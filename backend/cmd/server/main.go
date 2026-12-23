// GeekMovieVault Backend — Go implementation.
// Entry point: initializes the database, runs migrations and starts the HTTP server.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/jmoiron/sqlx"

	"geekmovievault/internal/catalog"
	"geekmovievault/internal/config"
	"geekmovievault/internal/database"
	"geekmovievault/internal/handler"
	"geekmovievault/internal/integrations"
	"geekmovievault/internal/kratos"
	"geekmovievault/internal/manifests"
	"geekmovievault/internal/middleware"
	"geekmovievault/internal/provider"
	"geekmovievault/internal/proxy"
	"geekmovievault/internal/router"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)

	// `server -healthcheck` is the container health probe. It is handled before
	// anything else — including config.Load — because the probe must work in a
	// container whose environment is already set but whose database is not yet
	// reachable, and because failing config validation must not be what decides
	// whether a container is reported healthy.
	//
	// It reuses the shipped binary on purpose. The alternative is installing
	// curl or wget into an image that otherwise carries ca-certificates and
	// tzdata, purely so a health check can make one HTTP request. Going over
	// HTTP (rather than pinging SQLite from a second process) is also the point:
	// it exercises the listener, the route table and the handler, so "healthy"
	// means the same thing an operator would get from curling the endpoint.
	if len(os.Args) > 1 && os.Args[1] == "-healthcheck" {
		os.Exit(runHealthcheck())
	}

	// --- Configuration ---
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		failFastConfig(err)
	}
	log.Printf("GeekMovieVault starting on port %d", cfg.Port)

	// --- Data directory ---
	if err := os.MkdirAll(filepath.Dir(cfg.DBPath), 0o755); err != nil {
		log.Fatalf("Failed to create data directory: %v", err)
	}

	// --- Database ---
	db, err := database.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("Failed to open database: %v", err)
	}

	if err := database.Migrate(db); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	// Media URL policy: say out loud when the allow-list is empty, because that
	// is the configuration every current deployment is running and it is the one
	// that still lets the provider's own request headers (Referer, User-Agent,
	// Cookie) follow any public host a provider names. See config.MediaHostPolicy.
	if _, open := cfg.MediaHostPolicy(); open {
		log.Printf("WARNING: MEDIA_HOSTS is empty, so the stream proxy will accept media " +
			"URLs on any public host (SSRF to internal addresses is still blocked). Set it to " +
			"the providers' CDN hosts, comma separated, to also keep those provider headers " +
			"off any host a provider might name.")
	}

	// --- Services ---
	//
	// The catalogue is constructed here rather than lazily so a missing TMDB
	// credential fails at boot: config.Validate already refuses, and this is the
	// same check stated once more at the construction site, because NewClient is
	// also the only place that knows the two credential variables' precedence.
	catalogClient, err := catalog.NewClient(cfg)
	if err != nil {
		failFastConfig(err)
	}
	providerClient := provider.NewClient(cfg)
	authMiddleware := middleware.NewAuthMiddleware(db, kratos.NewClient(cfg.Kratos.InternalURL), cfg)
	streamer := proxy.NewStreamer(cfg, db)

	// Manifest store, syncer and scheduler. All three are built from the SAME cfg
	// the rest of the server uses, and that is load-bearing: the syncer's fetcher
	// carries cfg.ValidateManifestURL as its per-hop policy, so a syncer built from
	// a copied or empty Config would silently ignore MANIFEST_HOST_ALLOWLIST and
	// refuse every LAN addon the operator added to it.
	manifestStore, manifestSyncer, manifestScheduler := newManifestService(db, cfg)

	// --- Handler ---
	syncBase, stopSync := context.WithCancel(context.Background())
	defer stopSync()
	h := &handler.Handler{
		SyncBase:       syncBase,
		DB:             db,
		Config:         cfg,
		Catalog:        catalogClient,
		Providers:      providerClient,
		Streamer:       streamer,
		Auth:           authMiddleware,
		Manifests:      manifestStore,
		ManifestSyncer: manifestSyncer,
		// The panel's writes ring this so an edit reaches the sidecar without waiting
		// for the 24-hour tick. One scheduler, one Store, one clock with the syncer —
		// see newManifestService.
		ManifestScheduler: manifestScheduler,
		// BundleClient is the sidecar's POST /catalog. It is the provider client, and
		// it is passed here rather than read from Providers because the two
		// interfaces are deliberately different: catalogues are not a source fan-out
		// and must not be able to reach Sources.
		BundleClient: providerClient,
	}

	h.Tracking = h.TrackingService()
	if err := sealIntegrations(h.Tracking.Store, cfg); err != nil {
		failFastConfig(err)
	}
	manifestScheduler.AfterPush = h.ForgetReadySources
	h.WarmHome()
	outboxDone, syncDone := make(chan struct{}), make(chan struct{})
	go func() { defer close(outboxDone); h.Tracking.RunOutbox(syncBase) }()
	go func() { defer close(syncDone); h.Tracking.RunScheduler(syncBase) }()
	// --- Router ---
	r := router.New(h, cfg)

	// --- Manifest scheduler ---
	//
	// Started after the Handler exists and before the listener, so the boot pass's
	// push coincides with the sidecar coming up rather than with the first visitor.
	// The context is cancelled by the shutdown path below, and this goroutine is
	// joined before the process exits: a pass holds a SQLite transaction and a
	// half-written sync is worse than a slow restart.
	schedulerCtx, stopScheduler := context.WithCancel(context.Background())
	schedulerDone := make(chan struct{})
	go func() {
		defer close(schedulerDone)
		manifestScheduler.Run(schedulerCtx)
	}()

	// Background OAuth2 token keeper: proactively refreshes expiring Trakt (24h)
	// and SIMKL (7d / 180d sliding) tokens so sessions never expire unexpectedly.
	tokenKeeperDone := make(chan struct{})
	go func() {
		defer close(tokenKeeperDone)
		svc := h.Tracking
		runRefresh := func() {
			rctx, rcancel := context.WithTimeout(schedulerCtx, 2*time.Minute)
			defer rcancel()
			refreshed, failed := svc.RefreshExpiringTokens(rctx, 24*time.Hour)
			if refreshed > 0 || failed > 0 {
				log.Printf("OAuth token refresh pass: refreshed=%d failed=%d", refreshed, failed)
			}
		}
		timer := time.NewTimer(15 * time.Second)
		defer timer.Stop()
		select {
		case <-schedulerCtx.Done():
			return
		case <-timer.C:
			runRefresh()
		}
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-schedulerCtx.Done():
				return
			case <-ticker.C:
				runRefresh()
			}
		}
	}()

	// --- HTTP Server ---
	srv := newServer(r, cfg.Port)

	// --- Graceful shutdown ---
	done := make(chan os.Signal, 1)
	signal.Notify(done, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("Server listening on %s", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	<-done
	log.Println("Shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	stopSync()
	stopScheduler()
	if !shutdownWithin(ctx, func() {
		if err := srv.Shutdown(ctx); err != nil {
			log.Printf("Shutdown error: %v", err)
		}
		if err := h.Close(ctx); err != nil {
			log.Printf("Handler shutdown error: %v", err)
		}
		handler.ShutdownRemuxManagers()
		h.FlushProviderUsage()
		<-schedulerDone
		<-tokenKeeperDone
		<-syncDone
		<-outboxDone
		h.Tracking.Wait()
		if err := db.Close(); err != nil {
			log.Printf("Database close: %v", err)
		}
	}) {
		log.Println("Shutdown deadline exceeded")
	}
	log.Println("Server stopped")
}

// sealIntegrations encrypts tracker credentials that are still plain text, and refuses
// to go on when the key does not open the ones that are not.
func sealIntegrations(store *integrations.Store, cfg *config.Config) error {
	if cfg.IntegrationsKey == "" {
		log.Printf("WARNING: INTEGRATIONS_ENC_KEY is not set, so tracker tokens are stored unencrypted. " +
			"Set it (`openssl rand -base64 48`) and restart; existing tokens are encrypted then.")
	}
	sealed, err := store.SealStoredCredentials(context.Background())
	if errors.Is(err, integrations.ErrSecretsKey) {
		return fmt.Errorf("%w: restore the key they were stored with, or see \"Integration credentials\" in docs/deployment.md", err)
	}
	if err != nil {
		return err
	}
	if sealed > 0 {
		log.Printf("Encrypted the stored tracker credentials of %d accounts", sealed)
	}
	return nil
}

// Include even components without a context parameter in the same grace period.
func shutdownWithin(ctx context.Context, shutdown func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); shutdown() }()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

// newManifestService builds the panel's manifest store, syncer and scheduler from one
// config.
//
// It is a named function, and not three lines inside main(), for one reason: the
// invariant it carries cannot be tested where it was written. The syncer's fetcher
// takes its per-hop policy from the *config.Config it is built with, so a syncer
// built from an empty Config would look correctly wired and silently refuse every
// LAN addon the operator named in MANIFEST_HOST_ALLOWLIST. A test that reads main.go
// as text cannot see that: comments containing the constructor calls satisfy it
// while all three variables stay nil. Reaching this function with a config whose only
// way to fetch the test server is the allow-list is what makes the wiring observable.
//
// The scheduler takes the SAME store and syncer as the panel's button, so both read
// one clock (NewScheduler and NewSyncer both adopt the store's) and write the same
// rows. It is also the only caller of the sidecar push: the button changes the
// database and rings the doorbell; the pass that answers it is the one thing that
// builds a /registry/sync body.
func newManifestService(db *sqlx.DB, cfg *config.Config) (*manifests.Store, *manifests.Syncer, *manifests.Scheduler) {
	store := manifests.NewStore(db)
	syncer := manifests.NewSyncer(cfg, store)
	return store, syncer, manifests.NewScheduler(cfg, store, syncer)
}

// Server timeouts. ReadTimeout covers a whole request, WriteTimeout deliberately
// does not exist, and the two header fields have no default at all — which is the
// gap this function closes. Being a separate function is what lets a test assert
// them: a timeout set on a struct literal inside main() is unreachable from a test,
// and an unreachable timeout is an unset one.
const (
	// readHeaderTimeout bounds the header block, separately from the body.
	//
	// ReadTimeout (10s) does bound it too, but only on the paths that survive long
	// enough to be measured. A client that opens a connection and then dribbles one
	// byte of header per nine seconds holds a connection, a goroutine and an fd for
	// as long as it likes: the header never completes, so the request never reaches
	// any handler, and the only thing that ever stops it is the client. Without
	// ReadHeaderTimeout there is no server-side ceiling on the pre-handler phase at
	// all, and connection count is the cheapest resource to exhaust.
	readHeaderTimeout = 10 * time.Second

	// maxHeaderBytes caps the header block. net/http's own default is 1 MiB, which
	// is 1 MiB of attacker-chosen strings per connection before the request is
	// even classified. 16 KiB is far above anything nginx or a browser sends
	// (Authorization, cookies, and a Range header for playback are the largest
	// legitimate cases here) and small enough that the buffer is not the attack.
	maxHeaderBytes = 16 << 10
)

// newServer builds the http.Server with every timeout stated explicitly.
func newServer(h http.Handler, port int) *http.Server {
	return &http.Server{
		Addr:    fmt.Sprintf(":%d", port),
		Handler: h,
		// ReadTimeout bounds the whole request, body included. httputil caps bodies
		// at 1 MiB on top of this, and the login routes are the only ones that read
		// one at all.
		ReadTimeout: 10 * time.Second,
		// WriteTimeout: 0, disabled. A legitimate stream runs for hours and
		// io.CopyBuffer on it must never be cut off mid-film; the per-transfer
		// budget is enforced by the stream semaphore and the stall watchdog in
		// internal/proxy instead.
		WriteTimeout:      0,
		ReadHeaderTimeout: readHeaderTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		IdleTimeout:       120 * time.Second,
	}
}

// healthcheckExitTimeout bounds the container probe's own HTTP request.
//
// Deliberately shorter than the `timeout: 5s` in the Compose healthcheck. The
// probe has to give up before Docker does, so a wedged server produces this
// process's non-zero exit (which names the problem in `docker inspect`) instead
// of Docker reporting a bare "healthcheck timed out". It is also shorter than
// the handler's 2s deadline on a *reachable but degraded* database, so a slow
// failure is still attributed to the server rather than to the probe.
const healthcheckExitTimeout = 3 * time.Second

// runHealthcheck is the `-healthcheck` mode: GET the server's own /healthz and
// map the result onto a process exit code, which is the only interface Docker's
// CMD healthcheck form has.
//
// Exits 0 on 200 and 1 on anything else — a non-2xx body, a connection refusal,
// a timeout. Anything but "the endpoint answered 200" is unhealthy by
// construction, so there is no status to parse and no way for a 500 that still
// carries a valid-looking body to read as healthy.
func runHealthcheck() int {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	// 127.0.0.1, not the service name: the probe runs inside the container, so
	// the listener it needs to reach is the local one, and asking Docker's DNS
	// for our own service name would add a second failure mode.
	url := "http://127.0.0.1:" + port + "/healthz"

	ctx, cancel := context.WithTimeout(context.Background(), healthcheckExitTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: build request: %v\n", err)
		return 1
	}

	// A dedicated client with no connection reuse: a cached keep-alive
	// connection from a previous run could report the server as healthy after it
	// stopped listening.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "healthcheck: %s: %v\n", url, err)
		return 1
	}
	defer resp.Body.Close()
	// Drain so the connection is not left half-read.
	_, _ = io.Copy(io.Discard, resp.Body)

	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "healthcheck: %s returned %d\n", url, resp.StatusCode)
		return 1
	}
	return 0
}

// failFastConfig aborts startup for configuration that must never reach the
// network. JWT_SECRET is the HMAC key for every playback link and signed URL:
// booting with a published placeholder means anyone who has seen the repo can
// sign their own. Refusing to start is the only safe outcome.
func failFastConfig(err error) {
	if errors.Is(err, config.ErrInsecureJWTSecret) {
		log.Printf("FATAL: güvenli olmayan yapılandırma: %v", err)
		log.Println("")
		log.Println("  JWT_SECRET boş, örnek değer, kolay tahmin edilir ya da 32 karakterden kısa.")
		log.Println("  Bu anahtar oynatma bağlantılarını imzalar; değeri bilinirse")
		log.Println("  bir kişi başkası adına geçerli bağlantı üretebilir.")
		log.Println("")
		log.Println("  Nasıl düzeltilir:")
		log.Println("    openssl rand -base64 48   # ya da: head -c 48 /dev/urandom | base64")
		log.Println("    JWT_SECRET='<üretilen-değer>'")
		log.Println("  Ardından .env dosyasına kalıcı olarak yazın ve container'ı yeniden başlatın.")
		log.Println("  (docker-compose.yml içindeki 'change-me-in-production' varsayılanını kullanmayın.)")
		log.Println("")
		log.Fatalf("Aborting: %v", err)
	}
	log.Fatalf("Geçersiz yapılandırma: %v", err)
}
