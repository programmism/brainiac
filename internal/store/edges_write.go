// Edge writes: insert and list the edges leaving a node.

package store

import (
	"context"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

// InsertEdge inserts an edge and fills in its generated ID, CreatedAt and AssertedAt.
func InsertEdge(ctx context.Context, db DBTX, e *model.Edge) error {
	locator, err := marshalJSON(e.SourceLocator)
	if err != nil {
		return err
	}
	status := e.Status
	if status == "" {
		status = model.StatusCurrent
	}
	trust := e.Trust
	if trust == "" {
		trust = model.TrustTrusted // chat-captured edges are trusted; extractor sets untrusted
	}
	// Optional app-level encryption of the rationale at rest (#399); no-op when the
	// key is unset, and empty stays NULL. edge.why is free text, not embedded or
	// indexed, so encrypting it has no search cost.
	storedWhy, err := encryptText(e.Why)
	if err != nil {
		return err
	}
	// Upsert: a repeated link for the same current (from,to,type) refreshes the
	// rationale/provenance instead of creating a duplicate edge (§11, #71).
	// A repeat leaves asserted_at alone: the claim was made when it was first
	// made, and the repeat is recorded as a confirmation. Only a caller naming
	// the date corrects it.
	var assertedAt *time.Time
	if !e.AssertedAt.IsZero() {
		assertedAt = &e.AssertedAt
	}
	return db.QueryRow(ctx, `
		INSERT INTO edges (from_id, to_id, type, why, source_uri, source_locator, author, status, trust, asserted_at, confidence)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7, $8, $9, COALESCE($10, now()), $11)
		ON CONFLICT (from_id, to_id, type) WHERE status = 'current'
		DO UPDATE SET why = EXCLUDED.why, source_uri = EXCLUDED.source_uri,
		              source_locator = EXCLUDED.source_locator, author = EXCLUDED.author,
		              asserted_at = COALESCE($10, edges.asserted_at),
		              confidence = COALESCE($11, edges.confidence),
		              last_confirmed_at = CASE WHEN $10 IS NULL THEN now() ELSE edges.last_confirmed_at END,
		              confirmations = edges.confirmations + CASE WHEN $10 IS NULL THEN 1 ELSE 0 END
		RETURNING id, created_at, asserted_at, confidence`,
		e.FromID, e.ToID, e.Type, nullStr(storedWhy), nullStr(e.SourceURI), locator, nullStr(e.Author), string(status), trust, assertedAt, e.Confidence,
	).Scan(&e.ID, &e.CreatedAt, &e.AssertedAt, &e.Confidence)
}

// ListEdgesFrom returns the current edges originating at fromID, oldest first.
func ListEdgesFrom(ctx context.Context, db DBTX, fromID string) ([]model.Edge, error) {
	rows, err := db.Query(ctx, `
		SELECT `+edgeCols+`
		FROM edges
		WHERE from_id = $1 AND status = 'current'
		ORDER BY created_at`, fromID)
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
