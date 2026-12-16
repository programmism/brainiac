// Consolidation tests for edge retirement, type normalization and the stale-by-source sweep.

package core

import (
	"context"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestRetireEdgeResolvesConflict(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Two current edges of a one-target relationship, different targets → a
	// conflict. Many-target types are not paired: see TestConflictsNeedAnArity.
	mustLink(ctx, t, c, "PaymentService", "part_of", "Checkout")
	mustLink(ctx, t, c, "PaymentService", "part_of", "Billing")

	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	var conf *Conflict
	for i := range rep.Conflicts {
		if rep.Conflicts[i].From == "PaymentService" && rep.Conflicts[i].Type == "part_of" {
			conf = &rep.Conflicts[i]
		}
	}
	if conf == nil {
		t.Fatalf("expected a part_of conflict: %+v", rep.Conflicts)
	}
	if conf.EdgeA == "" || conf.EdgeB == "" {
		t.Fatalf("conflict must carry both edge ids: %+v", conf)
	}

	// Retire the losing edge → conflict resolved (one current edge remains).
	if err := c.RetireEdge(ctx, conf.EdgeB); err != nil {
		t.Fatalf("retire: %v", err)
	}
	rep2, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("re-consolidate: %v", err)
	}
	if hasConflict(rep2.Conflicts, "PaymentService", "part_of") {
		t.Fatalf("conflict should be gone after retire: %+v", rep2.Conflicts)
	}

	// Replacement, not deletion: retired edge is historical but reachable via history.
	from, err := store.GetNodeByCanonicalName(ctx, pool, "PaymentService")
	if err != nil || from == nil {
		t.Fatalf("get node: %v", err)
	}
	currentEdges, err := store.EdgesForNode(ctx, pool, from.ID, false, 50, store.NoWall())
	if err != nil {
		t.Fatalf("current edges: %v", err)
	}
	for _, e := range currentEdges {
		if e.ID == conf.EdgeB {
			t.Fatalf("retired edge %s still current", conf.EdgeB)
		}
	}
	histEdges, err := store.EdgesForNode(ctx, pool, from.ID, true, 50, store.NoWall())
	if err != nil {
		t.Fatalf("edges incl history: %v", err)
	}
	var retired *model.Edge
	for i := range histEdges {
		if histEdges[i].ID == conf.EdgeB {
			retired = &histEdges[i]
		}
	}
	if retired == nil {
		t.Fatalf("retired edge not reachable via history")
	}
	if retired.Status != model.StatusHistorical {
		t.Fatalf("retired edge status = %s, want historical", retired.Status)
	}

	// A missing edge id is an error, not a silent no-op.
	if err := c.RetireEdge(ctx, "00000000-0000-0000-0000-000000000000"); err == nil {
		t.Error("retiring a missing edge should error")
	}
}

func TestTypeNormalizationEnablesConflictDetection(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Same relationship intent written two different ways (#156): without
	// normalization these would be distinct types and the contradiction would
	// slip past conflict detection.
	e1, err := c.Link(ctx, LinkInput{From: "Billing", Type: "part-of", To: "Platform", Why: "x"})
	if err != nil {
		t.Fatalf("link 1: %v", err)
	}
	if _, err := c.Link(ctx, LinkInput{From: "Billing", Type: "partOf", To: "Finance", Why: "x"}); err != nil {
		t.Fatalf("link 2: %v", err)
	}
	if e1.Type != "part_of" {
		t.Fatalf("edge type = %q, want normalized part_of", e1.Type)
	}

	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if !hasConflict(rep.Conflicts, "Billing", "part_of") {
		t.Fatalf("normalized types should surface the conflict: %+v", rep.Conflicts)
	}
}

func hasStaleEdge(es []model.Edge, id string) bool {
	for _, e := range es {
		if e.ID == id {
			return true
		}
	}
	return false
}

func TestConsolidateFlagsStaleBySource(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	const src = "src://design-doc"
	edge, err := c.Link(ctx, LinkInput{From: "OrderService", Type: "writes_to", To: "Kafka", Why: "durability", SourceURI: src})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	// Age the edge so a later source counts as "changed since we recorded it".
	if _, err := pool.Exec(ctx, `UPDATE edges SET created_at = now() - interval '1 hour' WHERE id=$1`, edge.ID); err != nil {
		t.Fatalf("age edge: %v", err)
	}

	// A chunk from the same source, modified after the edge was recorded.
	emb, _ := hashEmbedder{}.Embed(ctx, "orderservice now writes to rabbitmq")
	modAt := time.Now().Add(-time.Minute)
	ch := &model.Chunk{Text: "OrderService now writes to RabbitMQ", Embedding: emb, SourceURI: src, Tier: model.TierHot, ContentHash: "h1", SourceModifiedAt: &modAt}
	if err := store.InsertChunk(ctx, pool, ch); err != nil {
		t.Fatalf("insert chunk: %v", err)
	}

	// Consolidate auto-flags the edge as possibly stale (§8.3).
	report, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if !hasStaleEdge(report.Stale, edge.ID) {
		t.Fatalf("edge should be recency-flagged stale: %+v", report.Stale)
	}

	// Confirm it → a later consolidation must NOT re-flag (source unchanged since).
	if err := c.Confirm(ctx, edge.ID); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	report, err = c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("re-consolidate: %v", err)
	}
	if hasStaleEdge(report.Stale, edge.ID) {
		t.Fatalf("confirmed edge re-flagged though source unchanged: %+v", report.Stale)
	}

	// But if the source changes AGAIN (after the confirmation), it re-flags.
	if _, err := pool.Exec(ctx, `UPDATE chunks SET source_modified_at = now() + interval '1 minute' WHERE source_uri=$1`, src); err != nil {
		t.Fatalf("bump source: %v", err)
	}
	report, err = c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate after re-edit: %v", err)
	}
	if !hasStaleEdge(report.Stale, edge.ID) {
		t.Fatalf("edge should re-flag after source changed post-confirmation: %+v", report.Stale)
	}
}

func containsStr(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}
