# Decision log — Storage & scale (continued)

Part of the [decision log](INDEX-2.md). See [earlier entries](storage.md).

### 2026-07-15 — Per-namespace storage quotas (#186, part of #120)

A principal's namespace can cap
its row counts: `max_nodes` / `max_chunks` on the principal (0 = unlimited). Enforced in the core at write
time against the live count — `checkNodeQuota` before a *new* node in remember/link (so a link between two
existing nodes at cap still succeeds, only new endpoints count), `checkChunkQuota` in ingest *after* the
stale-chunk delete (a re-ingest that replaces content isn't wrongly rejected). Over-cap writes return
`ErrQuotaExceeded`. No principal or a 0 cap = unlimited (Layer 1 unchanged). **Rate limiting** (requests/s)
is deliberately out of scope here — it belongs at the proxy/middleware layer, orthogonal to the storage
quota; #186 covers the row-count half. DB-gated tests in `internal/core/quota_test.go`.

### 2026-07-15 — Migration numbering convention: next number = highest existing prefix + 1; never

reuse a prefix.** `0006_node_summary.sql` shipped alongside the pre-existing `0006_proposed_status.sql`
— two `0006_*` files. It *runs* (Migrate keys `schema_migrations` by full filename, and the two alter
independent objects), but a reused number is confusing and, worse, **unrenamable after shipping**: on
any DB that already recorded the file, renaming it makes Migrate re-run its `ADD COLUMN` and fail
"already exists". Concrete bite: a DB that had applied a superseded branch's `0007_node_summary.sql`
crash-looped on boot when main's `0006_node_summary.sql` tried to re-add the column; fixed by hand
(record `0006_node_summary` as applied, drop the stale `0007` row). **Rule going forward:** before
adding a migration, `ls internal/store/migrations/` and pick one past the highest numeric prefix — never
reuse a number, even across parallel branches (rebase/renumber before merge if two branches both grab N).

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
