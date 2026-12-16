// cross_scope_queue.go turns the cross-scope duplicate report into pairs a
// reviewer can decide, and remembers the ones already decided.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/store"
)

// CrossScopeLimit bounds one page of the queue.
const CrossScopeLimit = 50

// CrossScopeCandidate is one undecided pair of same-named entities living in
// different project scopes. Each side carries its scope, because that is the
// whole question: which of these is the entity, and which is a copy.
type CrossScopeCandidate struct {
	AID    string `json:"a_id"`
	AName  string `json:"a_name"`
	AScope string `json:"a_scope"`
	BID    string `json:"b_id"`
	BName  string `json:"b_name"`
	BScope string `json:"b_scope"`
}

// CrossScopeQueue lists cross-scope duplicate pairs nobody has decided about.
//
// It reads the same detector the consolidation report prints, so the queue and
// the report never disagree, and it drops pairs already recorded in the pair
// review — a group that has been answered stops coming back.
//
// Whole-corpus and unwalled, like the detector: a principal sees one namespace,
// and the question this queue asks only exists across namespaces.
func (c *Core) CrossScopeQueue(ctx context.Context, limit int) ([]CrossScopeCandidate, error) {
	if PrincipalFrom(ctx) != nil {
		return nil, nil
	}
	if limit <= 0 {
		limit = CrossScopeLimit
	}
	groups, err := store.FindCrossScopeDuplicates(ctx, c.pool)
	if err != nil {
		return nil, err
	}
	pairs := crossScopePairs(groups)
	if len(pairs) == 0 {
		return nil, nil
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
	open := make([]CrossScopeCandidate, 0, limit)
	for _, p := range pairs {
		if len(open) >= limit {
			break
		}
		if !decided[p.AID+"|"+p.BID] {
			open = append(open, p)
		}
	}
	return open, nil
}

// crossScopePairs expands each reported group into its distinct pairs. A group
// is usually two nodes; three scopes holding the same name ask three questions,
// and a reviewer answers them one at a time.
func crossScopePairs(groups [][]store.CrossScopeNode) []CrossScopeCandidate {
	var out []CrossScopeCandidate
	for _, group := range groups {
		for i := range group {
			for j := i + 1; j < len(group); j++ {
				a, b := group[i], group[j]
				// Smaller id first, the order a decision is stored under.
				if a.ID > b.ID {
					a, b = b, a
				}
				out = append(out, CrossScopeCandidate{
					AID: a.ID, AName: a.Name, AScope: a.Scope,
					BID: b.ID, BName: b.Name, BScope: b.Scope,
				})
			}
		}
	}
	return out
}
