// Edge views shared by recall and direct entity lookup.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// EdgeView includes the identity and lifecycle state of each endpoint.
type EdgeView struct {
	Edge        model.Edge
	FromName    string
	ToName      string
	FromProject string       `json:"from_project,omitempty"`
	FromStatus  model.Status `json:"from_status,omitempty"`
	ToProject   string       `json:"to_project,omitempty"`
	ToStatus    model.Status `json:"to_status,omitempty"`
}

func (c *Core) edgeViews(ctx context.Context, edges []model.Edge, wall store.Wall) ([]EdgeView, error) {
	if len(edges) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, 2*len(edges))
	for _, e := range edges {
		ids = append(ids, e.FromID, e.ToID)
	}
	endpoints, err := store.NodeEndpointsByIDs(ctx, c.pool, ids, wall)
	if err != nil {
		return nil, fmt.Errorf("resolve edge endpoints: %w", err)
	}
	views := make([]EdgeView, 0, len(edges))
	for _, e := range edges {
		from, fromOK := endpoints[e.FromID]
		to, toOK := endpoints[e.ToID]
		if !fromOK || !toOK {
			// A node may have moved outside the wall or been deleted after traversal.
			continue
		}
		views = append(views, EdgeView{
			Edge: e, FromName: from.Name, ToName: to.Name,
			FromProject: from.Project, FromStatus: from.Status,
			ToProject: to.Project, ToStatus: to.Status,
		})
	}
	return views, nil
}
