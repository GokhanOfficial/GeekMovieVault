package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestProviderErrorCodes(t *testing.T) {
	if got := providerLoadCode("exports no usable getStreams (has: getMeta)"); got != "missing_stream_export" {
		t.Fatalf("detailed missing export code = %q", got)
	}
	if providerLoadCode("bundle hash changed") != "bundle_hash_changed" || providerLoadCode("") != "" {
		t.Fatal("incorrect provider load code")
	}
	if streamFailureCode("timeout") != "provider_timeout" || streamFailureCode("cut off: budget") != "provider_cut_off" {
		t.Fatal("incorrect stream failure code")
	}
}

func TestIntegrationErrorParams(t *testing.T) {
	rec := httptest.NewRecorder()
	const detail = "redirect_uri must match this host and path /api/auth/callback/trakt"
	writeIntegrationError(rec, 400, detail)
	var body struct {
		Code, Detail string
		Params       map[string]string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 400 || body.Code != "redirect_mismatch" || body.Detail != detail || body.Params["path"] != "/api/auth/callback/trakt" {
		t.Fatal(rec.Body)
	}
}
