// GET /api/nodes: the browse endpoint's filters, paging and error shape (#489).

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/programmism/brainiac/internal/core"
	"github.com/programmism/brainiac/internal/plugins/density"
	"github.com/programmism/brainiac/internal/store"
)

type nodesPage struct {
	Nodes []struct {
		CanonicalName  string            `json:"canonical_name"`
		Discriminators map[string]string `json:"discriminators"`
		EdgeCount      int               `json:"edge_count"`
	} `json:"nodes"`
	NextCursor string `json:"next_cursor"`
}

func TestAPIListNodes(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping REST API test")
	}
	ctx := context.Background()
	pool, err := store.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE edges, nodes, chunks, namespace_usage CASCADE"); err != nil {
		t.Fatalf("truncate: %v", err)
	}

	c := core.New(pool, fakeEmbedder{}, density.New())
	for _, n := range []struct{ name, typ, project string }{
		{"Shared Ledger", "datastore", ""},
		{"Alpha Worker", "service", "alpha"},
		{"Beta Worker", "service", "beta"},
	} {
		disc := map[string]string{}
		if n.project != "" {
			disc["project"] = n.project
		}
		if _, err := c.Remember(ctx, core.RememberInput{
			CanonicalName: n.name, Type: n.typ, Discriminators: disc,
		}); err != nil {
			t.Fatalf("seed %q: %v", n.name, err)
		}
	}
	if _, err := c.Link(ctx, core.LinkInput{
		From: "Beta Worker", Type: "writes_to", To: "Shared Ledger",
		Why: "beta writes its results to the shared ledger", Author: "test",
		Discriminators: map[string]string{"project": "beta"},
	}); err != nil {
		t.Fatalf("seed edge: %v", err)
	}

	srv := httptest.NewServer(New(pool, nil, c, Options{}))
	defer srv.Close()

	var all nodesPage
	if code := getJSON(t, srv.URL+"/api/nodes", &all); code != http.StatusOK {
		t.Fatalf("/api/nodes = %d", code)
	}
	if len(all.Nodes) != 3 {
		t.Fatalf("expected the three seeded entities, got %+v", all.Nodes)
	}
	if all.Nodes[0].CanonicalName != "Beta Worker" || all.Nodes[0].EdgeCount != 1 {
		t.Errorf("newest first with its edge count expected, got %+v", all.Nodes[0])
	}

	var scoped nodesPage
	if code := getJSON(t, srv.URL+"/api/nodes?project=alpha", &scoped); code != http.StatusOK {
		t.Fatalf("scoped /api/nodes = %d", code)
	}
	for _, n := range scoped.Nodes {
		if p := n.Discriminators["project"]; p != "" && p != "alpha" {
			t.Errorf("a listing scoped to alpha returned %q (%s)", n.CanonicalName, p)
		}
	}

	var first nodesPage
	if code := getJSON(t, srv.URL+"/api/nodes?limit=1", &first); code != http.StatusOK {
		t.Fatalf("paged /api/nodes = %d", code)
	}
	if len(first.Nodes) != 1 || first.NextCursor == "" {
		t.Fatalf("a first page of one should carry a cursor: %+v", first)
	}

	if code := getJSON(t, srv.URL+"/api/nodes?cursor=nonsense", nil); code != http.StatusBadRequest {
		t.Errorf("a malformed cursor = %d, want 400", code)
	}
}
