// The read side of the JSON API: everything the WebUI and any client can GET.

package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/logbuf"
	"github.com/programmism/brainiac/internal/metrics"
)

// mountReadRoutes mounts the read-only /api endpoints. Split out of New so the
// router stays readable; the order and the handlers are unchanged.
func mountReadRoutes(r chi.Router, c *core.Core, reg *metrics.Registry, logs *logbuf.Buffer, writeEnabled, hardIso bool) {
	// Capabilities: what the current deployment allows, so the UI can gate
	// its controls. No DB; kept PUBLIC even under hard isolation (booleans
	// only, no memory data) so the WebUI can learn a token is required and
	// prompt for one — principalAuth allow-lists this path.
	r.Get("/capabilities", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"writable": writeEnabled, "auth_required": hardIso})
	})

	r.Get("/health", func(w http.ResponseWriter, req *http.Request) {
		m, err := c.Health(req.Context())
		if err != nil {
			writeError(req.Context(), w, http.StatusInternalServerError, err)
			return
		}
		idx, _ := c.IndexSizeBytes(req.Context())
		writeJSON(w, http.StatusOK, healthResponse{
			HealthMetrics:   m,
			Version:         core.Version,
			VectorIndexByte: idx,
			LatencyP50ms:    reg.Quantile(0.50) * 1000,
			LatencyP95ms:    reg.Quantile(0.95) * 1000,
		})
	})
	r.Get("/search", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query().Get("q")
		if q == "" {
			writeError(req.Context(), w, http.StatusBadRequest, errMissingQ)
			return
		}
		k, _ := strconv.Atoi(req.URL.Query().Get("k"))
		// Optional ?project= scopes the lens to that project + global;
		// omitting it spans all scopes (#119). ?include_cold=true also
		// searches the cold archive (slower, no index — #365).
		includeCold := req.URL.Query().Get("include_cold") == "true"
		hits, err := c.Search(req.Context(), q, k, req.URL.Query().Get("project"), includeCold)
		if err != nil {
			handleCoreErr(req.Context(), w, err)
			return
		}
		writeJSON(w, http.StatusOK, hits)
	})
	r.Get("/recall", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query().Get("q")
		if q == "" {
			writeError(req.Context(), w, http.StatusBadRequest, errMissingQ)
			return
		}
		res, err := c.Recall(req.Context(), q, req.URL.Query().Get("project"))
		if err != nil {
			handleCoreErr(req.Context(), w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	// Browse: the entities themselves, filtered rather than searched, for a
	// reader who has no question to type yet (#489). Keyset-paged: pass the
	// previous page's next_cursor back as ?cursor=.
	r.Get("/nodes", func(w http.ResponseWriter, req *http.Request) {
		qv := req.URL.Query()
		limit, _ := strconv.Atoi(qv.Get("limit"))
		list, err := c.ListNodes(req.Context(), core.ListNodesInput{
			Project: qv.Get("project"), Type: qv.Get("type"), Name: qv.Get("q"),
			Limit: limit, Cursor: qv.Get("cursor"),
		})
		if errors.Is(err, core.ErrNodeCursor) {
			writeError(req.Context(), w, http.StatusBadRequest, err)
			return
		}
		if err != nil {
			handleCoreErr(req.Context(), w, err)
			return
		}
		writeJSON(w, http.StatusOK, list)
	})

	// Direct entity lookup by name (+ optional project) or id, with edges.
	r.Get("/node", func(w http.ResponseWriter, req *http.Request) {
		qv := req.URL.Query()
		name, id := qv.Get("name"), qv.Get("id")
		if name == "" && id == "" {
			writeError(req.Context(), w, http.StatusBadRequest, errMissingNodeRef)
			return
		}
		det, err := c.GetNode(req.Context(), id, name, qv.Get("project"))
		if err != nil {
			handleCoreErr(req.Context(), w, err)
			return
		}
		if det == nil {
			writeError(req.Context(), w, http.StatusNotFound, errNodeNotFound)
			return
		}
		writeJSON(w, http.StatusOK, det)
	})

	// Operational snapshot: process footprint, container memory ceiling,
	// DB size + connection saturation (§9). Read-only, same posture as
	// the other read endpoints.
	r.Get("/system", func(w http.ResponseWriter, req *http.Request) {
		sm, err := c.SystemMetrics(req.Context())
		if err != nil {
			writeError(req.Context(), w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, sm)
	})

	// Recent application + access logs (WebUI Logs tab, #166). Mounted only
	// when a log sink is configured; secrets are redacted at capture time.
	// Same open-read posture as /system — protect the surface via the proxy.
	// NOT mounted under hard isolation: the log ring is process-global and
	// its access lines include other tenants' ?q= search text and namespaces,
	// which a per-token principal must not read (#268). Logs stay operator-
	// only (docker logs / a Layer-1 deployment).
	if logs != nil && !hardIso {
		r.Get("/logs", func(w http.ResponseWriter, req *http.Request) {
			limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
			writeJSON(w, http.StatusOK, map[string]any{"lines": logs.Lines(limit)})
		})
	}

	r.Get("/graph", func(w http.ResponseWriter, req *http.Request) {
		limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
		g, err := c.Graph(req.Context(), limit)
		if err != nil {
			writeError(req.Context(), w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, g)
	})

	// Consolidation queue (interactive).
	r.Get("/consolidate", func(w http.ResponseWriter, req *http.Request) {
		ctx, q := req.Context(), req.URL.Query()
		var rep *core.ConsolidationReport
		var err error
		if q.Has("limit") || q.Has("offset") {
			limit, offset := 0, 0
			if q.Has("limit") {
				limit, err = strconv.Atoi(q.Get("limit"))
			}
			if err == nil && q.Has("offset") {
				offset, err = strconv.Atoi(q.Get("offset"))
			}
			if err != nil {
				writeError(ctx, w, http.StatusBadRequest, errors.New("limit and offset must be integers"))
				return
			}
			rep, err = c.ConsolidatePage(ctx, false, limit, offset)
		} else {
			rep, err = c.Consolidate(ctx, false)
		}
		if errors.Is(err, core.ErrConsolidationPage) {
			writeError(ctx, w, http.StatusBadRequest, err)
			return
		}
		if err != nil {
			writeError(ctx, w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, rep)
	})

	// Extraction proposal queue (local-LLM output awaiting review). Empty
	// unless the extractor is enabled.
	r.Get("/proposals", func(w http.ResponseWriter, req *http.Request) {
		limit, _ := strconv.Atoi(req.URL.Query().Get("limit"))
		q, err := c.Proposals(req.Context(), limit)
		if err != nil {
			writeError(req.Context(), w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, q)
	})
}
