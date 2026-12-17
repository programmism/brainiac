// The write side of the JSON API: curation endpoints, mounted only on a writable Layer-1 deployment.

package server

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/programmism/brainiac/internal/core"
)

// mountWriteRoutes mounts the curation endpoints behind the bearer gate. The
// caller decides whether writes are enabled at all; this only describes them.
func mountWriteRoutes(r chi.Router, c *core.Core, authToken string) {
	r.Group(func(r chi.Router) {
		r.Use(bearerAuth(authToken))
		mountCaptureRoutes(r, c)
		r.Post("/merge", func(w http.ResponseWriter, req *http.Request) {
			var body struct{ Keep, Drop string }
			if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64<<10)).Decode(&body); err != nil {
				writeError(req.Context(), w, http.StatusBadRequest, err)
				return
			}
			if err := c.ApplyMerge(req.Context(), body.Keep, body.Drop); err != nil {
				handleCoreErr(req.Context(), w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		})
		r.Post("/split", func(w http.ResponseWriter, req *http.Request) {
			var body struct {
				NodeID string            `json:"node_id"`
				Axis   string            `json:"axis"`
				Routes map[string]string `json:"routes"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 256<<10)).Decode(&body); err != nil {
				writeError(req.Context(), w, http.StatusBadRequest, err)
				return
			}
			res, err := c.Split(req.Context(), body.NodeID, body.Axis, body.Routes)
			if err != nil {
				handleCoreErr(req.Context(), w, err)
				return
			}
			writeJSON(w, http.StatusOK, res)
		})
		r.Post("/edges/{id}/confirm", func(w http.ResponseWriter, req *http.Request) {
			if err := c.Confirm(req.Context(), chi.URLParam(req, "id")); err != nil {
				handleCoreErr(req.Context(), w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		})
		r.Post("/edges/{id}/flag-stale", func(w http.ResponseWriter, req *http.Request) {
			if err := c.FlagStale(req.Context(), chi.URLParam(req, "id")); err != nil {
				handleCoreErr(req.Context(), w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		})
		r.Post("/edges/{id}/retire", func(w http.ResponseWriter, req *http.Request) {
			if err := c.RetireEdge(req.Context(), chi.URLParam(req, "id")); err != nil {
				handleCoreErr(req.Context(), w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		})

		// Extraction proposal review: approve promotes to live, reject
		// retires. Node and edge each have their own path.
		r.Post("/proposals/nodes/{id}/approve", proposalHandler(c.ApproveNode))
		r.Post("/proposals/nodes/{id}/reject", proposalHandler(c.RejectNode))
		r.Post("/proposals/edges/{id}/approve", proposalHandler(c.ApproveEdge))
		r.Post("/proposals/edges/{id}/reject", proposalHandler(c.RejectEdge))
	})
}
