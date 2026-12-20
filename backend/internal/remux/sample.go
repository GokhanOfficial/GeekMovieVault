package remux

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
)

func (p *ProbeResult) useSize(size int64) {
	if p.BitRate == 0 && size > 0 && p.Duration > 0 {
		if bps := float64(size) * 8 / p.Duration; bps > 0 && bps < 1<<63 {
			p.BitRate = int64(bps)
		}
	}
}

// ProbeSampleWithBinary is the untrusted post-scan path. Only Go fetches
// bytes. No playlist retry, network access, local file access, or disk staging.
func ProbeSampleWithBinary(ctx context.Context, binary string, sample []byte, size int64) (ProbeResult, error) {
	if binary == "" {
		binary = "ffprobe"
	}
	cmd := newProcessGroupCmd(ctx, binary, "-v", "error", "-probesize", "2M", "-analyzeduration", "2M",
		"-protocol_whitelist", "pipe", "-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi",
		"-show_entries", "format=format_name,duration,bit_rate,size:format_tags=major_brand:stream=index,codec_type,codec_name,width,height,channels,bit_rate:stream_tags=language,title:stream_disposition=default,attached_pic",
		"-of", "json", "-i", "pipe:0")
	cmd.Stdin = bytes.NewReader(sample)
	output := &limitedBuffer{limit: 512 << 10}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return ProbeResult{}, err
	}
	p, err := ParseProbeJSON(output.buf.Bytes())
	if err != nil {
		return ProbeResult{}, err
	}
	if !p.HasVideo || p.IsHLS {
		return ProbeResult{}, errors.New("no file video")
	}
	p.useSize(size)
	return p, nil
}

// DirectPlayable requires a positive MP4 identification. An extension alone
// cannot override the demuxer, codec checks, or embedded track requirements.
func (p ProbeResult) DirectPlayable(raw string) bool {
	if p.IsHLS || !p.HasVideo || len(p.AudioTracks) > 1 || len(p.SubtitleTracks) != 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".mkv", ".avi", ".mov", ".webm", ".3gp":
		return false
	}
	if p.MajorBrand == "qt" || strings.HasPrefix(p.MajorBrand, "3g") {
		return false
	}
	if !strings.Contains(","+p.FormatName+",", ",mp4,") {
		return false
	}
	switch p.VideoCodec {
	case "h264", "vp9", "av1":
	default:
		return false
	}
	if len(p.AudioTracks) == 1 {
		switch p.AudioTracks[0].Codec {
		case "aac", "mp3", "opus":
		default:
			return false
		}
	}
	return true
}

// ProbePlaylist reads only declarations in the master. Never follow a URI.
func ProbePlaylist(body []byte) (ProbeResult, error) {
	p := ProbeResult{IsHLS: true}
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("#EXTM3U")) {
		return p, errors.New("invalid playlist")
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		line = strings.TrimSpace(line)
		if attrs, ok := strings.CutPrefix(line, "#EXT-X-STREAM-INF:"); ok {
			p.BitRate = max(p.BitRate, parseBitrate(parseHLSAttrList(attrs)["BANDWIDTH"]))
		}
		if attrs, ok := strings.CutPrefix(line, "#EXT-X-MEDIA:"); ok {
			a := parseHLSAttrList(attrs)
			switch a["TYPE"] {
			case "AUDIO":
				p.AudioTracks = append(p.AudioTracks, AudioTrack{Language: normalizeLang(a["LANGUAGE"]), Title: a["NAME"]})
			case "SUBTITLES":
				p.SubtitleTracks = append(p.SubtitleTracks, SubtitleTrack{Language: normalizeLang(a["LANGUAGE"]), Title: a["NAME"]})
			}
		}
	}
	return p, nil
}
