// Edge lifecycle writes used by consolidation: confirm, flag stale, and repointing after a merge.

package store

import (
	"context"
	"fmt"

	"github.com/programmism/brainiac/internal/model"
)

// RepointEdgeEndpoint moves one edge's endpoint from oldID to newID (whichever
// side matched), collision-safe: if a current edge with the resulting
// (from, to, type) already exists, this edge is retired (historical) instead —
// preserving the uniqueness invariant (migration 0003). Returns true if it was
// repointed, false if it was retired as a duplicate. Used by Split (#127).
func RepointEdgeEndpoint(ctx context.Context, db DBTX, edgeID, oldID, newID string) (bool, error) {
	var from, to, typ, status string
	err := db.QueryRow(ctx, `SELECT from_id, to_id, type, status FROM edges WHERE id = $1`, edgeID).Scan(&from, &to, &typ, &status)
	if err != nil {
		return false, err
	}
	if status != string(model.StatusCurrent) {
		return false, fmt.Errorf("edge %s is not current", edgeID)
	}
	newFrom, newTo := from, to
	if from == oldID {
		newFrom = newID
	}
	if to == oldID {
		newTo = newID
	}
	if newFrom == from && newTo == to {
		return false, fmt.Errorf("edge %s does not touch node %s", edgeID, oldID)
	}

	var collides bool
	if err := db.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM edges
			WHERE from_id = $1 AND to_id = $2 AND type = $3 AND status = 'current' AND id <> $4)`,
		newFrom, newTo, typ, edgeID).Scan(&collides); err != nil {
		return false, err
	}
	if collides {
		_, err := db.Exec(ctx, `UPDATE edges SET status = 'historical' WHERE id = $1`, edgeID)
		return false, err
	}
	_, err = db.Exec(ctx, `UPDATE edges SET from_id = $1, to_id = $2 WHERE id = $3`, newFrom, newTo, edgeID)
	return true, err
}

// FlagStale marks an edge as possibly stale (for human review).
func FlagStale(ctx context.Context, db DBTX, edgeID string) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE edges SET flagged_stale = true WHERE id = $1`, edgeID)
	return tag.RowsAffected(), err
}

// ConfirmEdge clears the stale flag, refreshes last_confirmed_at and counts the
// confirmation. Somebody saying "still true" is the strongest restatement there
// is, so it counts like any other — and stretches the claim's half-life.
func ConfirmEdge(ctx context.Context, db DBTX, edgeID string) (int64, error) {
	tag, err := db.Exec(ctx, `UPDATE edges SET flagged_stale = false, last_confirmed_at = now(),
		confirmations = confirmations + 1 WHERE id = $1`, edgeID)
	return tag.RowsAffected(), err
}

// FlagStaleBySource marks current edges "possibly stale, verify" when their
// backing source has changed more recently than we last recorded/confirmed the
// edge: a chunk for the edge's source_uri has source_modified_at newer than the
// edge's last_confirmed_at (or created_at if never confirmed). This is the
// automatic staleness signal specified in SYSTEM.md §8.3 (#147) — it only flags
// for human review (reversible via ConfirmEdge), it never changes the edge's
// meaning. Comparing against last_confirmed_at means a confirmed edge is not
// re-flagged until the source changes again, so it does not loop. Returns how
// many edges were newly flagged.
func FlagStaleBySource(ctx context.Context, db DBTX) (int64, error) {
	tag, err := db.Exec(ctx, `
		UPDATE edges e SET flagged_stale = true
		WHERE e.status = 'current' AND e.flagged_stale = false AND e.source_uri <> ''
		  AND EXISTS (
		    SELECT 1 FROM chunks c
		    WHERE c.source_uri = e.source_uri
		      AND c.source_modified_at IS NOT NULL
		      AND c.source_modified_at > COALESCE(e.last_confirmed_at, e.created_at))`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// RepointProposedEdges moves proposed edges off a retired duplicate node onto its
// survivor during cross-document batch entity resolution (#431). Proposed edges
// carry no current-only unique constraint (that index is WHERE status='current'),
// so this is a plain repoint; any self-loop the merge would create (both endpoints
// collapsing to the survivor) is retired rather than kept.
func RepointProposedEdges(ctx context.Context, db DBTX, oldID, newID string) error {
	if _, err := db.Exec(ctx, `UPDATE edges SET from_id = $2 WHERE from_id = $1 AND status = 'proposed'`, oldID, newID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE edges SET to_id = $2 WHERE to_id = $1 AND status = 'proposed'`, oldID, newID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE edges SET status = 'historical' WHERE from_id = $1 AND to_id = $1 AND status = 'proposed'`, newID)
	return err
}

// RepointEdges moves current edges from oldID to newID during a merge. Edges
// that would collide with an existing current (from,to,type) at newID are marked
// historical instead of repointed, so the (from,to,type) uniqueness invariant
// (migration 0003) holds. Historical edges keep their original endpoints.
func RepointEdges(ctx context.Context, db DBTX, oldID, newID string) error {
	// Repoint from_id where it does not collide, then retire the rest.
	if _, err := db.Exec(ctx, `
		UPDATE edges e SET from_id = $2
		WHERE e.from_id = $1 AND e.status = 'current'
		  AND NOT EXISTS (SELECT 1 FROM edges x
		                  WHERE x.from_id = $2 AND x.to_id = e.to_id AND x.type = e.type
		                    AND x.status = 'current' AND x.id <> e.id)`, oldID, newID); err != nil {
		return err
	}
	if _, err := db.Exec(ctx, `UPDATE edges SET status = 'historical' WHERE from_id = $1 AND status = 'current'`, oldID); err != nil {
		return err
	}
	// Same for to_id.
	if _, err := db.Exec(ctx, `
		UPDATE edges e SET to_id = $2
		WHERE e.to_id = $1 AND e.status = 'current'
		  AND NOT EXISTS (SELECT 1 FROM edges x
		                  WHERE x.to_id = $2 AND x.from_id = e.from_id AND x.type = e.type
		                    AND x.status = 'current' AND x.id <> e.id)`, oldID, newID); err != nil {
		return err
	}
	_, err := db.Exec(ctx, `UPDATE edges SET status = 'historical' WHERE to_id = $1 AND status = 'current'`, oldID)
	return err
}
