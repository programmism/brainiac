// Node lookup by name, mention and embedding, plus the alias/scope updates those rely on.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/pgvector/pgvector-go"

	"github.com/programmism/brainiac/internal/model"
)

// UpdateNodeScope rewrites a node's identity scope (discriminators + scope_key)
// in place. Edges reference the node by id, so they stay attached — the entity
// keeps its facts and just changes which scope it lives in (#126).
func UpdateNodeScope(ctx context.Context, db DBTX, id string, disc map[string]string) error {
	if disc == nil {
		disc = map[string]string{}
	}
	discJSON, err := json.Marshal(disc)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `UPDATE nodes SET discriminators = $2::jsonb, scope_key = $3 WHERE id = $1`,
		id, discJSON, model.ScopeKey(disc))
	if isUniqueViolation(err) {
		// A concurrent writer took the target identity between the caller's
		// collision check and this write; the partial unique index on current
		// nodes (0010) is what caught it. Report it as the same refusal.
		return ErrNodeExists
	}
	return err
}

// isUniqueViolation reports whether err is Postgres' unique_violation (23505).
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// FindNodesByNormalizedName returns current nodes in the given identity scope
// whose name matches after lowercasing and stripping non-alphanumerics
// ("Order Service" == "OrderService"), excluding the exact-name match (handled
// separately). Scoping keeps same-named entities in different projects from being
// flagged as duplicates of each other (#117).
func FindNodesByNormalizedName(ctx context.Context, db DBTX, name string, scope ScopeFilter) ([]model.Node, error) {
	const normArg = `regexp_replace(lower($1), ` + nonAlnumPattern + `, '', 'g')`
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`
		FROM nodes
		WHERE status = 'current'
		  AND (cardinality($2::text[]) = 0 OR scope_key = ANY($2::text[]))
		  AND `+normArg+` <> '' AND `+normExpr+` = `+normArg+`
		  AND canonical_name <> $1`, name, scope.arg())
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

// normalizeMention lowercases s, collapses every run of non-alphanumeric
// characters into a single space, and trims — the same shape the SQL side derives
// from canonical_name/aliases, so a space-padded substring test is a whole-word
// (whole-phrase) match rather than a raw substring.
func normalizeMention(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			space = false
		case !space:
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// FindNodesByMention returns current in-scope nodes whose canonical_name or any
// alias occurs as a whole word/phrase inside query. Matching is case-insensitive
// with every non-alphanumeric run treated as a word boundary ("Order Service"
// matches "...the order-service..."); names or aliases with fewer than minLen
// alphanumeric characters are skipped so short tokens don't match noise.
// The longest matching label ranks first, measured in alphanumeric characters.
// Canonical names win ties against aliases, then node ID breaks remaining ties.
//
// This is the lexical half of node retrieval. A query that literally names an
// entity can reach it even if the name or alias is absent from its summary or
// the node has no summary embedding.
func FindNodesByMention(ctx context.Context, db DBTX, query string, minLen int, scope ScopeFilter, wall Wall) ([]model.Node, error) {
	norm := normalizeMention(query)
	if norm == "" {
		return nil, nil
	}
	padded := " " + norm + " "
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`
		FROM nodes
		CROSS JOIN LATERAL (
		    SELECT length(replace(phrase, ' ', '')) AS match_length, ordinality = 1 AS is_canonical
		    FROM unnest(ARRAY[canonical_name] || aliases) WITH ORDINALITY AS labels(label, ordinality)
		    CROSS JOIN LATERAL (
		        SELECT btrim(regexp_replace(lower(label), '[^a-z0-9]+', ' ', 'g')) AS phrase
		    ) AS normalized
		    WHERE length(replace(phrase, ' ', '')) >= $2
		      AND position(' ' || phrase || ' ' IN $1) > 0
		    ORDER BY match_length DESC, is_canonical DESC
		    LIMIT 1
		) AS best_mention
		WHERE status = 'current'
		  AND (cardinality($3::text[]) = 0 OR scope_key = ANY($3::text[]))
		  AND `+projectClause(4)+`
		ORDER BY best_mention.match_length DESC, best_mention.is_canonical DESC, nodes.id
		LIMIT 32`, padded, minLen, scope.arg(), wall.arg())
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

// NodeHit is a node plus its cosine distance to a query embedding.
type NodeHit struct {
	Node     model.Node
	Distance float64
}

// FindSimilarNodes returns the k current nodes whose summary_embedding is
// nearest to emb by cosine distance, restricted to the given scope filter (an
// empty filter spans all scopes).
func FindSimilarNodes(ctx context.Context, db DBTX, emb []float32, k int, scope ScopeFilter, wall Wall) ([]NodeHit, error) {
	return findSimilarNodes(ctx, db, emb, k, scope, wall, "summary_embedding")
}

// FindSimilarNodeNames ranks current nodes by their name embedding in the same scope as summary search.
func FindSimilarNodeNames(ctx context.Context, db DBTX, emb []float32, k int, scope ScopeFilter, wall Wall) ([]NodeHit, error) {
	return findSimilarNodes(ctx, db, emb, k, scope, wall, "name_embedding")
}

// column is a fixed embedding column selected by the callers above.
func findSimilarNodes(ctx context.Context, db DBTX, emb []float32, k int, scope ScopeFilter, wall Wall, column string) ([]NodeHit, error) {
	vec := pgvector.NewHalfVector(emb).String()
	rows, err := db.Query(ctx, `
		SELECT `+nodeCols+`, (`+column+` <=> $1::halfvec)::float8 AS distance
		FROM nodes
		WHERE status = 'current' AND `+column+` IS NOT NULL
		  AND (cardinality($3::text[]) = 0 OR scope_key = ANY($3::text[]))
		  AND `+projectClause(4)+`
		ORDER BY `+column+` <=> $1::halfvec
		LIMIT $2`, vec, k, scope.arg(), wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []NodeHit
	for rows.Next() {
		var (
			h       NodeHit
			typ     *string
			status  string
			disc    []byte
			summary *string
			rollup  *string
		)
		if err := rows.Scan(&h.Node.ID, &h.Node.CanonicalName, &h.Node.Aliases, &typ, &status,
			&disc, &summary, &rollup, &h.Node.CreatedAt, &h.Node.LastConfirmedAt,
			&h.Node.Confirmations, &h.Distance); err != nil {
			return nil, err
		}
		if typ != nil {
			h.Node.Type = *typ
		}
		h.Node.Summary = deref(summary)
		h.Node.Rollup = deref(rollup)
		if err := decryptInto(&h.Node.Summary); err != nil {
			return nil, err
		}
		if err := decryptInto(&h.Node.Rollup); err != nil {
			return nil, err
		}
		h.Node.Status = model.Status(status)
		h.Node.Discriminators = decodeDiscriminators(disc)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
