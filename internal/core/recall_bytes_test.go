// The byte budget bounds the answer itself. These tests build bundles fat
// enough to hit it, which no real corpus does by accident.

package core

import (
	"context"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// fatBundle builds a bundle whose every part is far over the budget on its own,
// so the cut order is what decides what survives.
func fatBundle(chunks, nodes, edges, hints int) *RecallResult {
	text := strings.Repeat("x", 4096)
	res := &RecallResult{Query: "q"}
	for i := 0; i < chunks; i++ {
		res.Chunks = append(res.Chunks, model.ChunkHit{Chunk: model.Chunk{Text: text}})
	}
	for i := 0; i < nodes; i++ {
		res.Nodes = append(res.Nodes, RecallNode{Node: model.Node{CanonicalName: "n", Summary: text}})
	}
	for i := 0; i < edges; i++ {
		res.Edges = append(res.Edges, EdgeView{Edge: model.Edge{Type: "depends_on", Why: text}})
	}
	for i := 0; i < hints; i++ {
		res.RelatedEntities = append(res.RelatedEntities, RelatedEntity{Name: text})
	}
	return res
}

func TestTheBundleIsHeldToItsByteBudget(t *testing.T) {
	res := fatBundle(8, 8, 40, 5)
	if bundleBytes(res) <= MaxRecallBytes {
		t.Fatalf("the fixture does not reach the budget (%d bytes) — it cannot test the cut", bundleBytes(res))
	}
	trimToByteBudget(res)

	if got := bundleBytes(res); got > MaxRecallBytes {
		t.Errorf("bundle is %d bytes; the budget is %d", got, MaxRecallBytes)
	}
	if !res.BytesTruncated {
		t.Error("the cut has to say it happened, or a reader cannot tell 'no more' from 'did not fit'")
	}
	// What the answer can least afford to lose goes last.
	if len(res.Nodes) == 0 {
		t.Error("an answer that found an entity must not come back without one")
	}
	if len(res.Chunks) == 0 {
		t.Error("an answer that found a passage must not come back without one")
	}
	if len(res.RelatedEntities) != 0 {
		t.Error("neighbour hints are the first thing to go: a distance is not a reason somebody wrote down")
	}
}

func TestTheCutTakesTheLowestRankedFirst(t *testing.T) {
	res := fatBundle(0, 0, 40, 0)
	for i := range res.Edges {
		res.Edges[i].Edge.Why = strings.Repeat("y", 4096)
	}
	res.Edges[0].Edge.Why = "the best one"
	trimToByteBudget(res)

	if len(res.Edges) == 0 {
		t.Fatal("the edges were all dropped")
	}
	if res.Edges[0].Edge.Why != "the best one" {
		t.Error("the top-ranked relationship must survive the cut")
	}
	if len(res.Edges) == 40 {
		t.Error("nothing was dropped, so the budget did not bind")
	}
}

func TestAnAnswerThatFitsIsLeftAlone(t *testing.T) {
	res := fatBundle(2, 2, 2, 1)
	before := bundleBytes(res)
	trimToByteBudget(res)

	if bundleBytes(res) != before {
		t.Error("a bundle under the budget must come back untouched")
	}
	if res.BytesTruncated {
		t.Error("nothing was dropped, so nothing should be claimed")
	}
	if len(res.RelatedEntities) != 1 {
		t.Error("the hints were dropped from an answer that already fit")
	}
}

// A bundle with one item per list cannot be cut any further, and the trim must
// return rather than spin.
func TestTheTrimStopsWhenNothingMoreMayGo(t *testing.T) {
	res := fatBundle(1, 1, 0, 0)
	res.Chunks[0].Text = strings.Repeat("x", MaxRecallBytes)
	res.Nodes[0].Summary = strings.Repeat("y", MaxRecallBytes)
	trimToByteBudget(res)

	if len(res.Chunks) != 1 || len(res.Nodes) != 1 {
		t.Error("the first passage and the first entity always survive")
	}
	if !res.BytesTruncated {
		t.Error("the answer is over the budget and the reader is not told")
	}
}

// The trim has to be on the recall path, not merely correct in isolation: a
// guard that only exercises the function keeps passing after the call is gone.
func TestRecallItselfAppliesTheByteBudget(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Eight entities, each with a summary a fair fraction of the budget, all
	// matching one query. Nothing in a working corpus looks like this.
	fat := strings.Repeat("orders ", 1500)
	names := []string{"Alfa", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot", "Golf", "Hotel"}
	for _, name := range names {
		if _, err := c.Remember(ctx, RememberInput{CanonicalName: name, Type: "service", Summary: fat}); err != nil {
			t.Fatalf("remember %s: %v", name, err)
		}
	}
	emb, _ := hashEmbedder{}.Embed(ctx, "orders")
	if err := store.InsertChunk(ctx, pool, &model.Chunk{
		Text: fat, Embedding: emb, SourceURI: "doc://orders",
	}); err != nil {
		t.Fatalf("insert chunk: %v", err)
	}

	// Name every entity in the query, so the bundle fills by mention rather
	// than by how a test embedder happens to score a wall of repeated words.
	res, err := c.Recall(ctx, strings.Join(names, " ")+" orders", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if got := bundleBytes(res); got > MaxRecallBytes {
		t.Errorf("recall returned %d bytes; the budget is %d — is the trim still on the path?", got, MaxRecallBytes)
	}
	if !res.BytesTruncated {
		t.Error("the answer was cut and does not say so")
	}
	if len(res.Nodes) == 0 {
		t.Error("the answer came back with no entity at all")
	}
}

// A byte cut that takes relationships must leave the per-entity counts true,
// and must not undo the budget division: no entity may be stripped while
// another keeps depth.
func TestTheCutKeepsThePerEntityCountsHonest(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	names := []string{"Alfa", "Bravo", "Charlie", "Delta", "Echo", "Foxtrot"}
	for _, name := range names {
		if _, err := c.Remember(ctx, RememberInput{CanonicalName: name, Type: "service", Summary: "s"}); err != nil {
			t.Fatalf("remember %s: %v", name, err)
		}
	}
	// Fat reasons, so the relationships alone carry the bundle past the cap.
	why := strings.Repeat("because ", 600)
	for _, from := range names {
		for i := 0; i < 8; i++ {
			to := from + "-target-" + string(rune('a'+i))
			if _, err := c.Link(ctx, LinkInput{From: from, Type: "depends_on", To: to, Why: why}); err != nil {
				t.Fatalf("link: %v", err)
			}
		}
	}

	res, err := c.Recall(ctx, strings.Join(names, " "), "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if !res.BytesTruncated {
		t.Fatalf("the fixture did not reach the budget (%d bytes)", bundleBytes(res))
	}

	shown := map[string]int{}
	for _, e := range res.Edges {
		shown[e.Edge.FromID]++
		if e.Edge.ToID != e.Edge.FromID {
			shown[e.Edge.ToID]++
		}
	}
	admittedWithEdges := 0
	for _, n := range res.Nodes {
		if n.EdgesShown != shown[n.ID] {
			t.Errorf("%s claims %d relationships shown; %d are in the bundle",
				n.CanonicalName, n.EdgesShown, shown[n.ID])
		}
		if n.EdgesShown > 0 {
			admittedWithEdges++
		}
	}
	// Every admitted entity here has eight relationships, so after a cut that
	// kept any of them, none may have been left looking empty.
	if admittedWithEdges != len(res.Nodes) {
		t.Errorf("%d of %d admitted entities came back with no relationships, though all of them have some",
			len(res.Nodes)-admittedWithEdges, len(res.Nodes))
	}
	if !res.EdgesTruncated {
		t.Error("relationships were left out and the bundle does not say so")
	}
}
