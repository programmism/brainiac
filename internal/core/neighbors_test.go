// Tests for the single nearest-neighbour computation both consumers read.

package core

import (
	"context"
	"testing"
)

func TestNeighborsRespectIDsAndDistance(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	for _, s := range []struct{ name, summary string }{
		{"Alpha", "a note about scheduling and queues"},
		{"Beta", "a note about scheduling and queues, restated"},
		{"Gamma", "an unrelated note about colour and typography"},
	} {
		if _, err := c.Remember(ctx, RememberInput{CanonicalName: s.name, Summary: s.summary}); err != nil {
			t.Fatalf("remember %s: %v", s.name, err)
		}
	}
	alpha, err := c.GetNode(ctx, "", "Alpha", "")
	if err != nil || alpha == nil {
		t.Fatalf("get Alpha: %v", err)
	}

	// Asking for one node returns only that node's neighbours.
	found, err := c.Neighbors(ctx, []string{alpha.Node.ID}, NeighborK, 1.0)
	if err != nil {
		t.Fatalf("neighbours: %v", err)
	}
	if len(found) == 0 {
		t.Fatal("expected Alpha to have neighbours")
	}
	for _, n := range found {
		if n.NodeID != alpha.Node.ID {
			t.Errorf("asked for one node, got a neighbour of %s", n.NodeID)
		}
		if n.NeighborID == alpha.Node.ID {
			t.Error("a node must not be its own neighbour")
		}
	}

	// The ceiling is a parameter and it is applied.
	tight, err := c.Neighbors(ctx, []string{alpha.Node.ID}, NeighborK, 0.0001)
	if err != nil {
		t.Fatalf("neighbours with a tight ceiling: %v", err)
	}
	if len(tight) != 0 {
		t.Errorf("a near-zero ceiling should admit nothing, got %d", len(tight))
	}
}

// Both consumers read one computation, so the pair view must be exactly the
// neighbour list folded — same members, each pair once, nearest first.
func TestNeighborPairsFoldTheSameComputation(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	for _, s := range []struct{ name, summary string }{
		{"One", "deployment runbook for the nightly job"},
		{"Two", "deployment runbook for the nightly job, second copy"},
		{"Three", "notes on invoice rounding"},
	} {
		if _, err := c.Remember(ctx, RememberInput{CanonicalName: s.name, Summary: s.summary}); err != nil {
			t.Fatalf("remember %s: %v", s.name, err)
		}
	}

	raw, err := c.Neighbors(ctx, nil, NeighborK, 1.0)
	if err != nil {
		t.Fatalf("neighbours: %v", err)
	}
	pairs, err := c.NeighborPairs(ctx, NeighborK, 1.0)
	if err != nil {
		t.Fatalf("pairs: %v", err)
	}

	folded := make(map[[2]string]bool)
	for _, n := range raw {
		a, b := n.NodeID, n.NeighborID
		if a > b {
			a, b = b, a
		}
		folded[[2]string{a, b}] = true
	}
	if len(pairs) != len(folded) {
		t.Errorf("pairs = %d, distinct unordered neighbours = %d", len(pairs), len(folded))
	}
	for _, p := range pairs {
		if p.A >= p.B {
			t.Errorf("pair is not ordered: %+v", p)
		}
		if !folded[[2]string{p.A, p.B}] {
			t.Errorf("pair %+v is not in the neighbour list", p)
		}
	}
	for i := 1; i < len(pairs); i++ {
		if pairs[i-1].Distance > pairs[i].Distance {
			t.Errorf("pairs are not nearest-first: %v", pairs)
			break
		}
	}
}
