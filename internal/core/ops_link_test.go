// Tests for link and search over the core.

package core

import (
	"context"
	"errors"
	"strings"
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

func TestLinkEndpointSeedsRecall(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const from = "Quartz Mill"
	const to = "Copper Bin"
	const query = "where is ore processed?"
	c.embedder = angleEmbedder{angles: map[string]float64{from: 0, query: 0}}

	edge, err := c.Link(ctx, LinkInput{From: from, Type: "feeds", To: to, Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	res, err := c.Recall(ctx, query, "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res.Nodes) != 1 || res.Nodes[0].ID != edge.FromID {
		t.Fatalf("expected the new source endpoint as the sole seed: %+v", res.Nodes)
	}
	seed := res.Nodes[0]
	if seed.Summary != from || seed.Type != "" || len(seed.Aliases) != 0 || seed.Status != model.StatusCurrent {
		t.Errorf("unexpected fallback metadata: %+v", seed)
	}
	if !containsEdge(res.Edges, from, to, "feeds") {
		t.Errorf("recall did not traverse the new edge: %+v", res.Edges)
	}

	const summary = "Crushes ore before sorting"
	updated, err := c.Remember(ctx, RememberInput{CanonicalName: from, Summary: summary})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if updated.Created || updated.Node.ID != edge.FromID || updated.Node.Summary != summary {
		t.Errorf("remember should replace the fallback on the same node: %+v", updated)
	}
}

func TestLinkEmbeddingFailureLeavesNoEndpoints(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const from = "Quartz Mill"
	const to = "Copper Bin"
	embedder := &linkTestEmbedder{failOn: to, err: errors.New("test embedding failure")}
	c.embedder = embedder

	if _, err := c.Link(ctx, LinkInput{From: from, Type: "feeds", To: to, Why: "x"}); !errors.Is(err, embedder.err) {
		t.Fatalf("link error = %v, want embedding error", err)
	}
	for _, name := range []string{from, to} {
		n, err := store.GetNodeByCanonicalName(ctx, pool, name)
		if err != nil || n != nil {
			t.Fatalf("lookup %q after failure = %+v, %v; want no node", name, n, err)
		}
	}

	embedder.failOn = ""
	edge, err := c.Link(ctx, LinkInput{From: from, Type: "feeds", To: to, Why: "x"})
	if err != nil {
		t.Fatalf("retry link: %v", err)
	}
	embedder.failOn = to
	repeated, err := c.Link(ctx, LinkInput{From: from, Type: "feeds", To: to, Why: "x"})
	if err != nil || repeated.ID != edge.ID {
		t.Fatalf("relink existing endpoints = %+v, %v; want the same edge without embedding", repeated, err)
	}
}

type linkTestEmbedder struct {
	hashEmbedder
	failOn string
	err    error
}

func (e *linkTestEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if text == e.failOn {
		return nil, e.err
	}
	return e.hashEmbedder.Embed(ctx, text)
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

// The reason is the point of the memory, so the refusal belongs in the core
// where every way in meets it — not in one adapter, which is where it used to
// live while the MCP tools and the CLI wrote reasonless edges (#521).
func TestLinkRefusesAnEdgeWithNoReason(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	for _, why := range []string{"", "   ", "\t\n"} {
		_, err := c.Link(ctx, LinkInput{From: "A", Type: "writes_to", To: "B", Why: why})
		if err == nil {
			t.Fatalf("link with why %q was accepted", why)
		}
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("why %q: error is %v; an adapter needs ErrInvalidInput to answer 400 rather than 500", why, err)
		}
		if !strings.Contains(err.Error(), "why") {
			t.Errorf("why %q: the refusal does not say what is missing: %v", why, err)
		}
	}

	// And nothing was written on the way to refusing: no endpoint, no edge.
	var nodes, edges int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM nodes), (SELECT count(*) FROM edges)`).Scan(&nodes, &edges); err != nil {
		t.Fatalf("count: %v", err)
	}
	if nodes != 0 || edges != 0 {
		t.Errorf("a refused link left %d node(s) and %d edge(s) behind", nodes, edges)
	}

	// Capture refuses on the same check, and refuses BEFORE it creates the
	// endpoints — otherwise a rejected capture leaves two nodes behind and
	// reports failure.
	if _, err := c.Capture(ctx, CaptureInput{
		LinkInput:   LinkInput{From: "A", Type: "writes_to", To: "B"},
		FromSummary: "a summary", ToSummary: "another",
	}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("capture with no reason: %v; want ErrInvalidInput", err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM nodes`).Scan(&nodes); err != nil {
		t.Fatalf("count: %v", err)
	}
	if nodes != 0 {
		t.Errorf("a refused capture left %d endpoint node(s) behind", nodes)
	}
}
