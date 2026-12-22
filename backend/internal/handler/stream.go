package handler

import (
	"log"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"geekmovievault/internal/httputil"
	"geekmovievault/internal/middleware"
)

// StreamProxy handles GET /api/stream/proxy and GET /api/stream/proxy/{filename}.
//
// It no longer streams anything. The old contract addressed a stream by index into
// the upstream panel's `videos[]` array, and that array does not exist any more:
// the catalogue is TMDB, which has no stream links at all, and playback now comes
// from a provider fan-out that returns candidate sources addressed by an opaque
// source id (GET /api/media/{mediaID}/sources).
//
// The route stays registered — with its authentication check intact — so that a
// client which has not been updated yet gets a sentence it can act on instead of a
// bare 404 that reads as "the server is broken". The replacement path
// (/api/stream/play) lands with the HLS proxy; until then this is the honest
// answer.
func (h *Handler) StreamProxy(w http.ResponseWriter, r *http.Request) {
	// Authentication is still checked first, for the same reason it was added
	// here originally: `download` and the query shape must never be the difference
	// between anonymous access and a session. On a retired route the check also
	// keeps unauthenticated callers from learning anything about the deployment.
	user := middleware.UserFromContext(r.Context())
	if user == nil {
		httputil.ErrorCode(w, http.StatusUnauthorized, httputil.CodeAuthenticationRequired, "İzlemek veya indirmek için giriş yapmalısınız")
		return
	}
	httputil.ErrorCode(w, http.StatusGone, httputil.CodeStreamEndpointRetired, "Bu akış adresi artık kullanılmıyor. Kaynaklar /api/media/{id}/sources adresinden alınır.")
}

// createOrFetchDownloadLog creates or reuses a download log entry (within 12h window).
//
// The media id is a string because that is what the catalogue issues
// ("tmdb:movie:603"); the column became TEXT in migration 005.
func (h *Handler) createOrFetchDownloadLog(userID int, mediaID, mediaType string) int {
	threshold := time.Now().UTC().Add(-12 * time.Hour)

	var logID int
	err := h.DB.Get(&logID,
		`SELECT id FROM download_logs
		 WHERE user_id = ? AND media_id = ? AND media_type = ? AND started_at >= ?
		 LIMIT 1`,
		userID, mediaID, mediaType, threshold)
	if err == nil {
		return logID
	}

	result, err := h.DB.Exec(
		`INSERT INTO download_logs (user_id, media_id, media_type, bytes_transferred, completed)
		 VALUES (?, ?, ?, 0, 0)`,
		userID, mediaID, mediaType)
	if err != nil {
		log.Printf("failed to create download log: %v", err)
		return 0
	}
	id, _ := result.LastInsertId()
	return int(id)
}

// --- Filename helpers ---

// readablePattern requires a run of at least three consecutive ASCII letters in
// the *stem*. It is deliberately ASCII-only: a Turkish or Japanese title still
// carries some Latin run in the CDN's file name ("Kimya-Bakanimi.mkv"), and
// matching a long non-Latin run is indistinguishable from a hash in hex digits.
var readablePattern = regexp.MustCompile(`[a-zA-Z]{3,}`)

// machineStemPattern is a stem that is one unbroken alphanumeric token
// containing at least one digit: exactly the shape of a generated identifier
// ("a3f9c2d1e4", "deadbeef99"). A separator or a space makes a stem a name and
// exempts it, so "Alien-3" and "Movie" are kept while "deadbeef99" is not.
var machineStemPattern = regexp.MustCompile(`^[A-Za-z0-9]*[0-9][A-Za-z0-9]*$`)

// mediaExtensions are the file extensions an upstream video link may carry. A
// name without one of them is not a video file we recognise, so it is not
// trusted as the user's filename.
var mediaExtensions = map[string]bool{
	".mkv": true, ".mp4": true, ".m4v": true, ".avi": true, ".mov": true,
	".webm": true, ".ts": true, ".m3u8": true, ".mpd": true, ".flv": true,
	".ogv": true, ".mpg": true, ".mpeg": true, ".wmv": true,
}

// maxFilenameBytes caps the sanitized title. Windows' legacy MAX_PATH and many
// filesystems/extraction tools die well below the 255-byte per-component limit,
// and a too-long Content-Disposition makes the browser silently write the
// download as "download" with no extension at all.
const maxFilenameBytes = 180

// nonNegativeIndex parses a list index from a query parameter, clamping
// anything unusable to 0.
//
// strconv.Atoi's error used to be discarded, so "?video_idx=-1" reached
// videos[-1] and panicked: a remotely triggerable crash with no auth needed
// beyond a valid session, and no trace other than a stack line in the log. A
// non-numeric or negative value means "the first one", which is also what the
// existing out-of-range handling does.
func nonNegativeIndex(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// sanitizeFilename makes a media title safe to use as a filename while keeping
// Turkish characters intact.
//
// The old implementation replaced `[^\w\s.\-]` with "_", and in Go's regexp `\w`
// is ASCII-only ([0-9A-Za-z_]) — so "Yıldız: Savaş" became "Y_ld_z_ Sava_".
// For a Turkish-first product that silently destroys the one piece of metadata
// the user actually recognises, and it is impossible to recover afterwards.
//
// Rules:
//   - letters and digits of ANY script are kept (so ı, İ, ş, ğ, ç, ö, ü survive);
//   - path separators, Windows-reserved characters and control characters are
//     replaced with "_" (a "/" in a filename can also escape the intended
//     directory in any code that later joins the name onto a path);
//   - runs of whitespace collapse to a single space;
//   - leading/trailing dots and spaces are trimmed so the name cannot become
//     "." / ".." or a hidden file;
//   - the result is truncated on a rune boundary to maxFilenameBytes.
func sanitizeFilename(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))

	for _, r := range s {
		switch {
		case r == '/', r == '\\', r == ':', r == '*', r == '?',
			// Double quote would terminate the quoted-string in Content-Disposition.
			r == '"', r == '<', r == '>', r == '|', r == 0:
			// NUL is stripped by some layers and truncates C strings downstream.
			sb.WriteRune('_')
		case r < 0x20 || r == 0x7f: // C0 controls + DEL
			// Dropped entirely: they are invisible, break terminals and headers.
		case unicode.IsSpace(r):
			sb.WriteRune(' ')
		case unicode.IsLetter(r), unicode.IsDigit(r):
			sb.WriteRune(r)
		case r == '-' || r == '_' || r == '.' || r == '+' || r == '(' || r == ')' || r == '[' || r == ']':
			sb.WriteRune(r)
		default:
			// Other punctuation (e.g. "&", ",", "'", "!", "#") is harmless in a
			// filename and removing it makes titles hard to read, so keep it.
			sb.WriteRune(r)
		}
	}

	out := strings.TrimSpace(sb.String())
	// "." and ".." would resolve to the current/parent directory.
	out = strings.Trim(out, ".")
	out = strings.TrimSpace(out)

	return truncateBytes(out, maxFilenameBytes)
}

// truncateBytes shortens s to at most max bytes without splitting a UTF-8 rune.
func truncateBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	// Walk back to the start of the rune that the cut landed inside.
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], " ")
}

// extractOriginalFilename extracts a meaningful filename from the URL, or "" when
// the upstream name cannot be trusted as one.
//
// Two independent requirements, because the readability probe used to be run over
// the *whole* name: every media extension is at least three letters ("mkv",
// "mp4", "avi"), so `[a-zA-Z]{3,}` always matched the extension, the "random name"
// rejection could never fire for a real video file, and a hash-named CDN object
// ("a3f9c2d1e4.mkv") became the name the user saved the file as. The stem is now
// probed, and a recognised media extension is required as well — otherwise a
// hash-looking or non-video path segment (an id, a signed-internal token) becomes
// the filename.
//
// Returning "" is not a failure: the caller then falls back to the title, which is
// a better name than any hash.
func extractOriginalFilename(rawURL string) string {
	// PathUnescape, not QueryUnescape. The two differ in exactly one way that
	// matters for a filename: QueryUnescape maps "+" to a space, because that is
	// what a plus sign means in an application/x-www-form-urlencoded body or query
	// string. A media path segment is not a form — "Fast+and+Furious.mkv" is a
	// title with plus signs in it, and QueryUnescape silently rewrote it to "Fast
	// and Furious.mkv". The user's saved file was not the file the upstream
	// published. PathUnescape decodes %XX and leaves "+" alone, which is the
	// correct rule for a URL path.
	decoded, err := url.PathUnescape(rawURL)
	if err != nil {
		return ""
	}
	// The fragment is not part of the resource name either, and a "#" in a path is
	// a fragment delimiter to the browser, not a character in the file.
	if i := strings.IndexByte(decoded, '#'); i >= 0 {
		decoded = decoded[:i]
	}
	rawPath := strings.SplitN(decoded, "?", 2)[0]
	parts := strings.Split(rawPath, "/")
	filename := parts[len(parts)-1]

	if len(filename) < 5 {
		return ""
	}

	ext := strings.ToLower(path.Ext(filename))
	if !mediaExtensions[ext] {
		return ""
	}
	// The extension is stripped with the *original* case so the stem is exactly
	// what the name says, not what the lookup table spells.
	stem := strings.TrimSuffix(filename, path.Ext(filename))
	if !readablePattern.MatchString(stem) || machineStemPattern.MatchString(stem) {
		// Either the stem holds no word at all ("a3f9c2d1e4" has no run of three
		// letters) or it is one unbroken token with digits in it, which is what a
		// generated identifier looks like. Both mean the name carries no
		// information a human could recognise.
		return ""
	}
	// Sanitize here too: the upstream path segment ends up verbatim in the
	// Content-Disposition header, so an upstream name containing a quote or a
	// newline would otherwise let the upstream inject response headers.
	return sanitizeFilename(filename)
}
