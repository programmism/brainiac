# Operations: backup & restore

Brainiac stores everything — the graph, vectors, and provenance — in **one Postgres**, so a single
`pg_dump` is a complete, consistent backup (SYSTEM.md §16). No cross-store sync to coordinate.

For the retrieval-quality run on an isolated stand, see [eval.md](eval.md).

## Backup
```bash
./scripts/backup.sh            # → backups/brainiac-<UTC-stamp>.sql.gz
```
- Uses `pg_dump --clean --if-exists -Z 6` through the `db` container, so pg_dump compresses its own
  output and its exit status is the one that counts. The dump lands in a `.part` file and is renamed
  only after `gzip -t` passes — a failed dump leaves nothing behind rather than a truncated stub.
- Retention: keeps the newest `BACKUP_RETENTION` dumps (default 14).

### Schedule (daily)
Either a host cron:
```cron
0 2 * * * cd /path/to/brainiac && ./scripts/backup.sh >> backups/backup.log 2>&1
```
…or the bundled `backup` sidecar, which `docker compose up` already starts. It keeps the newest 15
dumps in `./backups` and takes a new one whenever the newest good dump is older than
`BACKUP_MAX_AGE_MIN` (default 1380, i.e. 23 hours).

The sidecar re-checks that age every `BACKUP_POLL_SEC` (default 3600) rather than sleeping a day
between dumps. On a laptop the Docker VM stops counting while the host sleeps, so a day-long `sleep`
drifts into four- and five-day gaps; polling against file mtimes keeps the cadence on wall-clock time
and catches up within the hour of the host waking. The healthcheck allows two hours past the cap, so
a catch-up that lands late in the poll window never shows as unhealthy. Dumps still only happen while
the host is awake — nothing can dump a database on a sleeping machine.

## Restore
**Destructive** — replaces the current database contents.
```bash
./scripts/restore.sh backups/brainiac-<stamp>.sql.gz          # prompts for confirmation
./scripts/restore.sh --force backups/brainiac-<stamp>.sql.gz  # unattended (DR scripts)
```
The script pipes the dump into `psql` in the `db` container of the default compose project, or of
`--project NAME`. After a restore the app picks up the data immediately (schema + vectors + graph all
came from the one dump). A dump nobody has restored is a hope rather than a backup, so rehearse one in
a project of its own: [docs/restore-drill.md](restore-drill.md).

## Notes
- Store backups off-box (e.g. sync `backups/` to object storage) for real disaster recovery.
- `pgvector` data (halfvec embeddings) is included in the dump — no separate vector export needed.
- For point-in-time recovery (PITR) at larger scale, enable WAL archiving on Postgres; the daily dump is
  the simple default for the prototype/team tier.

## Hot / cold tiering (#231)

The hot tier is HNSW-indexed and searched; cold is an archive (no vector index, not
in the default search path). Content is promoted to hot on ingest by the density
selector. On a large KB, cap the hot tier so its index stays within RAM (the §9 ★
ratio) with an **opt-in age-based demotion**: set `tiering.max_hot_age`
(env `TIERING_MAX_HOT_AGE`, a Go duration like `4320h` = 180d) and run periodically:

```bash
kb sweep-tiers      # archives hot chunks older than max_hot_age to cold
```

Demoted chunks keep their text + embedding — cold is **archival and re-promotable**
(`SetChunkTier` / a reindex), not deleted. It's a no-op until `max_hot_age` is set.

Cold content is out of the default search path but can be searched **on demand**
(#365) — `kb search --include-cold`, the MCP `search` tool's `include_cold` arg, or
`GET /api/search?include_cold=true`. This is a sequential scan (the cold tier has no
vector index), so it's noticeably slower; use it as a fallback when the hot search
misses. Cold hits are tagged `[cold]`.

## Retention of historical rows (#363)

Supersede/merge keep the old node/edge as history ("why we changed our minds"),
which is valuable but grows forever. Optionally bound it: set `retention.max_age`
(env `RETENTION_MAX_AGE`, a Go duration like `8760h` = 1y) and run periodically:

```bash
kb sweep-retention   # hard-deletes historical rows older than max_age
```

It only touches **historical** (superseded) rows whose valid-time is known and
older than the window — **current** memory is never affected, and a historical
node still referenced by an edge is kept until its edges age out. No-op until
`max_age` is set. At-rest encryption is tracked in #371.

## Right-to-erasure (#272)

Supersede/merge keep history; for a GDPR erasure you need a real delete. Hard-delete
at fact granularity with:

```bash
kb erase --node <id>        # an entity and all its edges
kb erase --source <uri>     # every chunk + edge from a document
# add --force to skip the confirmation prompt (unattended)
```

This is irreversible (no history row is kept) and audited (`erase_node` / `erase_source`
in the audit log). `--node` respects the Layer-2 wall (a principal can only erase
its own namespace); `--source` is an operator action. It is intentionally not an
MCP tool, so an agent can't erase mid-conversation. Retention-policy auto-purge and
at-rest encryption are tracked in #363.

## Updating safely (#261)

Migrations are **forward-only** (no down scripts) and run **automatically when the app boots**. That's what
keeps deploys one-command — but it means the moment a new image starts, the schema is migrated and there is
no in-app way back. So always **snapshot before you migrate**:

```bash
make update            # or: ./scripts/update.sh
```

`update.sh` (1) takes a pre-migrate `pg_dump` into `backups/pre-update/`, (2) `docker compose pull` + `up -d`
(the new binary runs pending migrations on boot), then (3) waits for `/brainiac healthcheck`. If the app
doesn't come up healthy it prints a rollback recipe (it does **not** auto-roll-back — a half-applied change
may need a look first): re-pin the previous `BRAINIAC_VERSION`, `restore.sh --force` the pre-migrate dump,
`up -d`.

**The pin lives in `.env`, so `brainiac update` writes it there.** The updater exports
`BRAINIAC_VERSION` for the `up -d` it runs, and that export dies with the process: without the file
being written, the next ordinary `docker compose up -d` reads the old pin back and silently puts the
stand on the previous image, while the checkout sits on the new tag saying all is well. `update` now
calls `scripts/pin-version.sh` once the new image is healthy, and again on the "already up to date"
path, so running `update` a second time repairs a file that drifted. A rollback deliberately leaves
`.env` alone: the pin happens only after the health gate, so on that path the file still names what is
running. The script is usable on its own — `scripts/pin-version.sh v1.2.3 [env-file]` — which
is what the rollback recipe above means by re-pinning (#515).

### Expand / contract migration discipline

Because an old binary may briefly run against the new schema (rolling restart) and a rollback restores the
*old* binary against the *migrated* schema, every migration must be **backward-compatible with the previous
release**. Split any breaking change across two releases:

- **Expand (release N):** only *additive*, nullable/defaulted changes — add a column/table/index, backfill,
  start writing both old and new shapes. The prior binary keeps working because nothing it reads was removed
  or made stricter.
- **Contract (release N+1):** once every running binary is on N, remove the old column, add the `NOT NULL`,
  drop the compatibility shim. Never drop or rename a column, nor add a `NOT NULL` without a default, in the
  same release that starts using it.

This is what makes the snapshot a genuine rollback point rather than a one-way door.

## Tuning Postgres at scale (#232)
The defaults are sized for the prototype/team tier. As the corpus and write rate
grow, three knobs matter. (For pointing at a **managed** Postgres and connection
pooling, see [managed-postgres.md](managed-postgres.md).)

**Autovacuum for churn.** Brainiac's write pattern creates dead tuples faster than a
typical app: supersede/merge **flip rows** `current → historical` (not deletes, but
updates), and the ingest reconcile **deletes** stale chunks. Make autovacuum keep up
on the hot tables — per-table so you don't disturb the whole cluster:

```sql
ALTER TABLE chunks SET (autovacuum_vacuum_scale_factor = 0.05, autovacuum_analyze_scale_factor = 0.02);
ALTER TABLE nodes  SET (autovacuum_vacuum_scale_factor = 0.05);
ALTER TABLE edges  SET (autovacuum_vacuum_scale_factor = 0.05);
```

(The default `0.2` scale factor waits until 20% of a table is dead — too lax for
churny tables; `0.05` vacuums at 5%.)

### Rebuild embeddings

After changing the embedding model or its document prefix, use the same embedding configuration
as the app and run both commands to refresh the corpus:

```bash
kb reembed           # chunks, from stored raw text
kb reembed --nodes   # nodes, from stored names, types, aliases, and summaries
```

After upgrading to the name embedding schema, run `kb reembed --nodes` to backfill existing nodes.
In Compose, use `docker compose exec app /kb reembed --nodes`. The command reports name and summary
updates separately. If it stops early, rerun it with the same configuration. A stub without a
summary gets a name vector. Any legacy summary vector on that stub is preserved.

### Vector index maintenance

The chunk vector index covers the hot tier. The name and summary vector indexes cover current nodes.
Heavy re-embedding or tier changes can bloat the indexes and affect recall. After a large
backfill or re-embed, rebuild without taking a write lock:

```sql
REINDEX INDEX CONCURRENTLY chunks_embedding_hot_idx;
REINDEX INDEX CONCURRENTLY nodes_summary_embedding_idx;
REINDEX INDEX CONCURRENTLY nodes_name_embedding_idx;
```

**HNSW build parameters (#233).** The indexes ship with pgvector's defaults
(`m=16`, `ef_construction=64`). Ahead of a large (10M+) tier, a denser graph
recalls better — raise them via config (`index.hnsw_m` / `index.hnsw_ef_construction`,
or env `HNSW_M` / `HNSW_EF_CONSTRUCTION`; `ef_construction` must be ≥ `2·m`) and
apply with:

```bash
kb reindex   # or: docker compose exec app /kb reindex
```

`reindex` rebuilds the vector indexes **online** (`CREATE INDEX CONCURRENTLY` → drop →
rename), so search keeps serving throughout. `REINDEX` alone rebuilds with the
*existing* params, so use `kb reindex` when you're *changing* `m`/`ef_construction`.
A higher `m`/`ef_construction` costs build time and index size (watch the ½-RAM
ratio below).

Watch `brainiac_vector_index_bytes` vs container RAM (the ★ ratio, §9 / alert
`BrainiacVectorIndexExceedsHalfRAM`) — when the index outgrows ~½ RAM, query p95
rises as it spills; raise memory or shrink the hot tier.

**Point-in-time recovery (PITR).** The daily `pg_dump` (below) is the simple default
and restores to the last snapshot. For finer recovery on self-hosted Postgres,
enable **WAL archiving** and base backups:

```
# postgresql.conf
wal_level = replica
archive_mode = on
archive_command = 'test ! -f /archive/%f && cp %p /archive/%f'   # ship WAL off-box
```

Take a `pg_basebackup -D /base -Ft -z` periodically; restore by unpacking the base
backup + replaying archived WAL to a `recovery_target_time`. Managed Postgres does
all of this for you (see managed-postgres.md).

## Monitoring & alerts (#264)
The app exposes Prometheus metrics at `/metrics` (per-route latency + error counts,
graph-health gauges, container memory, vector-index size). Ship-ready alerting
rules and a per-alert **runbook** live under `deploy/monitoring/`:

- [`brainiac.rules.yml`](../deploy/monitoring/brainiac.rules.yml) — alerts (down,
  5xx rate, search p95, index-exceeds-½-RAM, memory-near-limit, stale-edges).
- [`prometheus-scrape.yml`](../deploy/monitoring/prometheus-scrape.yml) — scrape +
  `rule_files` wiring.
- **[runbook.md](runbook.md)** — what each alert means and the first response.

⚠️ `/metrics` is unauthenticated and at the server root — scrape it over the
internal network, never expose it publicly.
