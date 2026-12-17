// Listing the entities: order, filters, lens and paging (#489).

package core

import (
	"context"
	"fmt"
	"testing"
)

func seedCorpus(ctx context.Context, t *testing.T, c *Core) {
	t.Helper()
	for _, n := range []struct {
		name, typ, project string
		aliases            []string
	}{
		{"Quarterly Ledger", "datastore", "", []string{"the ledger"}},
		{"Alpha Reconciler", "service", "alpha", nil},
		{"Beta Reconciler", "service", "beta", nil},
		{"Beta Shipper", "service", "beta", []string{"shipper"}},
	} {
		disc := map[string]string{}
		if n.project != "" {
			disc["project"] = n.project
		}
		if _, err := c.Remember(ctx, RememberInput{
			CanonicalName: n.name, Type: n.typ, Aliases: n.aliases,
			Discriminators: disc, Summary: "seeded for the listing test",
		}); err != nil {
			t.Fatalf("remember %q: %v", n.name, err)
		}
	}
	if _, err := c.Link(ctx, LinkInput{
		From: "Beta Reconciler", Type: "writes_to", To: "Quarterly Ledger",
		Why:            "beta posts its reconciliation batch to the shared ledger",
		Discriminators: map[string]string{"project": "beta"}, Author: "test",
	}); err != nil {
		t.Fatalf("link: %v", err)
	}
}

func names(list *NodeList) []string {
	out := make([]string, 0, len(list.Nodes))
	for _, n := range list.Nodes {
		out = append(out, n.CanonicalName)
	}
	return out
}

func TestListNodesNewestFirstWithEdgeCounts(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedCorpus(ctx, t, c)

	list, err := c.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if got := names(list); len(got) != 4 || got[0] != "Beta Shipper" || got[3] != "Quarterly Ledger" {
		t.Fatalf("newest first expected, got %v", got)
	}
	for _, n := range list.Nodes {
		want := 0
		if n.CanonicalName == "Beta Reconciler" || n.CanonicalName == "Quarterly Ledger" {
			want = 1
		}
		if n.EdgeCount != want {
			t.Errorf("%s: edge count %d, want %d", n.CanonicalName, n.EdgeCount, want)
		}
	}
	if list.NextCursor != "" {
		t.Errorf("a short page should not offer a next cursor: %q", list.NextCursor)
	}
}

func TestListNodesFilters(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedCorpus(ctx, t, c)

	for _, tc := range []struct {
		what string
		in   ListNodesInput
		want []string
	}{
		{"project keeps its own and global", ListNodesInput{Project: "beta"},
			[]string{"Beta Shipper", "Beta Reconciler", "Quarterly Ledger"}},
		{"type", ListNodesInput{Type: "datastore"}, []string{"Quarterly Ledger"}},
		{"name, case ignored", ListNodesInput{Name: "reconciler"},
			[]string{"Beta Reconciler", "Alpha Reconciler"}},
		{"name matches an alias", ListNodesInput{Name: "the ledger"}, []string{"Quarterly Ledger"}},
		{"filters combine", ListNodesInput{Project: "beta", Name: "reconciler"}, []string{"Beta Reconciler"}},
	} {
		list, err := c.ListNodes(ctx, tc.in)
		if err != nil {
			t.Fatalf("%s: %v", tc.what, err)
		}
		if got := names(list); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.what, got, tc.want)
		}
	}
}

func TestListNodesPagesWithoutRepeatingOrLosingRows(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	for i := range 7 {
		if _, err := c.Remember(ctx, RememberInput{
			CanonicalName: fmt.Sprintf("Entity %02d", i), Type: "service",
		}); err != nil {
			t.Fatalf("remember: %v", err)
		}
	}

	seen := map[string]bool{}
	cursor := ""
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatal("paging did not end")
		}
		list, err := c.ListNodes(ctx, ListNodesInput{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatalf("page %d: %v", page, err)
		}
		for _, n := range list.Nodes {
			if seen[n.ID] {
				t.Fatalf("page %d repeated %q", page, n.CanonicalName)
			}
			seen[n.ID] = true
		}
		if list.NextCursor == "" {
			break
		}
		cursor = list.NextCursor
		// A write between pages must not shift the ones still to come.
		if _, err := c.Remember(ctx, RememberInput{
			CanonicalName: fmt.Sprintf("Written during page %d", page), Type: "service",
		}); err != nil {
			t.Fatalf("write between pages: %v", err)
		}
	}
	if len(seen) != 7 {
		t.Errorf("walked %d of the 7 entities that existed when the walk started", len(seen))
	}
}

func TestListNodesObeysTheWallAndTheLimitCap(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	seedCorpus(ctx, t, c)

	walled := WithPrincipal(ctx, &Principal{Read: []string{"beta"}, Write: "beta"})
	list, err := c.ListNodes(walled, ListNodesInput{})
	if err != nil {
		t.Fatalf("walled list: %v", err)
	}
	for _, n := range list.Nodes {
		if n.Discriminators["project"] != "beta" {
			t.Errorf("a walled beta caller saw %q (%v)", n.CanonicalName, n.Discriminators)
		}
	}

	big, err := c.ListNodes(ctx, ListNodesInput{Limit: MaxNodeListLimit + 500})
	if err != nil {
		t.Fatalf("list with an oversized limit: %v", err)
	}
	if len(big.Nodes) > MaxNodeListLimit {
		t.Errorf("the cap did not apply: %d rows", len(big.Nodes))
	}

	if _, err := c.ListNodes(ctx, ListNodesInput{Cursor: "not-a-cursor"}); err == nil {
		t.Error("a malformed cursor was accepted")
	}
}
