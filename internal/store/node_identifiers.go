// Indexed identifier lookup across current, visible node names and aliases.

package store

import (
	"context"

	"github.com/programmism/brainiac/internal/model"
)

// FindNodesByIdentifier matches any of the extracted identifier phrases. Each
// phrase requires both the prefix and number, in order, at adjacent positions.
func FindNodesByIdentifier(ctx context.Context, db DBTX, tokens []string, k int, scope ScopeFilter, wall Wall) ([]model.Node, error) {
	if len(tokens) == 0 || k <= 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`
		FROM nodes
		CROSS JOIN (SELECT websearch_to_tsquery('pg_catalog.simple',
		    '"' || replace(array_to_string($1::text[], '" OR "'), '-', ' ') || '"') AS identifiers) AS q
		WHERE status = 'current'
		  AND identifier_tsv @@ q.identifiers
		  AND (cardinality($3::text[]) = 0 OR scope_key = ANY($3::text[]))
		  AND `+projectClause(4)+`
		ORDER BY ts_rank(identifier_tsv, q.identifiers) DESC, id
		LIMIT $2`, tokens, k, scope.arg(), wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []model.Node
	for rows.Next() {
		node, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}
