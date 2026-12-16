// consolidate_freshness.go scores how fresh a relationship's claim still is,
// in place of asking only how old it is.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/store"
)

// staleByFreshness lists the edges whose claims have decayed past the review
// threshold, least fresh first.
//
// Age alone could not say this. Every edge in a corpus crosses an age cutoff on
// the same schedule, whatever it claims and however often anybody restated it,
// so the whole backlog arrives in one undifferentiated queue and "stale" stops
// meaning anything. Freshness halves over a half-life that depends on the kind
// of claim, counts from the last confirmation rather than the row's birth, and
// stretches with each restatement.
func (c *Core) staleByFreshness(ctx context.Context) ([]store.EdgeFreshness, error) {
	spellings, days := RelationHalfLives()
	defaultDays := HalfLifeObservation.Hours() / 24
	stale, err := store.FindStaleByFreshness(ctx, c.pool, StaleFreshness, defaultDays, spellings, days)
	if err != nil {
		return nil, fmt.Errorf("score edge freshness: %w", err)
	}
	return stale, nil
}
