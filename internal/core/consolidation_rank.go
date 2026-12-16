// Ranking rules for each consolidation queue section.

package core

import (
	"cmp"
	"slices"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

func rankMergeGroups(exact [][]model.Node, semantic []store.SemanticMergeCandidate) [][]model.Node {
	slices.SortFunc(exact, func(a, b []model.Node) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), a[0].CreatedAt.Compare(b[0].CreatedAt), cmp.Compare(a[0].ID, b[0].ID))
	})
	slices.SortFunc(semantic, func(a, b store.SemanticMergeCandidate) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), cmp.Compare(a.Nodes[0].ID, b.Nodes[0].ID), cmp.Compare(a.Nodes[1].ID, b.Nodes[1].ID))
	})
	grouped := make(map[string]bool)
	for _, group := range exact {
		for _, node := range group {
			grouped[node.ID] = true
		}
	}
	for _, pair := range semantic {
		a, b := pair.Nodes[0], pair.Nodes[1]
		if grouped[a.ID] && grouped[b.ID] {
			continue
		}
		exact = append(exact, []model.Node{a, b})
	}
	return exact
}

func rankConflictsAndSplits(conflicts []store.ConflictRow, splits []store.SplitRow) {
	type relation struct{ from, kind string }
	byRelation := make(map[relation]int)
	for _, conflict := range conflicts {
		if conflict.Reason == store.ConflictAsserted {
			continue // one edge, not a pair, so it says nothing about fan-out
		}
		byRelation[relation{conflict.FromID, conflict.Type}]++
	}
	// Asserted conflicts come first — they are somebody's statement, not an
	// inference. Within each kind, an isolated pair is easier to adjudicate
	// than all pairs of a large fan-out.
	asserted := func(c store.ConflictRow) int {
		if c.Reason == store.ConflictAsserted {
			return 0
		}
		return 1
	}
	slices.SortFunc(conflicts, func(a, b store.ConflictRow) int {
		return cmp.Or(
			cmp.Compare(asserted(a), asserted(b)),
			cmp.Compare(byRelation[relation{a.FromID, a.Type}], byRelation[relation{b.FromID, b.Type}]),
			cmp.Compare(a.EdgeA, b.EdgeA), cmp.Compare(a.EdgeB, b.EdgeB),
		)
	})
	// For splits, a node implicated in more pairs is the more consequential
	// review. The count comes with the candidate: conflict detection reports a
	// much narrower set, so borrowing its tally would rank most splits as zero.
	slices.SortFunc(splits, func(a, b store.SplitRow) int {
		return cmp.Or(cmp.Compare(b.Pairs, a.Pairs), cmp.Compare(a.NodeID, b.NodeID))
	})
}

func rankStaleEdges(edges []model.Edge) {
	checkedAt := func(e model.Edge) time.Time {
		if e.LastConfirmedAt != nil {
			return *e.LastConfirmedAt
		}
		return e.CreatedAt
	}
	slices.SortFunc(edges, func(a, b model.Edge) int {
		return cmp.Or(checkedAt(a).Compare(checkedAt(b)), cmp.Compare(a.ID, b.ID))
	})
}

func rankOrphans(nodes []model.Node) {
	description := func(n model.Node) int {
		if n.Summary != "" || n.Rollup != "" {
			return 1
		}
		return 0
	}
	slices.SortFunc(nodes, func(a, b model.Node) int {
		return cmp.Or(cmp.Compare(description(b), description(a)), b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
}

func rankRollups(rollups []store.RollupCandidate) {
	slices.SortFunc(rollups, func(a, b store.RollupCandidate) int {
		return cmp.Or(cmp.Compare(b.EdgeCount, a.EdgeCount), cmp.Compare(a.NodeID, b.NodeID))
	})
}

// rankByFreshness puts the least fresh first. The query already orders by the
// score; sorting here keeps ranking in the core, where it belongs, and makes
// the tie-break explicit.
func rankByFreshness(edges []store.EdgeFreshness) {
	slices.SortFunc(edges, func(a, b store.EdgeFreshness) int {
		return cmp.Or(cmp.Compare(a.Freshness, b.Freshness), cmp.Compare(a.ID, b.ID))
	})
}
