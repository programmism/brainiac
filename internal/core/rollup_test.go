package core

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestRollupRoundTrip(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	r, err := c.Remember(ctx, RememberInput{CanonicalName: "Hub", Type: "service"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	const state = "Currently writes to Postgres; Kafka path retired 2026-06."
	node, err := c.Rollup(ctx, r.Node.ID, state)
	if err != nil || node.Rollup != state {
		t.Fatalf("rollup: node.Rollup=%q err=%v", node.Rollup, err)
	}
	// It round-trips through get_node.
	det, err := c.GetNode(ctx, r.Node.ID, "", "")
	if err != nil || det == nil || det.Node.Rollup != state {
		t.Fatalf("get_node rollup: %+v err=%v", det, err)
	}
}

func TestRollupPrincipalScoped(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)

	// Principal for A cannot roll up a B node.
	a := &Principal{Name: "a", Read: []string{"A"}, Write: "A"}
	if _, err := c.Rollup(ctxAs(a), ids["Gamma"], "x"); !errors.Is(err, ErrForbiddenNamespace) {
		t.Fatalf("rollup of foreign-namespace node must be forbidden, got %v", err)
	}
	// ...but can roll up its own.
	if _, err := c.Rollup(ctxAs(a), ids["Alpha"], "current state of Alpha"); err != nil {
		t.Fatalf("rollup of own node: %v", err)
	}
}

// A written rollup answers the report: the node leaves the rollup section and
// comes back only when an edge arrives that the rollup never saw (#481).
func TestRollupLeavesTheReportUntilANewEdgeArrives(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	hub := "Rollup hub"
	for i := 0; i < RollupMinEdges; i++ {
		if _, err := c.Link(ctx, LinkInput{From: hub, Type: "has_part", To: fmt.Sprintf("Part %d", i), Why: "fixture"}); err != nil {
			t.Fatalf("link %d: %v", i, err)
		}
	}
	id := rollupCandidateID(ctx, t, c, hub)

	if _, err := c.Rollup(ctx, id, "Five parts, nothing retired."); err != nil {
		t.Fatalf("rollup: %v", err)
	}
	if listed := rollupCandidateID(ctx, t, c, hub); listed != "" {
		t.Fatalf("a node with a written rollup is still listed as a candidate")
	}

	if _, err := c.Link(ctx, LinkInput{From: hub, Type: "has_part", To: "Part later", Why: "arrived after the rollup"}); err != nil {
		t.Fatalf("link after rollup: %v", err)
	}
	if listed := rollupCandidateID(ctx, t, c, hub); listed != id {
		t.Fatalf("an edge the rollup never saw must list the node again, got %q", listed)
	}
}

// rollupCandidateID returns the node id the report lists for name, or "".
func rollupCandidateID(ctx context.Context, t *testing.T, c *Core, name string) string {
	t.Helper()
	report, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	for _, r := range report.Rollups {
		if r.Name == name {
			return r.NodeID
		}
	}
	return ""
}
