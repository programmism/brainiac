// Nearest-neighbour search over node summary embeddings: one computation, read
// by both the recall bundle and the curation queue.

package store

import (
	"context"
	"fmt"
)

// Neighbor is one node's near neighbour and the cosine distance between them.
// It is a measurement, never a relationship: an edge carries a human's reason,
// a neighbour carries only a number.
type Neighbor struct {
	NodeID     string
	NeighborID string
	Distance   float64
}

// NearestNeighbors returns each node's k nearest current neighbours within
// maxDist, for the given ids or — when ids is empty — for every current node.
// Both consumers go through here, because two separate computations would
// drift apart and a reader would then be shown something the reviewer never
// saw.
//
// Neighbours stay inside the node's own identity scope, the same rule the
// semantic merge pass uses, and inside the caller's wall: a hint must not name
// a node the caller cannot otherwise see. Nodes without a summary embedding
// have no neighbours and are not neighbours of anything.
func NearestNeighbors(ctx context.Context, db DBTX, ids []string, k int, maxDist float64, wall Wall) ([]Neighbor, error) {
	if k <= 0 {
		return nil, fmt.Errorf("neighbours: k must be positive, got %d", k)
	}
	var idArg any
	if len(ids) > 0 {
		idArg = ids
	}
	rows, err := db.Query(ctx, `
		SELECT a.id, b.id, b.dist
		FROM nodes a
		CROSS JOIN LATERAL (
			SELECT n.id, a.summary_embedding <=> n.summary_embedding AS dist
			FROM nodes n
			WHERE n.status = 'current' AND n.summary_embedding IS NOT NULL
			  AND n.scope_key = a.scope_key AND n.id <> a.id
			  AND `+projectClauseFor("n", 4)+`
			ORDER BY a.summary_embedding <=> n.summary_embedding
			LIMIT $2
		) b
		WHERE a.status = 'current' AND a.summary_embedding IS NOT NULL
		  AND ($1::uuid[] IS NULL OR a.id = ANY($1::uuid[]))
		  AND `+projectClauseFor("a", 4)+`
		  AND b.dist <= $3
		ORDER BY a.id, b.dist, b.id`, idArg, k, maxDist, wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Neighbor
	for rows.Next() {
		var n Neighbor
		if err := rows.Scan(&n.NodeID, &n.NeighborID, &n.Distance); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// projectClauseFor is projectClause for a joined table that needs the alias.
func projectClauseFor(alias string, paramIdx int) string {
	return fmt.Sprintf(`($%d::text[] IS NULL OR %s.project = ANY($%d::text[]))`, paramIdx, alias, paramIdx)
}
