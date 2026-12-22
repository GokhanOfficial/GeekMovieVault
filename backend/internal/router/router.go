// Package router defines all API routes and middleware chains.
package router

import (
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chiCors "github.com/go-chi/cors"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/handler"
	"geekmovievault/internal/middleware"
)

// Explicit CORS allow-lists instead of "*".
//
// The session is a cookie, and browsers attach cookies to cross-origin requests
// only when the server opts in with Access-Control-Allow-Credentials. Combined
// with AllowedHeaders: ["*"] that handed any website on the internet the right to
// make authenticated, cookie-carrying calls to this API on behalf of a logged-in
// visitor — the classic CSRF-via-CORS setup. Naming the handful of headers this
// frontend actually sends keeps the cross-origin surface minimal.
var (
	corsAllowedMethods = []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"}
	corsAllowedHeaders = []string{
		"Accept",
		"Authorization",
		"Content-Type",
		"Range",
		"X-Requested-With",
		uiLanguageHeader,
	}
)

const uiLanguageHeader = "X-UI-Language"

func catalogueLanguage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", uiLanguageHeader)
		next.ServeHTTP(w, r.WithContext(catalog.WithLanguage(r.Context(), r.Header.Get(uiLanguageHeader))))
	})
}

// New creates the application router with all routes and middleware.
func New(h *handler.Handler, cfg *config.Config) chi.Router {
	r := chi.NewRouter()

	// --- Global middleware ---
	//
	// Same-origin is the normal case: nginx serves the SPA and proxies /api/ on
	// the same host, so the browser never makes a cross-origin call. When no
	// CORS_ORIGINS is configured we therefore reflect only the request's own
	// host, which keeps credentialed requests working.
	//
	// Returning "*" instead is the trap: browsers reject
	// "Access-Control-Allow-Origin: *" together with
	// "Access-Control-Allow-Credentials: true", so the wildcard silently
	// disables the session cookie and every login fails with no server-side
	// error to look at.
	opts := chiCors.Options{
		AllowedMethods:   corsAllowedMethods,
		AllowedHeaders:   corsAllowedHeaders,
		AllowCredentials: true,
		MaxAge:           300,
	}

	if cfg.SameOriginOnly() {
		opts.AllowOriginFunc = func(r *http.Request, _ string) bool {
			origin := r.Header.Get("Origin")
			if origin == "" {
				return true // same-origin navigation / curl, no CORS involved
			}
			u, err := url.Parse(origin)
			if err != nil || u.Host == "" {
				return false
			}
			return strings.EqualFold(u.Host, r.Host)
		}
	} else {
		origins := cfg.ParseCORSOrigins()
		opts.AllowedOrigins = origins
		opts.AllowCredentials = cfg.CORSAllowsCredentials()
		if !opts.AllowCredentials {
			log.Printf("CORS: AllowedOrigins is \"*\" — credentialed cross-origin requests are disabled. " +
				"Set CORS_ORIGINS to your frontend origin(s) (e.g. https://vault.example.com) to re-enable them.")
		} else {
			log.Printf("CORS: allowing credentialed requests from %v", origins)
		}
	}

	r.Use(chiCors.Handler(opts))
	r.Use(middleware.Timing(cfg.RequestTimingLogThreshold))

	// Shared limiters.
	byIP := middleware.ClientKey(cfg.TrustProxy)
	// Search and stream buckets follow the signed-in user; see UserOrClientKey.
	byUser := middleware.UserOrClientKey(byIP)
	loginIP := middleware.NewRateLimit(float64(cfg.RateLimitLoginPerMinute), cfg.RateLimitBurst,
		time.Duration(cfg.RateLimitBucketTTLMinutes)*time.Minute)
	searchLimit := middleware.NewRateLimit(float64(cfg.RateLimitSearchPerMinute), cfg.RateLimitBurst,
		time.Duration(cfg.RateLimitBucketTTLMinutes)*time.Minute)
	streamLimit := middleware.NewRateLimit(float64(cfg.RateLimitStreamPerMinute), cfg.RateLimitBurst*3,
		time.Duration(cfg.RateLimitBucketTTLMinutes)*time.Minute)

	// A bucket of its own: the bootstrap runs on every page load, and a viewer who
	// spent the search, stream or login budget must not read as signed out on the
	// next reload. The burst is wider because a restored window opens many tabs at
	// once.
	sessionLimit := middleware.NewRateLimit(float64(cfg.RateLimitSearchPerMinute), cfg.RateLimitBurst*3,
		time.Duration(cfg.RateLimitBucketTTLMinutes)*time.Minute)

	// --- Health check ---
	//
	// Registered on the root router, before /api and outside every limiter, so
	// that:
	//
	//   - it is reachable without a session, since an orchestrator has no
	//     cookie to present;
	//   - it is not subject to the per-IP rate limits, which would otherwise
	//     let a burst of health checks trip the same bucket that is there to
	//     slow down login guessing;
	//   - it stays a single, stable path that does not move when the /api
	//     route tree is reorganised.
	//
	// It is NOT under /api on purpose. The frontend's SPA catch-all
	// (try_files ... /index.html) would happily answer /api/healthz with the
	// HTML document, and a probe that receives HTML with a 200 is a probe that
	// reports a broken backend as healthy.
	r.Get("/healthz", h.Healthz)

	// --- API routes ---
	r.Route("/api", func(api chi.Router) {

		// Auth routes (no auth required).
		api.Route("/auth", func(auth chi.Router) {
			auth.With(loginIP.Middleware(byIP)).Get("/oidc/start", h.OIDCStart)
			auth.With(sessionLimit.Middleware(byIP)).Get("/oidc/callback", h.OIDCCallback)
			auth.Post("/logout", h.Logout)
			// Who is signed in, if anyone. Outside the Required group on purpose:
			// "nobody" is a 200 here, see Handler.Session.
			auth.With(sessionLimit.Middleware(byIP)).Get("/session", h.Session)
			// Public OAuth2 callback for external tracking providers (SIMKL V2, Trakt v2).
			// Authenticated via single-use CSRF state token bound server-side to user_id.
			auth.With(searchLimit.Middleware(byIP)).Get("/callback/{provider}", h.IntegrationOAuthCallback)

			// Authenticated.
			auth.Group(func(authed chi.Router) {
				authed.Use(h.Auth.Required)
				authed.Get("/me", h.Me)
				authed.Get("/stream-token", h.StreamToken)
			})
		})

		// Media routes (auth required).
		api.Route("/media", func(media chi.Router) {
			media.Use(h.Auth.Required)
			// Keep the viewer language out of source, subtitle and tracker matching.
			localized := media.With(catalogueLanguage)
			localized.Get("/home", h.Home)
			localized.With(searchLimit.Middleware(byUser)).Get("/addon/catalog", h.AddonCatalog)

			// Genre dictionary. Served from the local `genres` table with a
			// built-in fallback, so it costs no upstream quota and stays available
			// even when the provider is down — the browse menu must never go empty.
			localized.Get("/genres", h.Genres)

			// Search and browse both fan out to the upstream provider, so an
			// unbounded loop here spends someone else's API quota.
			localized.With(searchLimit.Middleware(byUser)).Get("/search", h.Search)
			localized.With(searchLimit.Middleware(byUser)).Get("/browse", h.Browse)
			localized.Get("/genre/{genreKey}", h.Genre)

			// Media detail inherits Required, including the fresh approval check.
			//
			// The live path is /api/media/media/{mediaID} — doubled, because this
			// group already contributes the first "media" segment and the route adds a
			// second one. That is not a typo to be cleaned up: the frontend has always
			// called it (frontend/src/api/media.ts, `/media/media/${mediaId}`) and
			// the equivalent for the similar shelf below. "Fixing" the route to
			// /api/media/{mediaID} alone would 404 the detail page and the "more like
			// this" shelf in every deployed frontend, so any change to this prefix has
			// to move the frontend in the same commit (or keep the old path as an
			// alias).
			localized.Get("/media/{mediaID}", h.MediaDetail)
			localized.With(searchLimit.Middleware(byUser)).Get("/media/{mediaID}/similar", h.Similar)

			// Provider fan-out for one title's playable sources.
			//
			// Auth is REQUIRED, unlike the detail route next to it: resolving sources
			// is a live request to a dozen third-party sites in the user's name, and it
			// is the one call in the API whose cost is paid by somebody else's servers.
			// It shares the search bucket because it is the same amplification shape —
			// a loop over it from one session is how a single visitor turns into a
			// provider-side rate limit.
			sources := media.With(searchLimit.Middleware(byUser))
			sources.Post("/sources/probe", h.ProbeSources)
			sources.Get("/{mediaID}/sources", h.Sources)
			sources.Get("/media/{mediaID}/sources", h.Sources)

			// The same question as a progressive NDJSON stream, for the detail page.
			//
			// Its OWN bucket, not searchLimit. The two routes ask the same fan-out, but
			// searchLimit is 60/min shared with search, browse, similar and every
			// detail view — a viewer opening three titles would exhaust it, and the 429
			// would arrive as JSON in the middle of a stream the client is already
			// parsing. streamLimit is 240/min with a 3x burst, which suits "one stream
			// per title view" and still bounds a loop.
			//
			// The doubled `media` segment is the same shape as /sources above and comes
			// from the same cause: this group contributes /api/media, and the route adds
			// /media/{mediaID}. The frontend and the nginx regex both use the doubled
			// form.
			media.With(streamLimit.Middleware(byUser)).
				Get("/media/{mediaID}/sources/stream", h.SourcesStream)

			// Subtitle and playback segment lookups share the media search limit.
			lookups := media.With(searchLimit.Middleware(byUser))
			lookups.Get("/media/{mediaID}/subtitles", h.Subtitles)
			lookups.Get("/media/{mediaID}/segments", h.Segments)
		})

		// Addon card resolution: one signed home-shelf card to one media id.
		//
		// Optional auth, not Required: a card click is how an anonymous visitor
		// arrives at a detail page, and the detail route next door is optional for
		// the same reason. What protects the route is the token's MAC, not the
		// session — see internal/handler/addon.go.
		//
		// searchLimit, not its own bucket: an uncached card costs one TMDB /find
		// call, which is exactly the amplification shape search has.
		api.Group(func(addons chi.Router) {
			addons.Use(h.Auth.Required)
			addons.With(searchLimit.Middleware(byUser)).Get("/addons/{token}", h.Addon)
			// A live-TV channel card's streams. It asks the bundle that listed the card,
			// a live request to a third party in the user's name, so it shares the same
			// bucket as the title sources route.
			addons.With(searchLimit.Middleware(byUser)).Get("/addons/{token}/sources", h.LiveSources)
		})

		// Stream routes (auth enforced inside the handler).
		//
		// The per-IP limit is deliberately generous — a single legitimate viewer
		// opens many segments/Range requests for one film — while the real bound
		// on total upstream load is the global concurrency semaphore in
		// proxy.Streamer, which answers 503 + Retry-After when it saturates.
		api.Route("/stream", func(sr chi.Router) {
			// StreamOptional, not Optional: this is the only route that accepts
			// ?token=, so a shareable playback link cannot be replayed against
			// the rest of the API.
			sr.Use(h.Auth.StreamOptional)
			sr.With(streamLimit.Middleware(byUser)).Get("/proxy", h.StreamProxy)
			sr.With(streamLimit.Middleware(byUser)).Get("/proxy/{filename}", h.StreamProxy)

			// The playback entry point. It takes ?token= like /proxy does (a
			// <video> element cannot send an Authorization header), and the
			// handler itself refuses an anonymous caller.
			sr.With(streamLimit.Middleware(byUser)).Get("/play", h.Play)

			// The same for a live-TV channel, identified by its signed addon card token
			// instead of a TMDB id. See internal/handler/live.go.
			sr.With(streamLimit.Middleware(byUser)).Get("/live/{token}/play", h.LivePlay)

			// The provider URL itself, for a download manager: 302 Location, or
			// 200 {"url":…} with ?as=json for the copy button. The one route where
			// a provider URL leaves this server; the handler's comment says why and
			// what it costs. It shares the stream bucket rather than getting its own:
			// one redirect per row action is nowhere near the limit, and a second
			// knob would be a second thing to tune for no gain.
			sr.With(streamLimit.Middleware(byUser)).Get("/direct", h.Direct)

			// The inner URL of a rewritten playlist — variant playlists, segments,
			// AES keys, fMP4 init segments. Its authentication is the HMAC in `k`,
			// not the session, so it deliberately sits behind StreamOptional rather
			// than Required: hls.js cannot attach a credential per request, and the
			// signature already binds URL, expiry and provider together. See
			// internal/handler/play.go.
			//
			// It shares the stream bucket, which is sized generously because one
			// viewer legitimately fetches many segments per minute.
			sr.With(streamLimit.Middleware(byUser)).Get("/hls", h.HLS)

			// Realtime pure-remux downloads (HLS -> MKV/MP4) & remuxed HLS assets (MP4/MKV -> HLS).
			sr.With(streamLimit.Middleware(byUser)).Get("/download", h.Download)
			sr.With(streamLimit.Middleware(byUser)).Get("/remux/{sessionID}/{filename}", h.RemuxAsset)

			// Signed same-origin WebVTT proxy for Stremio subtitle addons.
			sr.With(streamLimit.Middleware(byUser)).Get("/subtitle", h.SubtitleProxy)
		})

		// User watch progress, lists (watchlist/watched/collections) & external integrations.
		api.Route("/user", func(usr chi.Router) {
			usr.Use(h.Auth.Required)
			usr.Get("/preferences", h.Preferences)
			usr.Put("/preferences", h.Preferences)
			usr.Get("/track-choice/{mediaID}", h.TrackChoice)
			usr.Put("/track-choice/{mediaID}", h.TrackChoice)
			usr.Delete("/track-choices", h.ClearTrackChoices)
			usr.With(catalogueLanguage).Get("/continue-watching", h.GetContinueWatching)
			usr.With(catalogueLanguage).Get("/progress/{mediaID}", h.GetMediaProgress)
			usr.Put("/progress", h.UpsertProgress)
			usr.Delete("/progress/{mediaID}", h.DeleteProgress)
			usr.With(catalogueLanguage).Get("/media/{mediaID}/status", h.GetMediaTrackingStatus)
			usr.Post("/media/{mediaID}/watched", h.UpdateWatched)

			usr.Get("/lists", h.ListUserLists)
			usr.Post("/lists", h.CreateUserList)
			usr.Delete("/lists/{listID}", h.DeleteUserList)
			usr.With(catalogueLanguage).Get("/lists/{listID}/items", h.GetUserListItems)
			usr.Put("/lists/{listID}/items", h.PutUserListItem)
			usr.Delete("/lists/{listID}/items/{mediaID}", h.RemoveUserListItem)

			usr.Get("/integrations", h.ListIntegrations)
			usr.With(searchLimit.Middleware(byUser)).Post("/integrations/touch", h.TouchIntegrations)
			usr.Get("/integrations/{provider}/unmatched", h.IntegrationUnmatched)
			usr.Post("/integrations/{provider}/outbox/retry", h.RetryIntegrationOutbox)
			usr.Put("/integrations/{provider}", h.SaveIntegration)
			usr.Delete("/integrations/{provider}", h.DeleteIntegration)
			usr.With(searchLimit.Middleware(byUser)).Delete("/integrations/{provider}/credentials", h.DeleteIntegrationCredentials)
			usr.With(searchLimit.Middleware(byUser)).Post("/integrations/{provider}/sync", h.SyncIntegration)
			usr.With(searchLimit.Middleware(byUser)).Post("/integrations/{provider}/oauth/start", h.StartIntegrationOAuth)
			usr.With(searchLimit.Middleware(byUser)).Post("/integrations/{provider}/device-code", h.IntegrationDeviceCode)
			usr.With(searchLimit.Middleware(byUser)).Post("/integrations/{provider}/device-poll", h.IntegrationDevicePoll)
		})

		// Favorites routes (auth required).
		api.Route("/favorites", func(fav chi.Router) {
			fav.Use(h.Auth.Required, catalogueLanguage)
			fav.Get("/", h.ListFavorites)
			// The three write endpoints are throttled with the search budget, and
			// that is not a copy/paste of the wrong limiter: toggling a favourite
			// resolves the item's metadata from the upstream provider (see
			// refreshFavoriteItem), so each write spends a third party's API quota
			// and used to start an unbounded background goroutine to do it. It is
			// the same amplification shape as a search call, on a route a single
			// session can loop cheaply, so it gets the same bucket.
			//
			// The reads are not limited: they are served from the local media cache
			// and SQLite, so a client scrolling its own favourites cannot exhaust
			// anybody's upstream quota.
			fav.With(searchLimit.Middleware(byUser)).Post("/", h.AddFavorite)
			// Single-item read/upsert so a detail page can render the correct
			// favourite state and toggle it without a full list round-trip.
			fav.Get("/{mediaID}/{mediaType}", h.GetFavorite)
			fav.With(searchLimit.Middleware(byUser)).Put("/{mediaID}/{mediaType}", h.PutFavorite)
			fav.With(searchLimit.Middleware(byUser)).Delete("/{mediaID}/{mediaType}", h.RemoveFavorite)
		})

		api.Route("/admin", func(admin chi.Router) {
			admin.Group(func(private chi.Router) {
				private.Use(h.AdminOIDCRequired)
				private.Get("/overview", h.AdminOverview)
				private.Get("/accounts", h.ListOIDCAccounts)
				private.Put("/accounts/{userID}/approval", h.SetOIDCApproval)

				// Panel-managed manifests (migration 007). A sync refreshes the
				// manifest document and its provider/catalog rows in SQLite; it
				// does not download or load a bundle — that stays behind the
				// sidecar's digest gate.
				private.Get("/manifests", h.ListManifests)
				private.Post("/manifests", h.CreateManifest)
				private.Put("/manifests/{manifestID}", h.UpdateManifest)
				private.Delete("/manifests/{manifestID}", h.DeleteManifest)
				private.Post("/manifests/{manifestID}/sync", h.SyncManifest)
				private.Post("/manifests/{manifestID}/approve-hashes", h.ApproveManifestHashes)
				private.Put("/manifests/{manifestID}/catalogs", h.UpdateManifestCatalogs)
				private.Put("/manifests/{manifestID}/providers/{providerID}", h.UpdateManifestProvider)
			})
		})
	})

	return r
}
