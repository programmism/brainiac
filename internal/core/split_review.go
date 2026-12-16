// split_review.go records the answer "no, this node is one entity", so the
// report stops asking.

package core

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/store"
)

// DismissSplit records that a node reported as a possible conflation is in fact
// one entity. It writes nothing to the graph: the node, its edges and its
// identity are untouched. What it changes is the question — the report stops
// listing the node for the relationship types it repeats today.
//
// The node returns to the report when a type repeats that this answer did not
// cover. Another target on a type already answered for does not bring it back:
// an active hub gains those constantly, and an answer undone the same day it is
// given is not an answer (#480).
//
// Why is required, as it is for a pair review: the report offers a shape, not a
// finding, and the reason someone read it as a hub rather than a conflation is
// the part worth keeping.
func (c *Core) DismissSplit(ctx context.Context, nodeID, why, author string) error {
	if nodeID == "" {
		return fmt.Errorf("a split review needs a node id")
	}
	if why == "" {
		return fmt.Errorf("a split review records why; without one nothing is written")
	}
	node, err := store.GetNodeByID(ctx, c.pool, nodeID)
	if err != nil {
		return fmt.Errorf("load the node: %w", err)
	}
	if node == nil {
		return fmt.Errorf("node %q not found", nodeID)
	}
	types, err := store.SplitTypesForNode(ctx, c.pool, nodeID, ManyValuedSpellings())
	if err != nil {
		return fmt.Errorf("read the repeated types: %w", err)
	}
	if len(types) == 0 {
		return fmt.Errorf("%q repeats no relationship type, so the report is not asking about it", node.CanonicalName)
	}
	if err := store.RecordSplitReview(ctx, c.pool, nodeID, types, why, author); err != nil {
		return fmt.Errorf("record the review: %w", err)
	}
	c.audit(ctx, "dismiss_split", nodeID, "")
	return nil
}
