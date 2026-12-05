// Tests for link and search over the core.

package core

import (
	"context"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestLinkCreatesNodesAndEdge(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	edge, err := c.Link(ctx, LinkInput{
		From: "OrderService", Type: "writes_to", To: "Postgres",
		Why: "orders are persisted", SourceURI: "repo://orders", Author: "claude",
	})
	if err != nil {
		t.Fatalf("link: %v", err)
	}

	from, err := store.GetNodeByCanonicalName(ctx, pool, "OrderService")
	if err != nil || from == nil {
		t.Fatalf("from node missing: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	if len(edges) != 1 || edges[0].ID != edge.ID || edges[0].Why != "orders are persisted" {
		t.Fatalf("edge not persisted: %+v", edges)
	}
}

func TestLinkIsIdempotent(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	e1, err := c.Link(ctx, LinkInput{From: "A", Type: "writes_to", To: "B", Why: "first"})
	if err != nil {
		t.Fatalf("link 1: %v", err)
	}
	e2, err := c.Link(ctx, LinkInput{From: "A", Type: "writes_to", To: "B", Why: "second"})
	if err != nil {
		t.Fatalf("link 2: %v", err)
	}
	if e1.ID != e2.ID {
		t.Errorf("repeated link should return the same edge (%s vs %s)", e1.ID, e2.ID)
	}

	from, _ := store.GetNodeByCanonicalName(ctx, pool, "A")
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("want exactly 1 edge, got %d", len(edges))
	}
	if edges[0].Why != "second" {
		t.Errorf("rationale not refreshed on re-link: %q", edges[0].Why)
	}
}

func TestSearchReturnsNearestChunk(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	for _, text := range []string{"alpha", "beta", "gamma"} {
		emb, _ := hashEmbedder{}.Embed(ctx, text)
		if err := store.InsertChunk(ctx, pool, &model.Chunk{Text: text, Embedding: emb, SourceURI: "u/" + text}); err != nil {
			t.Fatalf("insert chunk %s: %v", text, err)
		}
	}

	hits, err := c.Search(ctx, "beta", 5, "", false)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	// With the relevance cutoff, only the exact match (distance 0) is returned;
	// the orthogonal one-hot chunks (distance ~1.0) are dropped.
	if len(hits) != 1 || hits[0].Text != "beta" {
		t.Fatalf("expected only 'beta', got %+v", hits)
	}
}

func hasDup(dups []DuplicateCandidate, name, reason string) bool {
	for _, d := range dups {
		if d.Node.CanonicalName == name && d.Reason == reason {
			return true
		}
	}
	return false
}
