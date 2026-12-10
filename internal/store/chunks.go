// Chunk storage and retrieval: insert, dedupe by hash, vector and lexical search.

package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"

	"github.com/programmism/brainiac/internal/model"
)

// InsertChunk inserts a chunk and fills in its generated ID and CreatedAt. The
// embedding is sent as text and cast to halfvec, avoiding a type registration
// that would fail before the vector extension exists.
func InsertChunk(ctx context.Context, db DBTX, c *model.Chunk) error {
	locator, err := marshalJSON(c.SourceLocator)
	if err != nil {
		return err
	}
	tier := c.Tier
	if tier == "" {
		tier = model.TierHot
	}
	disc := c.Discriminators
	if disc == nil {
		disc = map[string]string{}
	}
	discJSON, err := json.Marshal(disc)
	if err != nil {
		return err
	}
	trust := c.Trust
	if trust == "" {
		trust = model.TrustTrusted // matches the column default; core sets it explicitly
	}
	// Optional app-level encryption of the stored text (#377); no-op when the key
	// is unset. content_hash + embedding are already computed from plaintext.
	storedText, err := encryptText(c.Text)
	if err != nil {
		return err
	}
	scopeKey := model.ScopeKey(c.Discriminators)
	// Dedup is enforced at the schema level on (content_hash, scope_key, trust)
	// (#393) — the same key the reconcile dedups on (#389) — so identical content in
	// one scope+trust is stored once, whatever source it came from.
	err = db.QueryRow(ctx, `
		INSERT INTO chunks (text, embedding, source_uri, source_locator, quality_score, tier, content_hash, source_modified_at, discriminators, scope_key, trust)
		VALUES ($1, $2::halfvec, $3, $4::jsonb, $5::real, $6, $7, $8, $9::jsonb, $10, $11)
		ON CONFLICT (content_hash, scope_key, trust) WHERE content_hash IS NOT NULL DO NOTHING
		RETURNING id, created_at`,
		storedText, encodeVec(c.Embedding), c.SourceURI, locator, c.QualityScore,
		string(tier), nullStr(c.ContentHash), c.SourceModifiedAt, discJSON, scopeKey, trust,
	).Scan(&c.ID, &c.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Content already stored in this scope + trust — possibly under a different
		// source (a concurrent insert that raced the reconcile's dedup). Reuse the
		// existing chunk and record this source's membership so provenance stays
		// complete (#244/#393).
		id, ok, lerr := ChunkIDByHashScoped(ctx, db, c.ContentHash, scopeKey, trust)
		if lerr != nil {
			return lerr
		}
		if !ok {
			return nil
		}
		c.ID = id
		return RecordChunkSource(ctx, db, id, c.SourceURI)
	}
	if err != nil {
		return err
	}
	// Record multi-source provenance (#244): the chunk belongs to this source.
	return RecordChunkSource(ctx, db, c.ID, c.SourceURI)
}

// ChunkExistsByHash reports whether a chunk with the given content hash is
// already stored — used for dedup and change detection during ingest.
func ChunkExistsByHash(ctx context.Context, db DBTX, hash string) (bool, error) {
	var exists bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM chunks WHERE content_hash = $1)`, hash).Scan(&exists)
	return exists, err
}

// ChunkIDByHashScoped returns the id of a stored chunk with the given content hash
// within the same identity scope AND trust level (false if none). Global content
// dedup (#389) uses it to reuse an existing chunk across sources — recording the
// new source's membership instead of re-embedding identical content. It is scoped
// by scope_key so content never leaks across the per-project isolation wall (#120),
// and by trust so untrusted content never reuses (and inherits the posture of) a
// trusted chunk (#273) — different scope or trust means a genuinely distinct chunk.
func ChunkIDByHashScoped(ctx context.Context, db DBTX, hash, scopeKey, trust string) (string, bool, error) {
	var id string
	err := db.QueryRow(ctx,
		`SELECT id FROM chunks WHERE content_hash = $1 AND scope_key = $2 AND trust = $3 LIMIT 1`,
		hash, scopeKey, trust).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// SearchChunks returns the k nearest chunks to embedding by cosine distance, with
// provenance. By default only the hot (HNSW-indexed) tier is searched; includeCold
// also scans cold-tier chunks (#365) — a sequential scan with no vector index, so
// noticeably slower, for the on-demand "search the archive too" path.
func SearchChunks(ctx context.Context, db DBTX, embedding []float32, k int, scope ScopeFilter, wall Wall, includeCold bool) ([]model.ChunkHit, error) {
	vec := pgvector.NewHalfVector(embedding).String()
	rows, err := db.Query(ctx, `
		SELECT id, text, source_uri, source_locator, quality_score::float8, tier,
		       content_hash, created_at, source_modified_at, discriminators, trust,
		       (embedding <=> $1::halfvec)::float8 AS distance
		FROM chunks
		WHERE `+tierPredicate(includeCold)+`embedding IS NOT NULL
		  AND (cardinality($3::text[]) = 0 OR scope_key = ANY($3::text[]))
		  AND `+projectClause(4)+`
		ORDER BY embedding <=> $1::halfvec
		LIMIT $2`, vec, k, scope.arg(), wall.arg())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []model.ChunkHit
	for rows.Next() {
		var (
			h           model.ChunkHit
			locator     []byte
			tier        string
			contentHash *string
			disc        []byte
		)
		if err := rows.Scan(&h.ID, &h.Text, &h.SourceURI, &locator, &h.QualityScore, &tier,
			&contentHash, &h.CreatedAt, &h.SourceModifiedAt, &disc, &h.Trust, &h.Distance); err != nil {
			return nil, err
		}
		h.HasDistance = true
		if err := decryptInto(&h.Text); err != nil {
			return nil, err
		}
		h.Tier = model.Tier(tier)
		h.Scope = model.ScopeLabel(decodeDiscriminators(disc))
		if contentHash != nil {
			h.ContentHash = *contentHash
		}
		if len(locator) > 0 {
			if err := json.Unmarshal(locator, &h.SourceLocator); err != nil {
				return nil, err
			}
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// tierPredicate returns the SQL restricting a chunk search to the hot tier, or ""
// (no tier restriction — hot + cold) when includeCold is set (#365). It always
// ends with "AND " so it can prefix another condition.
func tierPredicate(includeCold bool) string {
	if includeCold {
		return ""
	}
	return "tier = 'hot' AND "
}

// SearchChunksLexical returns up to k full-text matches within maxDistance of the
// query embedding. It ranks eligible matches by ts_rank and uses the same scope,
// wall and tier restrictions as the vector path.
func SearchChunksLexical(ctx context.Context, db DBTX, query string, embedding []float32, maxDistance float64, k int, scope ScopeFilter, wall Wall, includeCold bool) ([]model.ChunkHit, error) {
	vec := pgvector.NewHalfVector(embedding).String()
	rows, err := db.Query(ctx, `
		SELECT id, text, source_uri, source_locator, quality_score::float8, tier,
		       content_hash, created_at, source_modified_at, discriminators, trust,
		       (embedding <=> $5::halfvec)::float8 AS distance
		FROM chunks
		WHERE `+tierPredicate(includeCold)+`tsv @@ plainto_tsquery('english', $1)
		  AND (cardinality($3::text[]) = 0 OR scope_key = ANY($3::text[]))
		  AND `+projectClause(4)+`
		  AND (embedding <=> $5::halfvec) <= $6::float8
		ORDER BY ts_rank(tsv, plainto_tsquery('english', $1)) DESC
		LIMIT $2`, query, k, scope.arg(), wall.arg(), vec, maxDistance)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hits []model.ChunkHit
	for rows.Next() {
		var (
			h           model.ChunkHit
			locator     []byte
			tier        string
			contentHash *string
			disc        []byte
		)
		if err := rows.Scan(&h.ID, &h.Text, &h.SourceURI, &locator, &h.QualityScore, &tier,
			&contentHash, &h.CreatedAt, &h.SourceModifiedAt, &disc, &h.Trust, &h.Distance); err != nil {
			return nil, err
		}
		h.HasDistance = true
		h.Tier = model.Tier(tier)
		h.Scope = model.ScopeLabel(decodeDiscriminators(disc))
		if contentHash != nil {
			h.ContentHash = *contentHash
		}
		if len(locator) > 0 {
			if err := json.Unmarshal(locator, &h.SourceLocator); err != nil {
				return nil, err
			}
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}
