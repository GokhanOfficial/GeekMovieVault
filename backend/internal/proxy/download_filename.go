package proxy

import (
	"mime"
	"net/http"
	"net/url"
	"path"
	"strings"
)

var mediaExtensions = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true,
	".webm": true, ".ts": true, ".m3u8": true, ".mpd": true, ".flv": true,
	".ogv": true, ".mpg": true, ".mpeg": true, ".wmv": true,
}

// MediaExtension returns a recognized video or playlist extension, never a source name.
func MediaExtension(filename string) string {
	if ext := strings.ToLower(path.Ext(filename)); mediaExtensions[ext] {
		return ext
	}
	return ""
}

// Direct downloads pass the upstream bytes through. Prefer the actual response
// over hints from a URL, which may redirect or contain only a signed token.
func directDownloadExtension(resp *http.Response, upstreamURL string) string {
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch kind {
	case "video/mp4":
		return ".mp4"
	case "video/x-matroska", "video/matroska":
		return ".mkv"
	case "video/webm":
		return ".webm"
	case "video/quicktime":
		return ".mov"
	case "video/x-msvideo":
		return ".avi"
	case "video/mp2t":
		return ".ts"
	case "video/mpeg":
		return ".mpeg"
	case "video/ogg":
		return ".ogv"
	case "video/x-ms-wmv":
		return ".wmv"
	case "video/x-flv":
		return ".flv"
	case "video/x-m4v":
		return ".m4v"
	}
	if resp.Request != nil && resp.Request.URL != nil {
		if ext := MediaExtension(resp.Request.URL.Path); ext != "" {
			return ext
		}
	}
	_, params, _ := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	if ext := MediaExtension(params["filename"]); ext != "" {
		return ext
	}
	if u, err := url.Parse(upstreamURL); err == nil {
		if ext := MediaExtension(u.Path); ext != "" {
			return ext
		}
	}
	return ".mp4"
}
