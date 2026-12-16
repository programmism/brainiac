// Tests for what the split section asks and what an answer does to it.

package core

import (
	"context"
	"testing"
)

func hasSplit(ctx context.Context, t *testing.T, c *Core, name string) bool {
	t.Helper()
	rep, err := c.Consolidate(ctx, false)
	if err != nil {
		t.Fatalf("consolidate: %v", err)
	}
	for _, s := range rep.Splits {
		if s.Node.CanonicalName == name {
			return true
		}
	}
	return false
}

// A type declared to hold many targets is a hub doing its job, not a node that
// conflates two entities. Repeating it must not raise the question at all.
func TestSplitsSkipManyTargetTypes(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Gateway", "depends_on", "Billing")
	mustLink(ctx, t, c, "Gateway", "depends_on", "Catalogue")
	mustLink(ctx, t, c, "Gateway", "requires", "Search") // an alias of the same type

	if hasSplit(ctx, t, c, "Gateway") {
		t.Error("a declared many-target type must not make a split candidate")
	}
}

// An undeclared type still raises it: nothing has been said about whether a
// second target is a second fact, so the reviewer is the one who knows.
func TestSplitsStillAskAboutUndeclaredTypes(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Warehouse", "ships_via", "Truck")
	mustLink(ctx, t, c, "Warehouse", "ships_via", "Rail")

	if !hasSplit(ctx, t, c, "Warehouse") {
		t.Error("an undeclared repeated type should still be offered for review")
	}
}

// The answer holds. A hub gains edges of the type it was answered for every
// day, and an answer undone by the next one is not an answer.
func TestDismissedSplitSurvivesAnotherEdgeOfTheSameType(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Warehouse", "ships_via", "Truck")
	mustLink(ctx, t, c, "Warehouse", "ships_via", "Rail")
	node, err := c.Remember(ctx, RememberInput{CanonicalName: "Warehouse"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}

	if err := c.DismissSplit(ctx, node.Node.ID, "one depot, several carriers", "tester"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}
	if hasSplit(ctx, t, c, "Warehouse") {
		t.Fatal("a dismissed node must leave the section")
	}

	mustLink(ctx, t, c, "Warehouse", "ships_via", "Barge")
	if hasSplit(ctx, t, c, "Warehouse") {
		t.Error("another target on an answered type must not re-open the question")
	}
}

// What does re-open it: a type the answer never covered. The reviewer said the
// carriers are one depot's; they said nothing about two owners.
func TestANewRepeatedTypeReopensADismissedSplit(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Warehouse", "ships_via", "Truck")
	mustLink(ctx, t, c, "Warehouse", "ships_via", "Rail")
	node, err := c.Remember(ctx, RememberInput{CanonicalName: "Warehouse"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if err := c.DismissSplit(ctx, node.Node.ID, "one depot, several carriers", "tester"); err != nil {
		t.Fatalf("dismiss: %v", err)
	}

	mustLink(ctx, t, c, "Warehouse", "staffed_by", "Night Shift")
	mustLink(ctx, t, c, "Warehouse", "staffed_by", "Day Shift")
	if !hasSplit(ctx, t, c, "Warehouse") {
		t.Error("a type the answer did not cover should bring the node back")
	}
}

// Nothing is recorded without a reason, and nothing is recorded about a node
// the report is not asking about.
func TestDismissSplitNeedsAWhyAndACandidate(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	mustLink(ctx, t, c, "Warehouse", "ships_via", "Truck")
	mustLink(ctx, t, c, "Warehouse", "ships_via", "Rail")
	node, err := c.Remember(ctx, RememberInput{CanonicalName: "Warehouse"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if err := c.DismissSplit(ctx, node.Node.ID, "", "tester"); err == nil {
		t.Error("a dismissal without a why should be refused")
	}

	quiet, err := c.Remember(ctx, RememberInput{CanonicalName: "Broom Cupboard"})
	if err != nil {
		t.Fatalf("remember: %v", err)
	}
	if err := c.DismissSplit(ctx, quiet.Node.ID, "nothing to answer", "tester"); err == nil {
		t.Error("a node that repeats no type is not a candidate and cannot be dismissed")
	}
}
