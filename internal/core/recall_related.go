// recall_related.go builds the bundle's related-entities section: neighbour
// hints, kept strictly apart from the recorded edges.

package core

import (
	"cmp"
	"context"
	"slices"

	"github.com/programmism/brainiac/internal/store"
)

const (
	// RelatedMaxDistance is the default cutoff for a hint shown to a reader,
	// tighter than the neighbour computation's own ceiling: a guess sitting
	// next to recorded facts has to be close enough to be worth the space.
	RelatedMaxDistance = 0.20
	relatedPerNode     = 3
	maxRelatedEntities = 12
)

// RelatedEntity is a neighbour of a node in the bundle, offered as a hint.
//
// It is never merged into Edges and never will be: an edge carries a human's
// reason for the relationship, a hint carries a distance and nothing else.
// Presenting the two together would pass a guess off as knowledge.
type RelatedEntity struct {
	NodeID   string  `json:"node_id"`
	Name     string  `json:"name"`
	Distance float64 `json:"distance"`
	// NearNodeID and NearName are the bundle entity this one sits near, so a
	// reader can see what the hint is a hint about.
	NearNodeID string `json:"near_node_id"`
	NearName   string `json:"near_name"`
}

// relatedEntities finds neighbours of the admitted nodes that the bundle does
// not already contain. A node already in the bundle, or already joined to one
// by a recorded edge, is left out: the reader has the fact itself, and a hint
// repeating it would only dilute the section.
func (c *Core) relatedEntities(ctx context.Context, res *RecallResult) ([]RelatedEntity, error) {
	if !c.retrieval.RelatedEntities || len(res.Nodes) == 0 {
		return nil, nil
	}
	known := make(map[string]string, len(res.Nodes))
	ids := make([]string, 0, len(res.Nodes))
	for _, n := range res.Nodes {
		known[n.ID] = n.CanonicalName
		ids = append(ids, n.ID)
	}
	covered := make(map[string]bool, len(known)+2*len(res.Edges))
	for id := range known {
		covered[id] = true
	}
	for _, e := range res.Edges {
		covered[e.Edge.FromID], covered[e.Edge.ToID] = true, true
	}

	found, err := c.Neighbors(ctx, ids, relatedPerNode, c.retrieval.RelatedMaxDistance)
	if err != nil {
		return nil, err
	}
	best := make(map[string]RelatedEntity, len(found))
	order := make([]string, 0, len(found))
	for _, n := range found {
		if covered[n.NeighborID] {
			continue
		}
		prev, seen := best[n.NeighborID]
		if seen && prev.Distance <= n.Distance {
			continue
		}
		if !seen {
			order = append(order, n.NeighborID)
		}
		best[n.NeighborID] = RelatedEntity{
			NodeID: n.NeighborID, Distance: n.Distance,
			NearNodeID: n.NodeID, NearName: known[n.NodeID],
		}
	}
	if len(order) == 0 {
		return nil, nil
	}
	names, err := store.NodeNamesByIDs(ctx, c.pool, order)
	if err != nil {
		return nil, err
	}

	// Nearest first, and bounded: the section is a sidebar, not a second bundle.
	out := make([]RelatedEntity, 0, len(order))
	for _, id := range order {
		r := best[id]
		r.Name = names[id]
		if r.Name == "" {
			continue // outside the wall after all, so it must not be named
		}
		out = append(out, r)
	}
	sortRelated(out)
	if len(out) > maxRelatedEntities {
		out = out[:maxRelatedEntities]
	}
	return out, nil
}

func sortRelated(rs []RelatedEntity) {
	slices.SortFunc(rs, func(a, b RelatedEntity) int {
		return cmp.Or(cmp.Compare(a.Distance, b.Distance), cmp.Compare(a.NodeID, b.NodeID))
	})
}
