package main

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestRunHealthcheckExitsZeroOnlyOnHTTP200 is the contract Docker's healthcheck
// depends on, and it has no room for interpretation: the exit code is the entire
// interface. Anything other than "the endpoint answered 200" has to be a
// non-zero exit, because a 500 that happens to carry a valid-looking body must
// not read as healthy.
func TestRunHealthcheckExitsZeroOnlyOnHTTP200(t *testing.T) {
	cases := []struct {
		name string
		code int
		want int
	}{
		{"ok", http.StatusOK, 0},
		{"service unavailable", http.StatusServiceUnavailable, 1},
		{"not found", http.StatusNotFound, 1},
		{"internal error", http.StatusInternalServerError, 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = w.Write([]byte(`{"status":"something else"}`))
			}))
			defer srv.Close()
			setPortEnv(t, srv.Listener.Addr().String())

			if got := runHealthcheck(); got != tc.want {
				t.Errorf("runHealthcheck() = %d, want %d for HTTP %d", got, tc.want, tc.code)
			}
		})
	}
}

// TestRunHealthcheckFailsWhenNothingIsListening covers the state that actually
// happens in practice: Docker probes a container whose process is not up yet, or
// has died. It must be a clean non-zero exit, not a panic and not a hang.
func TestRunHealthcheckFailsWhenNothingIsListening(t *testing.T) {
	// Bind and immediately release a port, so the number is almost certainly
	// free. Race-free enough for this: the only alternative would be a listener
	// we then close, which is the same thing with more steps.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve a port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	setPortEnv(t, addr)

	start := time.Now()
	var got int
	stderr := captureStderr(t, func() int {
		got = runHealthcheck()
		return got
	})
	if got == 0 {
		t.Errorf("runHealthcheck() = 0 with nothing listening on %s, want non-zero", addr)
	}
	if d := time.Since(start); d > healthcheckExitTimeout+2*time.Second {
		t.Errorf("probe took %s, want it bounded by healthcheckExitTimeout (%s)", d, healthcheckExitTimeout)
	}
	if !strings.Contains(stderr, "127.0.0.1") {
		t.Errorf("stderr = %q, want failure URL on stderr", stderr)
	}
}

// TestRunHealthcheckDefaultsToPort8080 pins the default. Getting it wrong would
// not show up in a compose deployment, where PORT is inherited from the image's
// environment, but would make the probe silently useless for anyone running the
// binary directly on the documented default port.
func TestRunHealthcheckDefaultsToPort8080(t *testing.T) {
	t.Setenv("PORT", "")

	// The listener has to be on 8080 specifically. httptest.NewServer picks a
	// random free port, so the previous version of this test started a server it
	// never pointed the probe at and then asserted the probe succeeded - which it
	// cannot, for the same reason a real container health check cannot: nothing
	// is listening where it looks.
	if !portIsFree(8080) {
		t.Skip("port 8080 is in use on this machine")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		t.Skipf("could not listen on 8080: %v", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	if got := runHealthcheck(); got != 0 {
		t.Errorf("runHealthcheck() = %d with PORT unset and a healthy server on 8080, want 0", got)
	}
}

// TestRunHealthcheckStaysBoundedAgainstASlowServer is the reason the request has
// a context deadline. Without it, a server that accepts the connection and never
// answers holds the probe open until Docker kills it, and the container reports
// "healthcheck timed out" instead of anything actionable.
func TestRunHealthcheckStaysBoundedAgainstASlowServer(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		<-release // never answers until the test is done
	}))
	defer func() {
		close(release)
		srv.Close()
	}()
	setPortEnv(t, srv.Listener.Addr().String())

	done := make(chan int, 1)
	go func() { done <- runHealthcheck() }()

	select {
	case got := <-done:
		if got == 0 {
			t.Error("runHealthcheck() = 0 against a server that never answers, want non-zero")
		}
	case <-time.After(healthcheckExitTimeout + 3*time.Second):
		t.Fatalf("runHealthcheck did not return within its own deadline (%s)", healthcheckExitTimeout)
	}
}

// setPortEnv points the probe at a test listener by setting PORT, and restores
// the previous value afterwards. t.Setenv handles the restore and forbids
// parallel tests, which is fine: these cases each need exclusive use of PORT.
func setPortEnv(t *testing.T, addr string) {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split %q: %v", addr, err)
	}
	if host != "127.0.0.1" && host != "::1" {
		t.Fatalf("probe only dials loopback, got host %q", host)
	}
	t.Setenv("PORT", port)
}

func portIsFree(port int) bool {
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	_ = ln.Close()
	return true
}

func captureStderr(t *testing.T, fn func() int) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	orig := os.Stderr
	os.Stderr = w

	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()

	fn()

	os.Stderr = orig
	_ = w.Close()
	out := <-done
	_ = r.Close()
	return out
}
