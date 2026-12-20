package remux

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Probe inspects inputURL using ffprobe to find the best video stream, all
// audio streams, and all subtitle streams.
func Probe(ctx context.Context, inputURL string, headers map[string]string) (ProbeResult, error) {
	return ProbeWithBinary(ctx, "ffprobe", inputURL, headers)
}

// ProbeWithBinary runs ffprobe at binaryPath against inputURL.
// If the standard probe fails (for example, an HLS master playlist whose
// segments use disguised extensions such as .jpg or .gif), it retries once
// with the HLS demuxer and -allowed_extensions ALL.
func ProbeWithBinary(ctx context.Context, binaryPath, inputURL string, headers map[string]string) (ProbeResult, error) {
	if strings.TrimSpace(binaryPath) == "" {
		binaryPath = "ffprobe"
	}

	res, err := runFFprobe(ctx, binaryPath, inputURL, headers, false)
	if err == nil && (res.HasVideo || len(res.AudioTracks) > 0) {
		return res, nil
	}
	if ctx.Err() != nil {
		return ProbeResult{}, ctx.Err()
	}

	// Retry explicitly as HLS with -allowed_extensions ALL for playlists
	// whose segments carry non-standard extensions (.gif, .jpg, .html, etc.).
	hlsRes, hlsErr := runFFprobe(ctx, binaryPath, inputURL, headers, true)
	if hlsErr == nil && (hlsRes.HasVideo || len(hlsRes.AudioTracks) > 0) {
		return hlsRes, nil
	}
	if err != nil {
		return ProbeResult{}, err
	}
	return res, nil
}

func runFFprobe(ctx context.Context, binaryPath, inputURL string, headers map[string]string, forceHLS bool) (ProbeResult, error) {
	args := []string{
		"-v", "quiet",
		"-probesize", "5M", "-analyzeduration", "3M",
		"-print_format", "json",
		"-show_streams",
		"-show_programs",
		"-show_format",
	}
	if forceHLS {
		args = append(args, "-f", "hls", "-allowed_extensions", "ALL")
	}
	args = append(args, httpInputArgs(headers)...)
	args = append(args, "-i", inputURL)

	cmd := newProcessGroupCmd(ctx, binaryPath, args...)
	var stdout bytes.Buffer
	stderr := &limitedBuffer{limit: maxStderrCapture}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ProbeResult{}, ctx.Err()
		}
		return ProbeResult{}, fmt.Errorf("ffprobe failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}

	return ParseProbeJSON(stdout.Bytes())
}

// ffprobeJSON mirrors the subset of ffprobe -print_format json output we need.
type ffprobeJSON struct {
	Streams  []ffprobeStream  `json:"streams"`
	Programs []ffprobeProgram `json:"programs"`
	Format   ffprobeFormat    `json:"format"`
}

type ffprobeProgram struct {
	Streams []ffprobeStream `json:"streams"`
}

type ffprobeFormat struct {
	BitRate    string            `json:"bit_rate"`
	Size       string            `json:"size"`
	Tags       map[string]string `json:"tags"`
	FormatName string            `json:"format_name"`
	Duration   string            `json:"duration"`
}

type ffprobeStream struct {
	Index       int               `json:"index"`
	CodecType   string            `json:"codec_type"`
	CodecName   string            `json:"codec_name"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	BitRate     string            `json:"bit_rate"`
	Channels    int               `json:"channels"`
	Disposition map[string]int    `json:"disposition"`
	Tags        map[string]string `json:"tags"`
}

// ParseProbeJSON parses ffprobe's JSON output into a ProbeResult.
func ParseProbeJSON(raw []byte) (ProbeResult, error) {
	var parsed ffprobeJSON
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ProbeResult{}, fmt.Errorf("parse ffprobe output: %w", err)
	}

	var res ProbeResult
	res.FormatName = strings.ToLower(strings.TrimSpace(parsed.Format.FormatName))
	for _, part := range strings.Split(res.FormatName, ",") {
		if strings.TrimSpace(part) == "hls" {
			res.IsHLS = true
			break
		}
	}
	if d, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64); err == nil && d > 0 {
		res.Duration = d
	}

	res.MajorBrand = strings.ToLower(strings.TrimSpace(tagFold(parsed.Format.Tags, "major_brand")))
	res.BitRate = parseBitrate(parsed.Format.BitRate)
	res.useSize(parseBitrate(parsed.Format.Size))
	videoOrd := 0
	audioOrd := 0
	subOrd := 0

	bestScore := int64(-1)
	bestBitrate := int64(-1)
	fallbackVideoFound := false
	fallbackVideoOrd := 0
	fallbackVideoStreamIdx := 0
	fallbackWidth := 0
	fallbackHeight := 0
	fallbackCodec := ""

	type audioMeta struct {
		track             AudioTrack
		hasVariantBitrate bool
		hasExplicitLabel  bool
	}
	var allAudio []audioMeta

	for _, st := range parsed.Streams {
		switch strings.ToLower(st.CodecType) {
		case "video":
			isAttachedPic := st.Disposition["attached_pic"] == 1
			if !fallbackVideoFound {
				fallbackVideoFound = true
				fallbackVideoOrd = videoOrd
				fallbackVideoStreamIdx = st.Index
				fallbackWidth = st.Width
				fallbackHeight = st.Height
				fallbackCodec = st.CodecName
			}
			if !isAttachedPic {
				pixels := int64(st.Width) * int64(st.Height)
				br := parseBitrate(st.BitRate)
				if br <= 0 {
					br = parseBitrate(tagFold(st.Tags, "variant_bitrate"))
				}
				if !res.HasVideo || pixels > bestScore || (pixels == bestScore && br > bestBitrate) {
					res.HasVideo = true
					res.BestVideoIndex = videoOrd
					res.BestVideoStreamIndex = st.Index
					res.VideoWidth = st.Width
					res.VideoHeight = st.Height
					res.VideoCodec = st.CodecName
					bestScore = pixels
					bestBitrate = br
				}
			}
			videoOrd++

		case "audio":
			rawLang := strings.TrimSpace(tagFold(st.Tags, "language"))
			lang := normalizeLang(rawLang)
			title := strings.TrimSpace(tagFold(st.Tags, "title"))
			tr := AudioTrack{
				StreamIndex: st.Index,
				AudioIndex:  audioOrd,
				Language:    lang,
				Title:       title,
				Codec:       strings.ToLower(strings.TrimSpace(st.CodecName)),
				Channels:    st.Channels,
				Default:     st.Disposition["default"] == 1,
			}
			allAudio = append(allAudio, audioMeta{
				track:             tr,
				hasVariantBitrate: strings.TrimSpace(tagFold(st.Tags, "variant_bitrate")) != "",
				hasExplicitLabel:  rawLang != "" || title != "",
			})
			audioOrd++

		case "subtitle":
			codec := strings.ToLower(strings.TrimSpace(st.CodecName))
			lang := normalizeLang(tagFold(st.Tags, "language"))
			title := strings.TrimSpace(tagFold(st.Tags, "title"))
			res.SubtitleTracks = append(res.SubtitleTracks, SubtitleTrack{
				StreamIndex:   st.Index,
				SubtitleIndex: subOrd,
				Language:      lang,
				Title:         title,
				Codec:         codec,
				IsText:        IsTextSubtitleCodec(codec),
				Default:       st.Disposition["default"] == 1,
			})
			subOrd++
		}
	}

	if !res.HasVideo && fallbackVideoFound {
		res.HasVideo = true
		res.BestVideoIndex = fallbackVideoOrd
		res.BestVideoStreamIndex = fallbackVideoStreamIdx
		res.VideoWidth = fallbackWidth
		res.VideoHeight = fallbackHeight
		res.VideoCodec = fallbackCodec
	}

	// For multi-program streams (e.g. HLS master playlists with 1080p + 480p
	// variants), restrict audio tracks to the program owning the selected best
	// video stream so lower-resolution variant audio is never duplicated.
	// When that program exposes dedicated #EXT-X-MEDIA audio renditions
	// (tracks without variant_bitrate), prefer them over redundant untagged
	// muxed audio inside the video TS variant.
	filteredAudio := allAudio
	if res.HasVideo && len(parsed.Programs) > 1 {
		var bestProgStreams map[int]bool
		for _, prog := range parsed.Programs {
			containsBest := false
			for _, ps := range prog.Streams {
				if ps.Index == res.BestVideoStreamIndex {
					containsBest = true
					break
				}
			}
			if containsBest {
				bestProgStreams = make(map[int]bool, len(prog.Streams))
				for _, ps := range prog.Streams {
					bestProgStreams[ps.Index] = true
				}
				break
			}
		}
		if len(bestProgStreams) > 0 {
			var inProg []audioMeta
			var dedicatedRenditions []audioMeta
			for _, a := range allAudio {
				if !bestProgStreams[a.track.StreamIndex] {
					continue
				}
				inProg = append(inProg, a)
				if !a.hasVariantBitrate || a.hasExplicitLabel {
					dedicatedRenditions = append(dedicatedRenditions, a)
				}
			}
			if len(dedicatedRenditions) > 0 {
				filteredAudio = dedicatedRenditions
			} else if len(inProg) > 0 {
				filteredAudio = inProg
			}
		}
	}

	if len(filteredAudio) > 0 {
		res.AudioTracks = make([]AudioTrack, 0, len(filteredAudio))
		for _, a := range filteredAudio {
			res.AudioTracks = append(res.AudioTracks, a.track)
		}
	}

	return res, nil
}
