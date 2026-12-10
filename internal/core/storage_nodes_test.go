// Regression tests for rebuilding node summary embeddings.

package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/pgvector/pgvector-go"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/plugins/ollama"
	"github.com/programmism/brainiac/internal/store"
)

func TestReembedNodesFromStoredSummaries(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	if err := store.SetChunkCipher(make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.SetChunkCipher(nil) })

	const prefix = "search_document: "
	const editedSummary = "A tree with red leaves"
	hash := hashEmbedder{}
	legacy, _ := hash.Embed(ctx, "A bird with blue wings")
	edited, _ := hash.Embed(ctx, prefix+editedSummary)
	tree := &model.Node{CanonicalName: "Tree", Summary: "A tree with green leaves"}
	tests := []struct {
		node    *model.Node
		wantVec []float32
	}{
		{node: &model.Node{CanonicalName: "Blue bird", Summary: "A bird with blue wings", SummaryEmbedding: legacy}},
		{node: &model.Node{CanonicalName: "Old map", Summary: "A map of a small island", Status: model.StatusHistorical}},
		{node: &model.Node{CanonicalName: "Legacy node", SummaryEmbedding: legacy}, wantVec: legacy},
		{node: &model.Node{CanonicalName: "Stub"}},
		{node: tree, wantVec: edited},
	}
	originalSummaries := make([]*string, len(tests))
	wantInputs := make(map[string]bool)
	for i := range tests {
		node := tests[i].node
		if err := store.InsertNode(ctx, pool, node); err != nil {
			t.Fatal(err)
		}
		if err := pool.QueryRow(ctx, `SELECT summary FROM nodes WHERE id = $1`, node.ID).Scan(&originalSummaries[i]); err != nil {
			t.Fatal(err)
		}
		if node.Summary != "" {
			wantInputs[prefix+node.Summary] = true
			if tests[i].wantVec == nil {
				tests[i].wantVec, _ = hash.Embed(ctx, prefix+node.Summary)
			}
		}
	}

	var embRequests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		embRequests.Add(1)
		var req struct{ Input []string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path != "/api/embed" || len(req.Input) != len(wantInputs) {
			t.Errorf("unexpected embedding request: %s (%d inputs)", r.URL.Path, len(req.Input))
		}
		vecs := make([][]float32, len(req.Input))
		for i, input := range req.Input {
			if !wantInputs[input] {
				t.Errorf("unexpected embedding input %q", input)
			}
			vecs[i], _ = hash.Embed(r.Context(), input)
		}

		// Commit a summary edit after the sweep has read the old text.
		if err := store.UpdateNodeSummary(r.Context(), pool, tree.ID, editedSummary, edited); err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string][][]float32{"embeddings": vecs})
	}))
	defer srv.Close()
	c.embedder = ollama.New(srv.URL, "nomic-embed-text", 768)

	n, err := c.ReembedNodes(ctx)
	if requests := embRequests.Load(); err != nil || n != 2 || requests != 1 {
		t.Fatalf("re-embed nodes: %d writes, %d requests, error %v", n, requests, err)
	}

	for i, tc := range tests {
		var summary, vector *string
		if err := pool.QueryRow(ctx, `
			SELECT summary, summary_embedding::text FROM nodes WHERE id = $1`, tc.node.ID,
		).Scan(&summary, &vector); err != nil {
			t.Fatal(err)
		}
		var wantVector *string
		if tc.wantVec != nil {
			encoded := pgvector.NewHalfVector(tc.wantVec).String()
			wantVector = &encoded
		}
		if !reflect.DeepEqual(vector, wantVector) {
			t.Errorf("%s: unexpected stored vector", tc.node.CanonicalName)
		}
		if tc.node == tree {
			got, err := store.GetNodeByID(ctx, pool, tree.ID)
			if err != nil || got == nil || got.Summary != editedSummary {
				t.Fatalf("concurrent edit lost: %+v, %v", got, err)
			}
		} else if !reflect.DeepEqual(summary, originalSummaries[i]) {
			t.Errorf("%s: stored summary changed", tc.node.CanonicalName)
		}
	}
}
