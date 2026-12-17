// The edge lens itself: what a project-scoped walk keeps, what it drops, and
// where the drop happens (#484).

package core

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// A hub's newest edges all belonging to one project must not starve another
// project's single old edge: the narrowing happens in the query, before the
// per-node limit, not after it.
func TestAProjectsEdgeSurvivesABusierProject(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	for i := 0; i <= maxEdgesPerNode; i++ {
		name := fmt.Sprintf("Alpha Batch %02d", i)
		if _, err := c.Link(ctx, LinkInput{
			From: name, Type: "writes_to", To: "Quarterly Ledger",
			Why:            "alpha's nightly batch " + name + " posts to the shared ledger",
			Discriminators: map[string]string{"project": "alpha"}, Author: "test",
		}); err != nil {
			t.Fatalf("link %q: %v", name, err)
		}
	}

	res, err := c.Recall(ctx, "Quarterly Ledger", "beta")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	var sawBeta bool
	for _, e := range res.Edges {
		if strings.Contains(e.FromName, "Alpha") || strings.Contains(e.ToName, "Alpha") {
			t.Fatalf("beta's recall walked into alpha: %s -%s-> %s", e.FromName, e.Edge.Type, e.ToName)
		}
		sawBeta = sawBeta || strings.Contains(e.FromName, "Beta")
	}
	if !sawBeta {
		t.Error("alpha's traffic crowded beta's own edge out of beta's answer")
	}

	// And pinned where it is decided: one edge off the hub, with every newer
	// edge alpha's. A filter applied after the limit would return nothing.
	hub, err := c.GetNode(ctx, "", "Quarterly Ledger", "")
	if err != nil || hub == nil {
		t.Fatalf("load the hub: %+v, %v", hub, err)
	}
	edges, err := store.EdgesForNodeInLens(ctx, pool, hub.Node.ID, false, 1, store.NoWall(),
		store.Namespaces([]string{"", "beta"}))
	if err != nil {
		t.Fatalf("edges in lens: %v", err)
	}
	if len(edges) != 1 {
		t.Fatalf("the hub's one beta edge did not survive the limit: %d edge(s)", len(edges))
	}
}

// The lens is project + global, so neither a global neighbour of the hub nor a
// node of this project carrying another identity axis may be cut.
func TestTheLensKeepsGlobalAndFinerAxes(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	if _, err := c.Link(ctx, LinkInput{
		From: "Ledger Auditor", Type: "reads_from", To: "Quarterly Ledger",
		Why: "the shared auditor reads the ledger; it belongs to no single project", Author: "test",
	}); err != nil {
		t.Fatalf("link the global neighbour: %v", err)
	}
	if _, err := c.Link(ctx, LinkInput{
		From: "Beta Shipper", Type: "writes_to", To: "Quarterly Ledger",
		Why:            "beta's production shipper posts to the ledger too",
		Discriminators: map[string]string{"project": "beta", "env": "prod"}, Author: "test",
	}); err != nil {
		t.Fatalf("link the finer-axis node: %v", err)
	}

	res, err := c.Recall(ctx, "Quarterly Ledger", "beta")
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	var auditor, shipper bool
	for _, e := range res.Edges {
		auditor = auditor || strings.Contains(e.FromName, "Auditor")
		shipper = shipper || strings.Contains(e.FromName, "Shipper")
	}
	if !auditor {
		t.Error("the hub's global neighbour was cut from a project's answer")
	}
	if !shipper {
		t.Error("beta's own env=prod node was cut from beta's answer")
	}
}

// A direct edge between two projects is nobody's scoped business: it is hidden
// from both projects' recall and visible to the unscoped one. The write side
// cannot make such an edge — a project-scoped link resolves its endpoints in
// that project and then globally, never in another project — so one exists only
// where history put it, and a reader asking about one project should not be
// handed the other's node through it.
func TestADirectCrossProjectEdgeIsHiddenFromBoth(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedTwoProjectsAroundAHub(ctx, t, c)

	alpha, err := c.GetNode(ctx, "", "Alpha Reconciler", "alpha")
	if err != nil || alpha == nil {
		t.Fatalf("load alpha's node: %+v, %v", alpha, err)
	}
	beta, err := c.GetNode(ctx, "", "Beta Reconciler", "beta")
	if err != nil || beta == nil {
		t.Fatalf("load beta's node: %+v, %v", beta, err)
	}
	if err := store.InsertEdge(ctx, pool, &model.Edge{
		FromID: beta.Node.ID, ToID: alpha.Node.ID, Type: "depends_on",
		Why: "written before either side was scoped; the shape the write side can no longer make",
	}); err != nil {
		t.Fatalf("insert the cross-project edge: %v", err)
	}

	for _, p := range []struct{ project, query string }{
		{"alpha", "Alpha Reconciler"}, {"beta", "Beta Reconciler"},
	} {
		res, err := c.Recall(ctx, p.query, p.project)
		if err != nil {
			t.Fatalf("recall in %s: %v", p.project, err)
		}
		if len(res.Nodes) == 0 {
			t.Fatalf("%s's recall admitted no node, so it proves nothing", p.project)
		}
		for _, e := range res.Edges {
			if e.Edge.Type == "depends_on" {
				t.Errorf("%s's recall returned the cross-project edge: %s -> %s", p.project, e.FromName, e.ToName)
			}
		}
	}
	res, err := c.Recall(ctx, "Beta Reconciler", "")
	if err != nil {
		t.Fatalf("unscoped recall: %v", err)
	}
	var found bool
	for _, e := range res.Edges {
		found = found || e.Edge.Type == "depends_on"
	}
	if !found {
		t.Error("the unscoped view lost the cross-project edge too")
	}
}
