// Tests for what counts as a conflict: arity, spelling folds, and assertions.

package core

import (
	"context"
	"slices"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

// A relationship that holds many targets is not a contradiction when it has
// two: pairing those is what filled the queue with noise.
func TestConflictsNeedAnArity(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "OrderService", "writes_to", "Kafka")
	mustLink(ctx, t, c, "OrderService", "writes_to", "RabbitMQ")
	mustLink(ctx, t, c, "OrderService", "ships_via", "Truck")
	mustLink(ctx, t, c, "OrderService", "ships_via", "Rail")

	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if hasConflict(rep.Conflicts, "OrderService", "writes_to") {
		t.Errorf("a many-target type must not be paired: %+v", rep.Conflicts)
	}
	if hasConflict(rep.Conflicts, "OrderService", "ships_via") {
		t.Errorf("an undeclared type must not be paired: %+v", rep.Conflicts)
	}
}

// Spellings of one type pair with each other, because the fold happens where
// the query reads the vocabulary, not where the edge was written.
func TestConflictsFoldSpellings(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Reporting", "part_of", "Platform")
	mustLink(ctx, t, c, "Reporting", "belongs_to", "Finance")

	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if !hasConflict(rep.Conflicts, "Reporting", "part_of") {
		t.Fatalf("an alias spelling should pair with its canonical: %+v", rep.Conflicts)
	}
	// The stored string is untouched — the fold is a read, not a rewrite.
	from, err := store.GetNodeByCanonicalName(ctx, pool, "Reporting")
	if err != nil || from == nil {
		t.Fatalf("get node: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	var kinds []string
	for _, e := range edges {
		kinds = append(kinds, e.Type)
	}
	if !slices.Contains(kinds, "belongs_to") {
		t.Errorf("stored types = %v; the written spelling must survive", kinds)
	}
}

// An edge whose type states the disagreement is a conflict on its own, and
// leads the queue ahead of anything inferred from arity.
func TestAssertedConflictLeadsTheQueue(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "CapacityNote", "part_of", "PlanA")
	mustLink(ctx, t, c, "CapacityNote", "part_of", "PlanB")
	mustLink(ctx, t, c, "CapacityNote", "contradicts", "ThroughputNote")

	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if len(rep.Conflicts) == 0 {
		t.Fatal("expected conflicts")
	}
	first := rep.Conflicts[0]
	if first.Type != "contradicts" || first.Reason != store.ConflictAsserted {
		t.Errorf("asserted conflict should lead: %+v", rep.Conflicts)
	}
	if first.EdgeB != "" || first.ToB != "" {
		t.Errorf("an asserted conflict describes one edge: %+v", first)
	}
	if !hasConflict(rep.Conflicts, "CapacityNote", "part_of") {
		t.Errorf("the one-target conflict should still be reported: %+v", rep.Conflicts)
	}
}
