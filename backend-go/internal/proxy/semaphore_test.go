package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"geekmovievault/internal/config"
)

// TestReleaseStreamCountsAnUnheldRelease is the LOW finding on releaseStream.
//
// The `default:` arm used to be a bare no-op, framed as leniency. It is not: the
// deferred release runs exactly once per successful acquireStream, so an empty
// channel here means the semaphore invariant is broken. A double release hands a
// stranger a slot the streamer believes is still occupied, so
// PROXY_MAX_CONCURRENT_STREAMS stops bounding in-flight upstream connections — which
// is the entire purpose of the semaphore, and the thing that keeps a container from
// being OOM-killed by a few hundred anonymous 4K streams. Swallowing the signal is
// how that bound would be lost with nothing in the log.
func TestReleaseStreamCountsAnUnheldRelease(t *testing.T) {
	s := newTestStreamer(t, nil)

	if got := s.OverReleases.Load(); got != 0 {
		t.Fatalf("OverReleases = %d on a fresh streamer, want 0", got)
	}
	s.releaseStream()
	if got := s.OverReleases.Load(); got != 1 {
		t.Errorf("OverReleases = %d after releasing a slot that was never taken, want 1", got)
	}
	s.releaseStream()
	if got := s.OverReleases.Load(); got != 2 {
		t.Errorf("OverReleases = %d, want 2: the counter must keep rising, not latch", got)
	}
	// Capacity must remain bounded after over-releases.
	sCap := newTestStreamer(t, func(c *config.Config) { c.ProxyMaxConcurrentStreams = 1 })
	if err := sCap.acquireStream(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil), StreamOptions{}); err != nil {
		t.Fatal(err)
	}
	sCap.releaseStream()
	sCap.releaseStream()
	if err := sCap.acquireStream(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/x", nil), StreamOptions{}); err != nil || len(sCap.streams) != 1 {
		t.Fatalf("acquire after over-release: err=%v len=%d", err, len(sCap.streams))
	}
}

// TestReleaseStreamIsQuietOnABalancedPair is the control: the ordinary
// acquire-then-release path must not report anything, or the counter becomes noise
// and gets ignored.
func TestReleaseStreamIsQuietOnABalancedPair(t *testing.T) {
	s := newTestStreamer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/stream/proxy", nil)

	if err := s.acquireStream(rec, req, StreamOptions{}); err != nil {
		t.Fatalf("acquireStream: %v", err)
	}
	s.releaseStream()

	if got := s.OverReleases.Load(); got != 0 {
		t.Errorf("OverReleases = %d after a balanced acquire/release, want 0", got)
	}
	if got := len(s.streams); got != 0 {
		t.Errorf("%d slots still held after the release, want 0", got)
	}
}

// TestOverReleaseIsReportedInTheExistingInvariantTest is covered by
// TestReleaseStreamIsSafeWhenEmpty in streamer_test.go, which already reproduces the
// failure mode; the assertion added there is that the signal is now reported.

// TestSleepCtxReturnsPromptlyOnCancellation covers the retry-backoff fix.
//
// doWithRetry used time.After(delay) inside a select on the request context. When
// the context wins the race, time.After's timer stays armed in the runtime's timer
// heap for the full backoff — one stranded timer per abandoned stream, and the
// abandoned-stream burst is exactly the load the semaphore is trying to shed.
func TestSleepCtxReturnsPromptlyOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	const delay = 10 * time.Minute
	start := time.Now()
	cancel()

	err := sleepCtx(ctx, delay)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("sleepCtx returned nil on a cancelled context")
	}
	if elapsed > time.Second {
		t.Errorf("sleepCtx took %v to notice a cancelled context; it is waiting out the timer", elapsed)
	}
}

// TestSleepCtxWaitsForTheTimer is the other half: a live context must actually sleep,
// or the backoff is not a backoff and a failing upstream is hammered.
func TestSleepCtxWaitsForTheTimer(t *testing.T) {
	start := time.Now()
	if err := sleepCtx(context.Background(), 20*time.Millisecond); err != nil {
		t.Fatalf("sleepCtx on a live context: %v", err)
	}
	if elapsed := time.Since(start); elapsed < 20*time.Millisecond {
		t.Errorf("sleepCtx returned after %v, want at least the 20ms it was asked for", elapsed)
	}
}

// TestSleepCtxTreatsANonPositiveDelayAsNoWait keeps a zero or negative PROXY_RETRY_DELAY
// from becoming a busy loop against a failing upstream.
func TestSleepCtxTreatsANonPositiveDelayAsNoWait(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		start := time.Now()
		if err := sleepCtx(context.Background(), d); err != nil {
			t.Errorf("sleepCtx(%v) = %v, want nil", d, err)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Errorf("sleepCtx(%v) took %v", d, elapsed)
		}
	}
}
