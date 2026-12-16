// Tests for the curation consumer: the queue of near pairs and the four
// decisions, including that nothing is written without a reason.

package core

import (
	"context"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

func twoNodes(ctx context.Context, t *testing.T, c *Core, a, b string) (string, string) {
	t.Helper()
	ra, err := c.Remember(ctx, RememberInput{CanonicalName: a, Summary: "a note about " + a})
	if err != nil {
		t.Fatalf("remember %s: %v", a, err)
	}
	rb, err := c.Remember(ctx, RememberInput{CanonicalName: b, Summary: "a note about " + b})
	if err != nil {
		t.Fatalf("remember %s: %v", b, err)
	}
	return ra.Node.ID, rb.Node.ID
}

func TestReviewPairNeedsAReason(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, b := twoNodes(ctx, t, c, "Alpha", "Beta")
	for _, outcome := range []string{PairOutcomeDismiss, PairOutcomeLink, PairOutcomeContradicts, PairOutcomeMerge} {
		err := c.ReviewPair(ctx, PairReviewInput{AID: a, BID: b, Outcome: outcome, KeepID: a, Type: "depends_on"})
		if err == nil || !strings.Contains(err.Error(), "why") {
			t.Errorf("%s without a why: err = %v; want a refusal naming why", outcome, err)
		}
	}
	// Nothing was recorded by any of those attempts.
	decided, err := store.ReviewedPairs(ctx, pool, []string{min2(a, b)}, []string{max2(a, b)})
	if err != nil {
		t.Fatalf("reviewed pairs: %v", err)
	}
	if len(decided) != 0 {
		t.Errorf("a refused review was recorded anyway: %v", decided)
	}
}

func TestReviewPairOutcomes(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	// link: writes the edge the reviewer named, with their confidence.
	a, b := twoNodes(ctx, t, c, "Scheduler", "Queue")
	sure := 0.9
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: a, BID: b, Outcome: PairOutcomeLink, Type: "depends_on",
		Why: "the scheduler reads the queue", Author: "curator", Confidence: &sure,
	}); err != nil {
		t.Fatalf("link outcome: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, a)
	if err != nil || len(edges) != 1 {
		t.Fatalf("edge not written: %v %+v", err, edges)
	}
	if edges[0].Confidence == nil || *edges[0].Confidence != sure {
		t.Errorf("confidence = %v; want %v — the review is the column's writer", edges[0].Confidence, sure)
	}

	// contradicts: the disagreement is recorded as the edge type.
	x, y := twoNodes(ctx, t, c, "CapacityNote", "ThroughputNote")
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: x, BID: y, Outcome: PairOutcomeContradicts, Why: "they state different limits",
	}); err != nil {
		t.Fatalf("contradicts outcome: %v", err)
	}
	xEdges, err := store.ListEdgesFrom(ctx, pool, x)
	if err != nil || len(xEdges) != 1 || xEdges[0].Type != "contradicts" {
		t.Fatalf("contradicts edge missing: %v %+v", err, xEdges)
	}
	if xEdges[0].Confidence != nil {
		t.Errorf("an unstated confidence must stay unstated, got %v", *xEdges[0].Confidence)
	}

	// dismiss: nothing is written to the graph, but the pair is decided.
	p, q := twoNodes(ctx, t, c, "ColourNote", "InvoiceNote")
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: p, BID: q, Outcome: PairOutcomeDismiss, Why: "similar wording, unrelated subjects",
	}); err != nil {
		t.Fatalf("dismiss outcome: %v", err)
	}
	pEdges, err := store.ListEdgesFrom(ctx, pool, p)
	if err != nil || len(pEdges) != 0 {
		t.Fatalf("dismiss must write no edge: %v %+v", err, pEdges)
	}
	decided, err := store.ReviewedPairs(ctx, pool, []string{min2(p, q)}, []string{max2(p, q)})
	if err != nil || len(decided) != 1 {
		t.Fatalf("dismissal not recorded: %v %v", err, decided)
	}
}

func TestReviewPairMerges(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	keep, drop := twoNodes(ctx, t, c, "Rate Limiter", "RateLimiter")
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: keep, BID: drop, Outcome: PairOutcomeMerge, KeepID: keep,
		Why: "the same component, written twice", Author: "curator",
	}); err != nil {
		t.Fatalf("merge outcome: %v", err)
	}
	gone, err := store.GetNodeByID(ctx, pool, drop)
	if err != nil {
		t.Fatalf("read the merged node: %v", err)
	}
	if gone != nil && gone.Status == "current" {
		t.Error("the node named as the duplicate should not still be current")
	}
	survivor, err := store.GetNodeByID(ctx, pool, keep)
	if err != nil || survivor == nil {
		t.Fatalf("the survivor must remain: %v", err)
	}
	// The decision is recorded even though one of its nodes is now historical.
	decided, err := store.ReviewedPairs(ctx, pool, []string{min2(keep, drop)}, []string{max2(keep, drop)})
	if err != nil || len(decided) != 1 {
		t.Fatalf("the merge decision was not recorded: %v %v", err, decided)
	}
	queue, err := c.NeighborQueue(ctx, 50, 2.0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	for _, p := range queue {
		if (p.AID == keep && p.BID == drop) || (p.AID == drop && p.BID == keep) {
			t.Errorf("a merged pair must not come back: %+v", p)
		}
	}
}

// A decided pair, and a pair a recorded edge already joins, are not questions.
func TestNeighborQueueSkipsDecidedAndLinked(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, b := twoNodes(ctx, t, c, "One", "Two")
	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: a, BID: b, Outcome: PairOutcomeDismiss, Why: "unrelated",
	}); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	queue, err := c.NeighborQueue(ctx, 50, 2.0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	for _, p := range queue {
		if (p.AID == a && p.BID == b) || (p.AID == b && p.BID == a) {
			t.Errorf("a decided pair came back: %+v", p)
		}
	}

	x, y := twoNodes(ctx, t, c, "Three", "Four")
	mustLink(ctx, t, c, "Three", "depends_on", "Four")
	queue, err = c.NeighborQueue(ctx, 50, 2.0)
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	for _, p := range queue {
		if (p.AID == x && p.BID == y) || (p.AID == y && p.BID == x) {
			t.Errorf("a linked pair is not a question: %+v", p)
		}
	}
}

func TestReviewPairRejectsBadInput(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, b := twoNodes(ctx, t, c, "Left", "Right")
	tooSure := 1.5
	cases := []struct {
		name string
		in   PairReviewInput
	}{
		{"unknown outcome", PairReviewInput{AID: a, BID: b, Outcome: "whatever", Why: "x"}},
		{"merge without a survivor", PairReviewInput{AID: a, BID: b, Outcome: PairOutcomeMerge, Why: "x"}},
		{"link without a type", PairReviewInput{AID: a, BID: b, Outcome: PairOutcomeLink, Why: "x"}},
		{"confidence out of range", PairReviewInput{AID: a, BID: b, Outcome: PairOutcomeLink, Type: "depends_on", Why: "x", Confidence: &tooSure}},
		{"the same node twice", PairReviewInput{AID: a, BID: a, Outcome: PairOutcomeDismiss, Why: "x"}},
	}
	for _, tc := range cases {
		if err := c.ReviewPair(ctx, tc.in); err == nil {
			t.Errorf("%s: expected a refusal", tc.name)
		}
	}
}

func min2(a, b string) string {
	if a < b {
		return a
	}
	return b
}

func max2(a, b string) string {
	if a < b {
		return b
	}
	return a
}
