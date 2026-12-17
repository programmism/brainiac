// consolidate_decided.go keeps answered questions out of the report.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// dropDecidedMerges removes the merge candidates somebody has already decided
// about.
//
// A decision in `reviewed_pairs` is the reviewer's answer to exactly this
// question, and the queue of near pairs honours it. The report did not, so a
// dismissed pair came back on every pass and the librarian's count never moved
// however much reviewing was done (#476).
//
// A group of more than two stays while any of its pairs is still open: the
// question "are these one entity" has not been answered until all of them have.
func (c *Core) dropDecidedMerges(ctx context.Context, exact [][]model.Node, semantic []store.SemanticMergeCandidate) ([][]model.Node, []store.SemanticMergeCandidate, error) {
	var aIDs, bIDs []string
	add := func(a, b string) {
		if a > b {
			a, b = b, a
		}
		aIDs, bIDs = append(aIDs, a), append(bIDs, b)
	}
	for _, group := range exact {
		for i := range group {
			for j := i + 1; j < len(group); j++ {
				add(group[i].ID, group[j].ID)
			}
		}
	}
	for _, pair := range semantic {
		add(pair.Nodes[0].ID, pair.Nodes[1].ID)
	}
	if len(aIDs) == 0 {
		return exact, semantic, nil
	}
	decided, err := store.ReviewedPairs(ctx, c.pool, aIDs, bIDs)
	if err != nil {
		return nil, nil, fmt.Errorf("reviewed pairs: %w", err)
	}
	if len(decided) == 0 {
		return exact, semantic, nil
	}

	openExact := make([][]model.Node, 0, len(exact))
	for _, group := range exact {
		ids := make([]string, len(group))
		for i, n := range group {
			ids[i] = n.ID
		}
		if anyPairOpen(ids, decided) {
			openExact = append(openExact, group)
		}
	}
	openSemantic := make([]store.SemanticMergeCandidate, 0, len(semantic))
	for _, pair := range semantic {
		if !decided[pairKey(pair.Nodes[0].ID, pair.Nodes[1].ID)] {
			openSemantic = append(openSemantic, pair)
		}
	}
	return openExact, openSemantic, nil
}

func anyPairOpen(ids []string, decided map[string]bool) bool {
	for i := range ids {
		for j := i + 1; j < len(ids); j++ {
			if !decided[pairKey(ids[i], ids[j])] {
				return true
			}
		}
	}
	return false
}

// pairKey names a pair the way a decision is stored: smaller id first.
func pairKey(a, b string) string {
	if a > b {
		a, b = b, a
	}
	return a + "|" + b
}

// dropDecidedCrossScope removes the cross-scope groups somebody has already
// decided about.
//
// The queue built from these groups honoured `reviewed_pairs` from the day it
// existed; the report printing the same groups did not, so the two surfaces
// disagreed about one corpus and a pair dismissed as "different things" met
// its reviewer again on every pass (#479).
//
// A group stays while any of its pairs is still open, exactly as a merge group
// does. Hiding a decided group hides no unrepaired duplicate: a cross-scope
// pair can only be decided merge — which merges them, and the group is gone on
// its own — or dismiss, which is the statement that there was nothing to
// repair.
func (c *Core) dropDecidedCrossScope(ctx context.Context, groups [][]store.CrossScopeNode) ([][]store.CrossScopeNode, error) {
	pairs := crossScopePairs(groups)
	if len(pairs) == 0 {
		return groups, nil
	}
	aIDs := make([]string, 0, len(pairs))
	bIDs := make([]string, 0, len(pairs))
	for _, p := range pairs {
		aIDs, bIDs = append(aIDs, p.AID), append(bIDs, p.BID)
	}
	decided, err := store.ReviewedPairs(ctx, c.pool, aIDs, bIDs)
	if err != nil {
		return nil, fmt.Errorf("reviewed pairs: %w", err)
	}
	if len(decided) == 0 {
		return groups, nil
	}
	open := make([][]store.CrossScopeNode, 0, len(groups))
	for _, group := range groups {
		ids := make([]string, len(group))
		for i, n := range group {
			ids[i] = n.ID
		}
		if anyPairOpen(ids, decided) {
			open = append(open, group)
		}
	}
	return open, nil
}
