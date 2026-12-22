package handler

import (
	"context"
	"net/http"
	"time"

	"log/slog"

	"geekmovievault/internal/httputil"
)

// healthzTimeout bounds the readiness probe.
//
// A container health check runs on a timer, and the orchestrator's own timeout
// is only a few seconds wider than this value (see the healthcheck block in
// docker-compose.yml). The ordering is the point: the probe has to give up
// *before* the orchestrator does, so a degraded database produces a readable
// `503` in the access log instead of an opaque "healthcheck timed out" that
// says nothing about which dependency failed.
//
// Why 2s and not longer: `SELECT 1` against a local SQLite file answers in
// microseconds or the database is in trouble, so waiting longer buys no
// information — it only delays the answer. It does not sit above SQLite's 5s
// busy_timeout on purpose either: when the probe finds the database contended
// it is already contending, and Docker re-runs the probe on the next interval,
// so a single slow round costs one interval rather than a restart.
const healthzTimeout = 2 * time.Second

// Healthz reports whether this process can actually serve traffic.
//
// Why it pings the database instead of just answering "the listener is up": a
// process that is alive but cannot open its database cannot log anyone in,
// cannot resolve a favourite and cannot stream. All of those need the SQLite
// file, and each of them fails in a way that a liveness probe returning 200
// would report as healthy. Proving the one dependency that is not in this
// process's memory is what makes the answer worth acting on.
//
// It is unauthenticated on purpose — an orchestrator has no session cookie, and
// a probe that needs one is a probe nobody wires up. That is safe because the
// response carries no version, no path, no host detail and no user data: the
// same yes/no an anonymous caller could already infer from a 401 on any /api
// route, minus the login attempt.
//
// The upstream provider is deliberately NOT probed. It goes down independently
// of this container, and tying "can I serve?" to "can they serve?" would take a
// perfectly healthy backend out of rotation through every provider blip.
//
// 503 is what makes `depends_on: condition: service_healthy` in
// docker-compose.yml hold the frontend back until the backend can answer a real
// request.
func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), healthzTimeout)
	defer cancel()

	// `SELECT 1` rather than Ping(): Ping() is driver-level and would be
	// satisfied by a connection to the wrong file, whereas this is the same
	// statement path every real request takes through the pool.
	var one int
	if err := h.DB.GetContext(ctx, &one, "SELECT 1"); err != nil {
		// The cause goes to the log, never to the response. "database is
		// locked" or "no such file: /app/data/geekmovie.db" tells an
		// unauthenticated caller exactly where the deployment keeps its data.
		slog.Error("healthz: database ping failed", "err", err)
		httputil.ErrorCode(w, http.StatusServiceUnavailable, httputil.CodeDatabaseUnavailable, "Veritabanı erişilemiyor")
		return
	}

	httputil.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
