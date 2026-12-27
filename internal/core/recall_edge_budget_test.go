// How the edge budget is divided among the entities a recall admitted: nobody
// who has a relationship inside the lens comes back with none, and what did not
// fit is said out loud rather than dropped in silence.

package core

import (
	"context"
	"fmt"
	"testing"
)

// linkFanOut gives name the given number of relationships, each to its own leaf
// entity, so the entity's fan-out is exactly n.
func linkFanOut(ctx context.Context, t *testing.T, c *Core, name string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		leaf := fmt.Sprintf("%s Record %03d", name, i)
		if _, err := c.Link(ctx, LinkInput{
			From: name, Type: "writes_to", To: leaf,
			Why:    "the budget test needs a relationship with a reason, and this is one: " + name + " posts to " + leaf,
			Author: "test",
		}); err != nil {
			t.Fatalf("link %s -> %s: %v", name, leaf, err)
		}
	}
}

// The duller, commoner loss: no hub anywhere, just more admitted entities of
// ordinary fan-out than the budget holds. Under first-come-first-served the
// lowest-ranked of them came back with nothing attached, which a reader cannot
// tell from an entity that has no relationships at all.
func TestEveryAdmittedEntityKeepsAtLeastOneRelationship(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	names := []string{
		"Alfa Ledger", "Bravo Register", "Charlie Pipeline", "Delta Gateway",
		"Echo Warehouse", "Foxtrot Scheduler", "Golf Dispatcher", "Hotel Archive",
	}
	for _, n := range names {
		linkFanOut(ctx, t, c, n, 10) // 80 relationships against a budget of 40
	}

	query := "Alfa Ledger, Bravo Register, Charlie Pipeline, Delta Gateway, " +
		"Echo Warehouse, Foxtrot Scheduler, Golf Dispatcher and Hotel Archive"
	res, err := c.Recall(ctx, query, "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}

	if len(res.Nodes) != len(names) {
		t.Fatalf("expected all %d entities admitted, got %d", len(names), len(res.Nodes))
	}
	if len(res.Edges) != maxRecallEdges {
		t.Errorf("budget should be spent in full: got %d edges, want %d", len(res.Edges), maxRecallEdges)
	}
	if !res.EdgesTruncated {
		t.Error("the answer is trimmed and does not say so")
	}

	var starved []string
	for _, n := range res.Nodes {
		if n.EdgesShown == 0 {
			starved = append(starved, n.CanonicalName)
		}
		if n.EdgesShown+n.EdgesOmitted != 10 {
			t.Errorf("%s: shown %d + omitted %d should account for all 10 of its relationships",
				n.CanonicalName, n.EdgesShown, n.EdgesOmitted)
		}
	}
	if len(starved) > 0 {
		t.Errorf("admitted entities left with no relationships at all: %v", starved)
	}
}

// A hub still cannot take the whole budget, which is what #73 set out to do and
// stopped doing once the total cap fell below the per-entity fetch limit. The
// smaller entity's reserve is one relationship, not an equal share: rank still
// decides depth.
func TestAHubLeavesRoomForASmallerEntity(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Deliberately past the per-entity fetch limit, so what is omitted is only
	// what was looked at and the bundle has to say the count is a floor.
	linkFanOut(ctx, t, c, "Mainframe Ledger", maxEdgesPerNode+5)
	linkFanOut(ctx, t, c, "Side Register", 3)

	res, err := c.Recall(ctx, "Mainframe Ledger and Side Register", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}

	byName := map[string]RecallNode{}
	for _, n := range res.Nodes {
		byName[n.CanonicalName] = n
	}
	small, ok := byName["Side Register"]
	if !ok {
		t.Fatalf("the smaller entity was not admitted at all: %+v", res.Nodes)
	}
	if small.EdgesShown == 0 {
		t.Errorf("the hub crowded the smaller entity out entirely: omitted %d of its relationships", small.EdgesOmitted)
	}

	hub, ok := byName["Mainframe Ledger"]
	if !ok {
		t.Fatalf("the hub was not admitted: %+v", res.Nodes)
	}
	if hub.EdgesShown >= maxRecallEdges {
		t.Errorf("the hub took the whole budget: shown %d of %d", hub.EdgesShown, maxRecallEdges)
	}
	if !hub.EdgesOmittedIsFloor {
		t.Error("the hub's fan-out ran past the fetch limit, so its omitted count is a floor and must say so")
	}
	if len(res.Edges) != maxRecallEdges {
		t.Errorf("the budget should still be spent in full: %d of %d", len(res.Edges), maxRecallEdges)
	}
}

// Rank still buys depth: the top-ranked entity keeps its relationships rather
// than being levelled down to hand equal shares to the least relevant entity.
// This is what a plain round-robin would have cost.
func TestRankStillBuysDepth(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// A realistic spread rather than a hub: one busy entity and a tail.
	fanOut := map[string]int{
		"Alfa Ledger": 13, "Bravo Register": 11, "Charlie Pipeline": 10,
		"Delta Gateway": 9, "Echo Warehouse": 8, "Foxtrot Scheduler": 5,
		"Golf Dispatcher": 4, "Hotel Archive": 3,
	}
	for name, n := range fanOut {
		linkFanOut(ctx, t, c, name, n)
	}

	res, err := c.Recall(ctx, "Alfa Ledger, Bravo Register, Charlie Pipeline, Delta Gateway, "+
		"Echo Warehouse, Foxtrot Scheduler, Golf Dispatcher and Hotel Archive", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if len(res.Nodes) == 0 {
		t.Fatal("nothing admitted")
	}

	for _, n := range res.Nodes {
		if n.EdgesShown == 0 {
			t.Errorf("%s was admitted with no relationships at all", n.CanonicalName)
		}
	}
	top := res.Nodes[0]
	if want := fanOut[top.CanonicalName]; top.EdgesShown < want {
		t.Errorf("the top-ranked entity %s was levelled down: %d of its %d relationships shown",
			top.CanonicalName, top.EdgesShown, want)
	}
}
