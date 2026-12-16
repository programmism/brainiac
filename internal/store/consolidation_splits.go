// consolidation_splits.go owns the split half of the librarian pass: the query
// that proposes split candidates.

package store

import (
	"context"
)

// SplitRow is a split candidate: the node, and how many of its edge pairs
// repeat a type with a different target. The count is the node's own, so the
// ranking no longer borrows it from conflict detection, which reports a much
// narrower set.
type SplitRow struct {
	NodeID string
	Pairs  int
}

// ProposeNodeSplits returns current nodes whose current edges contradict —
// the same (from, type) points at two or more different targets. That is a signal
// the node may conflate two entities that should be separated by a discriminator
// (the mirror of merge; #127). Proposal only — a human/agent reviews and routes.
func ProposeNodeSplits(ctx context.Context, db DBTX) ([]SplitRow, error) {
	rows, err := db.Query(ctx, `
		SELECT e1.from_id, count(*)
		FROM edges e1
		JOIN edges e2 ON e2.from_id = e1.from_id AND e2.type = e1.type AND e1.to_id < e2.to_id
		WHERE e1.status = 'current' AND e2.status = 'current'
		GROUP BY e1.from_id
		ORDER BY e1.from_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []SplitRow
	for rows.Next() {
		var r SplitRow
		if err := rows.Scan(&r.NodeID, &r.Pairs); err != nil {
			return nil, err
		}
		ids = append(ids, r)
	}
	return ids, rows.Err()
}
