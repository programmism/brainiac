# Decision log — Storage & scale

Part of the [decision log](INDEX-2.md). Newest first. See [earlier entries](storage-2.md).
Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-28 — The reason is required by the core, not by one door

Every edge carries why + provenance + author; that triple is what makes this a memory of decisions
rather than a fact dump. The rule was enforced in exactly one place — the WebUI's HTTP route — while
the MCP `link` and `capture` tools and `kb link` went straight to `core.Link` and wrote reasonless
edges without complaint. An adapter deciding what a valid edge is also contradicts the core rule.

`core.Link` refuses it now, whitespace included. `Capture` refuses on the same check but *before* it
creates the endpoints — it creates them first, so validating only inside `Link` left a rejected
capture with two nodes behind it. That is why the check is a function and not two lines.

A plain error from the core falls through to a 500 whose message is replaced, so the refusal would
have turned a helpful 400 into "Internal Server Error". It carries `ErrInvalidInput`, which the server
answers as a bad request — the shape `ErrReservedRelation` already had, and `link requires from, to,
and type` now gets it too.

Operations that write edges directly — supersede, import, extract — do not go through `Link` and are
unaffected, as the spec promised. Five tests passed no reason while testing something else; each got
one, rather than the rule getting an exception. (#521)

### 2026-12-28 — A restore is rehearsed in a project of its own, and retention counts dumps

CI exercises the backup round trip on synthetic data every run, which proves the mechanism and says
nothing about whether a particular stand's dumps restore. Nobody had restored a real one, because
there was no safe way to: `restore.sh` called `docker compose` with no project, so from a stand's
directory it targeted the default project — the live database, in the stack that also runs the MCP
server. A drill through it would have overwritten the memory it was meant to protect.

`restore.sh` now takes `--project`, and the drill has a written recipe of its own
([docs/restore-drill.md](../../restore-drill.md)), on the pattern the eval stand already uses: its own
project, its own volume, the target confirmed before anything is piped in, and a teardown that names
the project so it cannot take the live stack with it. The script also reads `.env` before applying its
defaults — the other way round, a stand that renamed its database user had that setting silently
ignored.

Separately, retention counted files rather than dumps, so a truncated file from a failed run held a
slot and crowded out a real backup. It now counts only what clears the same size floor the sidecar and
its healthcheck use, and that floor became one knob instead of a number written in three places. A
file below the floor is left out of the pruning as well: retention manages backups, and removing
something that never was one is a separate, deliberate decision. Ordering moved from mtime to the
timestamp in the name, which a copy or a drill cannot rewrite.

That first went into `scripts/backup.sh` alone, while on a running stand the dumps come from the
`backup` sidecar, whose loop is inline in `docker-compose.yml` and still pruned by file count with the
keep number as a literal: the fix had landed everywhere but the path that runs. `BACKUP_MIN_BYTES` was
in its `find` expressions, not its `environment`, so "one knob" was not yet true either. Both fixed and
checked in the sidecar's own image: with sixteen dumps and two stubs, the two oldest dumps go and both
stubs stay — the fix cannot quietly perform the deletion still owed to its owner (#523).

What is still missing is a copy off the host: every dump lives on the disk it protects. That needs a
destination and credentials, which is an owner's call, not a code change. (#516, #517)

### 2026-12-25 — The backup sidecar keeps wall-clock time, not VM time (#497)

`pg_dump; sleep 86400` is not a daily backup on a laptop. Docker Desktop's VM stops counting while the
host sleeps, so the sleep measures awake-time: on the live stack the container had been up 6.9 days by
the wall clock and 38 hours by `/proc/uptime`, and the dumps came 4 and 5 days apart.

The loop now polls every `BACKUP_POLL_SEC` (3600) and dumps only when the newest good dump is older
than `BACKUP_MAX_AGE_MIN` (1380 min). The schedule lives in the files' mtimes, which are wall-clock, so
the cadence survives suspend, restarts and clock jumps, and a wake-up catches up within the hour. The
poll interval is a judgement call, not a free parameter: the healthcheck allows two hours past the cap,
so anything up to an hour leaves room for a catch-up that lands late in the window without flapping.
Nothing can dump a database on a sleeping machine — that gap is real and stays.

The same pass closed a quieter hole. `pg_dump | gzip > file` reports gzip's status, and `sh` has no
`pipefail`, so a dump that failed on an unreachable database still wrote a 20-byte file, logged
`wrote`, consumed a retention slot and passed the healthcheck. The dump now goes through
`pg_dump -Z 6` into a `.part` file, is checked with `gzip -t`, and is renamed only on success; the
healthcheck carries a `-size +200c` floor so a stub can never read as healthy. `scripts/backup.sh`
got the same temp-and-rename treatment, and the DR job in CI now asserts that a failed dump reports
failure and writes nothing usable.

### 2026-12-16 — A restatement is a confirmation, and it has a writer

`last_confirmed_at` on a node had no writer, so it sat empty on all but a handful of rows and no
freshness rule could read it. The missing step was never the column; it was expecting somebody to
confirm by hand.

Saving something memory already holds is the confirmation. `remember` on an existing node now bumps
`last_confirmed_at` and a new `confirmations` count, as a repeat `link` already did for the edge, which
also gained the count. The signal arrives on its own, costs a writer nothing, and tells a fact asserted
once from one asserted weekly.

A first save asserts and does not confirm: a new row has zero confirmations and no confirmation time.
Rows written before the count start at zero, which is what we actually know about them. Link does not
confirm its endpoints — the edge's own repeat is recorded, and counting the endpoints too would let
edge churn inflate the entities.

### 2026-12-16 — `asserted_at` on an edge, with its writer

An edge read out of a dated source states a fact from that date, not from the import's, and ageing
from the write time would call every backfilled claim fresh. Added `asserted_at` to `edges`, backfilled
from `created_at`. It is recorded, not yet read: the ageing sweep keeps its existing rule until the
rule that reads it lands.

It ships with its writer, which is the point: `link` always sets it — to the write time by default, or
to the date a caller names — so the column cannot become another field nobody fills. A repeat of an
existing edge is a confirmation, not a fresh claim, so it refreshes `last_confirmed_at` and leaves
`asserted_at` where it was; only a caller naming a date corrects it. Exposed on the MCP `link` tool and
`kb link --asserted-at`, both RFC 3339, and a malformed value is rejected rather than quietly recorded
as now.

### 2026-12-10 — Rebuild node vectors from stored summaries

`kb reembed --nodes` refreshes summary vectors using the configured document embedding path,
including its task prefix, so legacy vectors can be refreshed after a model or prefix change.
Run `kb reembed` separately for chunks. The node pass writes only vectors and skips any row
whose summary changed during embedding. Rows without a stored summary keep their existing
vectors because there is no source text to rebuild them from.

### 2026-07-19 — Declarative table partitioning rejected; keep partial indexes + compaction (#418, scale

P2).** Investigated true `nodes`/`edges` partitioning by `status` and found it breaks a core invariant on
each table (both Postgres limitations, not effort): (1) a partitioned `nodes` can't keep `nodes.id`
table-level unique, so the `edges→nodes` **FK can't be enforced**; (2) the "one current edge per
(from,to,type)" **partial** unique index can't be a parent-level index on a partitioned `edges`, so
`InsertEdge`'s atomic `ON CONFLICT … WHERE status='current'` upsert (the idempotency behind `link`)
**breaks**. Partitioning and "keep integrity + the atomic edge upsert" are mutually exclusive here. The
practical goal is already met without compromise by #230 (current-tier partial indexes → small hot index)
+ #385 (`kb compact` → reclaim heap bloat). Decision recorded in **ADR 0004**; at genuinely huge history
(≫10M rows) the sound path is app-level `*_archive` tables + `UNION` in the history read paths, not
partitioning. `kb partition` is **not** added; #418 closed as superseded.

### 2026-07-18 — `kb compact` maintenance command; declarative partitioning deferred (#385, scale P2)

#385 asked for current/historical table partitioning to bound heap bloat. A full declarative-partition
conversion is a table rewrite whose real risk is *correctness* (faithfully recreating every index, unique
constraint, and FK — a partitioned table also forces the partition key into every unique index), not data
size — and #230's current-tier partial indexes already keep the hot path small. So at the current scale
the rewrite is high-risk / low-value. Shipped instead a safe, verifiable slice: `kb compact` reports the
current vs historical split and runs a plain (non-blocking) `VACUUM (ANALYZE)` on chunks/nodes/edges to
reclaim the dead-tuple space superseded rows leave behind and refresh planner stats — good to run after
`sweep-retention`. `store.VacuumAnalyze` uses the simple query protocol (VACUUM can't run in pgx's
extended-protocol implicit transaction). True declarative partitioning is deferred to #418 — a
maintenance-window rewrite to revisit only when the historical tail is large (10M+ rows).

### 2026-07-18 — Current-tier partial indexes to cap the hot working set (#230, scale P1 — safe slice)

Supersession never deletes (status flips `current`→`historical` and the row stays), so the full
`edges_from_idx`/`edges_to_idx` (0001) and `nodes_project_idx` (0011) index every historical/proposed row
too and grow without bound — while almost every read wants only the current tier (graph traversal
`(from_id=$1 OR to_id=$1) AND status='current'`, consolidation's `from_id=$1 AND status='current'`, the
current-node scan in `ListGraph`). Migration 0019 adds **partial** indexes `WHERE status='current'` on
`edges.from_id`, `edges.to_id`, `nodes.project`, so the hot index stays the size of *live* memory
regardless of history depth. Also indexed `superseded_at WHERE NOT NULL` on both tables (historical rows
only) for as-of reconstruction (#200) and the retention sweep (#363). Additive — the full indexes remain
for all-status paths (erase, as-of over historical); the planner picks the smaller partial index for
current-filtered queries. Plain `CREATE INDEX` (not `CONCURRENTLY`, illegal inside `applyOne`'s
BEGIN/COMMIT) — a brief lock, fine for an expand migration at boot on a fresh/small DB. Real declarative
table partitioning (current/historical split) needs a table rewrite / `pg_partman`, too risky to
auto-apply at boot — follow-up #385.

### 2026-07-18 — On-demand cold-tier search (#365, scale P2)

#231 archives aged chunks to the cold tier
but `SearchChunks`/`SearchChunksLexical` hard-coded `tier = 'hot'`, so cold content was unsearchable without
re-promotion. Threaded an `includeCold` flag through `core.Search` → `hybridSearch` → both store search
funcs (a `tierPredicate` helper drops the hot filter when set), so an operator can search the archive
on-demand — a **sequential scan, no vector index, documented as slower** (the cold tier has no HNSW). Recall
stays hot-only. Surfaced via `kb search --include-cold`, the MCP `search` tool's `include_cold` arg, and
`GET /api/search?include_cold=true`; results already carry `tier`, and the CLI tags cold hits `[cold]`.
DB-gated test (a demoted chunk is invisible to the default search but returned, tagged cold, with
include-cold). An optional cold HNSW index (queryable cold without a scan, at RAM cost) stays a noted
future option in #365's thread.

### 2026-07-18 — Automated hot→cold demotion policy (#231, scale P2)

Tiering was promote-only —
`SetChunkTier` existed but nothing auto-demoted, so the hot vector index only ever grew (against the §9 ★
RAM ratio). Added an **opt-in, age-based** policy: `store.DemoteStaleHotChunks(olderThan)` +
`core.SweepColdTier(maxHotAge)` archive hot chunks created before the window to cold, exposed as
`kb sweep-tiers` (run periodically on a large KB). Config `tiering.max_hot_age` (Go duration, env
`TIERING_MAX_HOT_AGE`; empty/0 = disabled, validated positive). Demoted chunks **keep their text +
embedding** and leave only the default hot search path — cold is **archival, re-promotable**, not deleted.
Audited (`sweep_cold_tier`). DB-gated test (a backdated chunk demotes, a recent one stays hot, and the
demoted chunk drops out of hot search). The **on-demand cold-search path** (query the archive when hot
misses) is the follow-up #365; cold remains reachable today via re-promotion / a reindex that includes it.

### 2026-07-18 — HNSW build params as config + online reindex (#233, scale P2)

Both HNSW indexes were
created in migrations with pgvector's defaults (`m=16`, `ef_construction=64`), which under-build recall at a
10M+ tier — and the params are baked into `CREATE INDEX`, unreadable from runtime config. Added
`index.hnsw_m` / `index.hnsw_ef_construction` config (env `HNSW_M` / `HNSW_EF_CONSTRUCTION`, validated to
pgvector's ranges m∈[2,100], ef_construction∈[4,1000] and ef_construction ≥ 2·m) plus a `kb reindex`
command backed by `store.ReindexHNSW`, which rebuilds both indexes **online** (`CREATE INDEX CONCURRENTLY`
a replacement → `DROP` old → `RENAME`), so search never runs unindexed and no write lock is taken. Since
historical migrations can't be re-parametrized, reindex is the apply path; `REINDEX` alone keeps the old
params, so it's only for *changing* them. Idempotent (drops a leftover temp first) and preserves the
partial-index predicates (`tier='hot'`, `status='current'`). DB-gated store test (reloptions reflect the
new params on both indexes; the `WHERE` predicate survives) + config validation test.

### 2026-07-18 — Incremental per-namespace usage counters (#229, scale P1)

`checkNodeQuota` /
`checkChunkQuota` ran `SELECT count(*) WHERE project = $1` on *every* write — a filtered aggregate whose
cost grows with the namespace even with the `project` index (#226). Added a `namespace_usage(project,
nodes, chunks)` table maintained in-transaction by statement-level triggers (with transition tables, so a
bulk delete is one grouped update, not N) on `nodes`/`chunks` INSERT/DELETE plus UPDATE (a disambiguate
re-scope moves a row's generated `project`; Postgres forbids a column list alongside transition tables, so
the UPDATE trigger fires on every update but `HAVING sum(delta) <> 0` makes an update that doesn't move
`project` a no-op that never touches the counter). The quota check is now a
primary-key lookup (`store.NamespaceUsage`), reading the caller's own uncommitted inserts inside a link tx
so the two-endpoint case still counts correctly. Because the triggers mirror row INSERT/DELETE exactly, the
counters stay equal to `count(*)` across every code path (remember/ingest/merge/split/prune/handoff);
`count(*)` stays the source of truth for the migration backfill and a reconciliation assertion. The handoff
emptiness precondition keeps using the authoritative `count(*)`. DB-gated store test (insert/delete/
re-scope/bulk-delete/backfill all match `count(*)`); the existing `quota_test.go` covers enforcement. All
test truncations now reset `namespace_usage` too (TRUNCATE doesn't fire the DELETE triggers).

### 2026-07-17 — Postgres tuning-at-scale guide (#232, scale P2)

`pgxpool` was fully defaulted and
there was no guidance for the churn Brainiac generates. Added a **"Tuning Postgres at scale"** section to
`operations.md`: (1) **autovacuum** — supersede/merge flip rows `current→historical` and ingest deletes
stale chunks, so per-table `autovacuum_vacuum_scale_factor = 0.05` on `chunks`/`nodes`/`edges` keeps dead
tuples in check; (2) **HNSW maintenance** — `REINDEX INDEX CONCURRENTLY` the partial hot-tier/summary
vector indexes after big re-embeds, watching `brainiac_vector_index_bytes` vs the ★ ½-RAM ratio; (3)
**PITR** — `wal_level`/`archive_mode`/`archive_command` + `pg_basebackup` for point-in-time recovery beyond
the daily `pg_dump`. The **pool-sizing** and **PgBouncer** knobs from #232 were documented with #253
(managed-postgres.md, `pool_max_conns` in the DSN). Docs only.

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
