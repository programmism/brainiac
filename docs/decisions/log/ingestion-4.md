# Decision log — Ingestion & connectors (4/4)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-07-02 — Decided: content is retained after a source file is deleted (#107 closed, not

built). Editing reconciles a source; deletion does not prune it — a memory persists even if the source
is gone. Documented in §7; drop content via `docker compose down -v` or targeted DB deletes.

### 2026-07-01 — Content-defined chunking (#99): replaced positional chunking with a Gear/FastCDC-style

rolling-hash chunker (`internal/chunk`, deterministic gear table, min/target/max bounds, cuts snapped to
the nearest line/word break, UTF-8 safe). Boundaries are now **content-defined and self-healing**, so an
edit near the top of a document only re-embeds the chunk(s) it touches — downstream boundaries
re-synchronize and their content hashes stay identical (skipped on reconcile), instead of the whole tail
cascading. Dropped the old size knob and overlap. Unit test proves an early insert changes ≤3 chunks;
DB test proves re-ingest re-embeds only the local region. (#99)

### 2026-07-01 — Ingestion quality (#81/#83): `chunkText` now splits oversized paragraphs on

**word/rune boundaries** (never mid-word or mid-rune) with a ~12% **overlap** (word-aligned) so
boundary-spanning facts stay retrievable. Density selector: `hasEntityLike` catches acronyms/identifiers
(`API`, `S3`, CamelCase) at the **first word** too; stop-words are **pluggable** via `WithStopwords`
(the seam for non-English corpora). (#81, #83)

### 2026-07-01 — Startup + connector resilience (#78/#79): `store.ConnectWithRetry` (exponential

backoff, 60s cap) so `cmd/http`/`cmd/mcp` wait for Postgres instead of crash-looping. The Notion `do`
now retries **429** honoring `Retry-After` (bounded). (#78, #79)

### 2026-07-01 — M5 (production readiness) started. Actualization + ingest resilience (#68/#72):

`Ingest` now reconciles **per document in one transaction** — unchanged chunks kept (by
`(hash)` for the source), edited-away/removed chunks **deleted** (`DeleteChunksBySourceURINotIn`), new
chunks inserted; so re-importing an edited doc no longer accumulates stale chunks. `source_modified_at`
is populated from the connector (Notion `last_edited_time`, Markdown mtime → `RawDoc.ModifiedAt`).
Embeddings computed outside the tx; the Ollama embedder retries transient failures with backoff
(`WithRetries`, default 3); a failed document is counted (`IngestStats.Failed`/`Deleted`) and skipped so
the run continues. Post-roadmap audit recorded in [docs/production-readiness.md](../../production-readiness.md)
(#68–#87). (#68, #72) One line per notable decision; link to the PR/issue.

### 2026-07-01 — Markdown connector + seams frozen (#31, M4 & roadmap complete):

`internal/plugins/markdown` implements `plugins.SourceConnector` over a folder of `.md`/`.markdown`
files (`markdown://<rel>` provenance). `kb import --source markdown --path <dir>`. Built as the
deliberate **second** connector — the `SourceConnector` interface fit both Notion and Markdown with no
changes, so the plugin seams are now declared **stable** (PRD §2.3, §20.4). Unit-tested against a temp
dir. (#31)

### 2026-07-01 — Notion connector (#19, ADR 0002 — M2 complete): `internal/plugins/notion`

implements `plugins.SourceConnector` over the Notion API — `Fetch` paginates `/v1/search`, recurses
page blocks (bounded), flattens rich-text → `RawDoc` (URL provenance + `page_id`/`last_edited_time`
locator); `Watch` emits upserts. Token via config `sources[].token` / `NOTION_TOKEN`. `kb import
--source notion` now runs the real ingest. Unit-tested against a mocked Notion API (pagination +
flattening). Live token/scope to verify at deploy time. (#19)

### 2026-07-01 — Ingest pipeline (#18): `Core.Ingest(connector, opts)` runs fetch → chunk → select →

embed → store per-chunk (PRD §8). Content-hash dedup skips unchanged chunks; Drop is discarded, Keep
stored hot, Queue stored cold (out of default search). `Core` now also holds a `plugins.Selector`
(interface — wired by clients as `density.New()`); `store.ChunkExistsByHash` added. DB-gated test
covers selection + idempotent re-ingest. (#18)

### 2026-07-01 — M2 started. Density selector (#17): `internal/plugins/density` implements

`plugins.Selector` — structural filter (empty/near-empty/short) + a no-LLM density heuristic
(content-word ratio, lexical diversity, entity-like + number signals) → keep/queue/drop with reversible
thresholds. Unit-tested. Wired into ingest next (#18). Transport + Notion paths resolved via ADRs
([0001](../0001-core-webui-transport.md), [0002](../0002-notion-ingestion-path.md); #32/#33).

### 2026-07-01 — M1 started. The four plugin interfaces + shared value types (`RawDoc`, `Change`,

`Entity`/`Relation`/`Extraction`, `Score`/`Decision`) landed in `internal/plugins`, with a generic
`Registry[T]` for config-by-name selection. Connectors use Go 1.23 range-over-func iterators
(`iter.Seq2`). No implementations yet (one per seam later). Fully unit-tested. (#7)
