package core

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// NodeDetail is a single entity with its edges — the direct-lookup counterpart to
// recall's semantic discovery. It answers "I already know this entity; give me its
// full record and relationships" without a query.
type NodeDetail struct {
	Node model.Node `json:"node"`
	// Candidates contains all visible matches, including Node, for an ambiguous name.
	Candidates []model.Node `json:"candidates,omitempty"`
	// Trust is the node's derived trust (#375): TrustUntrusted when the entity is
	// known *only* through untrusted content (every current edge is untrusted),
	// else TrustTrusted. A node accrues from many sources, so trust is computed
	// from its live edges rather than stored — treat an untrusted entity's
	// attributes as claims to weigh, not established fact.
	Trust string     `json:"trust"`
	Edges []EdgeView `json:"edges"`
}

// deriveNodeTrust computes a node's trust from its current edges (#375): untrusted
// only when the node has at least one current edge and every current edge is
// untrusted. A node with no current edges carries no untrusted signal (trusted).
func deriveNodeTrust(edges []EdgeView) string {
	current := 0
	for _, e := range edges {
		if e.Edge.Status != model.StatusCurrent {
			continue
		}
		current++
		if e.Edge.Trust != model.TrustUntrusted {
			return model.TrustTrusted // one trusted current edge → trusted
		}
	}
	if current == 0 {
		return model.TrustTrusted
	}
	return model.TrustUntrusted // ≥1 current edge and all untrusted
}

// GetNode looks up one entity — by id when non-empty, otherwise by canonical name
// within the project's lens — and returns the primary match with its edges
// (including supersedes history) and any candidates for an ambiguous name.
// Returns (nil, nil) when nothing matches.
func (c *Core) GetNode(ctx context.Context, id, name, project string) (*NodeDetail, error) {
	return c.getNode(ctx, id, name, project, nil)
}

// GetNodeAsOf answers "what did we think about X on date Y": the entity and only
// the relationships that were live at asOf — created by then and not yet
// superseded (#200). Returns (nil, nil) if the entity did not yet exist at asOf.
func (c *Core) GetNodeAsOf(ctx context.Context, id, name, project string, asOf time.Time) (*NodeDetail, error) {
	return c.getNode(ctx, id, name, project, &asOf)
}

func (c *Core) getNode(ctx context.Context, id, name, project string, asOf *time.Time) (*NodeDetail, error) {
	_, wall := c.readScope(ctx, project)
	matches, err := c.resolveNodeMatches(ctx, id, name, project, asOf, wall)
	if err != nil {
		return nil, fmt.Errorf("get node: %w", err)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	node := matches[0]
	var edges []model.Edge
	if asOf == nil {
		edges, err = store.EdgesForNode(ctx, c.pool, node.ID, true, maxEdgesPerNode, wall)
	} else {
		edges, err = store.EdgesForNodeAsOf(ctx, c.pool, node.ID, *asOf, maxEdgesPerNode, wall)
	}
	if err != nil {
		return nil, fmt.Errorf("get node edges: %w", err)
	}
	views, err := c.edgeViews(ctx, edges, wall)
	if err != nil {
		return nil, err
	}
	if views == nil {
		views = []EdgeView{}
	}
	detail := &NodeDetail{Node: node, Trust: deriveNodeTrust(views), Edges: views}
	if len(matches) > 1 {
		detail.Candidates = matches
	}
	return detail, nil
}

// resolveNodeMatches puts the primary match first, followed by any other visible
// current nodes with the same canonical name.
func (c *Core) resolveNodeMatches(ctx context.Context, id, name, project string, asOf *time.Time, wall store.Wall) ([]model.Node, error) {
	if id != "" {
		node, err := store.GetNodeByID(ctx, c.pool, id)
		if err != nil || node == nil {
			return nil, err
		}
		if !c.visibleToPrincipal(ctx, node.Discriminators) || (asOf != nil && node.CreatedAt.After(*asOf)) {
			return nil, nil
		}
		return []model.Node{*node}, nil
	}
	if name == "" {
		return nil, nil
	}
	if PrincipalFrom(ctx) != nil {
		// The newest visible match remains primary under a principal.
		return store.FindCurrentNodesByName(ctx, c.pool, name, asOf, wall)
	}
	if project != "" {
		wall = store.Namespaces([]string{project, ""})
	}
	matches, err := store.FindCurrentNodesByName(ctx, c.pool, name, asOf, wall)
	if err != nil || len(matches) < 2 {
		return matches, err
	}
	// Preserve the legacy Layer 1 choice: exact project scope, then exact global.
	scopeKey := model.ScopeKey(discFromProject(project))
	primary := slices.IndexFunc(matches, func(n model.Node) bool {
		return model.ScopeKey(n.Discriminators) == scopeKey
	})
	if primary < 0 && project != "" {
		primary = slices.IndexFunc(matches, func(n model.Node) bool { return len(n.Discriminators) == 0 })
	}
	if primary > 0 {
		node := matches[primary]
		copy(matches[1:primary+1], matches[:primary])
		matches[0] = node
	}
	return matches, nil
}
