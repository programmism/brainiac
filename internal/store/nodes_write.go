// Node writes and name lookups: insert, summary updates, and fetch by canonical name.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/programmism/brainiac/internal/model"
)

// InsertNode inserts a node and fills in its generated ID and CreatedAt. The
// node's discriminators (identity axes; empty = global) are stored alongside a
// canonical scope_key so identity lookups never have to recompute it (#117).
func InsertNode(ctx context.Context, db DBTX, n *model.Node) error {
	status := n.Status
	if status == "" {
		status = model.StatusCurrent
	}
	aliases := n.Aliases
	if aliases == nil {
		aliases = []string{}
	}
	disc := n.Discriminators
	if disc == nil {
		disc = map[string]string{}
	}
	discJSON, err := json.Marshal(disc)
	if err != nil {
		return err
	}
	// Optional app-level encryption of the summary at rest (#403); no-op when the
	// key is unset, empty stays NULL. The embedding is computed from plaintext in
	// the core, so vector search/dedup are unaffected.
	storedSummary, err := encryptText(n.Summary)
	if err != nil {
		return err
	}
	err = db.QueryRow(ctx, `
		INSERT INTO nodes (canonical_name, aliases, type, summary, summary_embedding, status, discriminators, scope_key, name_embedding)
		VALUES ($1, $2, $3, $4, $5::halfvec, $6, $7::jsonb, $8, $9::halfvec)
		ON CONFLICT (scope_key, canonical_name) WHERE status = 'current' DO NOTHING
		RETURNING id, created_at`,
		n.CanonicalName, aliases, nullStr(n.Type), nullStr(storedSummary), encodeVec(n.SummaryEmbedding), string(status),
		discJSON, model.ScopeKey(n.Discriminators), encodeVec(n.NameEmbedding),
	).Scan(&n.ID, &n.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// A concurrent writer already created the current node with this identity;
		// the caller re-reads and reuses it, keeping remember/link idempotent (#220).
		return ErrNodeExists
	}
	return err
}

// ErrNodeExists is returned by InsertNode when a current node with the same
// identity (scope_key, canonical_name) already exists — a concurrent create lost
// the race. Callers re-read the existing node instead of failing.
var ErrNodeExists = errors.New("node with this identity already exists")

// UpdateNodeSummary replaces a node's summary text and its derived embedding
// together, so the prose and the vector never drift apart. Used when an entity is
// re-remembered with a description — the backfill path for nodes created before
// summaries were persisted (#181).
func UpdateNodeSummary(ctx context.Context, db DBTX, id, summary string, emb []float32) error {
	storedSummary, err := encryptText(summary) // #403; embedding stays plaintext-derived
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `UPDATE nodes SET summary = $2, summary_embedding = $3::halfvec WHERE id = $1`,
		id, nullStr(storedSummary), encodeVec(emb))
	return err
}

// GetNodeByCanonicalName returns the most recent current node with the given
// name in the global scope, or (nil, nil) if none exists. Equivalent to
// GetNodeByCanonicalNameScoped with an empty scope.
func GetNodeByCanonicalName(ctx context.Context, db DBTX, name string) (*model.Node, error) {
	return GetNodeByCanonicalNameScoped(ctx, db, name, "")
}

// GetNodeByCanonicalNameScoped returns the most recent current node with the
// given name within the given identity scope, or (nil, nil) if none exists.
func GetNodeByCanonicalNameScoped(ctx context.Context, db DBTX, name, scopeKey string) (*model.Node, error) {
	n, err := scanNode(db.QueryRow(ctx, `
		SELECT `+nodeCols+`
		FROM nodes
		WHERE canonical_name = $1 AND scope_key = $2 AND status = 'current'
		ORDER BY created_at DESC
		LIMIT 1`, name, scopeKey))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// FindCurrentNodesByName lists exact-name matches in the given namespaces, newest first.
// asOf excludes matches that did not yet exist at the lookup time.
func FindCurrentNodesByName(ctx context.Context, db DBTX, name string, asOf *time.Time, wall Wall) ([]model.Node, error) {
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`
		FROM nodes
		WHERE canonical_name = $1 AND status = 'current'
		  AND `+projectClause(2)+`
		  AND ($3::timestamptz IS NULL OR created_at <= $3)
		ORDER BY created_at DESC, id DESC`, name, wall.arg(), asOf)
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

// ConfirmNode records that a writer restated an entity already in memory. That
// restatement is the confirmation: it costs the writer nothing extra and it is
// the only freshness signal that arrives on its own. A caller asking for a
// confirmation of a node that is gone is not an error — there is simply nothing
// to confirm.
func ConfirmNode(ctx context.Context, db DBTX, n *model.Node) error {
	err := db.QueryRow(ctx, `
		UPDATE nodes SET last_confirmed_at = now(), confirmations = confirmations + 1
		WHERE id = $1 AND status = 'current'
		RETURNING last_confirmed_at, confirmations`, n.ID).Scan(&n.LastConfirmedAt, &n.Confirmations)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}
