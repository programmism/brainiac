// What a move refuses, and what it records (#483).

package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/store"
)

func TestMoveRefusesWhenTheNameIsTaken(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Discriminators: map[string]string{"project": "A"}})
	if err != nil {
		t.Fatalf("seed a: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Config", Discriminators: map[string]string{"project": "B"}}); err != nil {
		t.Fatalf("seed b: %v", err)
	}
	_, err = c.MoveNode(ctx, a.Node.ID, MoveTarget{Project: "B"})
	if err == nil {
		t.Fatal("moving onto a taken name must refuse")
	}
	// The refusal must not send the reader to merge, which refuses project to
	// project itself (#474).
	if msg := err.Error(); strings.Contains(msg, "merge") {
		t.Fatalf("refusal must not point at merge: %q", msg)
	}
	if got := scopeOf(t, c, a.Node.ID); got != "project=A" {
		t.Fatalf("refused move must not change the scope, got %q", got)
	}
}

// Moving a node to global while another project keeps the same name is the one
// repair the cross-scope queue exists for, so it is allowed — and reported.
func TestMoveToGlobalReportsTheSameNameElsewhere(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	a, err := c.Remember(ctx, RememberInput{CanonicalName: "Payments", Discriminators: map[string]string{"project": "A"}})
	if err != nil {
		t.Fatalf("seed a: %v", err)
	}
	if _, err := c.Remember(ctx, RememberInput{CanonicalName: "Payments", Discriminators: map[string]string{"project": "B"}}); err != nil {
		t.Fatalf("seed b: %v", err)
	}
	res := mustMove(t, c, a.Node.ID, MoveTarget{Global: true})
	if len(res.SameNameElsewhere) != 1 || res.SameNameElsewhere[0] != "B" {
		t.Fatalf("same-name report = %+v, want [B]", res.SameNameElsewhere)
	}
}

func TestMoveNeedsAnExplicitTarget(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)
	ctx := context.Background()

	if _, err := c.MoveNode(ctx, ids["Alpha"], MoveTarget{}); err == nil {
		t.Fatal("a move with no target must refuse, not publish to global")
	}
	if _, err := c.MoveNode(ctx, ids["Alpha"], MoveTarget{Project: "B", Global: true}); err == nil {
		t.Fatal("a move to both a project and global must refuse")
	}
	if got := scopeOf(t, c, ids["Alpha"]); got != "project=A" {
		t.Fatalf("a refused move must not change the scope, got %q", got)
	}
}

func TestMoveToWhereItAlreadyIsIsANoOp(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)

	res := mustMove(t, c, ids["Alpha"], MoveTarget{Project: "A"})
	if res.Moved {
		t.Fatalf("moving an entity where it already is must report no move: %+v", res)
	}
}

// The namespace counters are maintained by a trigger on the generated project
// column, so a move must be visible to the quota accounting on both sides.
func TestMoveMovesTheNamespaceCount(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	ids := isoFixture(t, c, pool)

	beforeA, _, err := store.NamespaceUsage(ctx, c.pool, "A")
	if err != nil {
		t.Fatalf("usage A: %v", err)
	}
	beforeB, _, err := store.NamespaceUsage(ctx, c.pool, "B")
	if err != nil {
		t.Fatalf("usage B: %v", err)
	}
	mustMove(t, c, ids["Alpha"], MoveTarget{Project: "B"})
	afterA, _, _ := store.NamespaceUsage(ctx, c.pool, "A")
	afterB, _, _ := store.NamespaceUsage(ctx, c.pool, "B")
	if afterA != beforeA-1 || afterB != beforeB+1 {
		t.Fatalf("usage A %d->%d, B %d->%d", beforeA, afterA, beforeB, afterB)
	}
}

func TestMoveIsOperatorOnly(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ids := isoFixture(t, c, pool)
	a := &Principal{Name: "a", Read: []string{"A"}, Write: "A"}

	if _, err := c.MoveNode(ctxAs(a), ids["Alpha"], MoveTarget{Project: "B"}); !errors.Is(err, ErrForbiddenNamespace) {
		t.Fatalf("a principal moving its own node must be forbidden, got %v", err)
	}
	if _, err := c.MoveNode(ctxAs(a), ids["Gamma"], MoveTarget{Global: true}); !errors.Is(err, ErrForbiddenNamespace) {
		t.Fatalf("a principal moving a foreign node must be forbidden, got %v", err)
	}
}

func TestMoveIsAudited(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	ids := isoFixture(t, c, pool)

	mustMove(t, c, ids["Alpha"], MoveTarget{Global: true})
	entries, err := c.AuditLog(ctx, 5)
	if err != nil {
		t.Fatalf("audit log: %v", err)
	}
	if len(entries) == 0 || entries[0].Operation != "move_node" {
		t.Fatalf("newest audit entry = %+v, want move_node", entries)
	}
	if !strings.Contains(entries[0].Target, "Alpha") || !strings.Contains(entries[0].Target, "project \"A\"") ||
		!strings.Contains(entries[0].Target, "the global pool") {
		t.Fatalf("audit target must name the entity and both ends: %q", entries[0].Target)
	}
}

// A historical node keeps its own scope; moving one is allowed (it is still the
// entity's history) but must not collide with the current node of that name.
func TestMoveOfAHistoricalNodeDoesNotCollide(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	old, err := c.Remember(ctx, RememberInput{CanonicalName: "Ledger", Discriminators: map[string]string{"project": "A"}})
	if err != nil {
		t.Fatalf("seed old: %v", err)
	}
	cur, err := c.Remember(ctx, RememberInput{CanonicalName: "Ledger", Discriminators: map[string]string{"project": "B"}})
	if err != nil {
		t.Fatalf("seed current: %v", err)
	}
	if err := c.Supersede(ctx, old.Node.ID, cur.Node.ID, "replaced", "t"); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	// The historical node may now sit beside the current one: the unique index
	// covers current rows only.
	if _, err := c.MoveNode(ctx, old.Node.ID, MoveTarget{Project: "B"}); err != nil {
		t.Fatalf("moving a historical node into the current one's scope: %v", err)
	}
	if got := scopeOf(t, c, old.Node.ID); got != "project=B" {
		t.Fatalf("scope after move = %q", got)
	}
}
