// consolidate_conflicts.go gathers the two kinds of contradiction the review
// reports: a one-target relationship with two targets, and an asserted one.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/store"
)

// findConflicts collects both kinds and puts the asserted ones first. An
// asserted conflict is somebody's statement; a one-target conflict is inferred
// from the vocabulary, so it yields to the statement when a reviewer is
// deciding what to open.
//
// Relationship types that hold many targets are not paired at all: two targets
// there are two facts, and pairing them was what buried the real conflicts.
func (c *Core) findConflicts(ctx context.Context) ([]store.ConflictRow, error) {
	assertedSpellings, assertedCanonical := AssertedConflictSpellings()
	asserted, err := store.FindAssertedConflicts(ctx, c.pool, assertedSpellings, assertedCanonical)
	if err != nil {
		return nil, fmt.Errorf("find asserted conflicts: %w", err)
	}
	oneTargetSpellings, oneTargetCanonical := SingleValuedSpellings()
	oneTarget, err := store.FindConflicts(ctx, c.pool, oneTargetSpellings, oneTargetCanonical)
	if err != nil {
		return nil, fmt.Errorf("find conflicts: %w", err)
	}
	return append(asserted, oneTarget...), nil
}
