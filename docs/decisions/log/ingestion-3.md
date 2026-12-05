# Decision log — Ingestion & connectors (3/4)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-07-18 — Structure-aware chunking: don't split code fences / tables (#242, ingestion P1)

One
CDC chunker cut everything by rolling-hash boundaries, so a fenced code block or a Markdown table straddling
a cut was halved mid-structure — mangling both its rendering and its embedding. The chunker now computes the
document's **atomic regions** (fenced ```` ``` ````/`~~~` blocks — including unterminated ones, to EOF — and
runs of ≥2 pipe rows) as a pure function of content, and `avoidSplit` reroutes any cut that lands inside
one: keep the block whole when `[start,block_end] ≤ maxSize`, else cut *before* the block so it begins the
next chunk (its own shot at staying whole); only a block that both starts the chunk and exceeds `maxSize` is
split. The `maxSize` core bound is therefore unchanged, so overlap/size invariants and the self-healing
property all hold. Pure chunk unit tests (region detection incl. tables/unterminated fences, a fence and a
table kept whole across a multi-chunk split, determinism). Deferred to #350: dedicated code-by-symbol and
table-by-row chunkers + per-source Selection strategy routing (this slice keeps blocks intact but doesn't
yet chunk *within* a large code file by symbol).

### 2026-07-18 — Passage-level provenance (#243, ingestion P1)

A chunk's `source_locator` carried only
the document-level pointer (path / page id), so a citation could name the doc but not *where in it*. The
chunker now exposes `SplitWithProvenance` — same overlapped chunk text as `Split` (so content hashes /
reconcile are unchanged), plus each chunk's **byte offset** (its content-defined core's untrimmed start in
the normalized text) and the **nearest preceding Markdown heading** (`precedingHeading`/`atxHeading`).
`ingestDoc` stamps these per chunk into `source_locator` (`char_offset` + `heading`, merged over the doc
locator, copied so chunks don't alias the shared map), so search/recall hits point at a passage/section.
Pure chunk unit tests (offsets increase, text matches `Split` 1:1, heading detection incl. indented /
closing-`#` / too-many-`#`) + a DB-gated ingest test (stored chunks carry `char_offset` and the section
heading). Block/offset anchors for non-Markdown formats can extend `SplitWithProvenance` later.

### 2026-07-18 — Linear connector (#240, ingestion P1)

A sixth connector over the stable
`SourceConnector` seam — and the cleanest of the Confluence/Jira/**Linear** bundle, since Linear issue
descriptions are already **Markdown** (no format conversion). `internal/plugins/linear` runs a paginated
GraphQL query (`issues(first, after){ nodes{ identifier title description updatedAt url } pageInfo }`)
against the Linear API with the key in the `Authorization` header (Linear's raw-key convention, not
Bearer), surfacing GraphQL `errors` as a Go error. Each issue → one `RawDoc` (`url` provenance, `updatedAt`
→ `ModifiedAt`); empty ones skipped. Wired like the others: `LINEAR_TOKEN` auto-creates a `linear` source;
MCP `import` / CLI `kb import --source linear`. Unit-tested against a fake GraphQL endpoint (cursor
pagination, empty-skip, graphql-error). **Jira** (ADF descriptions) and **Confluence** (XHTML storage
format) need format conversion like `doctext` and are tracked as follow-up #343.

### 2026-07-18 — Google Drive connector (#239, ingestion P1)

A fifth connector over the stable
`SourceConnector` seam. `internal/plugins/gdrive` lists the files an OAuth **access token** (`GDRIVE_TOKEN`)
can see (`GET /drive/v3/files?q=trashed=false`, `nextPageToken`-paginated) and pulls their text: **Google
Docs** are exported to `text/plain` (`/files/{id}/export?mimeType=text/plain`), `text/*` files are
downloaded (`?alt=media`); folders, Sheets/Slides, and binaries are skipped, and a per-file error is
non-fatal (#241). Each file → one `RawDoc` (`webViewLink` provenance, `modifiedTime` → `ModifiedAt`). Wired
like the others: `GDRIVE_TOKEN` auto-creates a `gdrive` source; MCP `import` / CLI `kb import --source
gdrive` dispatch to it. Fully unit-tested against a fake Drive API (Doc export vs text download, folder/PDF
skip, 401→error) — no live token. **Minting/refreshing** the OAuth token is deliberately out of scope (the
per-source credential/OAuth store is #246); Sheets/Slides export and Drive change-token incremental sync
can follow (#323).

### 2026-07-18 — GitHub connector (#238, ingestion P1)

A fourth connector over the stable
`SourceConnector` seam. `internal/plugins/github` reads a repo's **issues + pull requests** (title/body)
over the GitHub REST API (`GET /repos/{owner}/{repo}/issues?state=all`, which returns PRs too — tagged
`kind: pr` by the `pull_request` field), page-paginated (stop on a short page), token-auth (`Authorization:
Bearer`, `X-GitHub-Api-Version`). Each issue/PR → one `RawDoc` (`html_url` provenance, `updated_at` →
`ModifiedAt`); empty ones skipped, and a per-page fetch error is non-fatal (#241). Wired like the other
connectors: `GITHUB_TOKEN` auto-creates a `github` source, repos come from `sources[].repos` /
`GITHUB_REPOS` / the import target, dispatched by MCP `import` and CLI `kb import --source github [--path
owner/repo]`. A new `SourceConfig.Repos` field carries the repo list. Fully unit-tested against an httptest
fake GitHub API (pagination, PR vs issue tagging, empty-skip, 401→error) — no live token. **Note:** the
ambient `GITHUB_TOKEN` in CI/Actions meant the config tests had to clear it to stay deterministic. GitLab,
code/file ingestion, and Discussions (GraphQL) are tracked as follow-up #340.

### 2026-07-17 — Non-fatal fetch errors in ingest (#241, ingestion P1)

A single fetch/pagination
error from a connector aborted the **entire** import (`return stats, err`) — so a large Notion/Slack
backfill was fragile: one bad page lost the whole run. `Core.Ingest` now **counts and skips** a yielded
fetch error (`IngestStats.FetchErrors`) and keeps consuming whatever the connector yields next; only a
cancelled context is terminal. Connectors that continue past an error (markdown per-file, Slack
per-channel) now import all the good items; ones that stop (Notion) return partial success with a count
instead of a hard failure. Surfaced in the auto-import log. **Resume** of an interrupted backfill rides on
the per-source **mtime skip** (#236, `Incremental`): a re-run skips already-synced docs. Persisted
connector-level cursors (Notion `start_cursor`, etc.) remain part of #323. DB-gated test in `ingest_test.go`
(a mid-stream error connector → both good docs import, `FetchErrors=1`, no error).

### 2026-07-17 — Claude-backed extractor (#235, ingestion P0)

The default extraction path is
chat-driven (Claude via MCP supplies structure) and the only *server-side* extractor was `local-llm`
(Ollama) — weaker, and needing a beefy box. Added `internal/plugins/anthropic`: a `plugins.Extractor`
over the **Claude Messages API** with a JSON-schema **structured output** (`output_config.format`), so bulk
ingest gets high-quality automated extraction wherever an `ANTHROPIC_API_KEY` is available. Kept to **raw
HTTP, no SDK** (minimal-dependency stance, §3) — mirrors the hand-rolled Ollama client, with retry/backoff
and `stop_reason: "refusal"` surfaced as a per-chunk error (skipped, chunk still stored). Selected via
`extraction.default: claude`; `extraction.model` defaults to `claude-opus-4-8` but can point at a cheaper
model (e.g. `claude-haiku-4-5`) for bulk cost; extracted rows still default to the review queue. Both
`cmd/http` and `cmd/mcp` `extractorOptions` now switch claude → local-llm → chat-driven. Config validates
that a key is present when `default: claude`. Unit-tested against an httptest fake Messages API (structured
parse + empty-field drop, refusal→error, non-200→error, model override) — no live key needed. **Batch API**
cost path and **cross-document entity resolution** (the issue's second half) need an ingest-side batching
seam and are tracked as follow-up #326.

### 2026-07-17 — Slack connector (#237, ingestion P0)

A third real connector over the stable
`SourceConnector` seam (after Notion + local files), validating the seam again against a chat source.
`internal/plugins/slack` reads the Slack Web API with a bot token (`SLACK_TOKEN`, scopes
`channels:read`+`channels:history`): `conversations.list` enumerates the readable public channels (or an
explicit set via `NewForChannels`), `conversations.history` pulls each channel's messages, both paginated
by `response_metadata.next_cursor`, with 429/`Retry-After` backoff and the `{ok,error}` envelope surfaced
as an error. Each substantive message becomes one `RawDoc` (`slack://<channel>/<ts>` provenance, message
`ts` → `ModifiedAt`); system/join/blank messages (non-empty `subtype` or empty text) are skipped. Wired
everywhere Notion is: `SLACK_TOKEN` auto-creates a `slack` source, and MCP `import` / CLI `kb import
--source slack [--path CHANNEL]` dispatch to it. Fully unit-tested against an httptest fake Slack server
(pagination, channel-filter skips `list`, `ok:false` → error, ts parsing) — no live workspace needed.
Threads (`conversations.replies`) and persisted per-channel cursors are future refinements (#323).

### 2026-07-17 — Persisted incremental-sync state + mtime skip (#236, ingestion P0)

Auto-import
re-scanned and re-reconciled every file each interval. Added a `source_sync` table (migration `0015`,
one row per `source_uri` with the last-synced `modified_at`) and an opt-in `IngestOptions.Incremental`:
when set, `ingestDoc` skips a document whose `RawDoc.ModifiedAt` has not advanced past the stored value —
before any chunking/hashing/embedding — and records the sync point inside the reconcile transaction. The
timer-based **auto-import turns this on**; the one-shot `import` leaves it off so it still does a full
content-hash reconcile (mtime is only *trusted* when the caller opts in, since a hand-reset mtime could
otherwise mask a content edit). DryRun never skips (its preview must be exact). DB-gated test in
`ingest_test.go` (skip on equal mtime, process on newer mtime, full reconcile when non-incremental).
Consuming `Watch()` for **deletion** sync and connector-side read-skipping (so unchanged files aren't even
read) need cross-connector scoping and are tracked as follow-up #323.

### 2026-07-17 — Multi-format extraction layer (#234, ingestion P0)

The local-file connector ingested
only `.md`/`.markdown`; a folder of HTML exports or `.docx` was invisible. Added `internal/doctext` — a
**dependency-free** extraction seam (`ToText(name, data)` / `Supported(name)`) that turns a document's
bytes into plain text: Markdown/plain text pass through, HTML is stripped with a small hand-rolled
tokenizer (drops `<script>`/`<style>` bodies, block tags → line breaks, decodes common entities), and DOCX
is unzipped and its `<w:t>` runs pulled from `word/document.xml` with the standard library (namespace-prefix
agnostic). The `markdown` connector now walks every `Supported` file and converts it, keeping `.md`
behavior and the `markdown://` source-URI scheme unchanged (so existing docs don't churn) — `/data/docs`
now ingests `.txt`/`.html`/`.docx` too. Fixture unit tests in `internal/doctext` (HTML strip + entity
decode + unterminated-tag safety, DOCX runs/paragraph/tab, invalid-zip, passthrough) and the connector
test. **PDF** needed a heavier parser, so at the time `ToText` returned `ErrUnsupported` for it (later added
via `rsc.io/pdf` in #321). Google Docs extraction belongs to the Drive connector (#239).

### 2026-07-07 — Ingest progress reporting (#139): a long import was a black box — only a final summary

line, nothing until the doc finished. Added `IngestOptions.OnProgress func(IngestProgress)`, emitted from
core between embed batches (`IngestProgress{Doc, Embedded, ToEmbed, Stats}`). Kept **opt-in and behind the
existing seam**: with no callback, embedding stays one shot (the #140 batch path unchanged); with one,
`embedWithProgress` steps through the chunks in `ingestProgressStep` (64) batches and reports between. CLI
renders `embedding <doc>: X/Y chunks` to stderr (and a final newline); auto-import logs only large-doc
(≥64 chunks) completion so small markdown files stay quiet. Denominator is real because chunking + density
selection happen before embedding, so `ToEmbed` is known up front. DB-gated test: a many-chunk doc yields
≥2 callbacks, non-decreasing `Embedded`, final `Embedded == ToEmbed`. (#139)

### 2026-07-07 — Dry-run import (#142): `kb import --dry-run` (`IngestOptions.DryRun`) runs chunk +

density selection but embeds nothing and writes nothing, returning `IngestStats` for what *would* happen —
chunk count, kept/queued/dropped/skipped, and a would-delete count (stored chunks whose hash is no longer
present, computed in-memory from the existing-hash set, no destructive call). Lets you preview the size of
a big import and see what the density filter keeps vs drops before committing, and catch a wrongly-scoped
import for free. CLI labels the output "dry run (nothing written)". `ingestDoc` now takes `IngestOptions`
(so dry-run and future per-run knobs thread through). DB-gated test: dry run writes 0 chunks and its
kept/queued/dropped exactly match a subsequent real ingest. (#142)

### 2026-07-07 — Whitespace normalization before chunking (#146): ingest had no text preprocessing —

`chunk.Split` trims only chunk edges, so interior formatting (e.g. a conversion that put a blank line
between every line) was embedded and stored verbatim (ugly evidence, byte-size inflation, and "sticky":
cleaning the source later re-hashes every chunk → full re-embed). Added `core.normalizeText`, applied once
in `ingestDoc` **before** `Split`: CRLF→LF, per-line trailing spaces/tabs stripped, blank-line runs
collapsed to one, whole text trimmed. Pure + idempotent, so chunk boundaries stay content-defined and
self-healing is preserved; touches formatting only, never drops content words (density scoring unaffected).
One-time effect: the first ingest after this ships re-hashes existing docs. Unit tests (normalization cases
+ idempotency). (#146)

### 2026-07-06 — Batch embedding on ingest (#140): ingest embedded one chunk per HTTP round-trip,

serially** — the dominant cost of a bulk import (a ~1,100-chunk book pegged Ollama for minutes while the
app sat blocked on each call). Added an optional `plugins.BatchEmbedder` seam (`EmbedBatch([]string)`);
`Ingest` now runs **two passes** — decide skip/drop/keep, then embed all survivors via the batch path when
the embedder exposes it (falls back to per-chunk `Embed` otherwise, so the core stays transparent). The
Ollama embedder implements it against **`/api/embed`** (array `input`), sending `embedding.batch_size`
(default 32) chunks per request — chosen over client-side concurrency to avoid swamping a 4 GB prototype
box; batch size is tunable for boxes with more headroom. `ingestDoc` still reconciles per document in one
short transaction (invariant unchanged; embeddings computed before the tx). Tests: Ollama `EmbedBatch`
(batching/alignment/error via httptest), core `embedTexts` (batch-vs-fallback, alignment), and the DB-gated
ingest suite now runs through the batch path (`hashEmbedder` implements `BatchEmbedder`). (#140)

### 2026-07-02 — MCP `add_document` (#111): `add_document{source_uri, text}` → `core.IngestText` runs

supplied text through the pipeline (chunk→select→embed→store, per-source reconcile). Enables the
**chat-driven** path: Claude reads a source with **its own** integration (Notion, web) and pushes the
text into the searchable memory — no `NOTION_TOKEN`/connector needed for ad-hoc imports. `remember`/`link`
still build the graph; the connector (`ingest`) remains for bulk/scheduled. DB-gated tests
(`IngestText` + MCP add_document→search). (#111)

### 2026-07-02 — MCP `ingest` tool (#108): Claude can now drive imports — `ingest{source, target}`

(source notion|markdown; target a Notion page URL/id or path; empty = whole source). The Notion
connector gained single-page fetch (`NewForPages` + `ParsePageID`, `GET /v1/pages/{id}`), so *"import
this Notion link"* imports just that page. `mcpserver.New(core, ImportFunc)` takes an app-supplied
dispatcher (keeps core/mcp plugin-agnostic); `cmd/mcp` builds it from config. CLI parity:
`kb import --source notion --path <url>`. Tests: ParsePageID, single-page fetch, MCP ingest round-trip. (#108)

### 2026-07-02 — Notion works out of the box (#105): compose now passes `NOTION_TOKEN` (and

`INGEST_INTERVAL` — which was missing, so auto-import never fired in Docker) into the app; setting
`NOTION_TOKEN` alone **auto-creates** a notion source (no config.yaml needed), so `./brainiac import
--source notion` works. Notion is on-demand/cron (not in the per-minute local auto-import loop) to
avoid hammering the API. Notion + Markdown share one corpus. Laptop guide gets a Notion section. (#105)

### 2026-07-01 — Simpler laptop UX (#103): a `./brainiac` wrapper turns `docker compose exec app /kb …`

into `./brainiac …` (+ `up`/`down`/`logs`/`mcp-config`, and `import` defaults to `/data/docs`). Optional
**auto-import**: `INGEST_INTERVAL` (env/`ingest.interval`) runs a background loop re-ingesting
`/data/docs` + configured markdown sources on a timer (cheap via content-hash reconcile + CDC) — drop
files, they appear. Markdown connector tolerates a missing dir. `.env.example` ships `INGEST_INTERVAL=60s`. (#103)
