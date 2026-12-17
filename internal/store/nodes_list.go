// Browsing the entities: the reads that answer "what is in here" without a
// question to search for (#489).

package store

import (
	"context"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

// NodeFilter narrows a listing. The zero value lists every current node, newest
// first.
//
// Project is the same lens the retrieval path uses: the project's own nodes plus
// global, never another project's. Name matches the canonical name or an alias,
// case-insensitively, anywhere in it — a browser's filter box, not a search.
type NodeFilter struct {
	Project string
	Type    string
	Name    string
	// AfterTime and AfterID continue a previous page: the listing resumes
	// strictly below that (created_at, id) in the listing's own order.
	AfterTime *time.Time
	AfterID   string
	Limit     int
}

// ListNodes returns current nodes matching the filter, newest first, bounded by
// the filter's limit. The wall applies as everywhere else.
func ListNodes(ctx context.Context, db DBTX, f NodeFilter, wall Wall) ([]model.Node, error) {
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`
		FROM nodes n
		WHERE n.status = 'current'
		  AND ($1::text IS NULL OR n.project = $1 OR n.project = '')
		  AND ($2::text IS NULL OR n.type = $2)
		  AND ($3::text IS NULL OR n.canonical_name ILIKE '%' || $3 || '%'
		       OR EXISTS (SELECT 1 FROM unnest(n.aliases) a WHERE a ILIKE '%' || $3 || '%'))
		  AND `+projectClauseFor("n", 4)+`
		  AND ($5::timestamptz IS NULL OR (n.created_at, n.id) < ($5, $6::uuid))
		ORDER BY n.created_at DESC, n.id DESC
		LIMIT $7`,
		nullIfEmpty(f.Project), nullIfEmpty(f.Type), nullIfEmpty(f.Name),
		wall.arg(), f.AfterTime, nullIfEmpty(f.AfterID), f.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Node, 0, f.Limit)
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// CurrentEdgeCounts returns how many current edges touch each of the given
// nodes, inside the wall — the cheapest honest signal of whether an entity is a
// hub, a leaf or an orphan. Ids with no edges are absent from the map.
func CurrentEdgeCounts(ctx context.Context, db DBTX, ids []string, wall Wall) (map[string]int, error) {
	counts := make(map[string]int, len(ids))
	if len(ids) == 0 {
		return counts, nil
	}
	rows, err := db.Query(ctx, `
		SELECT want.id, count(*)
		FROM unnest($1::uuid[]) AS want(id)
		JOIN edges e ON e.status = 'current' AND (e.from_id = want.id OR e.to_id = want.id)
		WHERE `+edgeEndpointsClause(2)+`
		GROUP BY want.id`, ids, wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		counts[id] = n
	}
	return counts, rows.Err()
}

// nullIfEmpty turns an unset filter field into SQL NULL, which the predicates
// above read as "do not narrow on this".
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
