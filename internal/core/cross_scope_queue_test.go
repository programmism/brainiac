package core

import (
	"context"
	"testing"
)

// The queue offers a cross-scope pair once, and stops offering it as soon as
// somebody has answered it (#474).
func TestCrossScopeQueueDropsDecidedPairs(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Type: "reference", Summary: "the shared config"})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}
	scoped, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Config", Type: "reference", Summary: "alpha's own config",
		Discriminators: map[string]string{"project": "alpha"},
	})
	if err != nil {
		t.Fatalf("remember scoped: %v", err)
	}

	pairs, err := c.CrossScopeQueue(ctx, 0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if len(pairs) != 1 {
		t.Fatalf("%d pair(s), want the one cross-scope pair", len(pairs))
	}
	if got := pairs[0].AScope + "/" + pairs[0].BScope; got != "/project=alpha" && got != "project=alpha/" {
		t.Errorf("scopes = %q, want one global and one project side", got)
	}

	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: global.Node.ID, BID: scoped.Node.ID, Outcome: PairOutcomeDismiss,
		Why: "alpha means something of its own by that name",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}
	after, err := c.CrossScopeQueue(ctx, 0)
	if err != nil {
		t.Fatalf("queue after review: %v", err)
	}
	if len(after) != 0 {
		t.Errorf("%d pair(s) after the decision, want none", len(after))
	}
}

// The queue is a whole-corpus question, so a walled caller is not shown it.
func TestCrossScopeQueueIsLayerOneOnly(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Type: "reference", Summary: "shared"}); err != nil {
		t.Fatalf("remember global: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Config", Type: "reference", Summary: "alpha's",
		Discriminators: map[string]string{"project": "alpha"},
	}); err != nil {
		t.Fatalf("remember scoped: %v", err)
	}

	walled := WithPrincipal(ctx, &Principal{Read: []string{"alpha"}, Write: "alpha"})
	pairs, err := c.CrossScopeQueue(walled, 0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if len(pairs) != 0 {
		t.Errorf("%d pair(s) for a walled caller, want none", len(pairs))
	}
}

// A project's entity may be folded into the shared one, which is the repair the
// queue exists for.
func TestMergeAcrossScopesNeedsAGlobalSide(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global, err := c.Remember(ctx, RememberInput{CanonicalName: "Kafka", Type: "tool", Summary: "the shared broker"})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}
	alpha, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Kafka", Type: "tool", Summary: "alpha's copy",
		Discriminators: map[string]string{"project": "alpha"},
	})
	if err != nil {
		t.Fatalf("remember alpha: %v", err)
	}
	beta, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Kafka", Type: "tool", Summary: "beta's copy",
		Discriminators: map[string]string{"project": "beta"},
	})
	if err != nil {
		t.Fatalf("remember beta: %v", err)
	}

	if err := c.ApplyMerge(ctx, alpha.Node.ID, beta.Node.ID); err == nil {
		t.Error("merging one project's entity into another's was allowed")
	}
	if err := c.ApplyMerge(ctx, global.Node.ID, alpha.Node.ID); err != nil {
		t.Errorf("folding a project copy into the global entity: %v", err)
	}
}

// The guard reads the project axis only: an extra axis on one side is not a
// project boundary, and folding two values of one axis back together is an
// ordinary correction.
func TestMergeAcrossScopesComparesTheProjectAxisOnly(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	globalProd, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Cache", Type: "datastore", Summary: "the shared prod cache",
		Discriminators: map[string]string{"env": "prod"},
	})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}
	alphaProd, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Cache", Type: "datastore", Summary: "alpha's copy",
		Discriminators: map[string]string{"env": "prod", "project": "alpha"},
	})
	if err != nil {
		t.Fatalf("remember scoped: %v", err)
	}
	if err := c.ApplyMerge(ctx, globalProd.Node.ID, alphaProd.Node.ID); err != nil {
		t.Errorf("folding a project copy into a global node that carries another axis: %v", err)
	}

	staging, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Queue", Type: "datastore", Summary: "staging",
		Discriminators: map[string]string{"env": "staging"},
	})
	if err != nil {
		t.Fatalf("remember staging: %v", err)
	}
	prod, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Queue", Type: "datastore", Summary: "prod",
		Discriminators: map[string]string{"env": "prod"},
	})
	if err != nil {
		t.Fatalf("remember prod: %v", err)
	}
	if err := c.ApplyMerge(ctx, prod.Node.ID, staging.Node.ID); err != nil {
		t.Errorf("folding two values of a non-project axis: %v", err)
	}
}

// A link outcome cannot be written for two nodes that share a name: Link
// resolves by name and both ends would be the same node (#474).
func TestReviewPairRefusesToLinkASharedName(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Type: "reference", Summary: "shared"})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}
	scoped, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Config", Type: "reference", Summary: "alpha's",
		Discriminators: map[string]string{"project": "alpha"},
	})
	if err != nil {
		t.Fatalf("remember scoped: %v", err)
	}

	err = c.ReviewPair(ctx, PairReviewInput{
		AID: scoped.Node.ID, BID: global.Node.ID, Outcome: PairOutcomeLink,
		Type: "depends_on", Why: "a relationship that cannot be written by name",
	})
	if err == nil {
		t.Fatal("linking two nodes that share a name was allowed")
	}
	var edges int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM edges`).Scan(&edges); err != nil {
		t.Fatalf("count: %v", err)
	}
	if edges != 0 {
		t.Errorf("%d edge(s) written by a refused review, want none", edges)
	}
}
