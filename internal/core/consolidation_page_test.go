// Regression tests for ranking before pagination and reaching the full queue.

package core

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func TestConsolidationRanksCandidates(t *testing.T) {
	old := time.Unix(100, 0)
	recent := time.Unix(200, 0)

	groups := rankMergeGroups(
		[][]model.Node{{{ID: "d"}, {ID: "e"}}, {{ID: "a"}, {ID: "b"}, {ID: "c"}}},
		[]store.SemanticMergeCandidate{
			{Nodes: [2]model.Node{{ID: "f"}, {ID: "g"}}, Distance: 0.1},
			{Nodes: [2]model.Node{{ID: "h"}, {ID: "i"}}, Distance: 0.05},
			{Nodes: [2]model.Node{{ID: "a"}, {ID: "b"}}, Distance: 0.01},
		},
	)
	var keepers []string
	for _, group := range groups {
		keepers = append(keepers, group[0].ID)
	}
	if !slices.Equal(keepers, []string{"a", "d", "h", "f"}) {
		t.Errorf("merge keepers in order: %v", keepers)
	}

	conflicts := []store.ConflictRow{
		{FromID: "b", Type: "routes_to", EdgeA: "a", EdgeB: "c"},
		{FromID: "a", Type: "routes_to", EdgeA: "y", EdgeB: "z"},
		{FromID: "b", Type: "routes_to", EdgeA: "a", EdgeB: "b"},
	}
	// The split candidate with more pairs of its own leads, whatever the
	// conflict report says — the two now count different things.
	splits := []store.SplitRow{{NodeID: "a", Pairs: 1}, {NodeID: "b", Pairs: 4}}
	rankConflictsAndSplits(conflicts, splits)
	if conflicts[0].FromID != "a" || conflicts[1].EdgeB != "b" || splits[0].NodeID != "b" {
		t.Errorf("conflicts in order: %v, splits in order: %v", conflicts, splits)
	}

	edges := []model.Edge{{ID: "a", CreatedAt: old, LastConfirmedAt: &recent}, {ID: "c", CreatedAt: old}, {ID: "b", CreatedAt: old}}
	rankStaleEdges(edges)
	if edges[0].ID != "b" || edges[1].ID != "c" || edges[2].ID != "a" {
		t.Errorf("edges in order: %v", edges)
	}

	orphans := []model.Node{{ID: "a", CreatedAt: recent}, {ID: "b", Summary: "fixture", CreatedAt: old}, {ID: "c", Rollup: "fixture", CreatedAt: recent}}
	rankOrphans(orphans)
	if orphans[0].ID != "c" || orphans[1].ID != "b" || orphans[2].ID != "a" {
		t.Errorf("orphans in order: %v", orphans)
	}

	rollups := []store.RollupCandidate{{NodeID: "c", EdgeCount: 6}, {NodeID: "a", EdgeCount: 5}, {NodeID: "b", EdgeCount: 6}}
	rankRollups(rollups)
	if rollups[0].NodeID != "b" || rollups[1].NodeID != "c" {
		t.Errorf("rollups in order: %v", rollups)
	}
}

func TestConsolidationPageBounds(t *testing.T) {
	counts := map[string]int{"orphans": 4, "rollups": 1}
	items := []string{"a", "b", "c", "d"}
	for _, tt := range []struct {
		offset, limit, next int
		want                []string
	}{
		{0, 3, 3, []string{"a", "b", "c"}},
		{3, 3, 0, []string{"d"}},
		{2, 2, 0, []string{"c", "d"}},
		{math.MaxInt, 3, 0, nil},
	} {
		page := &ConsolidationPage{Limit: tt.limit, Offset: tt.offset}
		page.setCounts(counts)
		if got := pageItems(page, items); !slices.Equal(got, tt.want) || page.NextOffset != tt.next || page.Counts["rollups"] != 1 {
			t.Errorf("page %+v gives %v, want %v with next %d", page, got, tt.want, tt.next)
		}
	}
}

func TestConsolidationPageReachesRollupsBeyondFifty(t *testing.T) {
	c, pool := newTestCore(t)
	defer pool.Close()
	ctx := context.Background()
	// Each fixture hub has five current relationships of distinct types.
	if _, err := pool.Exec(ctx, `
		WITH hubs AS (
			INSERT INTO nodes (canonical_name)
			SELECT 'Fixture hub ' || n FROM generate_series(1, 51) n RETURNING id
		), endpoint AS (
			INSERT INTO nodes (canonical_name) VALUES ('Fixture endpoint') RETURNING id
		)
		INSERT INTO edges (from_id, to_id, type)
		SELECT hubs.id, endpoint.id, 'fixture_relation_' || n
		FROM hubs CROSS JOIN endpoint CROSS JOIN generate_series(1, 5) n`); err != nil {
		t.Fatalf("seed rollups: %v", err)
	}
	first, err := c.ConsolidatePage(ctx, false, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Rollups) != 50 || first.Rollups[0].Name != "Fixture endpoint" || first.Counts["rollups"] != 52 || first.NextOffset != 50 {
		t.Fatalf("first page: %+v, %d rollups", first.ConsolidationPage, len(first.Rollups))
	}
	tail, err := c.ConsolidatePage(ctx, false, first.Limit, first.NextOffset)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail.Rollups) != 2 || tail.Counts["rollups"] != 52 || tail.NextOffset != 0 || first.Rollups[49].NodeID >= tail.Rollups[0].NodeID {
		t.Fatalf("last page: %+v, rollups %v", tail.ConsolidationPage, tail.Rollups)
	}
}
