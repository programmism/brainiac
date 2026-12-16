package core

import (
	"context"
	"testing"
)

// A pair somebody has decided about stops being reported as a merge candidate,
// so reviewing actually shortens the queue (#476).
func TestReportDropsDecidedMergeCandidates(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, err := c.Remember(ctx, RememberInput{CanonicalName: "Order Service", Type: "service", Summary: "takes orders"})
	if err != nil {
		t.Fatalf("remember a: %v", err)
	}
	b, err := c.Remember(ctx, RememberInput{CanonicalName: "order-service", Type: "service", Summary: "takes orders"})
	if err != nil {
		t.Fatalf("remember b: %v", err)
	}

	before, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	if len(before.MergeGroups) == 0 {
		t.Fatal("the two spellings were not proposed as a merge candidate")
	}

	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: a.Node.ID, BID: b.Node.ID, Outcome: PairOutcomeDismiss,
		Why: "two services whose names normalize the same; they are not one entity",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}

	after, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate after review: %v", err)
	}
	for _, group := range after.MergeGroups {
		for _, n := range group {
			if n.ID == a.Node.ID || n.ID == b.Node.ID {
				t.Fatalf("the decided pair is still a merge candidate: %q", n.CanonicalName)
			}
		}
	}
	// Counts lives on the paged report; an unpaged one has no page (#468), so
	// the sections themselves are what a reader counts.
	if len(after.MergeGroups) >= len(before.MergeGroups) {
		t.Errorf("merge groups did not fall: %d then %d", len(before.MergeGroups), len(after.MergeGroups))
	}
}

// A group of three is a question about every pair in it: deciding one pair is
// not an answer about the rest, so the group stays.
func TestReportKeepsAGroupWithAnOpenPair(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	names := []string{"Billing Service", "billing-service", "billing service"}
	ids := make([]string, 0, len(names))
	for _, name := range names {
		r, err := c.Remember(ctx, RememberInput{CanonicalName: name, Type: "service", Summary: "bills"})
		if err != nil {
			t.Fatalf("remember %q: %v", name, err)
		}
		ids = append(ids, r.Node.ID)
	}

	if err := c.ReviewPair(ctx, PairReviewInput{
		AID: ids[0], BID: ids[1], Outcome: PairOutcomeDismiss,
		Why: "these two are different services despite the spelling",
	}); err != nil {
		t.Fatalf("review: %v", err)
	}

	rep, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	var found bool
	for _, group := range rep.MergeGroups {
		for _, n := range group {
			if n.ID == ids[2] {
				found = true
			}
		}
	}
	if !found {
		t.Error("the group vanished while two of its pairs were still open")
	}
}
