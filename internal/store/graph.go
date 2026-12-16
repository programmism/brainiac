package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/programmism/brainiac/internal/model"
)

// edgeCols is the shared edge column list.
const edgeCols = "id, from_id, to_id, type, why, source_uri, source_locator, author, status, flagged_stale, created_at, asserted_at, confidence, last_confirmed_at, confirmations, trust"

// scanEdge reads the edgeCols projection into a model.Edge.
func scanEdge(s rowScanner) (model.Edge, error) {
	var (
		e                      model.Edge
		why, sourceURI, author *string
		locator                []byte
		status                 string
	)
	if err := s.Scan(&e.ID, &e.FromID, &e.ToID, &e.Type, &why, &sourceURI, &locator,
		&author, &status, &e.FlaggedStale, &e.CreatedAt, &e.AssertedAt, &e.Confidence, &e.LastConfirmedAt, &e.Confirmations, &e.Trust); err != nil {
		return e, err
	}
	e.Why = deref(why)
	dec, derr := decryptText(e.Why)
	if derr != nil {
		return e, derr
	}
	e.Why = dec
	e.SourceURI = deref(sourceURI)
	e.Author = deref(author)
	e.Status = model.Status(status)
	if len(locator) > 0 {
		if err := json.Unmarshal(locator, &e.SourceLocator); err != nil {
			return e, err
		}
	}
	return e, nil
}

// NodeNamesByIDs resolves many node ids to canonical names in one query.
// Missing ids are simply absent from the map.
func NodeNamesByIDs(ctx context.Context, db DBTX, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT id, canonical_name FROM nodes WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// NodeEndpoint is the identity and lifecycle state needed to render an edge.
type NodeEndpoint struct {
	Name    string
	Project string
	Status  model.Status
}

// NodeEndpointsByIDs batch-loads visible endpoints, including historical nodes.
func NodeEndpointsByIDs(ctx context.Context, db DBTX, ids []string, wall Wall) (map[string]NodeEndpoint, error) {
	rows, err := db.Query(ctx, `
		SELECT id, canonical_name, project, status
		FROM nodes WHERE id = ANY($1::uuid[]) AND `+projectClause(2), ids, wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]NodeEndpoint, len(ids))
	for rows.Next() {
		var id, status string
		var endpoint NodeEndpoint
		if err := rows.Scan(&id, &endpoint.Name, &endpoint.Project, &status); err != nil {
			return nil, err
		}
		endpoint.Status = model.Status(status)
		out[id] = endpoint
	}
	return out, rows.Err()
}

// GetNodeByID returns the node with the given id, or (nil, nil) if none.
func GetNodeByID(ctx context.Context, db DBTX, id string) (*model.Node, error) {
	n, err := scanNode(db.QueryRow(ctx, `SELECT `+nodeCols+` FROM nodes WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &n, nil
}

// UpdateNodeStatus sets a node's status (e.g. to historical on supersession). It
// also stamps superseded_at = now() on the flip to historical (cleared on a flip
// back to current), so the node's valid-time window is recorded for as-of queries
// (#200) — covering every path that retires a node (supersede, merge, split).
func UpdateNodeStatus(ctx context.Context, db DBTX, id string, status model.Status) error {
	_, err := db.Exec(ctx, `
		UPDATE nodes
		SET status = $2,
		    superseded_at = CASE WHEN $2 = 'historical' THEN now() ELSE NULL END
		WHERE id = $1`, id, string(status))
	return err
}

// UpdateNodeRollup sets a node's "current state of X" rollup text; returns how
// many rows changed so a caller can detect a missing node id (#198).
func UpdateNodeRollup(ctx context.Context, db DBTX, id, rollup string) (int64, error) {
	storedRollup, err := encryptText(rollup) // #403; rollup is free text, not embedded/indexed
	if err != nil {
		return 0, err
	}
	tag, err := db.Exec(ctx, `UPDATE nodes SET rollup = $2, rollup_at = now() WHERE id = $1`, id, nullStr(storedRollup))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// UpdateEdgeStatus sets an edge's status (e.g. to historical when retiring the
// losing side of a conflict — the edge-level mirror of node supersession, #148).
// Returns how many rows changed so callers can detect a missing edge id.
func UpdateEdgeStatus(ctx context.Context, db DBTX, id string, status model.Status) (int64, error) {
	tag, err := db.Exec(ctx, `
		UPDATE edges
		SET status = $2,
		    superseded_at = CASE WHEN $2 = 'historical' THEN now() ELSE NULL END
		WHERE id = $1`, id, string(status))
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
