package httputil

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func jsonRequest(body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	return r
}

// TestBadRequestMapsErrorsToPreciseStatusCodes pins the status mapping. The
// point of the sentinel errors is that "the body was too big", "wrong
// Content-Type" and "malformed JSON" are three different client mistakes and
// must not collapse into one opaque 400.
func TestBadRequestMapsErrorsToPreciseStatusCodes(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"too large", ErrBodyTooLarge, http.StatusRequestEntityTooLarge},
		// Both sentinels set: TooLarge is checked first, which is the safer
		// answer (it tells the client to send less, not to fix its syntax).
		{"joined errors prefer 413", errors.Join(ErrInvalidBody, ErrBodyTooLarge), http.StatusRequestEntityTooLarge},
		{"wrong content type", ErrUnsupportedMediaType, http.StatusUnsupportedMediaType},
		{"invalid json", ErrInvalidBody, http.StatusBadRequest},
		// A body that could not be read is still a 400 (the request as sent is
		// unusable) but it must not be answered with the "your JSON is broken"
		// sentence.
		{"transport", ErrTransport, http.StatusBadRequest},
		{"unclassified", errors.New("boom"), http.StatusBadRequest},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			BadRequest(rec, req, tc.err)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want JSON even for a request error", ct)
			}
			var body map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("body is not the single error shape: %s", rec.Body.String())
			}
			if body["detail"] == "" {
				t.Errorf("error body has no detail: %v", body)
			}
		})
	}
}

// TestWrongContentTypeIsRejectedWith415 keeps a form post or an HTML body from
// being decoded as JSON. Without the check, a request with no Content-Type at
// all and an HTML body produced a 400 that looked like a client bug.
func TestWrongContentTypeIsRejectedWith415(t *testing.T) {
	for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "text/html", "application/xml"} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`))
		r.Header.Set("Content-Type", ct)
		var dst struct{}
		if err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst); !errors.Is(err, ErrUnsupportedMediaType) {
			t.Errorf("Content-Type %q: err = %v, want ErrUnsupportedMediaType", ct, err)
		}
	}
}

// TestContentTypeParametersAreTolerated keeps real clients working:
// "application/json; charset=utf-8" is what most HTTP libraries send, and
// treating it as an unsupported type would break every frontend.
func TestContentTypeParametersAreTolerated(t *testing.T) {
	for _, ct := range []string{
		"application/json",
		"application/json; charset=utf-8",
		"application/json;charset=UTF-8",
		"  application/json  ",
		"APPLICATION/JSON",
	} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`))
		r.Header.Set("Content-Type", ct)
		var dst struct {
			A int `json:"a"`
		}
		if err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst); err != nil {
			t.Errorf("Content-Type %q: err = %v, want accepted", ct, err)
		}
		if dst.A != 1 {
			t.Errorf("Content-Type %q: decoded a = %d", ct, dst.A)
		}
	}
}

// TestMissingContentTypeIsTolerated keeps non-browser clients (curl without -H,
// some health checkers) working. Being strict about the header is only worth it
// when there is a header to check.
func TestMissingContentTypeIsTolerated(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`))
	var dst struct {
		A int `json:"a"`
	}
	if err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst); err != nil {
		t.Fatalf("err = %v, want a request without Content-Type to be decoded", err)
	}
	if dst.A != 1 {
		t.Fatalf("a = %d, want 1", dst.A)
	}
}

// TestMalformedJSONIsRejectedWithASentinel keeps the handler's error mapping
// simple and keeps the decoder's own message available for the server log.
func TestMalformedJSONIsRejectedWithASentinel(t *testing.T) {
	for _, body := range []string{`{`, `not json`, `{"a":}`, ``} {
		var dst map[string]any
		err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(body), &dst)
		if err == nil {
			t.Errorf("body %q was accepted", body)
			continue
		}
		if !errors.Is(err, ErrInvalidBody) {
			t.Errorf("body %q: err = %v, want ErrInvalidBody", body, err)
		}
		if errors.Is(err, ErrBodyTooLarge) || errors.Is(err, ErrUnsupportedMediaType) {
			t.Errorf("body %q: err = %v, misclassified", body, err)
		}
	}
}

// TestUnknownFieldsAreRejected stops a typo in a client payload from being
// silently ignored: {"media_typ": "movie"} used to create a favourite with an
// empty media type and fail later with a confusing error.
func TestUnknownFieldsAreRejected(t *testing.T) {
	var dst struct {
		MediaID   int    `json:"media_id"`
		MediaType string `json:"media_type"`
	}
	if err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(`{"media_id":1,"media_typ":"movie"}`), &dst); !errors.Is(err, ErrInvalidBody) {
		t.Fatalf("err = %v, want ErrInvalidBody for an unknown field", err)
	}
}

// TestErrorResponsesShareOneShape is the API contract: every error is JSON
// {"code": ..., "detail": ...}, so a client has exactly one
// parser. http.Error's text/plain body was the odd one out.
func TestErrorResponsesShareOneShape(t *testing.T) {
	rec := httptest.NewRecorder()
	ErrorCode(rec, http.StatusTeapot, "teapot", "Çay demleniyor")
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body = %q, want JSON", rec.Body.String())
	}
	if body["detail"] != "Çay demleniyor" {
		t.Fatalf("body = %v", body)
	}

	rec = httptest.NewRecorder()
	ErrorCode(rec, http.StatusTooManyRequests, "rate_limited", "Çok fazla istek")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body = %q, want JSON", rec.Body.String())
	}
	if body["code"] != "rate_limited" || body["detail"] == "" {
		t.Fatalf("body = %v, want both a machine code and a human detail", body)
	}
}

// TestJSONSetsContentTypeAndStatus covers the success path, including a status
// that is not 200 (the clients branch on it).
func TestJSONSetsContentTypeAndStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	JSON(rec, http.StatusCreated, map[string]int{"id": 7})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var body map[string]int
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if body["id"] != 7 {
		t.Fatalf("body = %v", body)
	}
}

// TestMaxRequestBodyBytesIsOneMib pins the documented constant: it is quoted in
// the user-facing 413 message, so changing it silently makes the message a lie.
func TestMaxRequestBodyBytesIsOneMib(t *testing.T) {
	if MaxRequestBodyBytes != 1<<20 {
		t.Fatalf("MaxRequestBodyBytes = %d, want 1 MiB", MaxRequestBodyBytes)
	}

	// Exactly at the cap must still be accepted (1 MiB of JSON with room for
	// the envelope). This is a boundary, not a guess.
	const envelope = len(`{"t":""}`) // opening + closing braces, key and quotes
	payload := `{"t":"` + strings.Repeat("b", MaxRequestBodyBytes-envelope) + `"}`
	if len(payload) != MaxRequestBodyBytes {
		t.Fatalf("fixture is %d bytes, want %d", len(payload), MaxRequestBodyBytes)
	}
	var dst struct {
		T string `json:"t"`
	}
	if err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(payload), &dst); err != nil {
		t.Fatalf("a body of exactly MaxRequestBodyBytes was rejected: %v", err)
	}

	// One byte more must fail in both ReadJSON and ReadJSONWithWriter.
	over := `{"t":"` + strings.Repeat("b", MaxRequestBodyBytes) + `"}`
	if err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(over), &dst); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("one byte over the cap: err = %v, want ErrBodyTooLarge", err)
	}
	if err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(over), &dst); !errors.Is(err, ErrBodyTooLarge) {
		t.Fatalf("ReadJSONWithWriter over cap: err = %v, want ErrBodyTooLarge", err)
	}
}

// TestMultipartBodyIsRejected confirms the 415 path also covers a form upload,
// which would otherwise be decoded as JSON and fail with a confusing message.
func TestMultipartBodyIsRejected(t *testing.T) {
	var buf strings.Builder
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("username", "alice")
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(buf.String()))
	r.Header.Set("Content-Type", mw.FormDataContentType())

	var dst map[string]any
	if err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst); !errors.Is(err, ErrUnsupportedMediaType) {
		t.Fatalf("err = %v, want ErrUnsupportedMediaType for multipart/form-data", err)
	}
}

// TestTransportErrorIsNotReportedAsAnInvalidBody is the regression guard for
// the classification that used to be wrong: decodeJSON wrapped *every* decoder
// error as "%w: %w" with ErrInvalidBody, so a network failure (client gone
// mid-upload, connection reset by a proxy) produced the same 400 "Geçersiz
// istek gövdesi" as genuinely malformed JSON.
//
// That told the operator the client sent garbage at the exact moment the real
// story was a flaky network or a scanner that opens a socket and drops it, and
// it told the client to fix its JSON when the only thing that would help is a
// retry. The cause must still survive for the server log; the classification
// must not claim the payload was bad.
func TestTransportErrorIsNotReportedAsAnInvalidBody(t *testing.T) {
	transportErr := errors.New("connection reset by peer")
	r := httptest.NewRequest(http.MethodPost, "/", errReader{err: transportErr})
	r.Header.Set("Content-Type", "application/json")

	var logged bytes.Buffer
	prevWriter := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(prevWriter)

	var dst map[string]any
	err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst)
	if err == nil {
		t.Fatal("a transport error was swallowed")
	}
	if !errors.Is(err, transportErr) {
		t.Fatalf("err = %v, want the original cause to survive for the server log", err)
	}
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("err = %v, want ErrTransport so a caller can tell a dead connection from a bad payload", err)
	}
	if errors.Is(err, ErrInvalidBody) {
		t.Fatalf("err = %v, want NOT ErrInvalidBody: the client never sent a payload to blame", err)
	}
	if errors.Is(err, ErrBodyTooLarge) || errors.Is(err, ErrUnsupportedMediaType) {
		t.Fatalf("err = %v, misclassified", err)
	}

	// The network detail is for the server log...
	if !strings.Contains(logged.String(), "connection reset by peer") {
		t.Errorf("server log = %q, want the transport cause recorded for the operator", logged.String())
	}

	// The status stays 400 — an unusable request is the client's problem either
	// way — but the body must not hand the network detail back to the client.
	rec := httptest.NewRecorder()
	BadRequest(rec, r, err)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "connection reset") || strings.Contains(body, "reset by peer") {
		t.Errorf("error body leaks the transport detail: %s", body)
	}
	var decoded map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("body is not the single error shape: %s", body)
	}
	if decoded["detail"] == "" {
		t.Errorf("error body has no detail: %v", decoded)
	}
}

// TestAbortedUploadIsClassifiedFromARealSocket exercises the same split over a
// real connection, because that is the case the sentinel exists for: a client
// that announces a Content-Length, sends half a JSON document and vanishes.
//
// The raw-socket trick is deliberate — net/http's client will not produce a
// half-sent body on purpose, and the error that reaches the handler
// (io.ErrUnexpectedEOF from the connection, not from the parser) is the exact
// case a decoder-side inspection cannot tell apart from a malformed document.
func TestAbortedUploadIsClassifiedFromARealSocket(t *testing.T) {
	errCh := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var dst map[string]any
		err := ReadJSONWithWriter(httptest.NewRecorder(), r, &dst)
		errCh <- err
		BadRequest(w, r, err)
	}))
	defer srv.Close()

	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	req := "POST / HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\n" +
		"Content-Length: 200\r\nConnection: close\r\n\r\n" + `{"a":`
	if _, err := conn.Write([]byte(req)); err != nil {
		t.Fatalf("write: %v", err)
	}
	// Hang up mid-body: the server has 8 of the promised 200 bytes.
	conn.Close()

	err = <-errCh
	if err == nil {
		t.Fatal("an aborted upload was accepted")
	}
	if !errors.Is(err, ErrTransport) {
		t.Fatalf("err = %v, want ErrTransport (the client stopped sending, it did not send bad JSON)", err)
	}
	if errors.Is(err, ErrInvalidBody) {
		t.Fatalf("err = %v, a dropped connection must not be blamed on the payload", err)
	}
}

// TestTruncatedBodyInMemoryStaysAClientFault pins the other half of the split.
// A body that arrived in full but ends mid-document is a malformed document, no
// matter that the decoder reports it with the same io.ErrUnexpectedEOF a dead
// connection produces.
func TestTruncatedBodyInMemoryStaysAClientFault(t *testing.T) {
	for _, body := range []string{"", "{", `{"a":`, `{"a":1`} {
		var dst map[string]any
		err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(body), &dst)
		if err == nil {
			t.Errorf("body %q was accepted", body)
			continue
		}
		if !errors.Is(err, ErrInvalidBody) {
			t.Errorf("body %q: err = %v, want ErrInvalidBody (the bytes arrived; the document is broken)", body, err)
		}
		if errors.Is(err, ErrTransport) {
			t.Errorf("body %q: err = %v, must not be classified as a transport failure", body, err)
		}
	}
}

// TestUntypedFieldValuesStayClientFaults covers the *json.UnmarshalTypeError
// branch: `{"n":"x"}` decodes cleanly as JSON but not into the target type, so
// it is the client's mistake, not the network's.
func TestUntypedFieldValuesStayClientFaults(t *testing.T) {
	var dst struct {
		N int `json:"n"`
	}
	err := ReadJSONWithWriter(httptest.NewRecorder(), jsonRequest(`{"n":"x"}`), &dst)
	if !errors.Is(err, ErrInvalidBody) {
		t.Fatalf("err = %v, want ErrInvalidBody for a type mismatch", err)
	}
	if errors.Is(err, ErrTransport) {
		t.Fatalf("err = %v, a type mismatch is a payload problem", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
