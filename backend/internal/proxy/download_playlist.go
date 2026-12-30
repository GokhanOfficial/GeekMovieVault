package proxy

import (
	"bytes"
	"net/url"
	"path"
	"strings"
)

// Playback tolerates references it cannot resolve. For a server-side demuxer
// every reference must instead be a local capability, or the playlist fails.
// Only emit supported tags, one normalized line at a time: an unknown tag
// must not give a different/future parser a second way to open a URL.
func (b *DownloadBridge) rewritePlaylist(body []byte, baseURL string, subtitles bool) ([]byte, error) {
	base, err := url.Parse(baseURL)
	if err != nil {
		return nil, errDownloadRoute
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(body), "\ufeff"))
	if !strings.HasPrefix(text, "#EXTM3U") || strings.ContainsAny(text, "\x00\\") {
		return nil, ErrNotAPlaylist
	}
	var out bytes.Buffer
	child, fragmented := false, false
	for raw := range strings.SplitSeq(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.ContainsRune(line, '\r') || strings.Contains(line, "{$") || len(line) > 16384 {
			return nil, errDownloadRoute
		}
		tag := tagName(line)
		switch {
		case line[0] != '#':
			ext := ".ts"
			switch {
			case child:
				ext = ".m3u8"
			case subtitles:
				ext = ".vtt"
			case fragmented:
				ext = ".m4s"
			default:
				if u, e := url.Parse(line); e == nil {
					switch suffix := strings.ToLower(path.Ext(u.Path)); suffix {
					case ".aac", ".ac3", ".eac3", ".mp3", ".m4s", ".mp4", ".m4a", ".vtt", ".webvtt", ".m3u8":
						ext = suffix
					}
				}
			}
			line, err = b.playlistReference(base, line, ext, false)
			child = false
		case uriTags[tag]:
			if tag == "#EXT-X-MAP" {
				fragmented = true
			}
			line, err = b.rewriteAttributes(base, tag, line)
		case tag == "#EXT-X-STREAM-INF":
			child = true
		case tag == "#EXTINF":
			// The optional title can contain arbitrary provider data.
			duration, _, _ := strings.Cut(line, ",")
			line = duration + ","
		case tag == "#EXTM3U", tag == "#EXT-X-TARGETDURATION", tag == "#EXT-X-MEDIA-SEQUENCE",
			tag == "#EXT-X-ENDLIST", tag == "#EXT-X-VERSION", tag == "#EXT-X-BYTERANGE",
			tag == "#EXT-X-DISCONTINUITY", tag == "#EXT-X-DISCONTINUITY-SEQUENCE",
			tag == "#EXT-X-PLAYLIST-TYPE", tag == "#EXT-X-INDEPENDENT-SEGMENTS",
			tag == "#EXT-X-PROGRAM-DATE-TIME", tag == "#EXT-X-START", tag == "#EXT-X-GAP":
		default:
			continue
		}
		if err != nil {
			return nil, err
		}
		// Do not forward URLs in metadata, or lines so long the reader may
		// split a tag in the middle and interpret its tail as a resource.
		if len(line) > 2048 || strings.Contains(strings.ReplaceAll(line, b.prefix, ""), "://") {
			return nil, errDownloadRoute
		}
		out.WriteString(line)
		out.WriteByte('\n')
		if out.Len() > 4<<20 {
			return nil, errDownloadRoute
		}
	}
	return out.Bytes(), nil
}

func (b *DownloadBridge) playlistReference(base *url.URL, ref, ext string, subtitlePlaylist bool) (string, error) {
	absolute, ok := resolveHLSReference(ref, base)
	if !ok {
		return "", errDownloadRoute
	}
	return b.register(downloadRoute{upstream: absolute, playlist: ext == ".m3u8", subtitles: subtitlePlaylist}, ext)
}

// Attribute values may contain quoted commas. Reject malformed or duplicate
// URI attributes so the demuxer cannot choose a different reference.
func (b *DownloadBridge) rewriteAttributes(base *url.URL, tag, line string) (string, error) {
	_, attrs, ok := strings.Cut(line, ":")
	if !ok {
		return "", errDownloadRoute
	}
	var ref string
	var start, end int
	subtitle := false
	for attrs != "" {
		name, rest, found := strings.Cut(attrs, "=")
		if !found || name == "" {
			return "", errDownloadRoute
		}
		// Accept only the attribute-name grammar shared by HLS readers.
		for _, c := range name {
			if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return "", errDownloadRoute
			}
		}
		var value string
		quoted := strings.HasPrefix(rest, "\"")
		if quoted {
			value, attrs, found = strings.Cut(rest[1:], "\"")
			if !found || attrs != "" && attrs[0] != ',' {
				return "", errDownloadRoute
			}
			attrs = strings.TrimPrefix(attrs, ",")
		} else {
			value, attrs, _ = strings.Cut(rest, ",")
			if strings.ContainsRune(value, '"') {
				return "", errDownloadRoute
			}
		}
		switch name {
		case "TYPE":
			subtitle = value == "SUBTITLES"
		case "URI":
			if !quoted || value == "" || ref != "" {
				return "", errDownloadRoute
			}
			ref = value
			start = len(line) - len(rest) + 1
			end = start + len(value)
		}
	}
	if ref == "" {
		return line, nil
	}
	ext := ".m4s"
	switch {
	case manifestURITags[tag]:
		ext = ".m3u8"
	case tag == "#EXT-X-KEY" || tag == "#EXT-X-SESSION-KEY":
		ext = ".key"
	case tag == "#EXT-X-MAP":
		ext = ".mp4"
	}
	local, err := b.playlistReference(base, ref, ext, subtitle)
	if err != nil {
		return "", err
	}
	return line[:start] + local + line[end:], nil
}
