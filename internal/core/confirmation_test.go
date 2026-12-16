// Tests for the confirmation writer: restating what memory already holds.

package core

import (
	"context"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/store"
)

func TestRestatingAnEntityConfirmsIt(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	first, err := c.Remember(ctx, RememberInput{CanonicalName: "Scheduler", Summary: "runs the nightly job"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if first.Node.Confirmations != 0 || first.Node.LastConfirmedAt != nil {
		t.Errorf("a first save is an assertion, not a confirmation: %+v", first.Node)
	}

	again, err := c.Remember(ctx, RememberInput{CanonicalName: "Scheduler", Summary: "runs the nightly job"})
	if err != nil {
		t.Fatalf("re-remember: %v", err)
	}
	if again.Created {
		t.Fatal("re-remembering must not create a second entity")
	}
	if again.Node.Confirmations != 1 {
		t.Errorf("confirmations = %d; want 1 — the restatement is the confirmation", again.Node.Confirmations)
	}
	if again.Node.LastConfirmedAt == nil {
		t.Error("last_confirmed_at must be written by the same path, or it stays empty forever")
	}

	third, err := c.Remember(ctx, RememberInput{CanonicalName: "Scheduler"})
	if err != nil {
		t.Fatalf("third remember: %v", err)
	}
	if third.Node.Confirmations != 2 {
		t.Errorf("confirmations = %d; want 2", third.Node.Confirmations)
	}
}

func TestRestatingARelationshipConfirmsIt(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	first, err := c.Link(ctx, LinkInput{From: "Scheduler", Type: "depends_on", To: "Queue", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if first.Confirmations != 0 {
		t.Errorf("a first link is an assertion: confirmations = %d", first.Confirmations)
	}
	if _, err := c.Link(ctx, LinkInput{From: "Scheduler", Type: "depends_on", To: "Queue", Why: "restated"}); err != nil {
		t.Fatalf("re-link: %v", err)
	}
	from, err := store.GetNodeByCanonicalName(ctx, pool, "Scheduler")
	if err != nil || from == nil {
		t.Fatalf("get node: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil || len(edges) != 1 {
		t.Fatalf("expected one edge: %v %+v", err, edges)
	}
	if edges[0].Confirmations != 1 {
		t.Errorf("edge confirmations = %d; want 1", edges[0].Confirmations)
	}
	if edges[0].LastConfirmedAt == nil {
		t.Error("a restated relationship must carry its confirmation time")
	}
	// The endpoints were not restated, only the relationship between them.
	if from.Confirmations != 0 {
		t.Errorf("link must not confirm its endpoints, got %d", from.Confirmations)
	}
}

// Replaying history is not restating it: an import carries the assertion time
// it is replaying, so it must not count as a fresh confirmation.
func TestReplayedAssertionIsNotAConfirmation(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	if _, err := c.Link(ctx, LinkInput{From: "A", Type: "depends_on", To: "B", Why: "x"}); err != nil {
		t.Fatalf("link: %v", err)
	}
	old := time.Now().Add(-90 * 24 * time.Hour)
	if _, err := c.Link(ctx, LinkInput{From: "A", Type: "depends_on", To: "B", Why: "x", AssertedAt: old}); err != nil {
		t.Fatalf("replay: %v", err)
	}
	from, err := store.GetNodeByCanonicalName(ctx, pool, "A")
	if err != nil || from == nil {
		t.Fatalf("get node: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil || len(edges) != 1 {
		t.Fatalf("expected one edge: %v %+v", err, edges)
	}
	if edges[0].Confirmations != 0 {
		t.Errorf("a replayed assertion must not count as a confirmation, got %d", edges[0].Confirmations)
	}
}

// Saying "still true" is the strongest restatement there is.
func TestConfirmingAnEdgeCountsIt(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	e, err := c.Link(ctx, LinkInput{From: "A", Type: "depends_on", To: "B", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if err := c.Confirm(ctx, e.ID); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	from, err := store.GetNodeByCanonicalName(ctx, pool, "A")
	if err != nil || from == nil {
		t.Fatalf("get node: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, from.ID)
	if err != nil || len(edges) != 1 {
		t.Fatalf("expected one edge: %v %+v", err, edges)
	}
	if edges[0].Confirmations != 1 {
		t.Errorf("kb confirm must count, got %d", edges[0].Confirmations)
	}
}
