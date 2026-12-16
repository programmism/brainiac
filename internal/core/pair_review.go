// pair_review.go is the curation consumer of the neighbour computation: the
// queue of near pairs, and the four things a reviewer can decide about one.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/store"
)

// NeighborReviewDistance is the ceiling for pairs put in front of a reviewer.
//
// It awaits wider validation: it was chosen on a small sample, and the author
// who proposed it disputed it in the same breath. Treat it as a starting point
// a deployment overrides, not as a measured boundary — which is why every entry
// point takes it as an argument.
const NeighborReviewDistance = 0.10

// NeighborReviewLimit bounds one page of the queue.
const NeighborReviewLimit = 50

// NeighborCandidate is a near pair that nobody has linked and nobody has
// decided about, offered for review with the distance that found it.
type NeighborCandidate struct {
	AID      string  `json:"a_id"`
	AName    string  `json:"a_name"`
	BID      string  `json:"b_id"`
	BName    string  `json:"b_name"`
	Distance float64 `json:"distance"`
}

// NeighborQueue returns near pairs worth a reviewer's time: inside maxDist,
// not already joined by a current edge, and not already decided. Nearest first.
//
// It reads the one neighbour computation (§8). A separate one here would drift
// from what readers are shown, which is the whole thing this layer avoids.
func (c *Core) NeighborQueue(ctx context.Context, limit int, maxDist float64) ([]NeighborCandidate, error) {
	if limit <= 0 {
		limit = NeighborReviewLimit
	}
	if maxDist <= 0 {
		maxDist = NeighborReviewDistance
	}
	pairs, err := c.NeighborPairs(ctx, NeighborK, maxDist)
	if err != nil {
		return nil, err
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	aIDs := make([]string, 0, len(pairs))
	bIDs := make([]string, 0, len(pairs))
	for _, p := range pairs {
		aIDs, bIDs = append(aIDs, p.A), append(bIDs, p.B)
	}
	decided, err := store.ReviewedPairs(ctx, c.pool, aIDs, bIDs)
	if err != nil {
		return nil, fmt.Errorf("reviewed pairs: %w", err)
	}
	linked, err := store.LinkedPairs(ctx, c.pool, aIDs, bIDs)
	if err != nil {
		return nil, fmt.Errorf("linked pairs: %w", err)
	}

	open := make([]NeighborCandidate, 0, limit)
	ids := make([]string, 0, 2*limit)
	for _, p := range pairs {
		if len(open) >= limit {
			break
		}
		key := p.A + "|" + p.B
		if decided[key] || linked[key] {
			continue
		}
		open = append(open, NeighborCandidate{AID: p.A, BID: p.B, Distance: p.Distance})
		ids = append(ids, p.A, p.B)
	}
	if len(open) == 0 {
		return nil, nil
	}
	names, err := store.NodeNamesByIDs(ctx, c.pool, ids)
	if err != nil {
		return nil, fmt.Errorf("resolve pair names: %w", err)
	}
	for i := range open {
		open[i].AName, open[i].BName = names[open[i].AID], names[open[i].BID]
	}
	return open, nil
}
