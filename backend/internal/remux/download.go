package remux

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
)

// BuildDownloadArgs builds pure-remux ffmpeg arguments that write either
// Matroska (mkv) or fragmented MP4 (mp4) directly to stdout (pipe:1) with zero
// temporary disk usage and zero video/audio re-encoding.
func BuildDownloadArgs(inputURL string, headers map[string]string, format string, probe ProbeResult) []string {
	fmtNorm := strings.ToLower(strings.TrimSpace(format))
	if fmtNorm != "mp4" {
		fmtNorm = "mkv"
	}

	isHLS := probe.IsHLS || (probe.FormatName == "" && looksLikeHLSURL(inputURL))
	hdrArgs := httpInputArgs(headers)

	args := []string{
		"-hide_banner",
		"-loglevel", "error",
	}
	if isHLS {
		args = append(args, "-f", "hls", "-allowed_extensions", "ALL")
	}
	args = append(args, hdrArgs...)
	args = append(args, "-i", inputURL)

	// Extra WebVTT inputs discovered from HLS #EXT-X-MEDIA:TYPE=SUBTITLES
	// renditions (which ffmpeg's HLS demuxer does not expose directly).
	for _, sub := range probe.ExternalHLSSubtitles {
		if strings.TrimSpace(sub.URL) == "" {
			continue
		}
		args = append(args, "-f", "webvtt")
		args = append(args, hdrArgs...)
		args = append(args, "-i", sub.URL)
	}

	videoIdx := 0
	if probe.HasVideo && probe.BestVideoIndex >= 0 {
		videoIdx = probe.BestVideoIndex
	}
	args = append(args, "-map", fmt.Sprintf("0:v:%d", videoIdx))

	explicitAudio := isHLS && len(probe.AudioTracks) > 0
	if explicitAudio {
		for _, a := range probe.AudioTracks {
			args = append(args, "-map", fmt.Sprintf("0:a:%d", a.AudioIndex))
		}
	} else {
		args = append(args, "-map", "0:a?")
	}

	// Track how many subtitle streams have been mapped so metadata indices match.
	mappedSubs := 0
	if fmtNorm == "mkv" {
		args = append(args, "-map", "0:s?")
		mappedSubs = len(probe.SubtitleTracks)
	} else {
		// Fragmented MP4: only map text subtitles (bitmap PGS/DVD subtitles
		// cannot be muxed into MP4 and would fail the remux).
		for _, sub := range probe.SubtitleTracks {
			if !sub.IsText {
				continue
			}
			args = append(args, "-map", fmt.Sprintf("0:s:%d", sub.SubtitleIndex))
			mappedSubs++
		}
	}

	extSubStart := mappedSubs
	extSubCount := 0
	for _, sub := range probe.ExternalHLSSubtitles {
		if strings.TrimSpace(sub.URL) == "" {
			continue
		}
		extSubCount++
		args = append(args, "-map", fmt.Sprintf("%d:0", extSubCount))
	}

	if fmtNorm == "mkv" {
		args = append(args, "-c", "copy")
	} else {
		args = append(args, "-c:v", "copy", "-c:a", "copy")
		if mappedSubs+extSubCount > 0 {
			args = append(args, "-c:s", "mov_text")
		}
	}

	// HLS MPEG-TS streams carry ADTS-framed AAC audio. Both Matroska and MP4
	// require ASC extradata via the zero-CPU aac_adtstoasc bitstream filter.
	if isHLS {
		if len(probe.AudioTracks) == 0 {
			args = append(args, "-bsf:a", "aac_adtstoasc")
		} else {
			for i, a := range probe.AudioTracks {
				if a.Codec == "" || a.Codec == "aac" {
					args = append(args, fmt.Sprintf("-bsf:a:%d", i), "aac_adtstoasc")
				}
			}
		}
	}

	// Preserve audio track language/title metadata cleanly in both MKV and fMP4.
	if explicitAudio {
		for i, a := range probe.AudioTracks {
			if lang := iso6392Lang(a.Language); lang != "" {
				args = append(args, fmt.Sprintf("-metadata:s:a:%d", i), "language="+lang)
			}
			if title := stripCRLF(strings.TrimSpace(a.Title)); title != "" {
				args = append(args, fmt.Sprintf("-metadata:s:a:%d", i), "title="+title)
			}
		}
	}

	// Preserve language/title metadata for embedded HLS WebVTT subtitles.
	extIdx := 0
	for _, sub := range probe.ExternalHLSSubtitles {
		if strings.TrimSpace(sub.URL) == "" {
			continue
		}
		outIdx := extSubStart + extIdx
		extIdx++
		if lang := iso6392Lang(sub.Language); lang != "" {
			args = append(args, fmt.Sprintf("-metadata:s:s:%d", outIdx), "language="+lang)
		}
		if title := stripCRLF(strings.TrimSpace(sub.Title)); title != "" {
			args = append(args, fmt.Sprintf("-metadata:s:s:%d", outIdx), "title="+title)
		}
	}

	if fmtNorm == "mkv" {
		args = append(args, "-f", "matroska", "pipe:1")
		return args
	}

	args = append(args,
		"-movflags", "frag_keyframe+delay_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	)
	return args
}

// needsStagedMKVPipe reports whether streaming MKV to a non-seekable pipe
// needs the zero-disk two-stage pipe (HLS -> delay_moov fMP4 -> Matroska).
// FFmpeg's Matroska muxer requires AAC AudioSpecificConfig extradata upfront
// when writing to a non-seekable pipe, whereas HLS ADTS AAC only acquires
// extradata after aac_adtstoasc processes the first packet. Piping through
// delay_moov fMP4 populates the 2-byte ASC header in real time with zero disk
// usage and zero re-encoding.
func needsStagedMKVPipe(inputURL string, format string, probe ProbeResult) bool {
	if strings.ToLower(strings.TrimSpace(format)) == "mp4" {
		return false
	}
	isHLS := probe.IsHLS || (probe.FormatName == "" && looksLikeHLSURL(inputURL))
	if !isHLS {
		return false
	}
	if len(probe.AudioTracks) == 0 {
		return true
	}
	for _, a := range probe.AudioTracks {
		if a.Codec == "" || a.Codec == "aac" {
			return true
		}
	}
	return false
}

// StreamDownload probes inputURL (best-effort) and streams a pure-remux MKV or
// fragmented MP4 directly to w, returning exact bytes written.
func StreamDownload(ctx context.Context, w io.Writer, inputURL string, headers map[string]string, format string) (int64, error) {
	return streamDownloadWithConfig(ctx, Config{}.withDefaults(), w, inputURL, headers, format)
}

func streamDownloadWithConfig(ctx context.Context, cfg Config, w io.Writer, inputURL string, headers map[string]string, format string) (int64, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}

	var probe ProbeResult
	probeCtx, cancelProbe := context.WithTimeout(ctx, cfg.ProbeTimeout)
	p, err := ProbeWithBinary(probeCtx, cfg.FFprobePath, inputURL, headers)
	cancelProbe()
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		// Best-effort probe: fall back cleanly to default stream mapping.
		slog.Warn("remux: ffprobe failed during download, using fallback stream map", "err", err)
	} else {
		probe = p
	}

	if probe.IsHLS || (probe.FormatName == "" && looksLikeHLSURL(inputURL)) {
		subCtx, cancelSub := context.WithTimeout(ctx, 5*time.Second)
		probe.ExternalHLSSubtitles = DiscoverHLSSubtitles(subCtx, inputURL, headers, cfg.URLValidator)
		cancelSub()
	}

	if needsStagedMKVPipe(inputURL, format, probe) {
		return streamDownloadStagedMKV(ctx, cfg, w, inputURL, headers, probe)
	}

	args := BuildDownloadArgs(inputURL, headers, format, probe)
	pipeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := newProcessGroupCmd(pipeCtx, cfg.FFmpegPath, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("remux: stdout pipe: %w", err)
	}
	stderr := &limitedBuffer{limit: maxStderrCapture}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("remux: start ffmpeg: %w", err)
	}

	buf := make([]byte, downloadCopyBufSize)
	written, copyErr := io.CopyBuffer(w, stdout, buf)
	if copyErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()

	if copyErr != nil {
		return written, copyErr
	}
	if waitErr != nil {
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		return written, fmt.Errorf("remux: ffmpeg exited with error: %w (%s)", waitErr, strings.TrimSpace(stderr.String()))
	}
	return written, nil
}

func streamDownloadStagedMKV(ctx context.Context, cfg Config, w io.Writer, inputURL string, headers map[string]string, probe ProbeResult) (int64, error) {
	pipeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stage1Args := BuildDownloadArgs(inputURL, headers, "mp4", probe)
	cmd1 := newProcessGroupCmd(pipeCtx, cfg.FFmpegPath, stage1Args...)
	stage1Out, err := cmd1.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("remux: stage1 stdout pipe: %w", err)
	}
	stderr1 := &limitedBuffer{limit: maxStderrCapture}
	cmd1.Stderr = stderr1

	hasSubs := len(probe.ExternalHLSSubtitles) > 0
	if !hasSubs {
		for _, sub := range probe.SubtitleTracks {
			if sub.IsText {
				hasSubs = true
				break
			}
		}
	}

	stage2Args := []string{
		"-hide_banner",
		"-loglevel", "error",
		"-i", "pipe:0",
		"-map", "0",
		"-c:v", "copy",
		"-c:a", "copy",
	}
	if hasSubs {
		stage2Args = append(stage2Args, "-c:s", "srt")
	}
	stage2Args = append(stage2Args, "-f", "matroska", "pipe:1")

	cmd2 := newProcessGroupCmd(pipeCtx, cfg.FFmpegPath, stage2Args...)
	cmd2.Stdin = stage1Out
	stage2Out, err := cmd2.StdoutPipe()
	if err != nil {
		return 0, fmt.Errorf("remux: stage2 stdout pipe: %w", err)
	}
	stderr2 := &limitedBuffer{limit: maxStderrCapture}
	cmd2.Stderr = stderr2

	if err := cmd1.Start(); err != nil {
		return 0, fmt.Errorf("remux: start stage1 ffmpeg: %w", err)
	}
	if err := cmd2.Start(); err != nil {
		cancel()
		_ = cmd1.Wait()
		return 0, fmt.Errorf("remux: start stage2 ffmpeg: %w", err)
	}

	buf := make([]byte, downloadCopyBufSize)
	written, copyErr := io.CopyBuffer(w, stage2Out, buf)
	if copyErr != nil {
		cancel()
	}
	waitErr2 := cmd2.Wait()
	if waitErr2 != nil {
		cancel()
	}
	waitErr1 := cmd1.Wait()

	if copyErr != nil {
		return written, copyErr
	}
	if waitErr1 != nil || waitErr2 != nil {
		if ctx.Err() != nil {
			return written, ctx.Err()
		}
		errMsg := strings.TrimSpace(stderr2.String())
		if s1 := strings.TrimSpace(stderr1.String()); s1 != "" {
			if errMsg != "" {
				errMsg = s1 + " | " + errMsg
			} else {
				errMsg = s1
			}
		}
		wErr := waitErr2
		if wErr == nil {
			wErr = waitErr1
		}
		return written, fmt.Errorf("remux: staged mkv ffmpeg exited with error: %w (%s)", wErr, errMsg)
	}
	return written, nil
}
