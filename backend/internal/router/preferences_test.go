package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"geekmovievault/internal/kratos/kratostest"
)

func TestLanguagePreferences(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "user-1", false)
	const path = "/api/user/preferences"
	put := func(token, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			kratostest.AddCookie(req, token)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var response map[string]any
		if rec.Code != want || json.Unmarshal(rec.Body.Bytes(), &response) != nil {
			t.Fatalf("PUT %d %s", rec.Code, rec.Body)
		}
		return response
	}
	if rec := get(t, srv, path, ""); rec.Code != 401 {
		t.Fatalf("anonymous GET %d", rec.Code)
	}
	put("", `{"ui_language":"de"}`, 401)
	check := func(want any) {
		t.Helper()
		for _, url := range []string{path, "/api/auth/me", "/api/auth/session"} {
			rec := get(t, srv, url, token)
			var obj map[string]any
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &obj) != nil {
				t.Fatalf("%s %d %s", url, rec.Code, rec.Body)
			}
			if url == "/api/auth/session" {
				obj, _ = obj["user"].(map[string]any)
			}
			if got, ok := obj["ui_language"]; !ok || got != want {
				t.Fatalf("%s language %v, present %v, want %v", url, got, ok, want)
			}
		}
	}
	check(nil)
	for _, lang := range []string{"de", "pt-BR"} {
		if out := put(token, `{"ui_language":"`+lang+`"}`, 200); out["ui_language"] != lang {
			t.Fatal(out)
		}
		check(lang)
	}
	if out := put(token, `{"ui_language":"pt-br"}`, 400); out["code"] != "invalid_language" || out["params"] != nil {
		t.Fatal(out)
	}
	check("pt-BR")
}

func TestGenreErrorParams(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "user-1", false)
	rec := get(t, srv, "/api/media/browse?genre=unknown-1", token)
	var out struct {
		Code, Detail string
		Params       map[string]string
	}
	if rec.Code != 400 || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out.Code != "unknown_genre" || out.Detail != "Unknown genre: unknown-1" || out.Params["genres"] != "unknown-1" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
