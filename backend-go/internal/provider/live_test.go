package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// liveServer answers POST /live/streams and records the body it was sent.
func liveServer(t *testing.T, status int, body string) (*httptest.Server, *map[string]string) {
	t.Helper()
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/live/streams" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s, want POST /live/streams", r.Method, r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &got)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv, &got
}

func TestLiveStreamsSendsTheProviderAndIDVerbatim(t *testing.T) {
	srv, got := liveServer(t, http.StatusOK, `{"streams":[
	  {"provider":"5-live-tv","provider_name":"Live TV Addon",
	   "url":"https://cdn.example.test/channel1/index.m3u8?tok=abc",
	   "headers":{"Referer":"https://cdn.example.test/","X-Evil":"1"},"quality":"1080p","format":"hls","lang":""}]}`)
	client := newTestClient(t, srv)

	result, err := client.LiveStreams(context.Background(), " 5-live-tv ", " tv:channel-1 ")
	if err != nil {
		t.Fatalf("LiveStreams: %v", err)
	}
	if (*got)["provider"] != "5-live-tv" || (*got)["id"] != "tv:channel-1" {
		t.Errorf("wire body = %v, want the trimmed provider key and the channel id verbatim", *got)
	}
	if len(result.Candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(result.Candidates))
	}
	c := result.Candidates[0]
	if c.Format != FormatHLS || c.Display != "Live TV Addon" || c.Headers["Referer"] == "" {
		t.Errorf("candidate = %+v", c)
	}
	if _, ok := c.Headers["X-Evil"]; ok {
		t.Errorf("a header outside the allow-list survived: %v", c.Headers)
	}
}

func TestLiveStreamsAppliesTheMediaPolicyToEachCandidate(t *testing.T) {
	// The same gate as a title's streams: a host outside MediaHosts is dropped and
	// reported, never listed as playable.
	srv, _ := liveServer(t, http.StatusOK, `{"streams":[
	  {"provider":"p","url":"https://not-allowed.example/x.m3u8","headers":{},"quality":"","format":"hls","lang":""}]}`)
	result, err := newTestClient(t, srv).LiveStreams(context.Background(), "p", "tv:x")
	if err != nil {
		t.Fatalf("LiveStreams: %v", err)
	}
	if len(result.Candidates) != 0 || len(result.Failed) != 1 {
		t.Errorf("candidates=%d failed=%d, want the off-policy URL rejected", len(result.Candidates), len(result.Failed))
	}
}

func TestLiveStreamsRejectsAnEmptyRequestWithoutANetworkCall(t *testing.T) {
	srv, _ := liveServer(t, http.StatusOK, `{"streams":[]}`)
	client := newTestClient(t, srv)
	for name, args := range map[string][2]string{
		"no provider": {"", "tv:x"},
		"no id":       {"p", "  "},
		"huge id":     {"p", strings.Repeat("x", 201)},
	} {
		if _, err := client.LiveStreams(context.Background(), args[0], args[1]); !errors.Is(err, ErrBadRequest) {
			t.Errorf("%s: err = %v, want ErrBadRequest", name, err)
		}
	}
}

func TestLiveStreamsMapsASidecarFailureToAnError(t *testing.T) {
	srv, _ := liveServer(t, http.StatusBadGateway, `{"error":"provider_error","detail":"provider failed"}`)
	if _, err := newTestClient(t, srv).LiveStreams(context.Background(), "p", "tv:x"); err == nil {
		t.Fatal("a 502 from the sidecar was reported as an empty channel, want an error")
	}
}
