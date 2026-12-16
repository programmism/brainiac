package core

import (
	"context"
	"fmt"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

func TestConsolidationOrphanAndAgingSweeps(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// A linked pair (not orphan) and a lone node (orphan — no edges).
	if _, err := c.Link(ctx, LinkInput{From: "OrderService", Type: "writes-to", To: "Kafka", Why: "durability"}); err != nil {
		t.Fatalf("seed link: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "LonelyEntity"}); err != nil {
		t.Fatalf("seed orphan: %v", err)
	}

	rep, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}

	// Orphan sweep: the lone node surfaces; the linked pair does not.
	orphanNames := map[string]bool{}
	for _, n := range rep.Orphans {
		orphanNames[n.CanonicalName] = true
	}
	if !orphanNames["LonelyEntity"] {
		t.Errorf("LonelyEntity should be an orphan: %v", orphanNames)
	}
	if orphanNames["OrderService"] || orphanNames["Kafka"] {
		t.Errorf("linked nodes must not be orphans: %v", orphanNames)
	}

	// Freshness sweep: a claim just made has not faded.
	if len(rep.Aging) != 0 {
		t.Errorf("a just-asserted edge must not be up for review: %d", len(rep.Aging))
	}

	// Age the claim itself. Freshness counts from when it was asserted or last
	// confirmed, not from when the row was written, so that is what moves.
	if _, err := pool.Exec(ctx, "UPDATE edges SET asserted_at = now() - interval '365 days', last_confirmed_at = NULL"); err != nil {
		t.Fatalf("age edge: %v", err)
	}
	rep2, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate 2: %v", err)
	}
	if len(rep2.Aging) != 1 {
		t.Fatalf("the faded edge should surface for review: %d", len(rep2.Aging))
	}
}

func TestConsolidationFlow(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Two normalized-duplicate nodes → one merge group.
	keep, err := c.Remember(ctx, RememberInput{CanonicalName: "OrderService"})
	if err != nil {
		t.Fatalf("remember keep: %v", err)
	}
	drop, err := c.Remember(ctx, RememberInput{CanonicalName: "Order Service"})
	if err != nil {
		t.Fatalf("remember drop: %v", err)
	}
	merges, err := c.ProposeMerges(ctx)
	if err != nil {
		t.Fatalf("propose merges: %v", err)
	}
	if len(merges) != 1 || len(merges[0]) != 2 {
		t.Fatalf("merge groups = %+v", merges)
	}

	// Conflict: a one-target relationship with two targets.
	mustLink(ctx, t, c, "OrderService", "part_of", "Kafka")
	mustLink(ctx, t, c, "OrderService", "part_of", "RabbitMQ")
	report, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if !hasConflict(report.Conflicts, "OrderService", "part_of") {
		t.Errorf("expected part_of conflict: %+v", report.Conflicts)
	}

	// Rollup: give the node ≥ RollupMinEdges edges.
	for i := 0; i < RollupMinEdges; i++ {
		mustLink(ctx, t, c, "OrderService", "depends_on", fmt.Sprintf("Svc%d", i))
	}
	report, _ = c.Consolidate(ctx, true)
	if !hasRollup(report.Rollups, "OrderService") {
		t.Errorf("expected OrderService rollup: %+v", report.Rollups)
	}

	// Stale flag lifecycle.
	edges, err := store.ListEdgesFrom(ctx, pool, keep.Node.ID)
	if err != nil || len(edges) == 0 {
		t.Fatalf("list edges: %v", err)
	}
	if err := c.FlagStale(ctx, edges[0].ID); err != nil {
		t.Fatalf("flag stale: %v", err)
	}
	report, _ = c.Consolidate(ctx, true)
	if len(report.Stale) != 1 {
		t.Fatalf("stale = %d, want 1", len(report.Stale))
	}
	if err := c.Confirm(ctx, edges[0].ID); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	report, _ = c.Consolidate(ctx, true)
	if len(report.Stale) != 0 {
		t.Fatalf("stale after confirm = %d, want 0", len(report.Stale))
	}

	// Apply merge: drop folds into keep.
	if err := c.ApplyMerge(ctx, keep.Node.ID, drop.Node.ID); err != nil {
		t.Fatalf("apply merge: %v", err)
	}
	if n, _ := store.GetNodeByCanonicalName(ctx, pool, "Order Service"); n != nil {
		t.Errorf("dropped node should be historical, got %+v", n)
	}
	merged, _ := store.GetNodeByID(ctx, pool, keep.Node.ID)
	if !containsStr(merged.Aliases, "Order Service") {
		t.Errorf("keep aliases should include 'Order Service': %+v", merged.Aliases)
	}
}

func mustLink(ctx context.Context, t *testing.T, c *Core, from, typ, to string) {
	t.Helper()
	if _, err := c.Link(ctx, LinkInput{From: from, Type: typ, To: to, Why: "x"}); err != nil {
		t.Fatalf("link %s-%s->%s: %v", from, typ, to, err)
	}
}

func hasConflict(cs []Conflict, from, typ string) bool {
	for _, c := range cs {
		if c.From == from && c.Type == typ {
			return true
		}
	}
	return false
}

func hasRollup(rs []store.RollupCandidate, name string) bool {
	for _, r := range rs {
		if r.Name == name {
			return true
		}
	}
	return false
}
