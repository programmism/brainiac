package core

import (
	"context"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func mustMove(t *testing.T, c *Core, id string, to MoveTarget) *MoveResult {
	t.Helper()
	res, err := c.MoveNode(context.Background(), id, to)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	return res
}

func scopeOf(t *testing.T, c *Core, id string) string {
	t.Helper()
	n, err := store.GetNodeByID(context.Background(), c.pool, id)
	if err != nil || n == nil {
		t.Fatalf("load node %s: %v", id, err)
	}
	return model.ScopeKey(n.Discriminators)
}

// The incident #483 was filed for: an orphan sits alone in one project while
// its real neighbour lives in another. A link from the neighbour cannot see
// across and makes a stub instead; after the move it joins the entity itself.
func TestMoveReunitesAnOrphanWithItsNeighbour(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	orphan, err := c.Remember(ctx, RememberInput{CanonicalName: "Rate Cache",
		Type: "datastore", Summary: "caches rates", Discriminators: map[string]string{"project": "A"}})
	if err != nil {
		t.Fatalf("seed orphan: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Pricer",
		Type: "service", Summary: "prices offers", Discriminators: map[string]string{"project": "B"}}); err != nil {
		t.Fatalf("seed neighbour: %v", err)
	}

	mustMove(t, c, orphan.Node.ID, MoveTarget{Project: "B"})

	if _, err := c.Link(ctx, LinkInput{From: "Pricer", Type: "writes_to", To: "Rate Cache",
		Why:            "the edge that could not be written before the move",
		Discriminators: map[string]string{"project": "B"}}); err != nil {
		t.Fatalf("link after move: %v", err)
	}
	all, err := store.FindCurrentNodesByName(ctx, c.pool, "Rate Cache", nil, store.NoWall())
	if err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if len(all) != 1 || all[0].ID != orphan.Node.ID {
		t.Fatalf("the link must reach the moved entity, not make a stub: %+v", all)
	}
	edges, err := store.EdgesForNode(ctx, c.pool, orphan.Node.ID, false, 10, store.NoWall())
	if err != nil || len(edges) != 1 {
		t.Fatalf("moved entity should carry the new edge, got %d (%v)", len(edges), err)
	}
}

func TestMoveBetweenProjectsKeepsEdgesAndReportsCrossings(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)

	// Alpha lives in A with an edge to Beta (A) and one to Shared (global).
	before, err := store.EdgesForNode(context.Background(), c.pool, ids["Alpha"], false, 50, store.NoWall())
	if err != nil {
		t.Fatalf("edges before: %v", err)
	}
	res := mustMove(t, c, ids["Alpha"], MoveTarget{Project: "B"})
	if !res.Moved || res.From != "A" || res.To != "B" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := scopeOf(t, c, ids["Alpha"]); got != "project=B" {
		t.Fatalf("scope after move = %q", got)
	}
	after, err := store.EdgesForNode(context.Background(), c.pool, ids["Alpha"], false, 50, store.NoWall())
	if err != nil {
		t.Fatalf("edges after: %v", err)
	}
	if len(after) != len(before) || len(after) == 0 {
		t.Fatalf("edges must follow the entity: %d before, %d after", len(before), len(after))
	}
	// Of Alpha's two neighbours only Beta (project A) is now in a different
	// named project; the edge to Shared (global) is reachable from anywhere.
	if res.CrossingEdges != 1 {
		t.Fatalf("crossing edges = %d, want 1 (Beta in A; the global edge is not a crossing)", res.CrossingEdges)
	}
}

// Moving into the global pool crosses nothing: every project may reach a global
// entity, so its edges to project nodes are ordinary (#470/#472, #484).
func TestMoveToGlobalReportsNoCrossings(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)

	res := mustMove(t, c, ids["Alpha"], MoveTarget{Global: true})
	if res.CrossingEdges != 0 {
		t.Fatalf("crossing edges after a move to global = %d, want 0", res.CrossingEdges)
	}
}

func TestMoveToTheGlobalPool(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)

	res := mustMove(t, c, ids["Gamma"], MoveTarget{Global: true})
	if !res.Moved || res.From != "B" || res.To != "" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if got := scopeOf(t, c, ids["Gamma"]); got != "" {
		t.Fatalf("scope after move to global = %q, want empty", got)
	}
}

// Other identity axes say what the entity is, not where it is kept, so they
// survive a move in both directions.
func TestMoveKeepsOtherAxes(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	r, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Type: "config",
		Discriminators: map[string]string{"project": "A", "env": "prod"}})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	mustMove(t, c, r.Node.ID, MoveTarget{Global: true})
	if got := scopeOf(t, c, r.Node.ID); got != "env=prod" {
		t.Fatalf("scope after move to global = %q, want env=prod", got)
	}
	mustMove(t, c, r.Node.ID, MoveTarget{Project: "B"})
	if got := scopeOf(t, c, r.Node.ID); got != "env=prod;project=B" {
		t.Fatalf("scope after move to B = %q", got)
	}
}
