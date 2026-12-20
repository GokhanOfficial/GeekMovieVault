package provider

// stream.go is the streaming transport: it reads the sidecar's NDJSON
// /streams/stream answer and hands each event to a callback as it arrives.
//
// It is a second transport beside client.go's doJSON for one reason, and the
// reason is the whole file: a body that can stay open for 120 s cannot go
// through either half of that path. c.http carries
// `Timeout: requestDeadline()+httpTimeoutMargin` (25 s budget + 2 s grace + 5 s
// margin = 32 s at the defaults) and would kill the stream a minute early, and
// doJSON does io.ReadAll followed by a single json.Unmarshal, which delivers
// nothing until the end — the exact "everything arrives at once" failure the
// streaming route exists to remove.
//
// So this transport's http.Client has **Timeout: 0**, deliberately, and the
// caller's context is the only deadline. That is the single line in this file
// most likely to be "tidied" back into the shared client by someone who sees a
// client without a timeout and reads it as an oversight. It is not: the relay in
// internal/handler owns the 120 s budget, and it must be free to exceed the
// fan-out budget because this route's promise is a longer, progressive answer.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"geekmovievault/internal/httputil"
)

const (
	// streamEndpoint is the sidecar route, not a URL: the base comes from config.
	streamEndpoint = "/streams/stream"

	// maxStreamBytes caps one whole stream body.
	//
	// The JSON route's 4 MiB is sized for "a few candidates per provider". A
	// stream carries more events than that — `started` and `empty` for every
	// provider in the pool, plus the sources — but the pool is capped at 40 and a
	// source line is about a kilobyte, so 8 MiB is roughly twenty times the
	// largest answer the contract permits. The cap exists so a sidecar that is
	// not speaking this contract cannot make this process buffer without limit.
	maxStreamBytes = 8 << 20
)

// errStreamTooLarge is what cappedReader returns past its budget. It is a
// sentinel so the failure reads as "this stream was too big" rather than as the
// malformed JSON that a silently truncated reader would produce.
var errStreamTooLarge = errors.New("stream exceeds the size cap")

// StreamEvent is one decoded line of the sidecar's stream.
//
// SECURITY: a `source` event carries a Candidate, which holds the live CDN URL
// and the headers that URL needs. This type therefore has no json tags AT ALL,
// on purpose: a handler that marshals it by mistake produces Go field names
// instead of a wire shape, and the mistake shows up in the first response rather
// than shipping a CDN link to a browser. The client-facing event the relay
// writes is a different type, built field by field.
type StreamEvent struct {
	// T is the event kind: ready, started, source, empty, failed, skipped, hb,
	// done. A kind this build does not know is skipped and logged; it is never an
	// error, so a newer sidecar cannot break an older server.
	T string

	// ready: the pool about to be scanned. The UI draws its "searching" rows from
	// this, which is why it is the first line and the relay must not drop it.
	RequestID string
	Providers []StreamProvider
	Total     int
	BudgetMS  int

	// started, empty, failed, skipped: which provider, and why it is silent.
	Provider string
	AtMS     int
	Error    string
	Reason   string

	// source. Candidate is non-nil exactly when T is "source"; a candidate this
	// client refused never produces an event at all (see StreamsStream).
	Candidate *Candidate

	// done: the terminal counts. CutOff is the wire's `cut_off`, "" when the pool
	// drained. Cached is the sidecar's always-false field — the relay overrides it
	// with its own answer, which is the one a viewer's second visit can prove.
	Count                int
	ProvidersWithSources int
	Partial              bool
	CutOff               string
	Cached               bool
	ElapsedMS            int
}

// StreamProvider is one entry of a `ready` event.
type StreamProvider struct {
	// Key is the namespaced working key ("<manifest_id>-<provider_id>"). It is
	// what a `source` event's Provider matches; Display is what a human reads.
	Key     string
	Display string
}

// StreamsStream runs the fan-out as a stream, calling emit for every event the
// sidecar sends, and returns what the stream collected.
//
// The returned StreamsResult is what the caller caches: the relay writes it to
// the same store Sources reads, which is what makes the second viewer of a title
// pay nothing. (The brief sketched this function as returning only an error. It
// returns the result as well because Part C's cache write has no other way to
// reach it without the relay re-doing this file's URL and header gates on raw
// wire fields.)
//
// A nil emit is a programming error and reported as one, not skipped silently: a
// stream nobody is listening to still costs a full fan-out.
func (c *Client) StreamsStream(ctx context.Context, req StreamRequest, emit func(StreamEvent) error) (StreamsResult, error) {
	if err := validateStreamRequest(req); err != nil {
		return StreamsResult{}, err
	}
	if emit == nil {
		return StreamsResult{}, fmt.Errorf("provider %s: nil emit: %w", streamEndpoint, ErrBadRequest)
	}

	raw, err := json.Marshal(requestBodyFor(req))
	if err != nil {
		return StreamsResult{}, fmt.Errorf("provider %s: encode request: %v", streamEndpoint, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+streamEndpoint, bytes.NewReader(raw))
	if err != nil {
		return StreamsResult{}, fmt.Errorf("provider %s: build request: %v", streamEndpoint, err)
	}
	httpReq.Header.Set("Accept", "application/x-ndjson")
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.stream.Do(httpReq)
	if err != nil {
		return StreamsResult{}, classifyTransportError(streamEndpoint, ctx, err)
	}
	defer resp.Body.Close()

	// A non-2xx answer is a bounded error document, exactly like doJSON's: this is
	// the branch that keeps "the sidecar is down" from being rendered as "this
	// title has no sources".
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := httputil.ReadBounded(resp.Body, maxResponseBytes)
		return StreamsResult{}, classifyStatus(streamEndpoint, resp.StatusCode, body)
	}

	dec := json.NewDecoder(&cappedReader{r: resp.Body, remaining: maxStreamBytes})

	var collected StreamsResult
	sawDone := false

	for {
		var line wireStreamEvent
		if err := dec.Decode(&line); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			if ctx.Err() != nil {
				// The caller's deadline or its client going away. Not a partial
				// answer: nobody is left to render one.
				return StreamsResult{}, classifyTransportError(streamEndpoint, ctx, err)
			}
			return StreamsResult{}, fmt.Errorf("provider %s: read stream: %w: %v", streamEndpoint, ErrUnavailable, err)
		}

		if line.T == "done" {
			sawDone = true
		}

		event := c.streamEventFor(line, &collected)
		if event == nil {
			continue
		}
		if err := emit(*event); err != nil {
			return collected, fmt.Errorf("provider %s: emit: %w", streamEndpoint, err)
		}
		if line.T == "done" {
			// The sidecar closes after `done`, so there is nothing left to read.
			// Returning here rather than waiting for EOF keeps a slow FIN from
			// holding the relay's goroutine open after the answer is complete.
			break
		}
	}

	if !sawDone {
		// The body ended without the terminal event: a sidecar that died, or a
		// proxy that cut the response. The relay's `finally` depends on `done`, so
		// this is recorded as a cut-off rather than left to look like a complete
		// answer — and a cut-off answer is never cached.
		collected.truncated = true
		collected.Failed = append(collected.Failed, Failure{
			Provider: sidecarFailureProvider,
			Error:    "cut off: stream ended without done",
		})
		slog.Warn("provider stream ended without a done event", "request_id", "")
	}

	return collected, nil
}

// streamEventFor maps one wire line onto a StreamEvent and records anything the
// collected result needs from it.
//
// nil means "nothing to emit": a heartbeat, a line this build does not understand,
// or a source this client refused. The refused case still emits something — a
// `failed` event — because the relay's provider map has a "searching" row for that
// provider and nothing else would ever resolve it. The refusal itself is recorded
// in collected.Failed, which is where the cache and the missing list read it from.
func (c *Client) streamEventFor(line wireStreamEvent, collected *StreamsResult) *StreamEvent {
	switch line.T {
	case "ready":
		providers := make([]StreamProvider, 0, len(line.Providers))
		for _, p := range line.Providers {
			providers = append(providers, StreamProvider{Key: p.Key, Display: p.Display})
		}
		return &StreamEvent{
			T:         "ready",
			RequestID: line.RequestID,
			Providers: providers,
			Total:     line.Total,
			BudgetMS:  line.BudgetMS,
		}

	case "started":
		return &StreamEvent{T: "started", Provider: line.Provider, AtMS: line.AtMS}

	case "empty":
		return &StreamEvent{T: "empty", Provider: line.Provider, AtMS: line.AtMS}

	case "failed":
		// Recorded, not just emitted. buildSourcesResult derives `partial` and
		// `missing_providers` from Failed, and the answer this run stores is what the
		// NEXT visit reads — so a failure that only reached the browser would make the
		// cached answer claim every provider replied.
		//
		// The error text is not stored: Failure.Error is a fixed string the relay and
		// the sidecar both own, and it reaches logs and the cache, never the client.
		collected.Failed = append(collected.Failed, Failure{Provider: line.Provider, Error: line.Error})
		return &StreamEvent{T: "failed", Provider: line.Provider, Error: line.Error, AtMS: line.AtMS}

	case "skipped":
		// A provider that was never asked answered nothing. It counts as a failure for
		// the same reason: the viewer's list is shorter than the pool, and only Failed
		// carries that fact into the cache.
		//
		// The reason becomes the fixed `cut off:` prefix — the wire's `reason` is
		// `budget`, and the JSON path's contract is that a shortened answer is marked
		// by a `cut off:` failure (see normaliseStreams). Reusing that string keeps ONE
		// rule for "this list is short because we stopped", whoever stopped.
		collected.Failed = append(collected.Failed, Failure{
			Provider: line.Provider,
			Error:    "cut off: " + line.Reason,
		})
		return &StreamEvent{T: "skipped", Provider: line.Provider, Reason: line.Reason}

	case "source":
		// The same gate Sources applies to a /streams candidate. It is the boundary
		// that has to exist in THIS process (see the header of client.go), so it is
		// the same function, not a second copy.
		candidate, reason := c.normaliseCandidate(wireStream{
			Provider:     line.Provider,
			URL:          line.URL,
			Headers:      line.Headers,
			Quality:      line.Quality,
			Format:       line.Format,
			Lang:         line.Lang,
			ProviderName: line.ProviderName,
		})
		if reason != "" {
			slog.Warn("provider: rejected a streamed candidate",
				"provider", line.Provider, "url", logSafeURL(line.URL), "reason", reason)
			collected.Failed = append(collected.Failed, Failure{
				Provider: line.Provider,
				Error:    "candidate rejected: " + reason,
			})
			return &StreamEvent{T: "failed", Provider: line.Provider, Error: "candidate rejected"}
		}
		collected.Candidates = append(collected.Candidates, candidate)
		return &StreamEvent{T: "source", Provider: line.Provider, AtMS: line.AtMS, Candidate: &candidate}

	case "done":
		cutOff := ""
		if line.CutOff != nil {
			cutOff = *line.CutOff
		}
		if cutOff != "" {
			// The sidecar stopped before the pool drained. Same rule as
			// normaliseStreams: a shortened list must never be cached as though it
			// were complete.
			collected.truncated = true
		}
		return &StreamEvent{
			T:                    "done",
			Count:                line.Count,
			ProvidersWithSources: line.ProvidersWithSources,
			Partial:              line.Partial,
			CutOff:               cutOff,
			Cached:               line.Cached,
			ElapsedMS:            line.ElapsedMS,
		}

	case "hb":
		return nil
	}

	// An event kind this build does not know. Ignored and logged rather than
	// treated as an error: a newer sidecar emitting a new line must not fail
	// playback for an older server, and the log is where an operator learns the
	// two are out of step.
	slog.Debug("provider stream: ignoring an unknown event", "t", line.T)
	return nil
}

// wireStreamEvent is the decode target for one NDJSON line.
//
// It is a distinct type from StreamEvent because the two have different jobs:
// this one is the wire's shape (json tags, nullable cut_off, a raw URL string),
// and StreamEvent is the gate-passed shape the rest of the server sees. Merging
// them would put a json tag on a type that must not be marshalled.
type wireStreamEvent struct {
	T string `json:"t"`

	RequestID string `json:"request_id"`
	Providers []struct {
		Key     string `json:"key"`
		Display string `json:"display"`
	} `json:"providers"`
	Total    int `json:"total"`
	BudgetMS int `json:"budget_ms"`

	Provider string `json:"provider"`
	AtMS     int    `json:"at_ms"`
	Error    string `json:"error"`
	Reason   string `json:"reason"`

	ProviderName string            `json:"provider_name"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	Quality      string            `json:"quality"`
	Format       string            `json:"format"`
	Lang         string            `json:"lang"`

	Count                int     `json:"count"`
	ProvidersWithSources int     `json:"providers_with_sources"`
	Partial              bool    `json:"partial"`
	CutOff               *string `json:"cut_off"`
	Cached               bool    `json:"cached"`
	ElapsedMS            int     `json:"elapsed_ms"`
}

// cappedReader bounds a whole stream at `remaining` bytes and reports
// errStreamTooLarge instead of truncating.
//
// json.Decoder has no per-value size limit, so without this a sidecar (or
// something standing in for one) could stream indefinitely into this process.
// A silent truncation would surface as "unexpected EOF" — a decode error that
// reads like a malformed answer; returning a sentinel makes the cause legible.
type cappedReader struct {
	r         io.Reader
	remaining int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.remaining <= 0 {
		// One more read before refusing: a body that is EXACTLY the budget is a
		// complete answer, and the decoder asks again after consuming the last byte
		// to learn there is nothing left. Returning the sentinel here classified a
		// complete 8 MiB answer as a truncated one, on a boundary no test happened to
		// hit. Only data past the budget is an error; EOF is not.
		var probe [1]byte
		n, err := c.r.Read(probe[:])
		if n > 0 {
			return 0, errStreamTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > c.remaining {
		p = p[:c.remaining]
	}
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	return n, err
}
