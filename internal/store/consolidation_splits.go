// consolidation_splits.go owns the split half of the librarian pass: the query
// that proposes split candidates, and the record of the answers given about
// them.

package store

import (
	"context"
	"fmt"
)

// SplitRow is a split candidate: the node, and how many of its edge pairs
// repeat a type with a different target. The count is the node's own, so the
// ranking no longer borrows it from conflict detection, which reports a much
// narrower set.
type SplitRow struct {
	NodeID string
	Pairs  int
}

// ProposeNodeSplits returns current nodes whose current edges repeat a
// relationship type at two or more different targets: a signal the node may
// conflate two entities that should be separated by a discriminator (the mirror
// of merge; #127). Proposal only — a human/agent reviews and routes.
//
// excluded carries the spellings of every type the caller's vocabulary declares
// to hold many targets. Declaring a type many-valued is exactly the statement
// that two targets are two facts, so repeating it is not a conflation and a hub
// with many of them is not a question (#480). An undeclared type still counts:
// without a declaration we cannot tell a second fact from a second entity, and
// the reviewer answers that with dismissSplit.
//
// A node drops out once a reviewer has answered for the types it repeats. It
// returns when a type repeats that the answer did not cover — not when a type
// already answered for gains another target, because an active hub does that
// constantly and the answer would be undone the same day it was given.
func ProposeNodeSplits(ctx context.Context, db DBTX, excluded []string) ([]SplitRow, error) {
	rows, err := db.Query(ctx, `
		WITH repeated AS (
			SELECT e1.from_id AS node_id, e1.type AS type, count(*) AS pairs
			FROM edges e1
			JOIN edges e2 ON e2.from_id = e1.from_id AND e2.type = e1.type AND e1.to_id < e2.to_id
			WHERE e1.status = 'current' AND e2.status = 'current'
			  AND NOT (e1.type = ANY($1::text[]))
			GROUP BY e1.from_id, e1.type
		), per_node AS (
			SELECT node_id, sum(pairs)::int AS pairs, array_agg(type) AS types
			FROM repeated GROUP BY node_id
		)
		SELECT p.node_id, p.pairs
		FROM per_node p
		LEFT JOIN reviewed_splits r ON r.node_id = p.node_id
		WHERE r.node_id IS NULL OR NOT (p.types <@ r.types)
		ORDER BY p.node_id`, excluded)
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

// RecordSplitReview stores a reviewer's answer about one node, together with
// the repeated relationship types they were looking at. Re-deciding a node
// overwrites the previous record: the newer answer covers the newer types.
func RecordSplitReview(ctx context.Context, db DBTX, nodeID string, types []string, why, author string) error {
	if nodeID == "" {
		return fmt.Errorf("a split review needs a node id")
	}
	if len(types) == 0 {
		return fmt.Errorf("a split review records the types it answers for")
	}
	_, err := db.Exec(ctx, `
		INSERT INTO reviewed_splits (node_id, types, why, author)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (node_id) DO UPDATE SET
			types = EXCLUDED.types, why = EXCLUDED.why,
			author = EXCLUDED.author, reviewed_at = now()`,
		nodeID, types, why, nullStr(author))
	return err
}

// SplitTypesForNode returns the relationship types that currently repeat on one
// node — the same shape the report counts, for the same node — so a decision
// records what was actually in front of the reviewer. Empty means the node is
// not a split candidate at all.
//
// excluded carries the spellings of the types the caller's vocabulary declares
// to hold many targets; see ProposeNodeSplits.
func SplitTypesForNode(ctx context.Context, db DBTX, nodeID string, excluded []string) ([]string, error) {
	rows, err := db.Query(ctx, `
		SELECT DISTINCT e1.type
		FROM edges e1
		JOIN edges e2 ON e2.from_id = e1.from_id AND e2.type = e1.type AND e1.to_id < e2.to_id
		WHERE e1.status = 'current' AND e2.status = 'current'
		  AND e1.from_id = $1
		  AND NOT (e1.type = ANY($2::text[]))
		ORDER BY e1.type`, nodeID, excluded)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
