// Read-only queries that build the consolidation review: conflicts, stale and aging edges, orphans, rollup candidates.

package store

import (
	"context"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

// ConflictRow is a contradiction: the same source and relationship type point at
// two different targets.
type ConflictRow struct {
	FromID string
	Type   string
	ToA    string
	ToB    string
	EdgeA  string // edge id from FromID → ToA
	EdgeB  string // edge id from FromID → ToB
}

// FindConflicts surfaces current edges from the same node with the same type but
// different targets (e.g. writes_to Kafka vs writes_to RabbitMQ).
func FindConflicts(ctx context.Context, db DBTX) ([]ConflictRow, error) {
	rows, err := db.Query(ctx, `
		SELECT e1.from_id, e1.type, e1.to_id, e2.to_id, e1.id, e2.id
		FROM edges e1 JOIN edges e2
			ON e1.from_id = e2.from_id AND e1.type = e2.type AND e1.to_id < e2.to_id
		WHERE e1.status = 'current' AND e2.status = 'current'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ConflictRow
	for rows.Next() {
		var c ConflictRow
		if err := rows.Scan(&c.FromID, &c.Type, &c.ToA, &c.ToB, &c.EdgeA, &c.EdgeB); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FindStaleEdges returns edges currently flagged stale.
func FindStaleEdges(ctx context.Context, db DBTX) ([]model.Edge, error) {
	rows, err := db.Query(ctx, `SELECT `+edgeCols+` FROM edges WHERE flagged_stale = true ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []model.Edge
	for rows.Next() {
		e, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

// FindAgingEdges returns current, not-already-flagged edges last confirmed (or, if
// never confirmed, created) before cutoff — the time-based staleness sweep (#263).
// The source-change staleness path (FlagStaleBySource) only fires when a source
// chunk changes, so chat-captured edges (no source_uri) and edges whose source
// vanished never age out; this catches them by age.
func FindAgingEdges(ctx context.Context, db DBTX, cutoff time.Time) ([]model.Edge, error) {
	rows, err := db.Query(ctx, `SELECT `+edgeCols+` FROM edges
		WHERE status = 'current' AND flagged_stale = false
		  AND COALESCE(last_confirmed_at, created_at) < $1
		ORDER BY COALESCE(last_confirmed_at, created_at)`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []model.Edge
	for rows.Next() {
		e, err := scanEdge(rows)
		if err != nil {
			return nil, err
		}
		edges = append(edges, e)
	}
	return edges, rows.Err()
}

// FindOrphanNodes returns current nodes with no current edge on either end (#263)
// — entities left disconnected after their relationships were retired/superseded,
// candidates for cleanup or a fresh link.
func FindOrphanNodes(ctx context.Context, db DBTX) ([]model.Node, error) {
	rows, err := db.Query(ctx, `SELECT `+nodeCols+` FROM nodes n
		WHERE n.status = 'current'
		  AND NOT EXISTS (
		      SELECT 1 FROM edges e
		      WHERE e.status = 'current' AND (e.from_id = n.id OR e.to_id = n.id))
		ORDER BY n.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var nodes []model.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, n)
	}
	return nodes, rows.Err()
}

// RollupCandidate is a node with enough edges to warrant a "current state of X"
// summary (§11.5).
type RollupCandidate struct {
	NodeID    string `json:"node_id"`
	Name      string `json:"name"`
	EdgeCount int    `json:"edge_count"`
}

// FindRollupCandidates returns current nodes with at least minEdges edges.
func FindRollupCandidates(ctx context.Context, db DBTX, minEdges int) ([]RollupCandidate, error) {
	rows, err := db.Query(ctx, `
		SELECT n.id, n.canonical_name, count(e.id) AS cnt
		FROM nodes n JOIN edges e ON (e.from_id = n.id OR e.to_id = n.id) AND e.status = 'current'
		WHERE n.status = 'current'
		GROUP BY n.id, n.canonical_name
		HAVING count(e.id) >= $1
		ORDER BY cnt DESC
		LIMIT 50`, minEdges)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []RollupCandidate
	for rows.Next() {
		var rc RollupCandidate
		if err := rows.Scan(&rc.NodeID, &rc.Name, &rc.EdgeCount); err != nil {
			return nil, err
		}
		out = append(out, rc)
	}
	return out, rows.Err()
}
