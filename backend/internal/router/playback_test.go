package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"geekmovievault/internal/kratos/kratostest"
)

func playbackRequest(srv http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/user/"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		kratostest.AddCookie(req, token)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func playbackClient(t *testing.T, srv http.Handler, token string) func(string, string, string, int, string) {
	t.Helper()
	return func(method, path, body string, status int, want string) {
		t.Helper()
		rec := playbackRequest(srv, token, method, path, body)
		if rec.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		if want == "" {
			return
		}
		var got, expected any
		if json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("invalid response: %s", rec.Body)
		}
		if status == 400 {
			if got.(map[string]any)["code"] != want {
				t.Fatalf("want %s, got %s", want, rec.Body)
			}
		} else if json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("%s %s: got %s, want %s", method, path, rec.Body, want)
		}
	}
}

const emptyGroup = `{"audio":["",""],"subtitle":["",""]}`

func prefsJSON(lang string, remember bool, movie, series string) string {
	return fmt.Sprintf(`{"ui_language":%s,"remember_tracks":%t,"playback":{"movie":%s,"series":%s}}`, lang, remember, movie, series)
}

func TestPlaybackPreferences(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	call := playbackClient(t, srv, insertTestUser(t, db, "user-1", false))
	const path = "preferences"
	call("GET", path, "", 200, prefsJSON("null", true, emptyGroup, emptyGroup))
	const movie = `{"audio":["ja",""],"subtitle":["en",""]}`
	call("PUT", path, `{"remember_tracks":false,"playback":{"movie":{"audio":["","ja"],"subtitle":["en","en"]}}}`, 200, prefsJSON("null", false, movie, emptyGroup))
	call("PUT", path, `{"ui_language":"de"}`, 200, prefsJSON(`"de"`, false, movie, emptyGroup))
	const series = `{"audio":["ko","ar"],"subtitle":["tr","pt"]}`
	want := prefsJSON(`"de"`, false, movie, series)
	call("PUT", path, `{"playback":{"series":`+series+`}}`, 200, want)
	for _, group := range []string{
		`{"audio":["en","zz"],"subtitle":["",""]}`, `{"audio":["en",""]}`,
		`{"audio":[""],"subtitle":["",""]}`, `{"audio":["en",null],"subtitle":["",""]}`,
		`{"audio":["en","",""],"subtitle":["",""]}`, "null",
	} {
		call("PUT", path, `{"ui_language":"fr","remember_tracks":true,"playback":{"movie":`+group+`}}`, 400, "invalid_track_language")
	}
	call("PUT", path, "null", 400, "invalid_body")
	call("PUT", path, `{"ui_language":null,"remember_tracks":true}`, 400, "invalid_language")
	call("PUT", path, `{"ui_language":"fr","remember_tracks":null}`, 400, "invalid_body")
	call("GET", path, "", 200, want)
	call("PUT", path, `{"playback":{"movie":`+emptyGroup+`}}`, 200, prefsJSON(`"de"`, false, emptyGroup, series))
}

func TestConcurrentPlaybackPatches(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "user-1", false)
	const group = `{"audio":["fr","es"],"subtitle":["de","it"]}`
	const path = "track-choice/tmdb:movie:1"
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, patch := range []struct{ path, body string }{
		{"preferences", `{"ui_language":"fr"}`},
		{"preferences", `{"playback":{"movie":` + group + `}}`},
		{"preferences", `{"playback":{"series":` + group + `}}`},
		{path, `{"audio":{"lang":"und","name":"Main"}}`},
		{path, `{"subtitle":{"kind":"off"}}`},
	} {
		wg.Go(func() {
			<-start
			rec := playbackRequest(srv, token, "PUT", patch.path, patch.body)
			if rec.Code != 200 {
				t.Errorf("%d %s", rec.Code, rec.Body)
			}
		})
	}
	close(start)
	wg.Wait()
	call := playbackClient(t, srv, token)
	call("GET", "preferences", "", 200, prefsJSON(`"fr"`, true, group, group))
	call("GET", path, "", 200, `{"choice":{"audio":{"lang":"und","name":"Main"},"subtitle":{"kind":"off","lang":"","name":"","source":"","release":""}}}`)
}

func TestTrackChoice(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	call := playbackClient(t, srv, insertTestUser(t, db, "user-1", false))
	other := playbackClient(t, srv, insertTestUser(t, db, "user-2", false))
	const anime, series, movie = "track-choice/tmdb:anime:7", "track-choice/tmdb:serie:7", "track-choice/tmdb:movie:7"
	const none = `{"choice":null}`
	const audio = `{"audio":{"lang":"unknown","name":"Dub"}}`
	const saved = `{"choice":` + audio + `}`
	const sub = `{"kind":"external","lang":"","name":"","release":"S01E01","source":"addon-1"}`
	const both = `{"choice":{"audio":{"lang":"unknown","name":"Dub"},"subtitle":` + sub + `}}`
	call("GET", anime, "", 200, none)
	call("PUT", anime, audio, 200, saved)
	call("PUT", series, `{"subtitle":`+sub+`}`, 200, both)
	call("GET", anime, "", 200, both)
	call("GET", movie, "", 200, none)
	other("GET", series, "", 200, none)
	other("PUT", series, audio, 200, saved)
	call("PUT", "track-choice/bad", audio, 400, "invalid_media_id")
	call("PUT", series, "{}", 400, "invalid_track_choice")
	call("PUT", series, `{"audio":{"lang":"tr"},"subtitle":{"kind":"bad"}}`, 400, "invalid_track_choice")
	call("PUT", "preferences", `{"remember_tracks":false}`, 200, "")
	call("GET", series, "", 200, none)
	call("PUT", series, `{"audio":{"lang":"tr"}}`, 200, none)
	call("PUT", movie, audio, 200, none)
	call("PUT", "preferences", `{"remember_tracks":true}`, 200, "")
	call("GET", movie, "", 200, none)
	call("GET", series, "", 200, both)
	choice := func(lang, name, source int) string {
		return fmt.Sprintf(`{"audio":{"lang":"%[1]s","name":"%[2]s"},"subtitle":{"kind":"embedded","lang":"%[1]s","name":"%[2]s","release":"%[2]s","source":"%[3]s"}}`,
			strings.Repeat("語", lang), strings.Repeat("ş", name), strings.Repeat("🎵", source))
	}
	call("PUT", movie, choice(300, 300, 300), 200, `{"choice":`+choice(32, 255, 64)+`}`)
	call("DELETE", "track-choices", "", 204, "")
	call("GET", anime, "", 200, none)
	call("GET", movie, "", 200, none)
	other("GET", series, "", 200, saved)
}

func TestTrackChoiceGuards(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	token := insertTestUser(t, db, "user-1", false)
	db.MustExec("UPDATE kratos_identities SET approved = 0")
	for _, route := range []struct{ method, path string }{
		{"GET", "preferences"}, {"PUT", "preferences"}, {"GET", "track-choice/tmdb:movie:1"},
		{"PUT", "track-choice/tmdb:movie:1"}, {"DELETE", "track-choices"},
	} {
		playbackClient(t, srv, "")(route.method, route.path, "{}", 401, "")
		playbackClient(t, srv, token)(route.method, route.path, "{}", 403, "")
	}
}

func TestTrackChoiceLimit(t *testing.T) {
	srv, db, _ := newTestServer(t, nil)
	call := playbackClient(t, srv, insertTestUser(t, db, "user-1", false))
	db.MustExec(`WITH RECURSIVE ids(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM ids WHERE n < 2000)
		INSERT INTO track_choices SELECT users.id,'tmdb:movie:'||n,'{"subtitle":{"kind":"off"}}',n FROM users,ids WHERE username='user-1'`)
	const prefix = "track-choice/tmdb:movie:"
	const audio = `{"audio":{"lang":"ru","name":""}}`
	call("PUT", prefix+"1", audio, 200, "")
	call("PUT", prefix+"2001", audio, 200, "")
	call("GET", prefix+"2", "", 200, `{"choice":null}`)
	call("GET", prefix+"1", "", 200, `{"choice":{"subtitle":{"kind":"off"},"audio":{"lang":"ru","name":""}}}`)
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM track_choices"); err != nil || count != 2000 {
		t.Fatalf("rows %d, err %v", count, err)
	}
}
