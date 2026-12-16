// Consolidation tests for merge scoping, disambiguation and splitting a tangled node.

package core

import (
	"context"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

func TestProposeMergesRespectsScope(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// Same normalized name in two different projects → NOT a merge candidate.
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "OrderService", Discriminators: map[string]string{"project": "alpha"}}); err != nil {
		t.Fatalf("remember alpha: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Order Service", Discriminators: map[string]string{"project": "beta"}}); err != nil {
		t.Fatalf("remember beta: %v", err)
	}
	merges, err := c.ProposeMerges(ctx)
	if err != nil {
		t.Fatalf("propose merges: %v", err)
	}
	if len(merges) != 0 {
		t.Fatalf("cross-project same-name must not be proposed for merge: %+v", merges)
	}

	// Two normalized-duplicates within the SAME project → one merge group.
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "PayService", Discriminators: map[string]string{"project": "alpha"}}); err != nil {
		t.Fatalf("remember pay1: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Pay Service", Discriminators: map[string]string{"project": "alpha"}}); err != nil {
		t.Fatalf("remember pay2: %v", err)
	}
	merges, err = c.ProposeMerges(ctx)
	if err != nil {
		t.Fatalf("propose merges 2: %v", err)
	}
	if len(merges) != 1 || len(merges[0]) != 2 {
		t.Fatalf("same-project duplicates should form one group of 2: %+v", merges)
	}
	if merges[0][0].Discriminators["project"] != "alpha" {
		t.Fatalf("merge group should be within project alpha: %+v", merges[0][0].Discriminators)
	}
}

func TestDisambiguate(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// A node in project goroutly with an edge (a fact) attached.
	if _, err := c.Link(ctx, LinkInput{
		From: "Config", Type: "loaded_by", To: "Bootstrap", Why: "startup",
		Discriminators: map[string]string{"project": "goroutly"},
	}); err != nil {
		t.Fatalf("seed link: %v", err)
	}
	orig, err := store.GetNodeByCanonicalNameScoped(ctx, pool, "Config", "project=goroutly")
	if err != nil || orig == nil {
		t.Fatalf("seed node missing: %v", err)
	}

	// Realize it's the prod one → add env=prod. Node id and edges are preserved.
	got, err := c.Disambiguate(ctx, orig.ID, map[string]string{"env": "prod"})
	if err != nil {
		t.Fatalf("disambiguate: %v", err)
	}
	if got.ID != orig.ID {
		t.Fatalf("disambiguate should re-scope in place, id changed %s→%s", orig.ID, got.ID)
	}
	if got.Discriminators["project"] != "goroutly" || got.Discriminators["env"] != "prod" {
		t.Fatalf("merged discriminators wrong: %+v", got.Discriminators)
	}
	// Edge still attached to the (re-scoped) node.
	edges, err := store.ListEdgesFrom(ctx, pool, orig.ID)
	if err != nil || len(edges) != 1 {
		t.Fatalf("edge must survive re-scope: edges=%d err=%v", len(edges), err)
	}
	// It now lives at the new identity, not the old one.
	if n, _ := store.GetNodeByCanonicalNameScoped(ctx, pool, "Config", "project=goroutly"); n != nil {
		t.Fatalf("old scope should be empty after re-scope, got %s", n.ID)
	}
	if n, _ := store.GetNodeByCanonicalNameScoped(ctx, pool, "Config", "env=prod;project=goroutly"); n == nil || n.ID != orig.ID {
		t.Fatalf("node should be findable at new scope")
	}

	// A later save of the staging variant is a distinct entity.
	staging, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Discriminators: map[string]string{"project": "goroutly", "env": "staging"}})
	if err != nil {
		t.Fatalf("remember staging: %v", err)
	}
	if !staging.Created || staging.Node.ID == orig.ID {
		t.Fatalf("staging Config must be distinct: created=%v", staging.Created)
	}

	// Disambiguating into an occupied identity errors (points to merge).
	if _, err := c.Disambiguate(ctx, staging.Node.ID, map[string]string{"env": "prod"}); err == nil {
		t.Fatal("disambiguate into an occupied identity should error")
	}
}

func TestSplitTangledNode(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// A conflated Config: same relationship, two different targets (prod vs
	// staging). The type is undeclared on purpose — the detector leaves the
	// declared many-target types alone, where a second target is a second fact.
	disc := map[string]string{"project": "goroutly"}
	if _, err := c.Link(ctx, LinkInput{From: "Config", Type: "publishes_to", To: "Kafka", Why: "prod bus", Discriminators: disc}); err != nil {
		t.Fatalf("link kafka: %v", err)
	}
	if _, err := c.Link(ctx, LinkInput{From: "Config", Type: "publishes_to", To: "RabbitMQ", Why: "staging bus", Discriminators: disc}); err != nil {
		t.Fatalf("link rabbit: %v", err)
	}

	// The detector flags Config as a split candidate with its edges.
	rep, err := c.Consolidate(ctx, true)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	var cand *SplitCandidate
	for i := range rep.Splits {
		if rep.Splits[i].Node.CanonicalName == "Config" {
			cand = &rep.Splits[i]
		}
	}
	if cand == nil || len(cand.Edges) != 2 {
		t.Fatalf("expected Config split candidate with 2 edges, got %+v", rep.Splits)
	}

	// Route each edge by its target: Kafka→prod, RabbitMQ→staging.
	routes := map[string]string{}
	for _, e := range cand.Edges {
		switch e.ToName {
		case "Kafka":
			routes[e.Edge.ID] = "prod"
		case "RabbitMQ":
			routes[e.Edge.ID] = "staging"
		}
	}
	if len(routes) != 2 {
		t.Fatalf("could not route both edges: %+v", routes)
	}

	res, err := c.Split(ctx, cand.Node.ID, "env", routes)
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if !res.ParentRetired || len(res.Children) != 2 {
		t.Fatalf("split result: retired=%v children=%d", res.ParentRetired, len(res.Children))
	}

	// Each child is a distinct scoped Config carrying one edge.
	prod, err := store.GetNodeByCanonicalNameScoped(ctx, pool, "Config", "env=prod;project=goroutly")
	if err != nil || prod == nil {
		t.Fatalf("prod child missing: %v", err)
	}
	staging, err := store.GetNodeByCanonicalNameScoped(ctx, pool, "Config", "env=staging;project=goroutly")
	if err != nil || staging == nil {
		t.Fatalf("staging child missing: %v", err)
	}
	if pe, _ := store.ListEdgesFrom(ctx, pool, prod.ID); len(pe) != 1 || pe[0].ToID == "" {
		t.Fatalf("prod child should carry exactly one edge, got %d", len(pe))
	}
	if se, _ := store.ListEdgesFrom(ctx, pool, staging.ID); len(se) != 1 {
		t.Fatalf("staging child should carry exactly one edge, got %d", len(se))
	}
	// The conflated parent is gone (retired), leaving no current edges.
	if pe, _ := store.ListEdgesFrom(ctx, pool, cand.Node.ID); len(pe) != 0 {
		t.Fatalf("parent should have no current edges after split, got %d", len(pe))
	}
}
