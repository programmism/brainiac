// recall_edges.go owns how a recall's edge budget is divided among the entities
// the bundle admitted: which relationships of which entity get shown when not
// all of them fit, and what the bundle says about the ones left out.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// edgeTally is what one admitted entity got out of the edge budget.
type edgeTally struct {
	shown   int
	omitted int
	// atLimit marks an entity whose fan-out reached the per-node fetch limit,
	// so omitted counts only what was fetched and is a floor, not a total.
	atLimit bool
}

// collectEdges shares the edge budget among the admitted entities: one
// relationship to each of them first, then the rest in rank order.
//
// It replaces first-come-first-served (#73), which handed each entity in rank
// order as much of the budget as it wanted. That rule was written to stop a hub
// entity flooding the bundle, and it stopped doing so once the total budget was
// lowered below the per-entity fetch limit: one entity could take all of it. In
// practice the loss was duller and more common than a hub — the bundle admits
// several entities, a handful of ordinary fan-out already sum past the budget,
// and the lowest-ranked of them came back with no relationships at all. A reader
// cannot tell that from an entity that genuinely has none.
//
// Dealing the whole budget round by round would fix that and overcorrect: on a
// realistic spread it cut the top-ranked entity to under half its relationships
// to hand single ones to the least relevant entity in the bundle. The reserve is
// one relationship, which is all it takes for an entity to stop looking empty;
// everything above that still goes by rank, so the most relevant entity keeps
// its depth. No slot is added either way — the bundle still holds at most
// maxRecallEdges, and what changes is who they belong to.
func (c *Core) collectEdges(ctx context.Context, nodes []RecallNode, wall, lens store.Wall) ([]model.Edge, map[string]edgeTally, error) {
	fetched := make([][]model.Edge, len(nodes))
	for i, n := range nodes {
		edges, err := store.EdgesForNodeInLens(ctx, c.pool, n.ID, true, maxEdgesPerNode, wall, lens)
		if err != nil {
			return nil, nil, fmt.Errorf("traverse edges: %w", err)
		}
		fetched[i] = edges
	}

	seen := make(map[string]bool)
	next := make([]int, len(nodes))
	var collected []model.Edge

	take := func(i, want int) {
		for taken := 0; taken < want && len(collected) < maxRecallEdges; {
			// Skip what another entity already contributed: a relationship
			// between two admitted entities is one edge, not two.
			for next[i] < len(fetched[i]) && seen[fetched[i][next[i]].ID] {
				next[i]++
			}
			if next[i] >= len(fetched[i]) {
				return
			}
			e := fetched[i][next[i]]
			next[i]++
			seen[e.ID] = true
			collected = append(collected, e)
			taken++
		}
	}

	// The reserve: one each, in rank order, so nobody admitted with a
	// relationship inside the lens comes back looking like they have none.
	for i := range nodes {
		take(i, 1)
	}
	// The rest by rank, as before.
	for i := range nodes {
		take(i, maxRecallEdges)
	}

	return collected, tallyEdges(nodes, fetched, collected), nil
}

// tallyEdges counts, per admitted entity, how many of its relationships reached
// the bundle and how many were left behind. An edge between two admitted
// entities counts as shown for both: from either end it is visible.
func tallyEdges(nodes []RecallNode, fetched [][]model.Edge, collected []model.Edge) map[string]edgeTally {
	shown := make(map[string]int, len(nodes))
	for _, e := range collected {
		shown[e.FromID]++
		if e.ToID != e.FromID {
			shown[e.ToID]++
		}
	}

	tallies := make(map[string]edgeTally, len(nodes))
	for i, n := range nodes {
		t := edgeTally{shown: shown[n.ID], atLimit: len(fetched[i]) >= maxEdgesPerNode}
		if omitted := len(fetched[i]) - t.shown; omitted > 0 {
			t.omitted = omitted
		}
		tallies[n.ID] = t
	}
	return tallies
}
