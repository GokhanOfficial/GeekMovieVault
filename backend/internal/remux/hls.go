package remux

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BuildHLSArgs builds pure-remux ffmpeg arguments that produce low-latency 4s
// HLS segments in outDir. When probe reports multiple audio tracks (DUAL), it
// builds a spec-compliant multi-audio master playlist using -var_stream_map.
// Embedded text subtitles are extracted alongside as WebVTT files.
func BuildHLSArgs(inputURL string, headers map[string]string, outDir string, probe ProbeResult) ([]string, []SubtitleOutput) {
	args := []string{
		"-hide_banner",
		"-loglevel", "error",
	}
	lowerURL := strings.ToLower(strings.TrimSpace(inputURL))
	if strings.HasPrefix(lowerURL, "http://") || strings.HasPrefix(lowerURL, "https://") {
		args = append(args, "-readrate", "1.5", "-readrate_initial_burst", "60",
			"-rw_timeout", "15000000", "-reconnect_on_network_error", "1", "-reconnect", "1", "-reconnect_streamed", "1", "-reconnect_delay_max", "5")
	}
	args = append(args, httpInputArgs(headers)...)
	args = append(args, "-i", inputURL)

	videoIdx := 0
	if probe.HasVideo && probe.BestVideoIndex >= 0 {
		videoIdx = probe.BestVideoIndex
	}

	if len(probe.AudioTracks) > 1 {
		// Multi-audio / DUAL: map every audio track + best video stream and
		// link them through an audio group via -var_stream_map.
		defaultAudio := -1
		for i, a := range probe.AudioTracks {
			if a.Default {
				defaultAudio = i
				break
			}
		}
		if defaultAudio < 0 {
			defaultAudio = 0
		}

		usedNames := make(map[string]int, len(probe.AudioTracks))
		varMapParts := make([]string, 0, len(probe.AudioTracks)+1)

		for i, a := range probe.AudioTracks {
			args = append(args, "-map", fmt.Sprintf("0:a:%d", a.AudioIndex))
			lang := sanitizeVarStreamToken(normalizeLang(a.Language))
			if lang == "" {
				lang = "und"
			}
			baseName := sanitizeVarStreamToken(displayTrackName(a.Title, lang, i+1, "Audio"))
			if baseName == "" {
				baseName = fmt.Sprintf("Audio_%d", i+1)
			}
			usedNames[baseName]++
			name := baseName
			if usedNames[baseName] > 1 {
				name = fmt.Sprintf("%s_%d", baseName, usedNames[baseName])
			}

			part := fmt.Sprintf("a:%d,agroup:aud,language:%s,name:%s", i, lang, name)
			if i == defaultAudio {
				part += ",default:yes"
			}
			varMapParts = append(varMapParts, part)
		}

		args = append(args, "-map", fmt.Sprintf("0:v:%d", videoIdx))
		varMapParts = append(varMapParts, "v:0,agroup:aud")

		args = append(args,
			"-c:v", "copy",
			"-c:a", "copy",
			"-sn",
			"-f", "hls",
			"-hls_time", strconv.Itoa(DefaultHLSTimeSeconds),
			"-hls_list_size", "0",
			"-hls_playlist_type", "event",
			"-hls_flags", "independent_segments+temp_file",
			"-var_stream_map", strings.Join(varMapParts, " "),
			"-master_pl_name", "master.m3u8",
			"-hls_segment_filename", filepath.Join(outDir, "seg_%v_%05d.ts"),
			filepath.Join(outDir, "stream_%v.m3u8"),
		)
	} else {
		// Single audio (or audio-less): emit master.m3u8 directly.
		args = append(args,
			"-map", fmt.Sprintf("0:v:%d", videoIdx),
			"-map", "0:a:0?",
			"-c:v", "copy",
			"-c:a", "copy",
			"-sn",
			"-f", "hls",
			"-hls_time", strconv.Itoa(DefaultHLSTimeSeconds),
			"-hls_list_size", "0",
			"-hls_playlist_type", "event",
			"-hls_flags", "independent_segments+temp_file",
			"-hls_segment_filename", filepath.Join(outDir, "seg_%05d.ts"),
			filepath.Join(outDir, "master.m3u8"),
		)
	}

	// Extract embedded text subtitles alongside as WebVTT files in one pass.
	var subs []SubtitleOutput
	usedSubNames := make(map[string]int)
	for _, st := range probe.SubtitleTracks {
		if !st.IsText {
			continue
		}
		outIdx := len(subs)
		lang := normalizeLang(st.Language)
		baseName := sanitizeQuotedHLSAttr(displayTrackName(st.Title, lang, outIdx+1, "Subtitle"))
		if baseName == "" {
			baseName = fmt.Sprintf("Subtitle %d", outIdx+1)
		}
		usedSubNames[baseName]++
		name := baseName
		if usedSubNames[baseName] > 1 {
			name = fmt.Sprintf("%s %d", baseName, usedSubNames[baseName])
		}

		vttName := fmt.Sprintf("sub_%d.vtt", outIdx)
		plName := fmt.Sprintf("sub_%d.m3u8", outIdx)

		args = append(args,
			"-map", fmt.Sprintf("0:s:%d", st.SubtitleIndex),
			"-c:s", "webvtt",
			"-f", "webvtt",
			filepath.Join(outDir, vttName),
		)

		subs = append(subs, SubtitleOutput{
			Index:            outIdx,
			SubtitleIndex:    st.SubtitleIndex,
			Language:         lang,
			Name:             name,
			VTTFilename:      vttName,
			PlaylistFilename: plName,
			Default:          st.Default,
		})
	}

	return args, subs
}

// InjectSubtitlesIntoMaster ensures an HLS master playlist declares every
// extracted text subtitle track via #EXT-X-MEDIA:TYPE=SUBTITLES.
//
// If master is already a multivariant playlist (contains #EXT-X-STREAM-INF:),
// the subtitle declarations are injected and SUBTITLES="subs" is attached to
// every stream entry.
//
// If master is a single-variant media playlist (single-audio case) and subs is
// non-empty, a compliant multivariant wrapper playlist is returned referencing
// "media.m3u8" (which ReadFile maps back to the on-disk master.m3u8).
func InjectSubtitlesIntoMaster(master []byte, subs []SubtitleOutput) []byte {
	if len(subs) == 0 {
		return master
	}

	var mediaLines strings.Builder
	for _, s := range subs {
		def := "NO"
		if s.Default {
			def = "YES"
		}
		fmt.Fprintf(&mediaLines,
			"#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"%s\",LANGUAGE=\"%s\",DEFAULT=%s,AUTOSELECT=YES,URI=\"%s\"\n",
			sanitizeQuotedHLSAttr(s.Name),
			sanitizeQuotedHLSAttr(normalizeLang(s.Language)),
			def,
			s.PlaylistFilename,
		)
	}

	text := string(master)
	if !strings.Contains(text, "#EXT-X-STREAM-INF:") {
		// Single-variant media playlist -> wrap in a multivariant master playlist.
		var b strings.Builder
		b.WriteString("#EXTM3U\n")
		b.WriteString("#EXT-X-VERSION:3\n")
		b.WriteString(mediaLines.String())
		b.WriteString("#EXT-X-STREAM-INF:BANDWIDTH=4000000,SUBTITLES=\"subs\"\n")
		b.WriteString("media.m3u8\n")
		return []byte(b.String())
	}

	lines := strings.Split(text, "\n")
	var out strings.Builder
	injected := false
	for i, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if !injected && strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-STREAM-INF:") {
			out.WriteString(mediaLines.String())
			injected = true
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#EXT-X-STREAM-INF:") && !strings.Contains(line, "SUBTITLES=") {
			line += `,SUBTITLES="subs"`
		}
		out.WriteString(line)
		if i < len(lines)-1 {
			out.WriteByte('\n')
		}
	}
	if !injected {
		out.WriteString("\n")
		out.WriteString(mediaLines.String())
	}
	return []byte(out.String())
}

// BuildSubtitlePlaylist returns a spec-compliant HLS WebVTT subtitle playlist
// referencing sub.VTTFilename.
func BuildSubtitlePlaylist(sub SubtitleOutput, duration float64) []byte {
	dur := int(duration + 0.999)
	if dur <= 0 {
		dur = 7200
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:3\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", dur)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")
	fmt.Fprintf(&b, "#EXTINF:%d.000,\n", dur)
	b.WriteString(sub.VTTFilename)
	b.WriteByte('\n')
	b.WriteString("#EXT-X-ENDLIST\n")
	return []byte(b.String())
}

// DiscoverHLSSubtitles fetches an HLS master playlist and resolves any single-file
// WebVTT #EXT-X-MEDIA:TYPE=SUBTITLES renditions so ffmpeg can embed them during
// MKV/MP4 remux downloads. Best-effort: returns nil on any fetch/parse error.
func DiscoverHLSSubtitles(ctx context.Context, masterURL string, headers map[string]string, validator func(string) error) []HLSSubtitleInput {
	base, err := url.Parse(strings.TrimSpace(masterURL))
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") {
		return nil
	}

	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if validator != nil {
				return validator(req.URL.String())
			}
			return nil
		},
	}

	body, ok := fetchSmallText(ctx, client, masterURL, headers, validator)
	if !ok || !strings.HasPrefix(strings.TrimSpace(body), "#EXTM3U") {
		return nil
	}

	var out []HLSSubtitleInput
	seen := make(map[string]bool)

	for _, rawLine := range strings.Split(body, "\n") {
		if len(out) >= maxHLSDiscoveredSubs {
			break
		}
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "#EXT-X-MEDIA:") {
			continue
		}
		attrs := parseHLSAttrList(strings.TrimPrefix(line, "#EXT-X-MEDIA:"))
		if !strings.EqualFold(attrs["TYPE"], "SUBTITLES") {
			continue
		}
		rawURI := strings.TrimSpace(attrs["URI"])
		if rawURI == "" {
			continue
		}
		subRef, err := url.Parse(rawURI)
		if err != nil {
			continue
		}
		subPlaylistURL := base.ResolveReference(subRef).String()
		resolvedVTT := resolveHLSSubtitleVTT(ctx, client, subPlaylistURL, headers, validator)
		if resolvedVTT == "" || seen[resolvedVTT] {
			continue
		}
		seen[resolvedVTT] = true
		out = append(out, HLSSubtitleInput{
			URL:      resolvedVTT,
			Language: normalizeLang(attrs["LANGUAGE"]),
			Title:    strings.TrimSpace(attrs["NAME"]),
			Default:  strings.EqualFold(attrs["DEFAULT"], "YES"),
		})
	}
	return out
}

func resolveHLSSubtitleVTT(ctx context.Context, client *http.Client, subURL string, headers map[string]string, validator func(string) error) string {
	body, ok := fetchSmallText(ctx, client, subURL, headers, validator)
	if !ok {
		return ""
	}
	trimmed := strings.TrimPrefix(strings.TrimSpace(body), "\ufeff")
	if strings.HasPrefix(trimmed, "WEBVTT") {
		return subURL
	}
	if !strings.HasPrefix(trimmed, "#EXTM3U") {
		return ""
	}

	subBase, err := url.Parse(subURL)
	if err != nil {
		return ""
	}
	var segments []string
	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		segRef, err := url.Parse(line)
		if err != nil {
			continue
		}
		segments = append(segments, subBase.ResolveReference(segRef).String())
	}
	// Single-segment WebVTT subtitle playlist (standard VOD pattern on Turkish CDNs).
	if len(segments) != 1 {
		return ""
	}
	segURL := segments[0]
	if validator != nil && validator(segURL) != nil {
		return ""
	}
	return segURL
}

func fetchSmallText(ctx context.Context, client *http.Client, targetURL string, headers map[string]string, validator func(string) error) (string, bool) {
	if validator != nil && validator(targetURL) != nil {
		return "", false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", false
	}
	for k, v := range headers {
		k = stripCRLF(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		req.Header.Set(k, stripCRLF(v))
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHLSManifestFetchBytes))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

func parseHLSAttrList(s string) map[string]string {
	attrs := make(map[string]string)
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ',' || s[i] == ' ' || s[i] == '\t') {
			i++
		}
		eq := strings.IndexByte(s[i:], '=')
		if eq <= 0 {
			break
		}
		key := strings.ToUpper(strings.TrimSpace(s[i : i+eq]))
		i += eq + 1
		if i >= n {
			break
		}
		var val string
		if s[i] == '"' {
			i++
			start := i
			for i < n && s[i] != '"' {
				i++
			}
			val = s[start:i]
			if i < n && s[i] == '"' {
				i++
			}
		} else {
			start := i
			for i < n && s[i] != ',' {
				i++
			}
			val = strings.TrimSpace(s[start:i])
		}
		if key != "" {
			attrs[key] = val
		}
	}
	return attrs
}
