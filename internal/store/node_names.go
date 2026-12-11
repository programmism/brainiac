// Node identity fields and the name embeddings derived from them.

package store

import (
	"context"
	"errors"

	"github.com/programmism/brainiac/internal/model"
)

// ErrNodeAliasesChanged indicates that the caller's alias snapshot is stale.
var ErrNodeAliasesChanged = errors.New("node aliases changed while updating")

// UpdateNodeAliases replaces the alias snapshot and invalidates the derived vector
// in the same write. A racing alias edit or deletion prevents the replacement.
func UpdateNodeAliases(ctx context.Context, db DBTX, node model.Node, aliases []string) error {
	tag, err := db.Exec(ctx, `
		UPDATE nodes
		SET aliases = $3, name_embedding = CASE WHEN aliases = $3 THEN name_embedding END
		WHERE id = $1 AND aliases = COALESCE($2::text[], '{}'::text[])`, node.ID, node.Aliases, aliases)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNodeAliasesChanged
	}
	return nil
}

// NodeNamesForReembed pages through identity fields across all statuses and scopes.
func NodeNamesForReembed(ctx context.Context, db DBTX, after string, limit int) ([]model.Node, error) {
	rows, err := db.Query(ctx, `
		SELECT id, canonical_name, COALESCE(type, ''), aliases FROM nodes
		WHERE ($1::uuid IS NULL OR id > $1)
		ORDER BY id LIMIT $2`, nullStr(after), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nodes []model.Node
	for rows.Next() {
		var node model.Node
		if err := rows.Scan(&node.ID, &node.CanonicalName, &node.Type, &node.Aliases); err != nil {
			return nil, err
		}
		nodes = append(nodes, node)
	}
	return nodes, rows.Err()
}

// UpdateNodeNameEmbedding writes the vector if its identity text still matches.
func UpdateNodeNameEmbedding(ctx context.Context, db DBTX, node model.Node, emb []float32) (bool, error) {
	tag, err := db.Exec(ctx, `
		UPDATE nodes SET name_embedding = $5::halfvec
		WHERE id = $1 AND canonical_name = $2 AND COALESCE(type, '') = $3
		  AND aliases = COALESCE($4::text[], '{}'::text[])`,
		node.ID, node.CanonicalName, node.Type, node.Aliases, encodeVec(emb))
	return tag.RowsAffected() == 1, err
}
