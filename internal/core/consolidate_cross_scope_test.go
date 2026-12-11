// Consolidation tests for report-only duplicate detection across projects.

package core

import (
	"context"
	"slices"
	"testing"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestConsolidateCrossScopeDuplicates(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	alpha := map[string]string{"project": "alpha"}
	beta := map[string]string{"project": "beta"}
	prodAlpha := map[string]string{"project": "alpha", "env": "prod"}
	prodBeta := map[string]string{"project": "beta", "env": "prod"}
	stageBeta := map[string]string{"project": "beta", "env": "staging"}

	seed := func(name string, disc map[string]string) store.CrossScopeNode {
		t.Helper()
		res, err := c.Remember(ctx, RememberInput{CanonicalName: name, Discriminators: disc})
		if err != nil {
			t.Fatalf("remember %q: %v", name, err)
		}
		if !res.Created {
			t.Fatalf("expected a distinct node for %q in %v", name, disc)
		}
		return store.CrossScopeNode{ID: res.Node.ID, Name: name, Scope: model.ScopeKey(disc)}
	}
	global := seed("Синий Шар", nil)
	local := seed("синий-шар", alpha)
	prodA := seed("Worker", prodAlpha)
	prodB := seed("Wor-ker", prodBeta)
	seed("Worker", stageBeta)
	seed("Worker", nil)
	seed("Зелёный куб", beta)
	seed("!!!", nil)
	seed("???", beta)
	seed("Same Scope", alpha)
	seed("SameScope", alpha)
	for _, status := range []model.Status{model.StatusHistorical, model.StatusProposed} {
		n := seed("СинийШар", beta)
		if err := store.UpdateNodeStatus(ctx, pool, n.ID, status); err != nil {
			t.Fatalf("set %s: %v", status, err)
		}
	}

	for _, refresh := range []bool{false, true} {
		report, err := c.Consolidate(ctx, refresh)
		if err != nil {
			t.Fatalf("consolidate (refresh=%v): %v", refresh, err)
		}
		want := map[string][]store.CrossScopeNode{global.ID: {global, local}, prodA.ID: {prodA, prodB}}
		if len(report.CrossScopeDuplicates) != len(want) {
			t.Fatalf("cross-scope groups = %+v", report.CrossScopeDuplicates)
		}
		for _, group := range report.CrossScopeDuplicates {
			if group.Reason != "cross-scope" || len(group.Nodes) == 0 || !slices.Equal(group.Nodes, want[group.Nodes[0].ID]) {
				t.Fatalf("unexpected cross-scope group %+v", group)
			}
			delete(want, group.Nodes[0].ID)
		}
		if len(report.MergeGroups) != 1 || len(report.MergeGroups[0]) != 2 || report.MergeGroups[0][0].Discriminators["project"] != "alpha" ||
			report.MergeGroups[0][1].Discriminators["project"] != "alpha" {
			t.Fatalf("expected only the same-scope merge group, got %+v", report.MergeGroups)
		}
	}
	for _, ref := range []store.CrossScopeNode{global, local, prodA, prodB} {
		n, err := store.GetNodeByCanonicalNameScoped(ctx, pool, ref.Name, ref.Scope)
		if err != nil || n == nil || n.ID != ref.ID || n.Status != model.StatusCurrent {
			t.Fatalf("node changed after consolidation: %+v, %v", n, err)
		}
	}

	walled := WithPrincipal(ctx, &Principal{Read: []string{"alpha"}, Write: "alpha"})
	report, err := c.Consolidate(walled, false)
	if err != nil || len(report.CrossScopeDuplicates) != 0 {
		t.Fatalf("walled report exposed cross-scope groups: %+v, %v", report, err)
	}
}
