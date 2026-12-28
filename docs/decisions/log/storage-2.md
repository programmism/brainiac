# Decision log — Storage & scale (continued)

Part of the [decision log](INDEX-2.md). See [earlier entries](storage.md).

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
