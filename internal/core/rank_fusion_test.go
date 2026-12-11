// Regression tests for shared rank fusion and its chunk scoring input.

package core

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

func TestRRFFuseRanksMultipleLanesByID(t *testing.T) {
	a := RecallNode{Node: model.Node{ID: "a", CanonicalName: "Relay"}}
	b := RecallNode{Node: model.Node{ID: "b"}, Reason: "mention"}
	c := RecallNode{Node: model.Node{ID: "c"}, Reason: "semantic"}
	d := RecallNode{Node: model.Node{ID: "d", CanonicalName: "Relay"}}
	lanes := [][]RecallNode{
		{a, b, a},
		{c, {Node: b.Node, Reason: "semantic"}},
		nil,
		{d, {Node: c.Node, Reason: "lexical"}},
	}
	for _, k := range []int{3, 10} {
		got := rrfFuse(k, func(n RecallNode) string { return n.ID }, nil, lanes...)
		want := []RecallNode{c, b, a, d}[:min(k, 4)]
		// C beats B on ranks, and A ties D. A's duplicate in the first lane
		// adds no credit. B and C keep their first records.
		if !slices.EqualFunc(got, want, func(a, b RecallNode) bool {
			return a.ID == b.ID && a.Reason == b.Reason
		}) {
			t.Errorf("k=%d: fused nodes = %+v, want %+v", k, got, want)
		}
	}
}

func TestRecallFusesNodeRanksBeforeTraversingEdges(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	const query = "Compare Amber Relay and Beacon"
	c.embedder = angleEmbedder{angles: map[string]float64{
		query: 0, "routes signals": 0, "marks the channel": atDistance(0.05),
		"stores recordings": atDistance(0.25),
	}}
	for _, node := range []RememberInput{
		{CanonicalName: "Amber Relay"},
		{CanonicalName: "Beacon", Summary: "marks the channel"},
		{CanonicalName: "Cinder", Summary: "routes signals"},
		{CanonicalName: "Dune", Summary: "stores recordings"},
	} {
		if _, err := c.Remember(ctx, node); err != nil {
			t.Fatalf("remember %s: %v", node.CanonicalName, err)
		}
	}
	for _, from := range []string{"Amber Relay", "Beacon"} {
		if _, err := c.Link(ctx, LinkInput{From: from, To: "Mast", Type: "attached_to", Why: "improves reception"}); err != nil {
			t.Fatalf("link %s: %v", from, err)
		}
	}

	res, err := c.Recall(ctx, query, "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	var names []string
	for _, n := range res.Nodes {
		names = append(names, n.CanonicalName)
	}
	// Beacon ranks second in both lists. It outranks the two single-lane
	// leaders, and the relative distance gate keeps Dune out.
	if want := []string{"Beacon", "Amber Relay", "Cinder"}; !slices.Equal(names, want) {
		t.Fatalf("recalled nodes = %v, want %v", names, want)
	}
	if n := res.Nodes[0]; n.Reason != "mention" || n.Distance != nil {
		t.Errorf("overlapping node lost mention provenance: %+v", n)
	}
	if n := res.Nodes[2]; n.Reason != "semantic" || n.Distance == nil || *n.Distance != 0 {
		t.Errorf("summary-only node lost semantic provenance: %+v", n)
	}
	if len(res.Edges) != 2 || res.Edges[0].FromName != "Beacon" || res.Edges[1].FromName != "Amber Relay" {
		t.Errorf("edges do not follow fused node order: %+v", res.Edges)
	}
}

func TestFuseChunkRanksKeepsFreshnessAndDenseRecord(t *testing.T) {
	now := time.Now()
	dense := []model.ChunkHit{
		{Chunk: model.Chunk{ID: "dense"}},
		{Chunk: model.Chunk{ID: "shared", Text: "dense record"}},
		{Chunk: model.Chunk{ID: "fresh", SourceModifiedAt: &now}},
	}
	lexical := []model.ChunkHit{
		{Chunk: model.Chunk{ID: "lexical"}},
		{Chunk: model.Chunk{ID: "shared", Text: "lexical record"}},
	}
	got := fuseChunkRanks(dense, lexical, 4)
	want := []model.ChunkHit{dense[1], dense[2], dense[0], lexical[0]}
	if !slices.EqualFunc(got, want, func(a, b model.ChunkHit) bool {
		return a.ID == b.ID && a.Text == b.Text
	}) {
		t.Errorf("fused chunks = %+v, want %+v", got, want)
	}
}
