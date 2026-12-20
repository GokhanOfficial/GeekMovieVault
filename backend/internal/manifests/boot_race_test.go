package manifests

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// TestPushWaitsForASidecarThatIsStillComingUp is the boot race, reproduced.
//
// compose starts this process on `provider: service_started`, not on its health:
// the sidecar has to be startable with an empty registry, or a stack where Go is
// the only source of the manifest list could never fill it. The sidecar does not
// bind its port until loadInitialRegistry() returns, though — and on a first boot
// with no committed generation that call downloads and requires every bundle in
// the lock, which is tens of seconds.
//
// The boot pass therefore POSTs into a port with no listener. Today that push fails
// once, is logged, and is not tried again until the 24-hour tick: a freshly started
// stack serves an empty pool for a day, which is the exact failure the boot pass
// exists to prevent. This test stands a server up only AFTER the first push would
// have been attempted, and asserts the registry still arrives.
func TestPushWaitsForASidecarThatIsStillComingUp(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "provider-addon", true)

	var refused atomic.Int32
	srv := h.srv
	h.sched.baseURL = srv.URL
	h.sched.client = srv.Client()

	// Close the listener so the first pushes fail the way a not-yet-listening
	// container does (connection refused), then serve again from the same address.
	srv.Close()
	addr := srv.Listener.Addr().String()

	var arrived atomic.Int32
	live := &http.Server{Addr: addr}
	live.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/registry/sync" {
			var body registrySyncRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			arrived.Add(1)
			h.mu.Lock()
			h.pushes = append(h.pushes, body)
			h.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"swap":"ok","loaded":[],"failed":[]}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"scrapers":[{"id":"imu","supportedTypes":["movie"],"filename":"providers/imu.js"}]}`)
	})

	// Come up after a beat, well within what a retry budget would cover but long
	// after the first POST. The retry interval is a package constant, so this has to
	// be comfortably shorter than it: the assertion is "the retry happened", not "a
	// particular number of them did".
	ready := make(chan struct{})
	go func() {
		time.Sleep(pushRetryInterval / 3)
		_ = live.ListenAndServe()
	}()
	go func() {
		for {
			time.Sleep(20 * time.Millisecond)
			resp, err := http.Get("http://" + addr + "/healthz")
			if err == nil {
				_ = resp.Body.Close()
				if resp.StatusCode > 0 {
					close(ready)
					return
				}
			}
		}
	}()
	t.Cleanup(func() { _ = live.Close() })

	_ = refused.Load()
	h.sched.pass(context.Background())

	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("the stand-in sidecar never came up")
	}

	if got := arrived.Load(); got == 0 {
		t.Fatalf("the sidecar received %d pushes; the boot pass gave up on the first connection "+
			"refusal and the next attempt is a day away", got)
	}
	if got := h.pushCount(); got == 0 {
		t.Fatal("no push reached the sidecar at boot")
	}
}

// TestPushGivesUpAfterItsRetryBudget pins the other side of the wait: a sidecar that
// never comes up must not hold a pass open indefinitely. The boot pass runs before the
// listener, so a push that never returns would delay the API starting.
//
// The transport returns a real *net.OpError wrapping ECONNREFUSED, because that is the
// shape the retry predicate matches. A bare fmt.Errorf would take the "not a dial
// failure" branch and pass this test without ever entering the loop — which is exactly
// what the first version did, in 30 ms, while claiming to prove a bounded retry.
func TestPushGivesUpAfterItsRetryBudget(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "provider-addon", true)
	h.sched.baseURL = h.srv.URL

	var attempts atomic.Int32
	h.sched.client = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		attempts.Add(1)
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	})}
	h.sched.pushRetryOverride = 200 * time.Millisecond

	start := time.Now()
	loads, err := h.sched.push(context.Background())
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("push reported success against a sidecar that never answered")
	}
	if loads != nil {
		t.Errorf("loads = %v after a failed push, want none", loads)
	}
	if got := attempts.Load(); got < 2 {
		t.Errorf("%d attempts in %v; the retry loop never ran", got, elapsed)
	}
	if elapsed > 5*time.Second {
		t.Errorf("push took %v with a 200 ms budget; the loop did not respect it", elapsed)
	}
}

// TestPushDoesNotRetryAnAnswerItGot is the other half of the predicate, and the one
// that keeps the retry from becoming a stall.
//
// A sidecar that answered 400 has made a decision about a body this process built. The
// manifest rows are not going to change by waiting, so retrying would turn one
// deterministic refusal into ninety seconds of delay on every pass while the log reads
// like slowness. Same for a body that will not decode.
func TestPushDoesNotRetryAnAnswerItGot(t *testing.T) {
	now := time.Date(2026, 10, 28, 9, 0, 0, 0, time.UTC)
	h := newSchedulerHarness(t, now)
	h.seedManifest("3", "provider-addon", true)
	h.sched.baseURL = h.srv.URL

	var attempts atomic.Int32
	h.sched.client = &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		attempts.Add(1)
		return &http.Response{
			StatusCode: http.StatusBadRequest,
			Body:       io.NopCloser(strings.NewReader(`{"error":"bad body"}`)),
			Header:     make(http.Header),
		}, nil
	})}
	h.sched.pushRetryOverride = 5 * time.Second

	if _, err := h.sched.push(context.Background()); err == nil {
		t.Fatal("push reported success against a 400")
	}
	if got := attempts.Load(); got != 1 {
		t.Errorf("%d attempts against a sidecar that answered, want exactly 1", got)
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
