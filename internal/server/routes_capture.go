// Capture over HTTP: remember an entity, link two of them. Write group only.

package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/model"
)

const (
	errNoCanonicalName = stringError("canonical_name is required")
	errLinkIncomplete  = stringError("link requires from, to and type")
)

// webuiAuthor is recorded when a caller names nobody. The deployment's token is
// shared, so this says where the claim came in, not who wrote it.
const webuiAuthor = "webui"

type rememberBody struct {
	CanonicalName  string            `json:"canonical_name"`
	Type           string            `json:"type"`
	Project        string            `json:"project"`
	Summary        string            `json:"summary"`
	Aliases        []string          `json:"aliases"`
	Discriminators map[string]string `json:"discriminators"`
}

type dupResponse struct {
	NodeID        string  `json:"node_id"`
	CanonicalName string  `json:"canonical_name"`
	Scope         string  `json:"scope"`
	Reason        string  `json:"reason"`
	Distance      float64 `json:"distance,omitempty"`
}

type rememberResponse struct {
	NodeID        string        `json:"node_id"`
	CanonicalName string        `json:"canonical_name"`
	Created       bool          `json:"created"`
	Duplicates    []dupResponse `json:"duplicates,omitempty"`
}

type linkBody struct {
	From           string            `json:"from"`
	Type           string            `json:"type"`
	To             string            `json:"to"`
	Why            string            `json:"why"`
	Project        string            `json:"project"`
	SourceURI      string            `json:"source_uri"`
	Author         string            `json:"author"`
	Discriminators map[string]string `json:"discriminators"`
}

// mountCaptureRoutes adds remember and link to an already authenticated group.
// Both forward to the core unchanged: the duplicate candidates remember finds
// are reported, never acted on, and a link without a why is refused here rather
// than stored empty.
func mountCaptureRoutes(r chi.Router, c *core.Core) {
	r.Post("/remember", func(w http.ResponseWriter, req *http.Request) {
		var body rememberBody
		if !decodeBody(w, req, &body) {
			return
		}
		if body.CanonicalName == "" {
			writeError(req.Context(), w, http.StatusBadRequest, errNoCanonicalName)
			return
		}
		disc := core.Discriminators(body.Project, body.Discriminators)
		if err := model.ValidateDiscriminators(disc); err != nil {
			writeError(req.Context(), w, http.StatusBadRequest, err)
			return
		}
		res, err := c.Remember(req.Context(), core.RememberInput{
			CanonicalName:  body.CanonicalName,
			Type:           body.Type,
			Aliases:        body.Aliases,
			Summary:        body.Summary,
			Discriminators: disc,
		})
		if err != nil {
			handleCaptureErr(req.Context(), w, err)
			return
		}
		writeJSON(w, http.StatusOK, rememberResponseOf(res))
	})

	r.Post("/link", func(w http.ResponseWriter, req *http.Request) {
		var body linkBody
		if !decodeBody(w, req, &body) {
			return
		}
		if body.From == "" || body.To == "" || body.Type == "" {
			writeError(req.Context(), w, http.StatusBadRequest, errLinkIncomplete)
			return
		}
		author := body.Author
		if author == "" {
			author = webuiAuthor
		}
		disc := core.Discriminators(body.Project, body.Discriminators)
		if err := model.ValidateDiscriminators(disc); err != nil {
			writeError(req.Context(), w, http.StatusBadRequest, err)
			return
		}
		edge, err := c.Link(req.Context(), core.LinkInput{
			From: body.From, Type: body.Type, To: body.To, Why: body.Why,
			SourceURI:      body.SourceURI,
			Author:         author,
			Discriminators: disc,
		})
		if err != nil {
			handleCaptureErr(req.Context(), w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"edge_id": edge.ID, "type": edge.Type})
	})
}

func rememberResponseOf(res *core.RememberResult) rememberResponse {
	out := rememberResponse{NodeID: res.Node.ID, CanonicalName: res.Node.CanonicalName, Created: res.Created}
	for _, d := range res.Duplicates {
		out.Duplicates = append(out.Duplicates, dupResponse{
			NodeID: d.Node.ID, CanonicalName: d.Node.CanonicalName,
			Scope: model.ScopeLabel(d.Node.Discriminators), Reason: d.Reason, Distance: d.Distance,
		})
	}
	return out
}

// decodeBody reads a small JSON body, answering 400 itself when it cannot.
func decodeBody(w http.ResponseWriter, req *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, 64<<10)).Decode(v); err != nil {
		writeError(req.Context(), w, http.StatusBadRequest, err)
		return false
	}
	return true
}

// handleCaptureErr answers 400 for the one mistake a person makes at a form
// that the core refuses — a verb an operation owns — and defers the rest. The
// message names the operation to use instead, so it is worth passing through.
func handleCaptureErr(ctx context.Context, w http.ResponseWriter, err error) {
	var reserved core.ErrReservedRelation
	if errors.As(err, &reserved) {
		writeError(ctx, w, http.StatusBadRequest, err)
		return
	}
	// What the caller sent is the caller's to fix, and the message is written
	// for them: answering 500 would both mislead and swallow it (#521).
	if errors.Is(err, core.ErrInvalidInput) {
		writeError(ctx, w, http.StatusBadRequest, err)
		return
	}
	handleCoreErr(ctx, w, err)
}
