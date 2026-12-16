package store

import (
	"context"

	"github.com/programmism/brainiac/internal/model"
)

// Name dedup keeps letters and digits recognized by the database locale.
const nonAlnumPattern = `'[^[:alnum:]]'`
const normExpr = `regexp_replace(lower(canonical_name), ` + nonAlnumPattern + `, '', 'g')`

// CrossScopeNode identifies a reported node and its full identity scope.
type CrossScopeNode struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Scope string `json:"scope"`
}

// FindCrossScopeDuplicates reports current nodes whose normalized names and
// non-project discriminators match across at least two projects (including global).
func FindCrossScopeDuplicates(ctx context.Context, db DBTX) ([][]CrossScopeNode, error) {
	rows, err := db.Query(ctx, `
		WITH candidates AS (
			SELECT id, canonical_name, scope_key, project, created_at,
			       discriminators - 'project' AS other_axes, `+normExpr+` AS norm
			FROM nodes WHERE status = 'current'
		)
		SELECT jsonb_agg(jsonb_build_object('id', id, 'name', canonical_name, 'scope', scope_key)
		                 ORDER BY project, created_at, id)
		FROM candidates
		WHERE norm <> ''
		GROUP BY norm, other_axes
		HAVING count(DISTINCT project) > 1
		ORDER BY norm, other_axes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups [][]CrossScopeNode
	for rows.Next() {
		var group []CrossScopeNode
		if err := rows.Scan(&group); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}

// SplitRow is a split candidate: the node, and how many of its edge pairs
// repeat a type with a different target. The count is the node's own, so the
// ranking no longer borrows it from conflict detection, which reports a much
// narrower set.
type SplitRow struct {
	NodeID string
	Pairs  int
}

// ProposeNodeSplits returns current nodes whose current edges contradict —
// the same (from, type) points at two or more different targets. That is a signal
// the node may conflate two entities that should be separated by a discriminator
// (the mirror of merge; #127). Proposal only — a human/agent reviews and routes.
func ProposeNodeSplits(ctx context.Context, db DBTX) ([]SplitRow, error) {
	rows, err := db.Query(ctx, `
		SELECT e1.from_id, count(*)
		FROM edges e1
		JOIN edges e2 ON e2.from_id = e1.from_id AND e2.type = e1.type AND e1.to_id < e2.to_id
		WHERE e1.status = 'current' AND e2.status = 'current'
		GROUP BY e1.from_id
		ORDER BY e1.from_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []SplitRow
	for rows.Next() {
		var r SplitRow
		if err := rows.Scan(&r.NodeID, &r.Pairs); err != nil {
			return nil, err
		}
		ids = append(ids, r)
	}
	return ids, rows.Err()
}

// SemanticMergeCandidate contains a same-scope pair and its cosine distance.
type SemanticMergeCandidate struct {
	Nodes    [2]model.Node
	Distance float64
}

// ProposeSemanticMergeCandidates returns pairs of current same-scope nodes whose
// summary embeddings are within maxDist cosine — likely duplicates the exact-name
// pass misses ("Postgres" vs "PostgreSQL", typos, reworded aliases). Each node's
// nearest same-scope neighbour is found via the HNSW index (LATERAL), then pairs
// are de-duplicated. This is the semantic half of the librarian's
// merge detection (#260); the exact-name half is ProposeNodeMerges.
func ProposeSemanticMergeCandidates(ctx context.Context, db DBTX, maxDist float64) ([]SemanticMergeCandidate, error) {
	rows, err := db.Query(ctx, `
		SELECT a.id, b.id, b.dist
		FROM nodes a
		CROSS JOIN LATERAL (
			SELECT nearest.id, nearest.dist
			FROM (
				SELECT n.id, a.summary_embedding <=> n.summary_embedding AS dist
				FROM nodes n
				WHERE n.status = 'current' AND n.summary_embedding IS NOT NULL
				  AND n.scope_key = a.scope_key AND n.id <> a.id
				ORDER BY a.summary_embedding <=> n.summary_embedding
				FETCH FIRST 1 ROW WITH TIES
			) nearest
			ORDER BY nearest.id
			LIMIT 1
		) b
		WHERE a.status = 'current' AND a.summary_embedding IS NOT NULL
		  AND b.dist < $1`, maxDist)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	distances := make(map[[2]string]float64)
	need := make(map[string]bool)
	for rows.Next() {
		var x, y string
		var distance float64
		if err := rows.Scan(&x, &y, &distance); err != nil {
			return nil, err
		}
		if x > y {
			x, y = y, x
		}
		distances[[2]string{x, y}] = distance
		need[x], need[y] = true, true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(distances) == 0 {
		return nil, nil
	}

	idList := make([]string, 0, len(need))
	for id := range need {
		idList = append(idList, id)
	}
	byID, err := nodesByIDs(ctx, db, idList)
	if err != nil {
		return nil, err
	}
	pairs := make([]SemanticMergeCandidate, 0, len(distances))
	for p, distance := range distances {
		a, okA := byID[p[0]]
		b, okB := byID[p[1]]
		if okA && okB {
			pairs = append(pairs, SemanticMergeCandidate{Nodes: [2]model.Node{a, b}, Distance: distance})
		}
	}
	return pairs, nil
}

// nodesByIDs loads full nodes for the given ids into a map.
func nodesByIDs(ctx context.Context, db DBTX, ids []string) (map[string]model.Node, error) {
	out := make(map[string]model.Node, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT `+nodeCols+` FROM nodes WHERE id = ANY($1::uuid[])`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out[n.ID] = n
	}
	return out, rows.Err()
}

// ProposeNodeMerges returns groups of current nodes that share a normalized
// name AND identity scope (likely duplicates), each group ordered oldest-first.
// Scoping by scope_key means same-named entities in different projects are never
// proposed for merge — Consolidate must respect the identity model (#117/#118).
func ProposeNodeMerges(ctx context.Context, db DBTX) ([][]model.Node, error) {
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`, scope_key, `+normExpr+` AS norm
		FROM nodes
		WHERE status = 'current' AND (scope_key, `+normExpr+`) IN (
			SELECT scope_key, `+normExpr+` FROM nodes WHERE status = 'current' AND `+normExpr+` <> ''
			GROUP BY scope_key, `+normExpr+` HAVING count(*) > 1
		)
		ORDER BY scope_key, norm, created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var groups [][]model.Node
	var cur []model.Node
	var curKey string
	for rows.Next() {
		var (
			n        model.Node
			typ      *string
			status   string
			disc     []byte
			summary  *string
			rollup   *string
			scopeKey string
			norm     string
		)
		if err := rows.Scan(&n.ID, &n.CanonicalName, &n.Aliases, &typ, &status, &disc, &summary, &rollup,
			&n.CreatedAt, &n.LastConfirmedAt, &n.Confirmations, &scopeKey, &norm); err != nil {
			return nil, err
		}
		if typ != nil {
			n.Type = *typ
		}
		n.Summary = deref(summary)
		n.Rollup = deref(rollup)
		if err := decryptInto(&n.Summary); err != nil {
			return nil, err
		}
		if err := decryptInto(&n.Rollup); err != nil {
			return nil, err
		}
		n.Status = model.Status(status)
		n.Discriminators = decodeDiscriminators(disc)
		// Group boundary is (scope, normalized name); the NUL separator can't
		// occur in either, so distinct pairs never collide.
		key := scopeKey + "\x00" + norm
		if key != curKey && len(cur) > 0 {
			groups = append(groups, cur)
			cur = nil
		}
		curKey = key
		cur = append(cur, n)
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups, rows.Err()
}
