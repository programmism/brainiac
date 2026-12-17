// What a project-scoped recall may return when its nodes touch a global hub
// that another project also touches (#484).

package core

import (
	"context"
	"strings"
	"testing"
)

// seedTwoProjectsAroundAHub builds the shape the question is about: one global
// entity, and one fact in each of two projects pointing at it.
func seedTwoProjectsAroundAHub(ctx context.Context, t *testing.T, c *Core) {
	t.Helper()
	if _, err := c.Remember(ctx, RememberInput{
		CanonicalName: "Quarterly Ledger", Type: "datastore",
		Summary: "the shared ledger both teams post to",
	}); err != nil {
		t.Fatalf("remember the hub: %v", err)
	}
	for _, p := range []struct{ project, node, why string }{
		{"alpha", "Alpha Reconciler", "alpha posts its own reconciliation batch to the shared ledger"},
		{"beta", "Beta Reconciler", "beta posts its own reconciliation batch to the shared ledger"},
	} {
		if _, err := c.Remember(ctx, RememberInput{
			CanonicalName: p.node, Type: "service", Discriminators: map[string]string{"project": p.project},
			Summary: "reconciles " + p.project + " and writes the result out",
		}); err != nil {
			t.Fatalf("remember %q: %v", p.node, err)
		}
		if _, err := c.Link(ctx, LinkInput{
			From: p.node, Type: "writes_to", To: "Quarterly Ledger",
			Why: p.why, Discriminators: map[string]string{"project": p.project}, Author: "test",
		}); err != nil {
			t.Fatalf("link %q: %v", p.node, err)
		}
	}
}

func TestRecallInOneProjectStaysOutOfAnother(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	res, err := c.Recall(ctx, "Quarterly Ledger", "beta")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	for _, n := range res.Nodes {
		if n.Discriminators["project"] == "alpha" {
			t.Errorf("beta's recall admitted alpha's node %q", n.CanonicalName)
		}
	}
	for _, e := range res.Edges {
		if strings.Contains(e.FromName, "Alpha") || strings.Contains(e.ToName, "Alpha") ||
			strings.Contains(e.Edge.Why, "alpha") {
			t.Errorf("beta's recall walked into alpha: %s -%s-> %s (%q)", e.FromName, e.Edge.Type, e.ToName, e.Edge.Why)
		}
	}
	var sawBeta bool
	for _, e := range res.Edges {
		if strings.Contains(e.FromName, "Beta") || strings.Contains(e.ToName, "Beta") {
			sawBeta = true
		}
	}
	if !sawBeta {
		t.Error("beta's own fact about the hub did not come back")
	}
}

// Unscoped recall is the librarian's view: it still sees both projects.
func TestUnscopedRecallStillSeesEveryProject(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	res, err := c.Recall(ctx, "Quarterly Ledger", "")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	var alpha, beta bool
	for _, e := range res.Edges {
		alpha = alpha || strings.Contains(e.FromName, "Alpha") || strings.Contains(e.ToName, "Alpha")
		beta = beta || strings.Contains(e.FromName, "Beta") || strings.Contains(e.ToName, "Beta")
	}
	if !alpha || !beta {
		t.Errorf("an unscoped recall should see both projects: alpha=%v beta=%v", alpha, beta)
	}
}

// The wall is unchanged by the lens: a principal narrowed to its own project
// still sees its own facts and nothing of another project's.
func TestAWalledCallerIsUnchanged(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	walled := WithPrincipal(ctx, &Principal{Read: []string{"beta"}, Write: "beta"})
	res, err := c.Recall(walled, "Beta Reconciler", "beta")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	var sawOwn bool
	for _, n := range res.Nodes {
		if n.Discriminators["project"] == "alpha" {
			t.Errorf("a walled beta caller saw alpha's node %q", n.CanonicalName)
		}
		sawOwn = sawOwn || n.CanonicalName == "Beta Reconciler"
	}
	if !sawOwn {
		t.Error("a walled beta caller lost its own node")
	}
	for _, e := range res.Edges {
		if strings.Contains(e.FromName, "Alpha") || strings.Contains(e.ToName, "Alpha") {
			t.Errorf("a walled beta caller saw an alpha edge: %s -> %s", e.FromName, e.ToName)
		}
	}
}
