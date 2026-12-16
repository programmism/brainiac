// Applies a reviewed merge to the memory graph.

package core

import (
	"context"
	"fmt"
	"github.com/programmism/brainiac/internal/model"
	"github.com/programmism/brainiac/internal/store"
)

// ApplyMerge merges the drop node into the keep node: its edges are repointed,
// its name/aliases folded into keep, and it is marked historical (reversible,
// alias history kept — §11.1). Atomic.
func (c *Core) ApplyMerge(ctx context.Context, keepID, dropID string) error {
	if keepID == "" || dropID == "" {
		return fmt.Errorf("merge requires both keep and drop ids")
	}
	if keepID == dropID {
		return fmt.Errorf("cannot merge a node into itself")
	}
	var survivor *model.Node
	err := store.WithTx(ctx, c.pool, func(db store.DBTX) error {
		// Both nodes must be in the caller's own namespace (#265).
		keep, err := c.assertNodeWritable(ctx, db, keepID)
		if err != nil {
			return err
		}
		drop, err := c.assertNodeWritable(ctx, db, dropID)
		if err != nil {
			return err
		}
		if err := mergeableScopes(*keep, *drop); err != nil {
			return err
		}
		merged := mergeAliases(keep.Aliases, append([]string{drop.CanonicalName}, drop.Aliases...))
		if err := store.UpdateNodeAliases(ctx, db, *keep, merged); err != nil {
			return err
		}
		keep.Aliases = merged
		survivor = keep
		if err := store.RepointEdges(ctx, db, drop.ID, keep.ID); err != nil {
			return err
		}
		return store.UpdateNodeStatus(ctx, db, drop.ID, model.StatusHistorical)
	})
	if err == nil {
		c.refreshNodeNames(ctx, *survivor)
		c.audit(ctx, "merge", dropID+" into "+keepID, "")
	}
	return err
}

// mergeableScopes rejects a merge that would erase a project boundary.
//
// Folding one project's entity into another project's destroys the distinction
// identity is built on: the two were separate because somebody said they belong
// to different projects, and no merge can state that they do not. A project and
// the global pool are the case this allows, because that pair is a copy of one
// entity, which is what the cross-scope queue exists to repair (#474).
//
// Only the project axis is compared. The other axes are what disambiguate and
// split write, and folding those back together is an ordinary correction — the
// one this never touches is the boundary between two projects.
func mergeableScopes(keep, drop model.Node) error {
	keepProject, dropProject := keep.Discriminators["project"], drop.Discriminators["project"]
	if keepProject == dropProject || keepProject == "" || dropProject == "" {
		return nil
	}
	return fmt.Errorf("cannot merge across projects (%q and %q): one side must be global, "+
		"or they are two entities and not one", keepProject, dropProject)
}
