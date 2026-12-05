# Decision log — Ingestion & connectors (1/4)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-08-14 — fsnotify markdown watch — push instead of poll (#436 part 1, ingestion P2)

Auto-import
only ever ran on a timer, so a file dropped into `./data/docs` waited up to `INGEST_INTERVAL` (60s by
default) to appear — and shortening the interval to fix that makes every idle laptop re-scan the tree
constantly. Opt-in **`WATCH_MARKDOWN=true`** now watches the markdown dirs with `fsnotify` and ingests on
change, typically a couple of seconds after the save. Design points: (1) it **reuses `markdownSweep`**, the
same incremental multi-root pass `autoImport` runs — extracted from it in this PR — so both paths ingest
identically, deletion propagation included (`INGEST_PRUNE_DELETED`); (2) an event triggers a sweep of **every**
dir, not just the one that changed, because the prune step's seen-set has to cover all roots or the other
dirs' files look "missing" (#391); (3) a **2s debounce** collapses a burst — an editor's save is several
events, copying a tree is hundreds — so the ingest runs once the filesystem settles rather than mid-copy;
(4) fsnotify is **not recursive**, so every subdirectory is added at startup and newly created ones are added
on their Create event; (5) only doctext-ingestible files (#234) plus extensionless create/remove/rename
(how a directory moving in shows up) count — `chmod -R` and stray `.swp` files do not trigger a re-ingest.
**Complements rather than replaces the timer**: both may run, and the docs recommend keeping the interval on
as a safety net, since watches miss events on some network mounts and container filesystems. When both are
enabled the watcher skips its startup sweep so boot does not ingest twice. Default off — the minimal stack
is unchanged, and this is the first new runtime dependency (`github.com/fsnotify/fsnotify`) since the
connector work. The **webhook** half of #436 (an opt-in `POST /webhooks/{source}` with per-provider
signature verification) is deliberately not here: it is provider-specific plumbing with its own auth story,
filed separately.

### 2026-08-14 — Embedding-based cross-document entity clustering (#437, ingestion P2)

#431 merged batch
proposals on **exact normalized-string** identity, which cannot see near-synonyms and typos —
"Postgres"/"PostgreSQL", "k8s"/"Kubernetes", "OrderSvc"/"OrderService" all stayed separate proposals. The
semantic half now runs right after the exact pass, over whatever it left. Two wrinkles shaped the design:
fresh proposals have **no `summary_embedding`** (`resolveOrProposeNode` writes only a name + aliases; the
summary and its vector come later), so `store.ProposeSemanticMergeCandidates` — which reads that column —
finds nothing among them; and unlike exact identity, embedding distance is fuzzy, so an over-eager threshold
silently merges distinct entities. Hence: the pass embeds each proposal's **identity text** (canonical name +
aliases) on the fly via the existing `embedTexts` batch path — no column, no migration, nothing persisted —
and clusters in memory behind **three guards**: (1) `BatchSemanticMergeThreshold` = **0.08**, deliberately
tighter than the review-time `SemanticDupThreshold` (0.15), which only *suggests* a merge to a human while
this one performs it; (2) **type agreement** — a `service` never merges into a `person`, though an untyped
proposal may merge, since extraction often omits the type; (3) **mutual nearest neighbour** — each node must
be the other's closest proposal in scope, so a hub-like name cannot pull a crowd of loosely-similar nodes
into one blob. Same conservatism as #431 otherwise: **proposed nodes only**, scope is part of the key, a human
still reviews the merged proposal, and both passes now share one union-find + `mergeProposalGroups`. The
O(n²) neighbour scan is capped at `maxSemanticMergeNodes` (2000) — past that the pass is skipped rather than
run for minutes, and nothing is lost: the exact pass already ran and every remaining duplicate is still a
reviewable proposal in Consolidate. Pairs between 0.08 and 0.15 are not lost either — they surface in the
librarian's merge review (#260) as before.

### 2026-08-14 — Give up on extraction batches past the provider window (#444, ingestion P2)

A batch
job only ever left `submitted` by succeeding: `PollExtractionBatches` treated both "still processing" and a
fetch error as transient and `continue`d, and `store.BatchFailed` — declared since #383 — was never written
by anything. So a batch whose provider id had **expired** (Anthropic drops a Message Batch and its results
24h after creation), been deleted, or was permanently erroring stayed in the poller's work queue forever:
re-fetched on every cron run, its chunks silently never getting nodes/edges, with no signal anywhere. The
poller now checks a job's age against **`core.BatchWindow` (24h, the provider's documented expiry)** — a
named constant, not a magic literal, since the value is Anthropic-specific — and abandons any job still
unfinished past it: `abandonBatch` counts the job's items into the existing extract-failure counter (#319),
so the drop shows up in `rate()` like a failed synchronous extraction, and sets the job `failed` so it
leaves the queue. Age, not the error, is the trigger — a young job with an erroring fetch is still retried.
`PollExtractionBatches` now returns `(applied, expired int, err error)` and `kb poll-batches` prints the
give-up line only when it happens, so a cron log stays quiet on the happy path. Nothing changes unless
`EXTRACTION_BATCH` is on.

### 2026-07-20 — Cross-document entity resolution for batch extraction (#431, ingestion P2)

Per-chunk
resolution (`resolveOrProposeNode`) matches only **exact** canonical names, so the same entity written
under variant names across a batch's documents ("OrderService" in one doc, "Order Service" in another)
lands as separate proposals. After a batch's whole document set is applied, `PollExtractionBatches` now runs
`resolveBatchDuplicates` over the identity scopes it touched: proposed nodes that share a **normalized**
name or alias (the same `normExpr` — lowercase, strip non-alphanumeric — that the review-time merge proposer
uses) are collapsed into one survivor (oldest wins), aliases folded, proposed edges repointed
(`RepointProposedEdges`), the duplicate retired to `historical`. **Conservative:** exact normalized-string
identity only — never fuzzy/embedding similarity; **only proposed** nodes are touched (nothing live changes,
a human still reviews the merged proposal); scope is part of the key, so cross-project entities never merge
(#117/#118). Runs only on the batch path (the sync path already dedups current nodes via `Consolidate`).
**Embedding/semantic cross-document clustering** (near-synonyms, typos the normalizer misses) needs
proposal-summary embeddings that fresh proposals don't yet carry, plus threshold tuning — filed as a
follow-up.

### 2026-07-20 — Shared connector builder + opt-in in-process sync scheduler (#428, ingestion P2)

The ~150-line connector-construction switch was duplicated in the CLI (`buildConnector`) and the MCP server
(`importFunc`); it now lives once in **`internal/connectors.Build(ctx, kb, cfg, source, path, ocr)`** —
the CLI and MCP adapters are thin wrappers over it, so a new/changed connector is edited in one place. OAuth
token resolution (#246) lives inside the builder; the OCR fallback is passed in by the caller so the
shell-out stays in the cmd layer (the markdown connector is the only consumer). On top of it, `cmd/http`
gains an **opt-in background sync** (`autoSync`, mirrors `autoImport`): with `SYNC_INTERVAL` set (e.g.
`15m`), the HTTP server re-ingests every configured **remote** connector on a timer — the in-process form
of `kb sync` (#415) — incrementally, honoring `INGEST_PRUNE_DELETED`. markdown is skipped (already swept by
`autoImport`). **Default off** (`SYNC_INTERVAL` empty → scheduler never starts), so the minimal single-user
stack is unchanged. Push adapters (fsnotify for markdown, connector webhooks) remain a follow-up.

### 2026-07-20 — Wire async batch extraction into the ingest loop (#430, completes #420, ingestion P2)

With `EXTRACTION_BATCH` + the Claude extractor (`c.batchExtractor` set), ingest's extractor step now
submits the document's hot chunks as one Message Batch (`SubmitExtractionBatch`, custom_id = content hash,
deduped) instead of extracting synchronously per chunk — so a bulk import defers node/edge creation to
`kb poll-batches` (run on cron) at ~50% of the API cost. `IngestStats.BatchesSubmitted` counts it;
`ExtractedNodes/Edges` stay 0 for that document (the graph is written at poll time). The synchronous path
is unchanged when batch mode is off (default). Batches are per-document; coalescing across a run is a
minor future optimization. Cross-doc entity resolution remains #431.

### 2026-07-19 — Async batch-extraction submit/poll/apply + `kb poll-batches` (#420 part 1, ingestion P2)

Turns #383's batch infrastructure into a working submit→apply pipeline. `applyExtraction` is factored out
of `extractChunk` so the synchronous path and the batch poller share one apply. `BatchExtractor` interface
(satisfied by the anthropic Extractor; wired via `WithBatchExtractor` when `EXTRACTION_BATCH` + Claude).
`SubmitExtractionBatch(items)` calls `CreateBatch`, records the job (#383) + a new
`extraction_batch_items` mapping (0024: custom_id → source_uri/discriminators/force_review). `kb
poll-batches` (`PollExtractionBatches`) checks each submitted job's `FetchBatchResults`; once ended it
applies each succeeded result to the graph via `applyExtraction` keyed by custom_id (honoring scope +
trust), then marks the job applied — best-effort per item (a missing result is a failed extraction).
Opt-in, nothing runs by default. Wiring the **submit into the ingest loop** (batch instead of sync extract
when `EXTRACTION_BATCH`) is follow-up #430; **cross-doc entity resolution** is #431.

### 2026-07-19 — `kb sync` — scheduled all-connector sync (#415, ingestion P2)

Auto-import keeps local
`./data/docs` fresh in-process, but remote connectors (github, notion, gmail, …) only synced on a manual
import. `kb sync` runs one ingest pass over every configured connector source (`Config.ConnectorSources`),
reusing the connector builder + token resolver (#246): new/changed docs are (re)ingested (upsert), and
with `--prune`/`INGEST_PRUNE_DELETED` source-side deletions propagate (#247, membership-based). A source
that isn't configured is skipped. Meant for cron, like `kb sweep-*`. Together with `ApplyChanges` /
`SyncDeletions` (#323/#395) this is the deletion+upsert reconcile for any source; an **in-process
scheduler** and **push adapters** (fsnotify for files, webhooks) are follow-up #428. Opt-in — nothing runs
it automatically.

### 2026-07-19 — Per-source OAuth credential store with auto-refresh (#246, ingestion P2)

OAuth
connectors (gdrive, gmail) broke when their access token expired. Migration 0023 adds `oauth_credentials`
(one row per source: access/refresh token, expiry, token_url, client id/secret — the token secrets
encrypted at rest via the #377/#403 cipher). `core.ResolveSourceToken(source, fallback)` returns the
stored token, **refreshing it via the OAuth `refresh_token` grant** (`internal/oauth.Refresh`, raw HTTP,
no SDK) when it's expired and persisting the fresh one; it falls back to the `<TYPE>_TOKEN` env value when
nothing is stored, so the env path is unchanged. `kb oauth set/show` loads/inspects a credential
(secrets masked). gdrive/gmail dispatch (mcp + cli) now resolve their token through it. The **interactive
consent flow** that yields the initial refresh token is the operator's (#409) — out of scope here.
Opt-in: empty store ⇒ today's behavior exactly.

### 2026-07-19 — Gmail connector (#245 part 1, ingestion P2)

Reads a mailbox's messages (subject +
plain-text body) so email threads become searchable memory. Blind connector, unit-tested against a fake
Gmail API: lists messages (paginated via `nextPageToken`), fetches each `format=full`, walks the MIME tree
for the first `text/plain` part (base64url-decoded), falls back to the API `snippet`, and stamps
`internalDate` as the modified time. Auth is a Google OAuth Bearer token (`GMAIL_TOKEN`, gmail.readonly
scope; minting/refresh is the #246 OAuth store); optional `GMAIL_QUERY` (Gmail search syntax) narrows the
import. Wired through config auto-source + the `import --source gmail` dispatch; opt-in, off until the
token is set. The **Granola** (meeting-notes) half of #245 is follow-up #425 — its API shape needs
confirming against Granola's docs before a blind implementation is trustworthy.

### 2026-07-18 — Enforce content dedup at the schema level; collapse legacy duplicates (#393, scale P2 —

destructive).** #389 made the *reconcile* reuse a chunk with the same content within a scope+trust, but
rows created before it lingered and the old `chunks_source_hash_uniq (source_uri, content_hash)` index
still permitted new duplicates. Migration 0021: (1) merges each duplicate group's `chunk_sources`
memberships onto a survivor (smallest id), (2) deletes the duplicate rows (memberships cascade), (3) swaps
the unique index to `chunks_content_scope_trust_uniq (content_hash, scope_key, trust) WHERE content_hash
IS NOT NULL` — the exact `ChunkIDByHashScoped` dedup key. `InsertChunk`'s `ON CONFLICT` target moves to
`(content_hash, scope_key, trust)` and, on conflict, looks up the existing chunk and records this source's
membership (so a concurrent insert that races the reconcile's dedup still keeps full provenance).
**Destructive but content-preserving** — the survivor keeps the text and no source loses provenance
(memberships are repointed first); idempotent; runs in the migration transaction (all-or-nothing). Safe to
auto-apply at boot on a small DB; operators with real data should run `scripts/backup.sh` first.

### 2026-07-18 — General poll-based source-watch primitive (#395, ingestion P2)

`core.SyncDeletions(conn,
scheme, opts)` is the source-agnostic "watch for deletions" mechanism: it lists a connector's *current*
documents cheaply via `Watch()` (a file source walks names without reading bytes), diffs them against what
was previously synced under the URI scheme (`source_sync`), and propagates a deletion for any vanished
document — re-reading and re-embedding nothing (unlike a full Ingest sweep), so it's cheap to run
periodically for *any* connector, including ones whose `Watch()` doesn't itself emit deletes. Opt-in
(`PruneMissing`) and fail-safe (skips pruning if the listing hit any error) like the Ingest prune (#247),
scheme-scoped, and membership-based (#387 — a shared chunk survives until its last source is gone).
Together with `ApplyChanges` (#323, push-consume) this is the reusable general-watch layer over the
`plugins.Change` event — works uniformly for files, S3, Notion, etc. A background scheduler that runs it
per configured connector, upsert re-ingest (a changed doc needs a Fetch), per-connector cursors, and
push adapters (fsnotify/webhooks) are follow-up #415.

### 2026-07-18 — Multi-dir deletion propagation via a multi-root markdown connector (#391, ingestion P2)

Deletion propagation (#247) was gated to a single docs dir because every markdown dir shared the
`markdown://` scheme, so a per-dir sweep saw the other dirs' files as "missing". The markdown connector is
now **multi-root** (`markdown.NewMulti(dirs)`; `New(dir)` delegates to it), and auto-import runs **one
sweep over all docs dirs** — so the seen-set covers everything and prune is correct with any number of
dirs (the `len(dirs)==1` gate is removed). A **single** root keeps the historical `markdown://<rel>` URI
unchanged (existing single-dir data/behavior identical); with **several** roots each URI is namespaced by
its root (`markdown://<root>/<rel>`) so same-relative-path files in different dirs don't collide. Note:
an existing *multi-dir* deployment's URIs change on the next sweep (one-time re-ingest; multi-dir was
effectively unusable before this anyway). Push-based file watching (fsnotify) remains #395's scope.

### 2026-07-18 — Per-source chunking strategy (#401, ingestion P2)

The chunker's size bounds were fixed
constants. `chunk.Params{MinSize,TargetLen,MaxSize,OverlapMax}` + `SplitWithProvenanceParams(text, p)` now
let a source pick a strategy — named presets `"prose"` (larger chunks) / `"code"` (tighter) via
`chunk.Preset`, selected per source with `sources[].chunk_preset`. Plumbed through
`IngestOptions.ChunkParams` and set in the CLI/MCP ingest paths from config. `Params.withDefaults` fills
zero fields and, on any invalid ordering (`MinSize < TargetLen ≤ MaxSize` violated), falls back to the
defaults wholesale — so a misconfiguration can never break the `maxSize + overlapMax` size invariant. The
default reproduces the original constants byte-for-byte, so `SplitWithProvenance` and the content-hash /
reconcile behavior are unchanged unless a source opts in.

### 2026-07-18 — Self-describing table fragments: repeat the header on split (#369, ingestion P2)

When a
Markdown table is too large for one chunk it splits at row boundaries (#350), so continuation chunks
started with a bare body row — losing the column meaning for embedding/retrieval. `SplitWithProvenance`
now, for a chunk that begins inside a table *body*, carries that table's **header + separator rows** as
the chunk's overlap prefix (`tableHeaderOverlap`) instead of the generic previous-tail overlap, so each
fragment reads as a complete table. It's capped to `overlapMax` (falling back to the generic overlap when
the header wouldn't fit), so the chunk-size invariant (`maxSize + overlapMax`) is unchanged — verified by
the existing `TestSizeBoundsAndNoMidWord` plus a new split-table test. Tables that already fit a chunk are
untouched. Per-source chunking-strategy selection (the other half of #369) is follow-up #401.
