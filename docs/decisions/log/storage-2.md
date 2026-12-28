# Decision log — Storage & scale (continued)

Part of the [decision log](INDEX-2.md). See [earlier entries](storage.md).

### 2026-07-01 — Edge uniqueness (#71): migration 0003 adds a partial unique index on current edges

`(from_id,to_id,type) WHERE status='current'` (dedups any pre-existing first). `InsertEdge` is now an
**upsert** — a repeated `link` refreshes the rationale/provenance instead of creating a duplicate.
`RepointEdges` (merge) is conflict-safe: colliding edges are marked historical rather than duplicated.
DB-gated test: re-linking returns the same edge id and refreshes `why`. (#71)

### 2026-07-01 — Storage optimizations (#30): `Core.Reembed` rebuilds every chunk's vector from stored

raw text (the embedding-model-upgrade path, no source re-read — §13.5), exposed as `kb reembed`.
`Core.SetChunkTier` moves chunks hot↔cold (cold excluded from default search — §13.4). Quantization
progression (halfvec→int8→binary) is documented in [ADR 0003](../0003-cold-tier-at-scale.md);
schema is already `halfvec`. DB-gated tests (reembed lowers distance; cold hidden from search). (#30)

### 2026-07-01 — Backups (#28): `scripts/backup.sh` (gzipped `pg_dump --clean` through the `db`

container, retention `BACKUP_RETENTION`=14) + `scripts/restore.sh` (confirmed restore) +
`docs/operations.md` runbook (daily cron). One DB → one consistent snapshot covers graph + vectors +
provenance (§16). (#28)

### 2026-07-01 — Core schema (`chunks`/`nodes`/`edges`, halfvec(768), HNSW on hot chunks) + a tiny

embedded forward-only migration runner (`internal/store`) landed; `kb migrate` wired; validated in CI
against the pgvector service (local `go test` skips without `DATABASE_URL`). Chose a ~60-LOC runner
over goose — no external migration dep, forward-only matches our stable-schema stance. Added pgx as
the only DB dependency. (#4)

### 2026-07-01 — Data-access layer (#9, PR mislabeled as #8): domain types in `internal/model` (Chunk/Node/Edge); repository

functions in `internal/store` (InsertChunk, SearchChunks by cosine, InsertNode, GetNodeByCanonicalName,
InsertEdge, ListEdgesFrom) taking a `DBTX` (pool or tx), plus `WithTx` for atomic writes. Embeddings
sent as text + `::halfvec` cast (no type registration — avoids the fresh-DB boot chicken-egg). Numerics
cast to `float8` on read to keep pgx scans simple. DB-gated test (CI) covers insert/search/traverse/
rollback; added pgvector-go. (#8)
