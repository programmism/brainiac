// Tests for the reserved-verb guard on link and for asserted_at.

package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/store"
)

func TestLinkRejectsReservedVerbs(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	for _, tc := range []struct{ typ, op string }{
		{"replaces", "supersede"},
		{"Supersedes", "supersede"},
		{"same-as", "merge"},
		{"retires", "retire_edge"},
	} {
		_, err := c.Link(ctx, LinkInput{From: "A", Type: tc.typ, To: "B", Why: "x"})
		var reserved ErrReservedRelation
		if !errors.As(err, &reserved) {
			t.Errorf("link %q: err = %v; want ErrReservedRelation", tc.typ, err)
			continue
		}
		if reserved.Op != tc.op {
			t.Errorf("link %q: advised %q; want %q", tc.typ, reserved.Op, tc.op)
		}
	}

	// Nothing was written, and the endpoints were not created either.
	node, err := store.GetNodeByCanonicalName(ctx, pool, "A")
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if node != nil {
		t.Error("a rejected link must not create its endpoints")
	}
}

// Capture writes the endpoint summaries before the edge, so the verb has to be
// refused before any of that happens.
func TestCaptureRejectsReservedVerbsBeforeWriting(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	_, err := c.Capture(ctx, CaptureInput{
		LinkInput:   LinkInput{From: "PlanB", Type: "replaces", To: "PlanA", Why: "x"},
		FromSummary: "the new plan", ToSummary: "the old plan",
	})
	var reserved ErrReservedRelation
	if !errors.As(err, &reserved) || reserved.Op != "supersede" {
		t.Fatalf("capture err = %v; want ErrReservedRelation advising supersede", err)
	}
	for _, name := range []string{"PlanA", "PlanB"} {
		node, err := store.GetNodeByCanonicalName(ctx, pool, name)
		if err != nil {
			t.Fatalf("get %s: %v", name, err)
		}
		if node != nil {
			t.Errorf("a refused capture left %s behind", name)
		}
	}
}

// Supersede writes its own edge and must keep working: the guard belongs to the
// link path, not to the operation it points callers at.
func TestSupersedeStillRecordsItsEdge(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	oldR, err := c.Remember(ctx, RememberInput{CanonicalName: "OldPlan", Summary: "the old plan"})
	if err != nil {
		t.Fatalf("remember old: %v", err)
	}
	newR, err := c.Remember(ctx, RememberInput{CanonicalName: "NewPlan", Summary: "the new plan"})
	if err != nil {
		t.Fatalf("remember new: %v", err)
	}
	if err := c.Supersede(ctx, oldR.Node.ID, newR.Node.ID, "the plan changed", "tester"); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	edges, err := store.ListEdgesFrom(ctx, pool, newR.Node.ID)
	if err != nil {
		t.Fatalf("list edges: %v", err)
	}
	if len(edges) != 1 || edges[0].Type != "supersedes" {
		t.Fatalf("supersede edge missing: %+v", edges)
	}
}

func TestAssertedAtDefaultsAndBackdates(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	before := time.Now().Add(-time.Minute)
	plain, err := c.Link(ctx, LinkInput{From: "Doc", Type: "part_of", To: "Handbook", Why: "x"})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if plain.AssertedAt.Before(before) {
		t.Errorf("asserted_at = %v; a plain link should assert now", plain.AssertedAt)
	}

	// A dated source backdates the claim; the write time does not move.
	dated := time.Date(2024, 3, 4, 10, 0, 0, 0, time.UTC)
	back, err := c.Link(ctx, LinkInput{From: "Note", Type: "depends_on", To: "Policy", Why: "x", AssertedAt: dated})
	if err != nil {
		t.Fatalf("backdated link: %v", err)
	}
	if !back.AssertedAt.Equal(dated) {
		t.Errorf("asserted_at = %v; want %v", back.AssertedAt, dated)
	}
	if back.CreatedAt.Before(before) {
		t.Errorf("created_at = %v; the row was written now", back.CreatedAt)
	}

	// A repeat is a confirmation, not a fresh claim: asserted_at holds.
	again, err := c.Link(ctx, LinkInput{From: "Note", Type: "depends_on", To: "Policy", Why: "restated"})
	if err != nil {
		t.Fatalf("repeat link: %v", err)
	}
	if again.ID != back.ID {
		t.Fatalf("repeat created a second edge")
	}
	if !again.AssertedAt.Equal(dated) {
		t.Errorf("a repeat moved asserted_at to %v; want %v", again.AssertedAt, dated)
	}
}
