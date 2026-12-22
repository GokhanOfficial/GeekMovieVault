// Package httputil provides JSON response helpers for HTTP handlers.
package httputil

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
)

// MaxRequestBodyBytes caps the size of a decoded JSON request body.
//
// Without a cap, ReadTimeout is the only limit: an attacker can stream gigabytes
// to a login endpoint for 10 seconds and pin that much memory per connection,
// turning a cheap DoS into an OOM kill of the whole process. 1 MiB is far more
// than any request in this API needs (the largest is a favourites payload).
const MaxRequestBodyBytes = 1 << 20

// Sentinel errors returned by ReadJSON so handlers can map them to precise
// status codes and user-facing messages instead of a generic "bad request".
var (
	// ErrBodyTooLarge means the body exceeded MaxRequestBodyBytes.
	ErrBodyTooLarge = errors.New("request body too large")
	// ErrUnsupportedMediaType means the Content-Type was not application/json.
	ErrUnsupportedMediaType = errors.New("Content-Type must be application/json")
	// ErrInvalidBody means the payload was not valid JSON for the target type.
	ErrInvalidBody = errors.New("invalid JSON body")
	// ErrResponseTooLarge means an upstream response exceeded the byte limit.
	ErrResponseTooLarge = errors.New("response exceeds the size limit")
	// ErrTransport means the body could not be *read*, as opposed to being
	// unreadable: the client went away mid-upload, a proxy hung up, the socket
	// was reset.
	//
	// It is deliberately not a flavour of ErrInvalidBody. Collapsing the two
	// made every network hiccup answer 400 "Geçersiz istek gövdesi", so the
	// operator was told the client sent garbage JSON at the exact moment the
	// real problem was a flaky network or a scanner that opens a socket and
	// drops it. The distinction is also what lets a caller answer differently:
	// a malformed body will never succeed on a retry, a transport failure might.
	ErrTransport = errors.New("request body could not be read")
)

// JSON writes a JSON response with the given status code and data.
func JSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("httputil.JSON encode error: %v", err)
	}
}

// Error is the generic fallback for callers without a specific failure code.
func Error(w http.ResponseWriter, status int, message string) {
	ErrorCode(w, status, CodeRequestFailed, message)
}

// ErrorCode writes a JSON error response that also carries a stable machine
// readable "code". Clients that need to react programmatically (e.g. retrying
// after a 429) should branch on "code" and only show "detail" to humans.
func ErrorCode(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, map[string]string{"code": code, "detail": message})
}

// ReadJSON decodes a JSON request body into the given struct, enforcing the
// Content-Type requirement and the MaxRequestBodyBytes cap.
func ReadJSON(r *http.Request, dst any) error {
	tracker := &readTracker{ReadCloser: r.Body}
	return decodeJSON(r, http.MaxBytesReader(nil, tracker, MaxRequestBodyBytes), tracker, dst)
}

// ReadJSONWithWriter behaves exactly like ReadJSON but takes the ResponseWriter
// so that http.MaxBytesReader can close the connection as soon as the client
// exceeds the cap, instead of letting it keep pushing bytes at us.
func ReadJSONWithWriter(w http.ResponseWriter, r *http.Request, dst any) error {
	tracker := &readTracker{ReadCloser: r.Body}
	return decodeJSON(r, http.MaxBytesReader(w, tracker, MaxRequestBodyBytes), tracker, dst)
}

// decodeJSON does the shared Content-Type check and decoding. src is already
// size-limited by the caller; tracker is the reader underneath it, consulted
// only to tell a dropped connection from a malformed document.
func decodeJSON(r *http.Request, src io.Reader, tracker *readTracker, dst any) error {
	if ct := r.Header.Get("Content-Type"); ct != "" {
		mediaType := strings.TrimSpace(strings.SplitN(ct, ";", 2)[0])
		if !strings.EqualFold(mediaType, "application/json") {
			return ErrUnsupportedMediaType
		}
	}

	dec := json.NewDecoder(src)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return ErrBodyTooLarge
		}
		// Did the bytes ever arrive? The decoder reports a dropped connection
		// and a broken document with the same kinds of error (a body that ends
		// mid-document is io.ErrUnexpectedEOF, and so is a body the client
		// stopped sending), so the error value cannot answer the question — but
		// the reader underneath can, and that is the honest source: every error
		// the decoder itself raises is a statement about the payload, while a
		// read failure never is. The network detail goes to the server log and
		// stays in the returned error for the handler's own logging; BadRequest
		// answers with a static message.
		if !bodyDelivered(tracker) {
			log.Printf("httputil: request body read failed (%s %s): %v", r.Method, r.URL.Path, err)
			// Wrap with %w so errors.Is(err, ErrTransport) works, and keep the
			// cause for the log.
			return fmt.Errorf("%w: %w", ErrTransport, err)
		}
		// Wrap with %w so errors.Is(err, ErrInvalidBody) works, and keep the
		// decoder's own message for the server log only. This covers every
		// decoder-side complaint: *json.SyntaxError, *json.UnmarshalTypeError,
		// the DisallowUnknownFields rejection, io.EOF for an empty body and
		// io.ErrUnexpectedEOF for one that was delivered truncated.
		return fmt.Errorf("%w: %w", ErrInvalidBody, err)
	}
	return nil
}

// bodyDelivered reports whether the request body was read to a clean EOF, i.e.
// the server really did receive everything the client sent. It is the whole
// payload/transport split: a read that failed says nothing about the shape of
// the document, and a document the decoder rejected is a client fault even when
// the failure looks like a transport error.
func bodyDelivered(tracker *readTracker) bool {
	// A nil tracker means the body was not wrapped by ReadJSON (a direct
	// handler read, a middleware that replaced it): do not guess, treat it as
	// delivered and keep the historical ErrInvalidBody classification.
	return tracker == nil || tracker.readErr == nil
}

// readTracker remembers the last non-EOF read failure.
//
// Without it an aborted upload is indistinguishable from a malformed document,
// and the two produce opposite answers for the client: fix your JSON vs. try
// again. It embeds the body so http.MaxBytesReader still sees an io.ReadCloser
// and can close the connection on an oversized request.
type readTracker struct {
	io.ReadCloser
	readErr error
}

func (t *readTracker) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		t.readErr = err
	}
	return n, err
}

// BadRequest maps a ReadJSON error onto the right HTTP status and writes a
// consistent Turkish error body. Handlers should prefer this over a hardcoded
// 400 so that oversized bodies return 413 and a wrong Content-Type returns 415
// instead of being reported as generic bad JSON.
//
// The body is a static, human-readable sentence in every branch: the decoder's
// own message and the network error stay in the server log, because a
// response that echoes "unexpected EOF" or a connection address back to an
// anonymous client is both unreadable and an information leak.
func BadRequest(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrBodyTooLarge):
		ErrorCode(w, http.StatusRequestEntityTooLarge, CodeBodyTooLarge, "İstek gövdesi çok büyük (en fazla 1 MB)")
	case errors.Is(err, ErrUnsupportedMediaType):
		ErrorCode(w, http.StatusUnsupportedMediaType, CodeUnsupportedMediaType, "Content-Type başlığı application/json olmalı")
	case errors.Is(err, ErrTransport):
		// 400, not 5xx: the request as sent is unusable, but the cause is ours
		// to log, not the client's to fix.
		ErrorCode(w, http.StatusBadRequest, CodeBodyReadFailed, "İstek gövdesi alınamadı")
	default:
		ErrorCode(w, http.StatusBadRequest, CodeInvalidBody, "Geçersiz istek gövdesi")
	}
}

// ReadBounded reads at most limit bytes from r and returns ErrResponseTooLarge
// if the stream contains more data, preventing silent truncation into malformed
// JSON errors.
func ReadBounded(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w (%d bytes)", ErrResponseTooLarge, limit)
	}
	return body, nil
}

// ErrorParams includes only explicitly selected public interpolation values.
func ErrorParams(w http.ResponseWriter, status int, code, message string, params map[string]any) {
	if len(params) == 0 {
		ErrorCode(w, status, code, message)
		return
	}
	JSON(w, status, map[string]any{"code": code, "detail": message, "params": params})
}
