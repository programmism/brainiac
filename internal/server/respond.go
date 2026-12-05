// Readiness, error mapping, JSON responses and the health gauges.

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/metrics"
	"github.com/programmism/brainiac/internal/sysstat"
)

// proposalHandler adapts a core review action (approve/reject a node/edge by id)
// to an HTTP handler, so the four proposal routes share one shape.
func proposalHandler(action func(context.Context, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if err := action(req.Context(), chi.URLParam(req, "id")); err != nil {
			writeError(req.Context(), w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func readyz(db Pinger, embedder Checker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		resp := map[string]string{"db": "ok", "embedder": "ok"}
		code := http.StatusOK
		if err := db.Ping(ctx); err != nil {
			resp["db"] = "error"
			code = http.StatusServiceUnavailable
		}
		if embedder == nil {
			resp["embedder"] = "not-configured"
		} else if err := embedder(ctx); errors.Is(err, ErrEmbedderModelMissing) {
			resp["embedder"] = "model-missing" // reachable, but the model isn't pulled yet
		} else if err != nil {
			resp["embedder"] = "unreachable" // reported, not fatal
		}
		writeJSON(w, code, resp)
	}
}

// registerHealthGauges exposes the corpus/graph health signals — collected only
// as on-demand JSON before — as Prometheus gauges, so an operator can build a
// panel or alert (#255). The counts come from one c.Health() query cached ~10s so
// a scrape doesn't fan out into a query per gauge. Container memory is added too so
// index-vs-RAM (the ★ scaling ratio, #256) is alertable externally.
func registerHealthGauges(reg *metrics.Registry, c *core.Core) {
	var (
		mu       sync.Mutex
		at       time.Time
		snap     core.HealthMetrics
		haveSnap bool
	)
	health := func() core.HealthMetrics {
		mu.Lock()
		defer mu.Unlock()
		if haveSnap && time.Since(at) < 10*time.Second {
			return snap
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if h, err := c.Health(ctx); err == nil {
			snap, at, haveSnap = h, time.Now(), true
		}
		return snap
	}
	g := func(name, help string, f func(core.HealthMetrics) float64) {
		reg.SetGauge(name, help, func() float64 { return f(health()) })
	}
	g("brainiac_nodes_current", "current nodes in the graph", func(h core.HealthMetrics) float64 { return float64(h.Nodes) })
	g("brainiac_nodes_historical", "historical (superseded) nodes", func(h core.HealthMetrics) float64 { return float64(h.NodesHistorical) })
	g("brainiac_edges_current", "current edges", func(h core.HealthMetrics) float64 { return float64(h.Edges) })
	g("brainiac_edges_historical", "historical edges", func(h core.HealthMetrics) float64 { return float64(h.EdgesHistorical) })
	g("brainiac_edges_stale", "edges flagged stale for review", func(h core.HealthMetrics) float64 { return float64(h.EdgesStale) })
	g("brainiac_chunks_hot", "hot-tier chunks (searchable)", func(h core.HealthMetrics) float64 { return float64(h.ChunksHot) })
	g("brainiac_chunks_cold", "cold-tier chunks (archived)", func(h core.HealthMetrics) float64 { return float64(h.ChunksCold) })
	g("brainiac_edges_per_node", "average current edges per node", func(h core.HealthMetrics) float64 { return h.EdgesPerNode })
	g("brainiac_percent_nodes_historical", "percent of nodes that are historical", func(h core.HealthMetrics) float64 { return h.PercentNodesHistory })
	g("brainiac_percent_edges_stale", "percent of current edges flagged stale", func(h core.HealthMetrics) float64 { return h.PercentEdgesStale })
	// Consolidation queue depth: proposed nodes+edges awaiting review (#319). The
	// embedding backlog is already exposed as brainiac_chunks_cold.
	g("brainiac_review_queue_depth", "proposed nodes+edges awaiting review (consolidation queue)", func(h core.HealthMetrics) float64 { return float64(h.ReviewQueue) })

	reg.SetGauge("brainiac_container_mem_limit_bytes", "container memory limit (cgroup), 0 if unset", func() float64 {
		return float64(sysstat.ReadContainer().MemLimitBytes)
	})
	reg.SetGauge("brainiac_container_mem_used_bytes", "container memory in use (cgroup)", func() float64 {
		return float64(sysstat.ReadContainer().MemUsedBytes)
	})

	// Subsystem throughput/failure counters (#319) — read directly from the core's
	// process-lifetime atomics (not the ~10s-cached health snapshot).
	reg.SetCounter("brainiac_ingested_chunks_total", "chunks stored by ingest (cumulative)", func() float64 {
		return float64(c.IngestedChunksTotal())
	})
	reg.SetCounter("brainiac_extract_failures_total", "chunks whose extraction errored and was skipped (cumulative)", func() float64 {
		return float64(c.ExtractFailuresTotal())
	})
}

// healthResponse enriches the core metrics with operational fields.
type healthResponse struct {
	core.HealthMetrics
	Version         string  `json:"version"`
	VectorIndexByte int64   `json:"vector_index_bytes"`
	LatencyP50ms    float64 `json:"latency_p50_ms"`
	LatencyP95ms    float64 `json:"latency_p95_ms"`
}

// handleCoreErr maps an embedder outage to 503 and everything else to 500.
func handleCoreErr(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, core.ErrEmbed):
		writeError(ctx, w, http.StatusServiceUnavailable, err)
	case errors.Is(err, core.ErrForbiddenNamespace):
		writeError(ctx, w, http.StatusForbidden, err)
	case errors.Is(err, core.ErrQuotaExceeded):
		writeError(ctx, w, http.StatusTooManyRequests, err)
	default:
		writeError(ctx, w, http.StatusInternalServerError, err)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError logs server-side (≥500) with the real error and returns a generic
// message to the client, so internal details never leak (#77). The ≥500 log line
// carries the request's request_id (#348) — the same id the JSON access log
// records — so a 5xx can be correlated across both logs.
func writeError(ctx context.Context, w http.ResponseWriter, code int, err error) {
	if code >= http.StatusInternalServerError {
		loggerFrom(ctx).Error("http error", "status", code, "err", err.Error())
		writeJSON(w, code, map[string]string{"error": http.StatusText(code)})
		return
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// ctxKey is the private context key for the request-scoped logger (#348).
type ctxKey struct{}
