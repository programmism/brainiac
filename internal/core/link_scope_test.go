package core

import (
	"context"
	"testing"
)

// A project fact must be able to point at a shared entity. The global node is
// picked up instead of a scoped copy being made beside it (#470).
func TestLinkReachesAGlobalEndpointFromAProject(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global, err := c.Remember(ctx, RememberInput{CanonicalName: "PostgreSQL", Type: "tool", Summary: "the database"})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}

	edge, err := c.Link(ctx, LinkInput{
		From: "Checkout", Type: "uses", To: "PostgreSQL",
		Why:            "the service stores orders there",
		Discriminators: map[string]string{"project": "shop"},
	})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if edge.ToID != global.Node.ID {
		t.Errorf("to-endpoint = %s, want the global node %s", edge.ToID, global.Node.ID)
	}

	var copies int
	if err := pool.QueryRow(ctx,
		`SELECT count(*) FROM nodes WHERE canonical_name = 'PostgreSQL' AND status = 'current'`).Scan(&copies); err != nil {
		t.Fatalf("count: %v", err)
	}
	if copies != 1 {
		t.Errorf("%d nodes named PostgreSQL, want the one global node", copies)
	}
}

// The project's own node wins: the fallback only runs when the scope has none.
func TestLinkPrefersTheProjectNodeOverTheGlobalOne(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	global, err := c.Remember(ctx, RememberInput{CanonicalName: "Gateway", Type: "service", Summary: "the shared gateway"})
	if err != nil {
		t.Fatalf("remember global: %v", err)
	}
	scoped, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Gateway", Type: "service", Summary: "the shop's own gateway",
		Discriminators: map[string]string{"project": "shop"},
	})
	if err != nil {
		t.Fatalf("remember scoped: %v", err)
	}

	edge, err := c.Link(ctx, LinkInput{
		From: "Checkout", Type: "uses", To: "Gateway",
		Why:            "the project means its own gateway",
		Discriminators: map[string]string{"project": "shop"},
	})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if edge.ToID != scoped.Node.ID {
		t.Errorf("to-endpoint = %s, want the project node %s (global is %s)", edge.ToID, scoped.Node.ID, global.Node.ID)
	}
}

// Nothing resolves the other way: a global link never reaches into a project.
func TestGlobalLinkDoesNotReachIntoAProject(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	scoped, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Ledger", Type: "service", Summary: "the shop's ledger",
		Discriminators: map[string]string{"project": "shop"},
	})
	if err != nil {
		t.Fatalf("remember scoped: %v", err)
	}

	edge, err := c.Link(ctx, LinkInput{
		From: "Finance", Type: "uses", To: "Ledger",
		Why: "a global claim must not borrow a project's entity",
	})
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if edge.ToID == scoped.Node.ID {
		t.Error("the global link resolved to the project's node")
	}
}

// With no node anywhere, the endpoint is still created in the caller's scope.
func TestLinkStillCreatesTheEndpointInScope(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()

	if _, err := c.Link(ctx, LinkInput{
		From: "Checkout", Type: "uses", To: "Warehouse",
		Why:            "neither end exists yet",
		Discriminators: map[string]string{"project": "shop"},
	}); err != nil {
		t.Fatalf("link: %v", err)
	}

	var scope string
	if err := pool.QueryRow(ctx,
		`SELECT scope_key FROM nodes WHERE canonical_name = 'Warehouse' AND status = 'current'`).Scan(&scope); err != nil {
		t.Fatalf("lookup: %v", err)
	}
	if scope != "project=shop" {
		t.Errorf("scope_key = %q, want the caller's scope", scope)
	}
}
