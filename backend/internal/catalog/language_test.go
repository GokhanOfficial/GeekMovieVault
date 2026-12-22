package catalog

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDetailFillsOnlyMissingOverview(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
		if r.q("language") == "en-US" {
			writeJSON(w, `{"id":7,"title":"English","overview":"Synopsis"}`)
		} else {
			writeJSON(w, `{"id":7,"title":"Film","overview":"  ","credits":{}}`)
		}
		return true
	})
	c := newTestClient(t, fake, nil)
	d, err := c.Detail(context.Background(), ID{TypeMovie, 7})
	if err != nil || d.Title != "Film" || d.Overview != "Synopsis" || fake.countRequests() != 2 {
		t.Fatalf("detail=%+v err=%v requests=%d", d, err, fake.countRequests())
	}
}

func TestCatalogueLanguageIsolation(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
		tag := r.q("language")
		switch {
		case strings.HasPrefix(r.Path, "/genre/"):
			writeJSON(w, fmt.Sprintf(`{"genres":[{"id":28,"name":%q}]}`, tag))
		case r.Path == "/tv/7/season/1":
			writeJSON(w, fmt.Sprintf(`{"episodes":[{"name":%q,"episode_number":1}]}`, tag))
		case r.Path == "/tv/7":
			writeJSON(w, fmt.Sprintf(`{"id":7,"name":%[1]q,"overview":%[1]q,"credits":{},"genres":[{"id":999,"name":%[1]q}],"seasons":[{"season_number":1,"episode_count":1}],"last_episode_to_air":{"name":%[1]q,"episode_number":1}}`, tag))
		default:
			writeJSON(w, fmt.Sprintf(`{"results":[{"id":7,"title":%[1]q,"name":%[1]q,"poster_path":"/%[1]s.png"}]}`, tag))
		}
		return true
	})
	c := newTestClient(t, fake, nil)
	for lang, tag := range map[string]string{"fr": "fr-FR", "de": "de-DE"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			ctx := WithLanguage(t.Context(), lang)
			id := ID{TypeSerie, 7}
			for range 2 {
				for _, call := range []func() (Page, error){
					func() (Page, error) { return c.Latest(ctx, TypeMovie, 1) },
					func() (Page, error) { return c.Discover(ctx, DiscoverQuery{MediaType: TypeMovie}) },
					func() (Page, error) { return c.SearchMulti(ctx, "film", 1) },
					func() (Page, error) { return c.Similar(ctx, id, 1) },
				} {
					p, err := call()
					if err != nil || len(p.Items) == 0 {
						t.Fatal(p, err)
					}
					for _, item := range p.Items {
						if item.Title != tag || !strings.HasSuffix(item.Poster, tag+".png") {
							t.Errorf("item=%+v", item)
						}
					}
				}
				d, err := c.Detail(ctx, id)
				if err != nil || d.Title != tag || d.Overview != tag || len(d.Genres) != 1 || d.Genres[0].LabelTR != tag || len(d.Seasons) != 1 || len(d.Seasons[0].Episodes) != 1 || d.Seasons[0].Episodes[0].Name != tag {
					t.Fatalf("detail=%+v err=%v", d, err)
				}
				eps, err := c.LatestEpisodes(ctx, 1)
				if err != nil || len(eps) != 1 || eps[0].Title != tag || eps[0].EpisodeName != tag {
					t.Errorf("episodes=%v err=%v", eps, err)
				}
				genres, err := c.Genres(ctx)
				if err != nil || len(genres) != 1 || genres[0].LabelTR != tag {
					t.Errorf("genres=%v err=%v", genres, err)
				}
			}
		})
	}
}

func TestViewerScriptAndEnglishRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		lang, title, want string
		calls             int
	}{
		{"ru", "Кино", "Кино", 1}, {"ru", "Film", "Film", 1}, {"ru", "映画", "Movie", 2}, {"de", "Кино", "Movie", 2}, {"en", "映画", "映画", 1},
	} {
		t.Run(tc.lang+tc.title, func(t *testing.T) {
			fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
				title, overview := tc.title, "Text"
				if tc.lang == "en" {
					overview = ""
				} else if r.q("language") == "en-US" {
					title = "Movie"
				}
				writeJSON(w, fmt.Sprintf(`{"id":7,"title":%q,"overview":%q,"credits":{}}`, title, overview))
				return true
			})
			d, err := newTestClient(t, fake, nil).Detail(WithLanguage(t.Context(), tc.lang), ID{TypeMovie, 7})
			if err != nil || d.Title != tc.want || fake.countRequests() != tc.calls {
				t.Errorf("title=%q requests=%d err=%v", d.Title, fake.countRequests(), err)
			}
		})
	}
}

func TestEnglishFallbackCachePerViewerLanguage(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
		if r.q("language") == "en-US" {
			writeJSON(w, `{"results":[{"id":7,"title":"Movie","overview":"Synopsis"}]}`)
		} else {
			writeJSON(w, `{"results":[{"id":7,"title":"映画"}]}`)
		}
		return true
	})
	c := newTestClient(t, fake, nil)
	for _, lang := range []string{"ru", "fr"} {
		t.Run(lang, func(t *testing.T) {
			t.Parallel()
			ctx := WithLanguage(t.Context(), lang)
			p, err := c.Latest(ctx, TypeMovie, 1)
			if err != nil || len(p.Items) == 0 || p.Items[0].Title != "Movie" || p.Items[0].Overview != "" {
				t.Fatalf("page=%v err=%v", p, err)
			}
			if overview := c.HeroOverview(ctx, ID{TypeMovie, 7}); overview != "Synopsis" {
				t.Errorf("hero overview=%q", overview)
			}
		})
	}
	t.Cleanup(func() {
		if got := fake.countRequests(); got != 4 {
			t.Errorf("got %d calls, want one local and one English page per language", got)
		}
	})
}

func TestDetailKeepsKnownEnglishTitleWhenOverviewLookupFails(t *testing.T) {
	fake := newFakeTMDB(t, func(w http.ResponseWriter, _ *http.Request, r recordedRequest) bool {
		if r.Path == "/movie/7" {
			if r.q("language") == "en-US" {
				return false
			}
			writeJSON(w, `{"id":7,"title":"映画","credits":{}}`)
		} else if r.q("language") == "en-US" {
			writeJSON(w, `{"results":[{"id":7,"title":"Movie"}]}`)
		} else {
			writeJSON(w, `{"results":[{"id":7,"title":"映画"}]}`)
		}
		return true
	})
	c := newTestClient(t, fake, nil)
	if _, err := c.Latest(t.Context(), TypeMovie, 1); err != nil {
		t.Fatal(err)
	}
	d, err := c.Detail(t.Context(), ID{TypeMovie, 7})
	if err != nil || d.Title != "Movie" {
		t.Errorf("title=%q err=%v", d.Title, err)
	}
}
