// Read-only queries that build the consolidation review: conflicts, stale and aging edges, orphans, rollup candidates.

package store

import (
	"context"

	"github.com/programmism/brainiac/internal/model"
)

// Conflict reasons: why a pair was surfaced for review.
const (
	// ConflictOneTarget: the relationship type is declared to hold one target
	// per source, and two current edges name different ones.
	ConflictOneTarget = "one_target"
	// ConflictAsserted: somebody wrote the disagreement down as an edge.
	ConflictAsserted = "asserted"
)

// ConflictRow is a contradiction: either a declared one-target relationship
// with two current targets, or an edge that asserts the disagreement itself.
// An asserted row describes one edge, so ToB and EdgeB are empty.
type ConflictRow struct {
	FromID string
	Type   string // the canonical type, not necessarily the string stored
	ToA    string
	ToB    string
	EdgeA  string // edge id from FromID → ToA
	EdgeB  string // edge id from FromID → ToB
	Reason string
}

// FindConflicts pairs current edges that leave the same node with the same
// relationship type and reach different targets — but only for the types the
// caller declares to hold **one** target per source. For every other type a
// second target is a second fact, not a contradiction, and pairing them buries
// the real conflicts.
//
// The caller passes the accepted spellings and the canonical type each folds
// to, as two parallel slices, so edges written with different spellings of one
// type still pair and the vocabulary stays in the core.
func FindConflicts(ctx context.Context, db DBTX, spellings, canonical []string) ([]ConflictRow, error) {
	if len(spellings) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `
		SELECT e1.from_id, v1.canon, e1.to_id, e2.to_id, e1.id, e2.id
		FROM edges e1
		JOIN unnest($1::text[], $2::text[]) AS v1(raw, canon) ON e1.type = v1.raw
		JOIN edges e2 ON e2.from_id = e1.from_id AND e1.to_id < e2.to_id
		JOIN unnest($1::text[], $2::text[]) AS v2(raw, canon)
			ON e2.type = v2.raw AND v2.canon = v1.canon
		WHERE e1.status = 'current' AND e2.status = 'current'`, spellings, canonical)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ConflictRow
	for rows.Next() {
		c := ConflictRow{Reason: ConflictOneTarget}
		if err := rows.Scan(&c.FromID, &c.Type, &c.ToA, &c.ToB, &c.EdgeA, &c.EdgeB); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FindAssertedConflicts returns current edges whose own relationship type says
// the two ends disagree. Nothing is inferred here: somebody wrote it down, so
// these outrank anything derived from arity.
func FindAssertedConflicts(ctx context.Context, db DBTX, spellings, canonical []string) ([]ConflictRow, error) {
	if len(spellings) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `
		SELECT e.from_id, v.canon, e.to_id, e.id
		FROM edges e
		JOIN unnest($1::text[], $2::text[]) AS v(raw, canon) ON e.type = v.raw
		WHERE e.status = 'current'`, spellings, canonical)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ConflictRow
	for rows.Next() {
		c := ConflictRow{Reason: ConflictAsserted}
		if err := rows.Scan(&c.FromID, &c.Type, &c.ToA, &c.EdgeA); err != nil {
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

// EdgeFreshness is an edge and how fresh its claim still is: 1 right after it
// was asserted or confirmed, halving every half-life for its relationship type,
// and slowed by how often it has been restated.
type EdgeFreshness struct {
	model.Edge
	Freshness float64 `json:"freshness"`
}

// FindStaleByFreshness returns current, not-already-flagged edges whose
// freshness has fallen below the threshold, least fresh first.
//
// It replaces a boolean cutoff on age. An age cutoff says only "older than N"
// — every edge in a corpus crosses it on the same schedule whatever it claims,
// and the whole backlog arrives at once. Freshness decays instead: age counts
// from the last confirmation, each relationship type has its own half-life, and
// restatements stretch it, so an often-restated decision outlives a one-off
// observation.
//
// The source-change path (FlagStaleBySource) only fires when a source chunk
// changes, so chat-captured edges and edges whose source vanished never age out
// that way; this is what catches them.
//
// The caller passes the spellings and their half-lives in days, and the default
// for a type that declares none.
func FindStaleByFreshness(ctx context.Context, db DBTX, threshold, defaultDays float64, spellings []string, days []float64) ([]EdgeFreshness, error) {
	rows, err := db.Query(ctx, `
		SELECT `+edgeCols+`, freshness FROM (
			SELECT e.*, power(
				0.5,
				(EXTRACT(EPOCH FROM (now() - COALESCE(e.last_confirmed_at, e.asserted_at))) / 86400.0)
				/ (COALESCE(h.days, $2) * (1 + ln(1 + e.confirmations) / ln(2)))
			) AS freshness
			FROM edges e
			LEFT JOIN unnest($3::text[], $4::float8[]) AS h(raw, days) ON e.type = h.raw
			WHERE e.status = 'current' AND e.flagged_stale = false
		) scored
		WHERE freshness < $1
		ORDER BY freshness, id`, threshold, defaultDays, spellings, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []EdgeFreshness
	for rows.Next() {
		var f EdgeFreshness
		e, err := scanEdge(rowScannerFunc(func(dest ...any) error {
			return rows.Scan(append(dest, &f.Freshness)...)
		}))
		if err != nil {
			return nil, err
		}
		f.Edge = e
		out = append(out, f)
	}
	return out, rows.Err()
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

// FindRollupCandidates returns current nodes with at least minEdges edges whose
// rollup does not yet cover them: never written, or written before one of the
// edges it would have to summarise (#481). Retiring an edge changes the picture
// too and does not re-list the node — the time of a retirement is on the edge,
// not on the node, and the current edges are all this query sees.
func FindRollupCandidates(ctx context.Context, db DBTX, minEdges int) ([]RollupCandidate, error) {
	rows, err := db.Query(ctx, `
		SELECT n.id, n.canonical_name, count(e.id) AS cnt
		FROM nodes n JOIN edges e ON (e.from_id = n.id OR e.to_id = n.id) AND e.status = 'current'
		WHERE n.status = 'current'
		GROUP BY n.id, n.canonical_name, n.rollup_at
		HAVING count(e.id) >= $1
		   AND (n.rollup_at IS NULL OR n.rollup_at < max(e.created_at))`, minEdges)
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
