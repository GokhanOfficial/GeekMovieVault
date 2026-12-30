package remux

import (
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
)

// ErrSelectedSubtitle lets a caller offer to retry without the requested track.
var ErrSelectedSubtitle = errors.New("remux: selected subtitle is unavailable")

// StreamBridgedDownload accepts only addresses minted by this download's local
// bridge. Neither provider headers nor remote URLs belong in subprocess arguments.
func (m *Manager) StreamBridgedDownload(ctx context.Context, w io.Writer, inputURL string, format string, validate func(string) error, selected *HLSSubtitleInput) (int64, error) {
	if validate == nil || validate(inputURL) != nil {
		return 0, errors.New("remux: invalid download address")
	}
	cfg := m.cfg
	if selected != nil {
		if validate(selected.URL) != nil {
			return 0, ErrSelectedSubtitle
		}
		// The WebVTT demuxer can report a stream for an empty or malformed
		// document. Require a real cue before committing the video headers.
		subCtx, cancel := context.WithTimeout(ctx, cfg.ProbeTimeout)
		out, err := newProcessGroupCmd(subCtx, cfg.FFprobePath, "-v", "error", "-protocol_whitelist", "http,tcp", "-f", "webvtt", "-count_packets", "-show_entries", "stream=nb_read_packets", "-of", "csv=p=0", "-i", selected.URL).Output()
		cancel()
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		count, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || count < 1 {
			return 0, ErrSelectedSubtitle
		}
	}
	d := downloadOptions{bridge: validate, selected: selected}
	n, err := d.stream(ctx, cfg, w, inputURL, nil, format)
	if ctx.Err() != nil {
		return n, ctx.Err()
	}
	// ffmpeg diagnostics may contain capability URLs. Don't expose stderr.
	if err != nil || n == 0 {
		return n, errors.New("remux: download failed")
	}
	return n, nil
}

// FFmpeg and ffprobe must use the same demuxer policy. A direct file must
// never be interpreted as a second playlist outside the bridge's parser.
func bridgeInputArgs(inputURL string) []string {
	if looksLikeHLSURL(inputURL) {
		return []string{"-protocol_whitelist", "http,tcp,crypto", "-f", "hls"}
	}
	return []string{"-protocol_whitelist", "http,tcp", "-format_whitelist", "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm"}
}

func (d downloadOptions) selectedMetadata(args []string) []string {
	if d.selected == nil {
		return args
	}
	args = append(args, "-disposition:s", "0", "-disposition:s:0", "default")
	if lang := iso6392Lang(d.selected.Language); lang != "" {
		args = append(args, "-metadata:s:s:0", "language="+lang)
	}
	if title := stripCRLF(strings.TrimSpace(d.selected.Title)); title != "" {
		// MOV stores the track name as handler_name, Matroska uses title.
		args = append(args, "-metadata:s:s:0", "title="+title, "-metadata:s:s:0", "handler_name="+title)
	}
	return args
}
