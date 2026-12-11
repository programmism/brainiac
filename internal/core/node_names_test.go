// Regression tests for name embedding inputs, recall ranking, and backfill.

package core

import (
	"context"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestNodeNameText(t *testing.T) {
	for _, tc := range []struct {
		node model.Node
		want string
	}{
		{model.Node{CanonicalName: "Fern Relay"}, "Fern Relay"},
		{model.Node{CanonicalName: "Fern Relay", Type: "service", Aliases: []string{"Fern", " ", "Relay Seven"}}, "service · Fern Relay · Fern, Relay Seven"},
		{model.Node{CanonicalName: "Fern Relay", Aliases: []string{"Relay Seven"}}, "Fern Relay · Relay Seven"},
		{model.Node{Type: " ", Aliases: []string{" "}}, ""},
	} {
		if got := nodeNameText(tc.node); got != tc.want {
			t.Errorf("nodeNameText(%+v) = %q, want %q", tc.node, got, tc.want)
		}
	}
}

func TestNameAndSummaryHitsUseIndependentDistanceGaps(t *testing.T) {
	c := &Core{retrieval: RetrievalThresholds{MaxNodeDistance: MaxNodeDistance, NodeDistanceGap: NodeDistanceGap}}
	names := c.eligibleNodeHits([]store.NodeHit{
		{Node: model.Node{ID: "near-name"}, Distance: 0.35},
		{Node: model.Node{ID: "farther-name"}, Distance: 0.5},
	}, "name_semantic")
	summaries := c.eligibleNodeHits([]store.NodeHit{
		{Node: model.Node{ID: "near-summary"}, Distance: 0},
	}, "semantic")
	if len(names) != 1 || names[0].ID != "near-name" || names[0].Distance == nil || *names[0].Distance != 0.35 {
		t.Fatalf("unexpected name candidates: %+v", names)
	}
	if len(summaries) != 1 || summaries[0].ID != "near-summary" || summaries[0].Distance == nil || *summaries[0].Distance != 0 {
		t.Fatalf("unexpected summary candidates: %+v", summaries)
	}
}

func TestRecallRanksNameEmbeddingAfterAliasUpdate(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query = "telemetry for relay seven"
	c.embedder = angleEmbedder{angles: map[string]float64{
		query: 0, "network telemetry": atDistance(0.05), "service · Fern Relay · Fern, RelaySeven": 0,
	}}
	target, err := c.Remember(ctx, RememberInput{CanonicalName: "Fern Relay", Type: "SERVICE", Aliases: []string{"Fern"}})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := c.Remember(ctx, RememberInput{CanonicalName: "Network Catalog", Summary: "network telemetry"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := c.Recall(ctx, query, "")
	if err != nil || len(before.Nodes) != 1 || before.Nodes[0].ID != summary.Node.ID {
		t.Fatalf("recall before alias: %+v, %v", before, err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: target.Node.CanonicalName, Aliases: []string{"RelaySeven"}}); err != nil {
		t.Fatal(err)
	}
	after, err := c.Recall(ctx, query, "")
	if err != nil || len(after.Nodes) != 2 {
		t.Fatalf("recall after alias: %+v, %v", after, err)
	}
	if hit := after.Nodes[0]; hit.ID != target.Node.ID || hit.Reason != "name_semantic" || hit.Distance == nil || *hit.Distance != 0 {
		t.Fatalf("expected the alias vector at rank 1, got %+v", hit)
	}
	if hit := after.Nodes[1]; hit.ID != summary.Node.ID || hit.Reason != "semantic" {
		t.Fatalf("expected the summary result at rank 2, got %+v", hit)
	}
}

func TestReembedNodeNamesMakesLegacyStubTraversable(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query = "where are signals collected"
	c.embedder = angleEmbedder{angles: map[string]float64{
		query: 0, "Amber Mast": 0, "Closed Mast": 0, "Hidden Mast": 0,
	}}
	stub := &model.Node{CanonicalName: "Amber Mast", Discriminators: map[string]string{"project": "grove"}}
	target := &model.Node{CanonicalName: "The Dunes"}
	for _, node := range []*model.Node{stub, target,
		{CanonicalName: "Closed Mast", Status: model.StatusHistorical, Discriminators: stub.Discriminators},
		{CanonicalName: "Hidden Mast", Discriminators: map[string]string{"project": "oasis"}},
	} {
		if err := store.InsertNode(ctx, pool, node); err != nil {
			t.Fatal(err)
		}
	}
	edge := &model.Edge{FromID: stub.ID, ToID: target.ID, Type: "monitors", Why: "collects signals"}
	if err := store.InsertEdge(ctx, pool, edge); err != nil {
		t.Fatal(err)
	}
	if before, err := c.Recall(ctx, query, "grove"); err != nil || len(before.Nodes) != 0 {
		t.Fatalf("recall before backfill: %+v, %v", before, err)
	}
	if n, err := c.ReembedNodeNames(ctx); err != nil || n != 4 {
		t.Fatalf("name backfill wrote %d vectors, error %v", n, err)
	}
	walled := WithPrincipal(ctx, &Principal{Read: []string{"grove"}})
	for _, tc := range []struct {
		ctx     context.Context
		project string
	}{{ctx, "grove"}, {walled, ""}} {
		after, err := c.Recall(tc.ctx, query, tc.project)
		if err != nil || len(after.Nodes) != 1 || after.Nodes[0].ID != stub.ID ||
			after.Nodes[0].Reason != "name_semantic" || after.Nodes[0].Summary != "" {
			t.Fatalf("recall after backfill: %+v, %v", after, err)
		}
	}
	after, err := c.Recall(ctx, query, "grove")
	if err != nil || !containsEdge(after.Edges, stub.CanonicalName, target.CanonicalName, edge.Type) {
		t.Fatalf("the name-only stub did not seed edge traversal: %+v, %v", after, err)
	}
	var missingSummary bool
	if err := pool.QueryRow(ctx, "SELECT summary_embedding IS NULL FROM nodes WHERE id = $1", stub.ID).Scan(&missingSummary); err != nil || !missingSummary {
		t.Fatalf("stub summary embedding should still be NULL, got %v, %v", missingSummary, err)
	}
}

func TestReembedNodeNamesSkipsStaleAliasSnapshot(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	node := model.Node{CanonicalName: "Fern Relay", Aliases: []string{"Fern"}}
	if err := store.InsertNode(ctx, pool, &node); err != nil {
		t.Fatal(err)
	}
	c.embedder = nameSweepEmbedder{beforeBatch: func(ctx context.Context) error {
		return store.UpdateNodeAliases(ctx, pool, node, []string{"RelaySeven"})
	}}
	if n, err := c.ReembedNodeNames(ctx); err != nil || n != 0 {
		t.Fatalf("stale sweep wrote %d vectors, error %v", n, err)
	}
	c.embedder = hashEmbedder{}
	if n, err := c.ReembedNodeNames(ctx); err != nil || n != 1 {
		t.Fatalf("retried sweep wrote %d vectors, error %v", n, err)
	}
	emb, _ := c.embedder.Embed(ctx, "Fern Relay · RelaySeven")
	hits, err := store.FindSimilarNodeNames(ctx, pool, emb, 1, store.AllScopes(), store.NoWall())
	if err != nil || len(hits) != 1 || hits[0].Node.ID != node.ID || hits[0].Distance != 0 {
		t.Fatalf("expected the updated alias vector, got %+v, %v", hits, err)
	}
}

type nameSweepEmbedder struct {
	hashEmbedder
	beforeBatch func(context.Context) error
}

func (e nameSweepEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	if err := e.beforeBatch(ctx); err != nil {
		return nil, err
	}
	return e.hashEmbedder.EmbedBatch(ctx, texts)
}
