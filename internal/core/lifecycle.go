package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// FlagStale marks an edge as possibly stale, for later human review (§11.3).
func (c *Core) FlagStale(ctx context.Context, edgeID string) error {
	updated, err := store.FlagStale(ctx, c.pool, edgeID)
	if err == nil && updated > 0 {
		c.audit(ctx, "flag_stale", edgeID, "")
	}
	return err
}

// Confirm clears an edge's stale flag, refreshes its last_confirmed_at and
// counts the confirmation: somebody saying "still true" restates the claim.
func (c *Core) Confirm(ctx context.Context, edgeID string) error {
	updated, err := store.ConfirmEdge(ctx, c.pool, edgeID)
	if err == nil && updated > 0 {
		c.audit(ctx, "confirm", edgeID, "")
	}
	return err
}

// RetireEdge marks an edge historical — the edge-level mirror of supersession,
// used to resolve a conflict by keeping the winning edge and retiring the losing
// one (#148). Replacement, not deletion: recall still reaches it via history.
func (c *Core) RetireEdge(ctx context.Context, edgeID string) error {
	if edgeID == "" {
		return fmt.Errorf("retire requires an edge id")
	}
	n, err := store.UpdateEdgeStatus(ctx, c.pool, edgeID, model.StatusHistorical)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("edge %q not found", edgeID)
	}
	c.audit(ctx, "retire_edge", edgeID, "")
	return nil
}

// ProposeMerges returns groups of likely-duplicate nodes (by normalized name)
// for the consolidation queue. Nothing is merged — a merge is always an explicit
// call by a reviewer (human or agent), never automatic.
func (c *Core) ProposeMerges(ctx context.Context) ([][]model.Node, error) {
	return store.ProposeNodeMerges(ctx, c.pool)
}
