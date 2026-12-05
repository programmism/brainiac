// Package server builds the HTTP surface for the app: health endpoints and the
// read-only REST API over the core (ADR 0001). It is a thin adapter — handlers
// forward to internal/core and render JSON; no business logic lives here.
package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/logbuf"
	"github.com/programmism/brainiac/internal/metrics"
	"github.com/programmism/brainiac/internal/webui"
)

// Pinger is the minimal storage dependency readiness needs.
type Pinger interface {
	Ping(ctx context.Context) error
}

// Checker reports whether an optional backend (e.g. the embedder) is reachable.
// A nil Checker means "not configured".
type Checker func(ctx context.Context) error

// ErrEmbedderModelMissing is returned by a Checker when the embedder is reachable
// but the required model hasn't been pulled yet — a distinct, actionable state
// from "unreachable" (the model pull is still running or failed, #250).
var ErrEmbedderModelMissing = errors.New("embedder model not pulled")

// Options controls the writable surface. Secure by default: write endpoints are
// mounted only when Writable is true AND an AuthToken is set, and then they
// require `Authorization: Bearer <AuthToken>`. Read endpoints stay open (put the
// whole surface behind the reverse proxy for read protection — §16).
type Options struct {
	Writable  bool
	AuthToken string
	// Auth, when non-nil, turns on Layer 2 hard isolation (#120): every /api call
	// must present a bearer token the matcher recognizes, and the core walls reads
	// / pins writes to that token's principal. The matcher resolves tokens against
	// the wall clock so expiry/revocation apply live (#269); a reloadable matcher
	// swaps the roster on SIGHUP. Nil = Layer 1 (open reads, single AuthToken gates
	// writes) — unchanged.
	Auth PrincipalMatcher
	// Logs, when set, is the in-memory log sink the access logger tees into and
	// GET /api/logs reads from (the WebUI Logs tab, #166). Nil keeps the default
	// access logger and mounts no logs endpoint.
	Logs *logbuf.Buffer
	// RateLimitRPS > 0 turns on per-client /api rate limiting (#270): each client
	// (principal, else bearer token, else source IP) gets a token bucket refilling
	// at this many requests/sec. RateLimitBurst is the bucket depth (defaulted to
	// ceil(rps), min 1, when <= 0). 0 RPS = no limiting.
	RateLimitRPS   float64
	RateLimitBurst int
	// MCP, when non-nil, is the streamable-HTTP MCP handler mounted at /mcp behind
	// the AuthToken bearer gate, so clients can register brainiac as an HTTP MCP
	// transport and auto-reconnect across app restarts (#440). Nil = not served
	// (stdio remains the default transport).
	MCP http.Handler
}

// New builds the HTTP handler:
//   - GET /healthz — liveness.
//   - GET /readyz  — readiness (DB-gated; embedder reported, not fatal — §11).
//   - GET /api/capabilities — {writable, auth_required}, so the WebUI can gate
//     its controls and learn whether a token is required (public even under
//     hard isolation).
//   - GET /api/health, /api/system, /api/search, /api/recall, /api/graph,
//     /api/consolidate, /api/proposals — read REST.
//   - GET /api/logs — recent app + access logs, only when a log sink is set (#166).
//   - POST /api/merge, /api/split, /api/edges/{id}/confirm|flag-stale|retire,
//     /api/proposals/{nodes|edges}/{id}/{approve|reject} — writes, only when
//     opts.Writable && opts.AuthToken != "", behind bearer auth.
//
// Unmatched /api routes and methods answer with a JSON error, never plain text,
// so a client never has to parse a non-JSON body (#168).
func New(db Pinger, embedder Checker, c *core.Core, opts Options) http.Handler {
	reg := metrics.New()

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(requestLogger) // bind a request_id-tagged logger to the ctx (#348)
	r.Use(accessLogger(opts.Logs))
	r.Use(middleware.Recoverer)
	r.Use(reg.Middleware)
	r.Use(routeMetrics(reg))
	r.Use(middleware.Timeout(30 * time.Second))

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": core.Version})
	})
	r.Get("/readyz", readyz(db, embedder))
	r.Handle("/metrics", reg.Handler())

	if c != nil {
		reg.SetGauge("brainiac_vector_index_bytes", "hot-tier HNSW vector index size in bytes", func() float64 {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			n, _ := c.IndexSizeBytes(ctx)
			return float64(n)
		})
		registerHealthGauges(reg, c)
	}

	// Writes are live only when explicitly enabled AND a token is set (secure by
	// default). The WebUI reads this via /api/capabilities to gate its action
	// buttons instead of firing them at unmounted routes.
	//
	// Under Layer 2 hard isolation (principals configured), the whole /api surface
	// requires a principal token — reads included — and the operator-only curation
	// write group is not mounted (id-based curation crosses namespaces; deferred to
	// #188). Writes into an isolated namespace flow through MCP, pinned per-token.
	hardIso := opts.Auth != nil
	writeEnabled := opts.Writable && opts.AuthToken != "" && !hardIso

	if c != nil {
		r.Route("/api", func(r chi.Router) {
			if hardIso {
				r.Use(principalAuth(opts.Auth))
			}
			// Rate limiting sits after auth so it keys on the resolved principal
			// (falling back to token/IP). Each /api/search costs an Ollama embed, so
			// this is the front-line cap against one caller exhausting the box (#270).
			if opts.RateLimitRPS > 0 {
				burst := opts.RateLimitBurst
				if burst < 1 {
					burst = int(math.Ceil(opts.RateLimitRPS))
					if burst < 1 {
						burst = 1
					}
				}
				r.Use(rateLimit(newRateLimiter(opts.RateLimitRPS, burst)))
			}
			// API errors are always JSON, even for unmatched routes/methods, so a
			// client (the WebUI) never gets a plain-text body it then fails to parse
			// as JSON (#168). Without this, a write button in read-only mode POSTs to
			// an unmounted route and chi's default plain-text 404 surfaces as a
			// cryptic "invalid JSON" error in the browser.
			r.NotFound(func(w http.ResponseWriter, req *http.Request) {
				writeError(req.Context(), w, http.StatusNotFound, errNotFound)
			})
			r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
				writeError(req.Context(), w, http.StatusMethodNotAllowed, errMethodNotAllowed)
			})

			mountReadRoutes(r, c, reg, opts.Logs, writeEnabled, hardIso)

			// Write endpoints: mounted only when explicitly writable + a token is
			// set, and gated by bearer auth. Secure by default.
			if writeEnabled {
				mountWriteRoutes(r, c, opts.AuthToken)
			}
		})
	}

	// MCP over streamable HTTP (#440), behind the same bearer gate as writes: the
	// endpoint exposes write tools and the app binds localhost by default, so it
	// still requires AUTH_TOKEN. Mounted only when the app wired a handler in.
	if opts.MCP != nil {
		r.Handle("/mcp", bearerAuth(opts.AuthToken)(opts.MCP))
	}

	// Read-only WebUI as a catch-all (specific routes above win).
	r.Handle("/*", webui.Handler())

	return r
}
