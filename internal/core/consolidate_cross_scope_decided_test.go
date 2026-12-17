// Cross-scope groups a reviewer has answered must leave the report, the way
// merge candidates do (#479).

package core

import (
	"context"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

// seedScoped remembers a node and fails the test if it is not a new one.
func seedScoped(ctx context.Context, t *testing.T, c *Core, name string, disc map[string]string) string {
	t.Helper()
	res, err := c.Remember(ctx, RememberInput{CanonicalName: name, Type: "service", Discriminators: disc})
	if err != nil {
		t.Fatalf("remember %q in %v: %v", name, disc, err)
	}
	if !res.Created {
		t.Fatalf("expected a distinct node for %q in %v", name, disc)
	}
	return res.Node.ID
}

// reportHasNode says whether the cross-scope section still names the node.
func reportHasNode(ctx context.Context, t *testing.T, c *Core, refresh bool, id string) bool {
	t.Helper()
	rep, err := c.Consolidate(ctx, refresh)
	if err != nil {
		t.Fatalf("consolidate (refresh=%v): %v", refresh, err)
	}
	for _, group := range rep.CrossScopeDuplicates {
		for _, n := range group.Nodes {
			if n.ID == id {
				return true
			}
		}
	}
	return false
}

func TestReportDropsADecidedCrossScopeGroup(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global := seedScoped(ctx, t, c, "Scheduler", nil)
	local := seedScoped(ctx, t, c, "scheduler", map[string]string{"project": "alpha"})

	if !reportHasNode(ctx, t, c, false, global) {
		t.Fatal("the two scopes were not reported as a cross-scope group")
	}

	// Decided with the ids the other way round: a decision is about a pair,
	// not about an order.
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: local, BID: global, Outcome: PairOutcomeDismiss,
		Why: "alpha's scheduler is its own cron, not the shared one",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}

	for _, refresh := range []bool{false, true} {
		if reportHasNode(ctx, t, c, refresh, global) {
			t.Fatalf("the decided group came back (refresh=%v)", refresh)
		}
	}
}

func TestReportKeepsACrossScopeGroupWithAnOpenPair(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global := seedScoped(ctx, t, c, "Gateway", nil)
	alpha := seedScoped(ctx, t, c, "gateway", map[string]string{"project": "alpha"})
	beta := seedScoped(ctx, t, c, "Gate-way", map[string]string{"project": "beta"})

	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: global, BID: alpha, Outcome: PairOutcomeDismiss,
		Why: "alpha wrote its own gateway down; it is not the shared one",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}

	rep, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if len(rep.CrossScopeDuplicates) != 1 || len(rep.CrossScopeDuplicates[0].Nodes) != 3 {
		t.Fatalf("one open pair should keep the whole group: %+v", rep.CrossScopeDuplicates)
	}

	for _, other := range []string{alpha, beta} {
		if err := c.ReviewPair(ctx, PairReviewInput{
			AID: global, BID: other, Outcome: PairOutcomeDismiss,
			Why: "each project keeps its own gateway; nothing to fold together",
		}); err != nil {
			t.Fatalf("review: %v", err)
		}
	}
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: alpha, BID: beta, Outcome: PairOutcomeDismiss,
		Why: "two projects' own gateways, unrelated to each other",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}
	if reportHasNode(ctx, t, c, false, beta) {
		t.Error("every pair was decided and the group is still reported")
	}
}

// The queue and the report read one detector; after a decision they must still
// describe the same corpus.
func TestCrossScopeReportAndQueueAgree(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global := seedScoped(ctx, t, c, "Indexer", nil)
	alpha := seedScoped(ctx, t, c, "indexer", map[string]string{"project": "alpha"})
	open := seedScoped(ctx, t, c, "Collector", nil)
	seedScoped(ctx, t, c, "collector", map[string]string{"project": "beta"})

	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: global, BID: alpha, Outcome: PairOutcomeDismiss,
		Why: "alpha's indexer is a different process from the shared one",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}

	rep, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	groups := make([][]store.CrossScopeNode, 0, len(rep.CrossScopeDuplicates))
	for _, g := range rep.CrossScopeDuplicates {
		groups = append(groups, g.Nodes)
	}
	fromReport := crossScopePairs(groups)
	queue, err := c.CrossScopeQueue(ctx, 0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if len(fromReport) != len(queue) {
		t.Fatalf("report expands to %d pair(s), queue has %d", len(fromReport), len(queue))
	}
	for i := range queue {
		if queue[i] != fromReport[i] {
			t.Fatalf("queue pair %d = %+v, report pair = %+v", i, queue[i], fromReport[i])
		}
	}
	if len(queue) != 1 || (queue[0].AID != open && queue[0].BID != open) {
		t.Fatalf("expected only the undecided pair to remain: %+v", queue)
	}
}
