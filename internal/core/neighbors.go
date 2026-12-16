// neighbors.go is the one place nearest neighbours are computed. Reading and
// curation both call it; neither may compute its own.

package core

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/programmism/brainiac/internal/store"
)

const (
	// NeighborK is how many neighbours a node gets by default. Five is the
	// breadth the association measurement was taken at; past that the tail is
	// mostly noise.
	NeighborK = 5
	// NeighborMaxDistance is the default ceiling, deliberately loose: it bounds
	// the work, and each consumer narrows it further for its own purpose. It is
	// a parameter everywhere, never a constant a caller cannot reach.
	NeighborMaxDistance = 0.35
)

// NeighborPair is an unordered pair of nodes and the distance between them,
// A < B so a pair appears once however it was found.
type NeighborPair struct {
	A        string  `json:"a"`
	B        string  `json:"b"`
	Distance float64 `json:"distance"`
}

// Neighbors returns the k nearest neighbours within maxDist for the given
// nodes, or for every current node when ids is empty. This is the single
// computation: a second one would drift from this, and a reader would be shown
// associations the reviewer never saw.
func (c *Core) Neighbors(ctx context.Context, ids []string, k int, maxDist float64) ([]store.Neighbor, error) {
	if k <= 0 {
		k = NeighborK
	}
	if maxDist <= 0 {
		maxDist = NeighborMaxDistance
	}
	_, wall := c.readScope(ctx, "")
	found, err := store.NearestNeighbors(ctx, c.pool, ids, k, maxDist, wall)
	if err != nil {
		return nil, fmt.Errorf("nearest neighbours: %w", err)
	}
	return found, nil
}

// NeighborPairs is the curation view of the same computation: each pair once,
// nearest first. A pair found from both ends keeps the one distance they share.
func (c *Core) NeighborPairs(ctx context.Context, k int, maxDist float64) ([]NeighborPair, error) {
	found, err := c.Neighbors(ctx, nil, k, maxDist)
	if err != nil {
		return nil, err
	}
	seen := make(map[[2]string]float64, len(found))
	for _, n := range found {
		a, b := n.NodeID, n.NeighborID
		if a > b {
			a, b = b, a
		}
		key := [2]string{a, b}
		if prev, ok := seen[key]; !ok || n.Distance < prev {
			seen[key] = n.Distance
		}
	}
	pairs := make([]NeighborPair, 0, len(seen))
	for key, dist := range seen {
		pairs = append(pairs, NeighborPair{A: key[0], B: key[1], Distance: dist})
	}
	slices.SortFunc(pairs, func(x, y NeighborPair) int {
		return cmp.Or(cmp.Compare(x.Distance, y.Distance), cmp.Compare(x.A, y.A), cmp.Compare(x.B, y.B))
	})
	return pairs, nil
}
