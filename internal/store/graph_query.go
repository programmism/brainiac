// Graph reads: a node's edges (now or as of a time), the graph snapshot, and chunks by source URI.

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/programmism/brainiac/internal/model"
)

// EdgesForNode returns up to limit edges touching nodeID in either direction,
// most recent first. With includeHistorical, superseded edges are included (for
// the "why we changed our minds" history, §10, §11.2). The limit bounds recall
// on hub nodes (#73).
func EdgesForNode(ctx context.Context, db DBTX, nodeID string, includeHistorical bool, limit int, wall Wall) ([]model.Edge, error) {
	return EdgesForNodeInLens(ctx, db, nodeID, includeHistorical, limit, wall, NoWall())
}

// EdgesForNodeInLens is EdgesForNode narrowed by the caller's own lens as well
// as the wall. Both take the same shape — a set of project namespaces an edge's
// two endpoints must both sit in — and they mean different things: the wall is
// the ceiling a deployment enforces, the lens is the narrowing this caller
// asked for. An off lens (NoWall) is every project, which is what every caller
// but a project-scoped recall wants (#484).
func EdgesForNodeInLens(ctx context.Context, db DBTX, nodeID string, includeHistorical bool, limit int, wall, lens Wall) ([]model.Edge, error) {
	q := `SELECT ` + edgeCols + ` FROM edges e WHERE (from_id = $1 OR to_id = $1)`
	if !includeHistorical {
		q += ` AND status = 'current'`
	}
	q += ` AND ` + edgeEndpointsClause(3) + ` AND ` + edgeEndpointsClause(4) +
		` ORDER BY created_at DESC LIMIT $2`

	rows, err := db.Query(ctx, q, nodeID, limit, wall.arg(), lens.arg())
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

// EdgesForNodeAsOf returns the edges touching nodeID that were live at the given
// instant — created by then and not yet superseded (#200). A row already
// historical before valid-time was recorded (superseded_at NULL) is excluded: its
// window is unknown, so it can't be placed in time. Same both-endpoints wall as
// the live read.
func EdgesForNodeAsOf(ctx context.Context, db DBTX, nodeID string, asOf time.Time, limit int, wall Wall) ([]model.Edge, error) {
	rows, err := db.Query(ctx, `
		SELECT `+edgeCols+` FROM edges e
		WHERE (from_id = $1 OR to_id = $1)
		  AND created_at <= $2
		  AND (superseded_at IS NULL OR superseded_at > $2)
		  AND NOT (status = 'historical' AND superseded_at IS NULL)
		  AND `+edgeEndpointsClause(4)+`
		ORDER BY created_at DESC LIMIT $3`, nodeID, asOf, limit, wall.arg())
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

// GraphSnapshot returns up to limit current nodes and the current edges among
// them, for visualization.
func GraphSnapshot(ctx context.Context, db DBTX, limit int, wall Wall) ([]model.Node, []model.Edge, error) {
	nrows, err := db.Query(ctx, `SELECT `+nodeCols+` FROM nodes WHERE status = 'current' AND `+projectClause(2)+` ORDER BY created_at LIMIT $1`, limit, wall.arg())
	if err != nil {
		return nil, nil, err
	}
	defer nrows.Close()
	var nodes []model.Node
	for nrows.Next() {
		n, err := scanNode(nrows)
		if err != nil {
			return nil, nil, err
		}
		nodes = append(nodes, n)
	}
	if err := nrows.Err(); err != nil {
		return nil, nil, err
	}

	erows, err := db.Query(ctx, `SELECT `+edgeCols+` FROM edges e WHERE status = 'current' AND `+edgeEndpointsClause(2)+` ORDER BY created_at LIMIT $1`, limit*4, wall.arg())
	if err != nil {
		return nil, nil, err
	}
	defer erows.Close()
	var edges []model.Edge
	for erows.Next() {
		e, err := scanEdge(erows)
		if err != nil {
			return nil, nil, err
		}
		edges = append(edges, e)
	}
	return nodes, edges, erows.Err()
}

// GetChunksBySourceURI returns up to limit hot chunks sharing a source URI.
func GetChunksBySourceURI(ctx context.Context, db DBTX, uri string, limit int, wall Wall) ([]model.Chunk, error) {
	rows, err := db.Query(ctx, `
		SELECT id, text, source_uri, source_locator, quality_score::float8, tier, content_hash, created_at, source_modified_at
		FROM chunks
		WHERE source_uri = $1 AND tier = 'hot'
		  AND `+projectClause(3)+`
		ORDER BY created_at
		LIMIT $2`, uri, limit, wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []model.Chunk
	for rows.Next() {
		var (
			c           model.Chunk
			locator     []byte
			tier        string
			contentHash *string
		)
		if err := rows.Scan(&c.ID, &c.Text, &c.SourceURI, &locator, &c.QualityScore, &tier,
			&contentHash, &c.CreatedAt, &c.SourceModifiedAt); err != nil {
			return nil, err
		}
		if err := decryptInto(&c.Text); err != nil {
			return nil, err
		}
		c.Tier = model.Tier(tier)
		if contentHash != nil {
			c.ContentHash = *contentHash
		}
		if len(locator) > 0 {
			if err := json.Unmarshal(locator, &c.SourceLocator); err != nil {
				return nil, err
			}
		}
		chunks = append(chunks, c)
	}
	return chunks, rows.Err()
}

// CountEdgesCrossingProjects counts the node's current relationships whose other
// end is in a DIFFERENT, non-empty project. An edge to a global entity is not a
// crossing: a project-scoped link resolves its endpoint globally when the project
// has none (#470/#472), and the recall lens admits such an edge (#484). Only an
// edge between two named projects is one no write can produce, which is why a
// move reports the number (#483, corrected in #508).
func CountEdgesCrossingProjects(ctx context.Context, db DBTX, nodeID, project string) (int, error) {
	if project == "" {
		return 0, nil // a global entity crosses nothing: every project may reach it
	}
	var n int
	err := db.QueryRow(ctx, `
		SELECT count(*)
		FROM edges e
		JOIN nodes other ON other.id = CASE WHEN e.from_id = $1 THEN e.to_id ELSE e.from_id END
		WHERE (e.from_id = $1 OR e.to_id = $1)
		  AND e.status = 'current'
		  AND other.project <> ''
		  AND other.project <> $2`, nodeID, project).Scan(&n)
	return n, err
}
