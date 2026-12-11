// Regression tests for identifier gating and indexed recall.

package core

import (
	"context"
	"slices"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestIdentifierTokens(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"Compare (Fern-314), fern-314 and Q2-007.", []string{"fern-314", "q2-007"}},
		{"Статус Fern-314?", []string{"fern-314"}},
		{"when do fern spores germinate?", nil},
		{"do 314 records mention fern or a short-lived token?", nil},
		{"Fern-314ms _Fern-314 Fern-314_more", nil},
	} {
		if got := identifierTokens(tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("identifierTokens(%q) = %v, want %v", tc.query, got, tc.want)
		}
	}
}

func TestRecallIdentifierMatchesWholeTokensWithinLensAndWall(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	grove := map[string]string{"project": "grove"}
	nameHit := &model.Node{CanonicalName: "Bench calibration Fern-314", Discriminators: grove}
	aliasHit := &model.Node{CanonicalName: "Antenna ledger", Aliases: []string{"warehouse Pine-120 revision"}, Discriminators: grove}
	for _, n := range []*model.Node{
		nameHit, aliasHit,
		{CanonicalName: "Duplicate report Fern-314", Status: model.StatusHistorical, Discriminators: grove},
		{CanonicalName: "Global report Fern-314"},
		{CanonicalName: "Other project Fern-314", Discriminators: map[string]string{"project": "oasis"}},
		{CanonicalName: "Long number Fern-3140", Discriminators: grove},
		{CanonicalName: "Different prefix Alder-314", Discriminators: grove},
		{CanonicalName: "Separate labels", Aliases: []string{"warehouse FERN", "314 revision"}, Discriminators: grove},
	} {
		if err := store.InsertNode(ctx, pool, n); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.InsertEdge(ctx, pool, &model.Edge{FromID: nameHit.ID, ToID: aliasHit.ID, Type: "references"}); err != nil {
		t.Fatal(err)
	}

	const query = "Compare fern-314 with Pine-120"
	scoped, err := c.Recall(ctx, query, "grove")
	if err != nil {
		t.Fatal(err)
	}
	if scoped.identifierCandidates != 3 || !containsRecallNode(scoped.Nodes, "Global report Fern-314") {
		t.Fatalf("expected the project and global candidates, got %+v", scoped.Nodes)
	}
	walled := WithPrincipal(ctx, &Principal{Read: []string{"grove", "oasis"}})
	res, err := c.Recall(walled, query, "grove")
	if err != nil {
		t.Fatal(err)
	}
	if res.identifierTokens != 2 || res.identifierCandidates != 2 || len(res.Nodes) != 2 {
		t.Fatalf("identifier recall found %d tokens, %d candidates, %d returned nodes", res.identifierTokens, res.identifierCandidates, len(res.Nodes))
	}
	for _, n := range res.Nodes {
		if (n.ID != nameHit.ID && n.ID != aliasHit.ID) || n.Reason != "identifier" || n.Distance != nil {
			t.Errorf("unexpected result: %+v", n)
		}
	}
	if !containsEdge(res.Edges, nameHit.CanonicalName, aliasHit.CanonicalName, "references") {
		t.Errorf("identifier result did not seed edge traversal: %+v", res.Edges)
	}

	if err := store.UpdateNodeAliases(ctx, pool, *aliasHit, []string{"warehouse Pine-121 revision"}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query           string
		tokens, matches int
	}{
		{"when do fern spores germinate", 0, 0},
		{"find the fern listing near number 314", 0, 0},
		{"what happened to Alder-3140", 1, 0},
		{"where is Pine-120", 1, 0},
		{"where is Pine-121", 1, 1},
	} {
		res, err := c.Recall(walled, tc.query, "grove")
		if err != nil {
			t.Fatal(err)
		}
		if res.identifierTokens != tc.tokens || res.identifierCandidates != tc.matches || len(res.Nodes) != tc.matches {
			t.Errorf("%q: got %d tokens, %d candidates, %d returned nodes", tc.query, res.identifierTokens, res.identifierCandidates, len(res.Nodes))
		}
	}
}
