# Decision log — Ingestion & connectors (2/4)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-07-18 — GitHub Discussions + Link-header pagination (#381, ingestion P2)

The GitHub connector
paginated issues by requesting `page=N` until a short page — which mis-stops if the last page is exactly
`per_page` long. It now follows GitHub's `Link: rel="next"` header (`nextLink` parses it) and stops when
there's no next link. Added opt-in GitHub **Discussions** ingestion (`WithDiscussions` /
`GITHUB_DISCUSSIONS`, default OFF): Discussions live only in the GraphQL API, so it POSTs a `discussions`
query and paginates by GraphQL cursor (`pageInfo.hasNextPage`/`endCursor`), yielding one RawDoc per
discussion (`kind:"discussion"`). Blind-implemented and unit-tested against a fake REST+GraphQL server
(Link-header paging, cursor paging, off-by-default). No default behavior change — issues/PRs still ingest
exactly as before; Discussions require the opt-in.

### 2026-07-18 — Watch()-driven deletion capability (#323, ingestion P1)

Connectors implement `Watch()`
(streaming source-side changes) but nothing consumed it. New `Core.ApplyChanges(conn, opts)` consumes the
`Watch()` stream: a `deleted` change propagates the deletion via the shared `propagateDelete` helper
(membership-based #387 — a document's chunks drop only when this source was their last claim, and its
`source_sync` row is removed), gated on the same opt-in as the full-sweep prune (`PruneMissing`, default
OFF, #247/#107). An `upserted` change is counted but not applied — `Watch()` carries only the SourceURI,
so re-ingesting new content needs a `Fetch` (that, connector cursors, and the connector-side mtime skip
are follow-up #395). Standalone capability: nothing wires `Watch()` into the running server yet (the
markdown connector's `Watch` is a no-op), so no default behavior changes — like BatchExtractor (#326),
it's ready for a future streaming-sync driver. `propagateDelete` was factored out of the #247 sweep prune
so both the sweep and the stream share one deletion path.

### 2026-07-18 — Global content dedup across sources (#389, ingestion P1)

Ingest deduped only *within* a
source (`ChunkHashesBySourceURI`), so byte-identical content from two sources was embedded and stored
twice. Now the reconcile decides skip/link/insert by **membership + global content_hash**: skip-detection
uses `SourceMemberHashes` (hashes this source vouches for via `chunk_sources`, including shared chunks);
content already stored **in the same scope and trust level** (`ChunkIDByHashScoped`) is **reused** — record
this source's membership (`RecordChunkSource`) and skip re-embedding — and only genuinely new content is
embedded + inserted. Dedup is scoped by `scope_key` so content never crosses the per-project isolation
wall (#120) and by `trust` so untrusted content never reuses (and inherits the posture of) a trusted
chunk (#273) — different scope or trust is a genuinely distinct chunk. Deletion stays membership-based (#387), so a shared chunk drops only when its last source is
gone. Single-source behavior is unchanged (a source only ever links content another source already has,
which can't happen with one source; `SourceMemberHashes` equals the old per-source hash set for
single-source chunks) — verified by a re-ingest-skips control. New `IngestStats.Deduped` counts reused
chunks. Done **non-destructively**: the `(source_uri, content_hash)` unique index is untouched and no rows
are collapsed — the app simply stops creating cross-source duplicates. The storage cleanup (relax the
index to unique on `content_hash`, collapse pre-existing duplicate rows) and multi-source provenance
*display* (a search hit for a shared chunk shows its representative `chunks.source_uri`, not yet the full
`chunk_sources` set) are follow-up #393.

### 2026-07-18 — Opt-in source-side deletion propagation (#247/#323, ingestion P1)

A document deleted at
its source was never removed from memory (the #107 retention default — keep everything). New opt-in
`IngestOptions.PruneMissing` (config `INGEST_PRUNE_DELETED`, default OFF): after a full connector sweep,
a document previously synced from one of the swept URI schemes but absent this run is removed —
membership-based (#387), so its chunks drop only when this source was their last claim (content another
source still vouches for survives), and its `source_sync` row is deleted. **Two safety gates:** (1) pruning
is skipped entirely if the sweep had any fetch or document error, so a transient failure can never be
mistaken for a deletion (fail-safe); (2) scope is by URI **scheme** (`markdown://`) so one connector never
deletes another's docs. Because every markdown dir shares the `markdown://` scheme, auto-import enables
prune only for the single-dir (minimal `/data/docs`) case; multi-dir prune is follow-up #391. Default OFF
keeps the minimal single-user config behaving exactly as before (pluggability invariant). This consumes
the reconcile primitives from #387; the streaming `Watch()`-driven delete path and connector cursors
remain #323's larger scope.

### 2026-07-18 — Membership-based ingest reconcile (#387, ingestion P1 — activates #244's deletion side)

The re-ingest reconcile deleted stale chunks with the per-source `DeleteChunksBySourceURINotIn` (drop this
source's chunks whose content is gone). Now it drops this source's *membership* for gone content
(`DropChunkSourceMembershipNotIn`) and then `PruneOrphanChunks` deletes only chunks whose **last** source
is gone. For a single-source chunk this is identical to before — its sole membership drops, it orphans, it
is pruned — so minimal single-user re-ingest behaves exactly as it did (verified by a single-source
control in the test). The new behavior only shows once a chunk has more than one source: content another
source still vouches for survives a re-ingest that removes it elsewhere. This is the deletion foundation
the watch-driven / opt-in deletion issues (#323, #247) need. The now-dead `DeleteChunksBySourceURINotIn`
was removed. **Global content dedup** (reuse an existing chunk by `content_hash` across sources instead of
storing a duplicate; relax `chunks_source_hash_uniq` → unique on `content_hash`; move skip-detection and
the `chunks.source_uri` provenance column onto membership) is the other half of #387 and is follow-up #389
— a destructive migration that collapses legacy duplicate rows, kept separate for its own careful DB
tests. Until it lands, dedup stays per-source, so a chunk gains a second source only via an explicit
`RecordChunkSource` (not yet on the ingest path).

### 2026-07-18 — Multi-source chunk provenance schema (#244, ingestion P1 — keystone, schema half)

A chunk carried a single `source_uri`, so identical content ingested from two sources became two rows
(`chunks_source_hash_uniq` is `(source_uri, content_hash)`) and deleting one source could delete content
another source still vouches for. Migration 0020 adds `chunk_sources(chunk_id → chunks ON DELETE CASCADE,
source_uri, PRIMARY KEY(chunk_id, source_uri))` — the *set* of sources a chunk belongs to — backfilled
from every chunk's current `source_uri`. `InsertChunk` now records membership for each newly stored chunk
(additive; the idempotent no-op path already has its membership). Store primitives `RecordChunkSource`,
`ChunkSourceURIs`, `DropChunkSourceMembershipNotIn` (membership analog of `DeleteChunksBySourceURINotIn`),
and `PruneOrphanChunks` (delete a chunk only when its LAST source is gone) land here and are DB-tested,
but the ingest reconcile still uses the per-source `DeleteChunksBySourceURINotIn` and dedup is still
per-source — so this migration changes **no** runtime behavior (reads, deletes, dedup all unchanged). ON
DELETE CASCADE (unlike the intentionally un-cascaded edges FKs): membership is meaningless without its
chunk. Wiring reconcile + global content dedup onto membership (drop a chunk only when orphaned; dedup on
`content_hash` across sources) is follow-up #387 — it de-risks the deletion-propagation issues #323/#247.

### 2026-07-18 — Claude Message Batches extraction path (#326, ingestion P1)

Bulk ingest calls the
Claude extractor once per chunk (one Messages request each). Added `BatchExtractor.BatchExtract(items)` on
`internal/plugins/anthropic` — submit all chunks (each with a `custom_id`) to the **Message Batches API**
(`/v1/messages/batches`, ~50% cheaper, async), poll `…/batches/{id}` until `processing_status=ended`,
fetch the JSONL `results_url`, and map each `succeeded` result back to a `plugins.Extraction` by
`custom_id` (items that errored/expired are absent → the caller treats them as failed extraction, like
Extract erroring on one chunk). The per-request build + response parse are refactored into shared
`buildRequest`/`parseMessage` so the batch path reuses Extract's exact structured-output shape. It is a
**standalone capability**, not wired into the synchronous ingest loop (the batch flow is async and needs a
job model) — so nothing's default behavior changes. httptest covers create → poll (in_progress then ended)
→ JSONL results (one succeeded, one errored). Async ingest-job wiring + cross-doc entity resolution are
follow-up #383.

### 2026-07-18 — Opt-in repo tracked-file ingestion in the GitHub connector (#354, ingestion P2)

The
GitHub connector read only issues/PRs. Added an **opt-in** file mode (`github.WithFiles(globs)`, config
`sources[].files` / env `GITHUB_FILES`, **default off** so issues/PRs behavior is unchanged): it lists the
repo's default-branch tree (`git/trees/{branch}?recursive=1`), filters blobs to the configured path globs
*and* to formats `doctext` can convert, fetches each blob (`git/blobs/{sha}`, base64), and yields a RawDoc
(`github://{repo}/{path}`). Glob forms: `dir/**` (subtree), a glob with `/` (path.Match on the full path),
else basename (`README*`, `*.md`, `ADR*`). Best-effort per file (a bad blob is surfaced then skipped, #241).
Blind + httptest (mocked tree/blob/issues: `README*`+`docs/**` ingest README.md + docs/guide.md, a `.go`
file and an unmatched `.txt` excluded; the default connector never touches the file endpoints) + a matchGlob
unit test. GitHub Discussions (GraphQL) + Link-header pagination remain in follow-up #381.

### 2026-07-18 — Opt-in OCR for scanned/image-only PDFs (#356, ingestion P2)

#321 extracts a PDF's text
layer; an image-only scan has none, so it ingested as empty. Added an **opt-in** OCR fallback that keeps
doctext's dependency-free posture: `doctext.OCRFunc` (a `func([]byte)(string,error)` the caller supplies)
and `ToTextOCR(name,data,ocr)` — when a PDF's text layer is empty *and* an OCR func is set, it's used;
otherwise the PDF yields "" (skipped), and a text PDF never invokes OCR. The app wires the func from config
`ocr.enabled` + `ocr.command` (env `OCR_ENABLED`/`OCR_COMMAND`, **off by default**, validated: enabled
requires a command), shelling out via `exec.Command(cmd, tmpfile, "stdout")` — explicit args, never a shell
string (injection-safe), tesseract's CLI (wrap other tools in a script). Only the local-file (markdown)
connector, which reads `.pdf`, carries the OCRFunc (`markdown.WithOCR`); `go.mod` gains **no** new dep.
Pure doctext unit test with a stub OCR func + a blank (no-text) PDF fixture (image-only → "" without OCR,
→ the OCR text with it, text PDF skips OCR, OCR error surfaces) + a config test (off by default, env,
enabled-requires-command).

### 2026-07-18 — Local markdown ingest is trusted by default (pluggability invariant)

#273 made *all*
ingest untrusted by default (fail-closed). For a single-user local deploy that opts into the extractor over
its own `./data/docs`, that forced every extraction to the review queue — friction for the "minimal config,
one person, just works" promise (CLAUDE.md "deployment is a feature"). Fixed at the policy layer:
`SourceTrust("markdown")` now defaults to **trusted** (local files are operator-placed, hence vouched-for),
while remote connector firehoses stay **untrusted** by default. An explicit `sources[].trust` /
`<TYPE>_TRUST` still wins. So the default deploy (no extractor → trust never gates anything) and the
local-extractor-over-own-files path both work with zero extra config; only remote sources are fail-closed.
Reaffirms the invariant: **every integration added in the v1.68–v1.87 work is opt-in** — connectors
(env-gated), tiering/retention sweeps (CLI, disabled unless configured), HNSW/retrieval/logging tuning
(defaults baked in), extractor (off) — so the minimal `docker compose up` + `DATABASE_URL` experience is
unchanged. Config unit test (markdown trusted by default, remote untrusted, explicit override wins).

### 2026-07-18 — Structured splitting of oversized code/table blocks (#350, ingestion P2)

#242 keeps a
fenced code block or table whole when it fits within `maxSize`, but a block that both *starts* a chunk and
exceeds `maxSize` still fell back to an arbitrary rolling-hash cut mid-block. `avoidSplit` now routes that
case to `structuredCut`, which splits at the last blank line (a function/paragraph break), else the last
top-level line start (a non-indented line — a symbol boundary, and every row start of a pipe table), else
the snapped cut. So a big code file breaks at symbol boundaries and a big table on row boundaries, each
piece coherent. The result stays in `[start+minSize, cut]`, so the `maxSize` bound and self-healing hold.
Pure `internal/chunk` unit tests (structuredCut prefers blank > symbol > unchanged; a >maxSize code block
and a >maxSize table each split with every source line/row intact). Follow-up #369: per-source chunking
strategy selection + repeating a table's header on each split piece.

### 2026-07-18 — PDF text extraction in doctext (#321, ingestion P1)

`doctext.ToText` returned
`ErrUnsupported` for `.pdf`, so a folder of PDFs was skipped-and-counted rather than ingested. Added a
`.pdf` converter — the **one deliberate exception** to doctext's dependency-free rule, since robust PDF
parsing is far beyond a hand-rolled tokenizer (the issue scoped a library in): it uses `rsc.io/pdf` to pull
the **text layer**, reconstructing reading order from each fragment's position (top-to-bottom by Y, then
left-to-right by X, spaces on X-gaps, newlines on Y-drops). `rsc.io/pdf` **panics** on some malformed
inputs, so the parse is wrapped in a `recover` — a bad PDF becomes a skip-and-count error, never a process
crash. **Image-only / scanned PDFs** have no text layer, so they yield `""` (the caller skips an empty
doc); **OCR is out of scope**, deferred to #356. Unit-tested with a PDF fixture built in-test (valid xref,
Helvetica, word-positioned so reading order + spacing are exercised) + a malformed-PDF error (no-panic)
test. `go.mod` gains exactly one direct dep (`rsc.io/pdf v0.1.1`).

### 2026-07-18 — GitLab connector (#340, ingestion P1)

The ninth connector over the stable
`SourceConnector` seam, the GitLab sibling of the GitHub connector (#238): `internal/plugins/gitlab` reads a
project's **issues + merge requests** (title + Markdown description — no format conversion, like Linear) via
`/api/v4/projects/:id/{issues,merge_requests}`, auth by the `PRIVATE-TOKEN` header. The **host is
configurable** (`GITLAB_BASE_URL`, default gitlab.com) for self-managed instances, and the "group/project"
path is URL-encoded into the `:id` slot. A failure on one project is non-fatal — it surfaces the error and
moves to the next (matching the GitHub connector). Wired like the others: `GITLAB_TOKEN` +
`GITLAB_PROJECTS` (+ optional `GITLAB_BASE_URL`) auto-create a source; MCP `import` / CLI `kb import
--source gitlab --path group/project` dispatch to it (reusing `SourceConfig.Repos` for the project list,
`BaseURL` for the host). httptest coverage (issues + MRs, URL-encoded path, PRIVATE-TOKEN header, empty-item
skip, per-project non-fatal error) + a config auto-create test. **Code/file ingestion, GitHub/GitLab
Discussions (GraphQL), and Link-header pagination** are the remaining #340 scope, deferred to #354.

### 2026-07-18 — Jira + Confluence connectors (#343, ingestion P1)

The seventh and eighth connectors
over the stable `SourceConnector` seam, completing the Atlassian trio (Linear shipped in #240). Both use
Basic `email:token` auth against Atlassian Cloud REST and offset-paginate: **Jira** reads issues via
`/rest/api/3/search`, and its descriptions are **ADF** (Atlassian Document Format, nested JSON), so
`internal/plugins/jira` walks the ADF tree to text (lenient — an unknown node keeps its text rather than
losing it; a pre-v3 string description is used as-is). **Confluence** reads pages via `/rest/api/content`
and its bodies are **XHTML storage format**, so it reuses `doctext`'s HTML tokenizer (`ToText("…​.html",…)`)
rather than duplicating a stripper. Wired like the others: `JIRA_*` / `CONFLUENCE_*` (base URL + email +
token together) auto-create a source; MCP `import` / CLI `kb import --source jira|confluence` dispatch to
it. `SourceConfig` gained `base_url`/`email` for the site-scoped Basic-auth connectors. Fully unit-tested
against fake endpoints (pagination, ADF render, XHTML strip, Basic-auth header, error surfacing) + a config
auto-create test. Deletion sync / persisted cursors remain the shared connector follow-up (#323).
