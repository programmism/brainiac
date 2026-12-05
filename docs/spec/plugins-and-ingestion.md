# Plugin seams & ingestion

The four plugin seams, the ingest pipeline, and storage optimizations.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 7. Plugin seams + ingestion + storage optimizations

**Four seams** (interfaces from the start, one impl each for v1):
- `SourceConnector.fetch()/watch()` — "give me documents, tell me when they change." v1: Notion.
- `Extractor.extract(chunk)` — text → nodes/edges. Default: **chat-driven** (bypassed; Claude supplies
  the structure). Two server-side extractors exist for automated bulk paths: **`local-llm`** (Ollama chat
  model + structured output, `extraction.default: local-llm`) for a self-hosted box, and **`claude`**
  (Claude Messages API structured output, `extraction.default: claude` + `ANTHROPIC_API_KEY`, #235) for
  the strongest quality when an API key is available (`internal/plugins/anthropic`, raw HTTP, no SDK — a
  cheaper model like `claude-haiku-4-5` can be set via `extraction.model`). Extracted nodes/edges default
  to the **review queue** (`extraction.review`, see §8). Runs on kept (hot) chunks during ingest,
  best-effort — a failed chunk (or a Claude `refusal`) is counted and skipped, never failing the document.
  Per-chunk today; the Batch API cost path and cross-doc entity resolution are follow-ups (#326).
- `Selector.score(chunk)` — the water filter; keep/queue/drop. v1: `density-filter`.
- `Embedder.embed()/dims()` — v1: Ollama nomic-embed-text.

**Ingestion pipeline (selection *before* the index — PRD §8):** structural filter (free rules) → density
heuristic (unique nouns/terms, entities/numbers) → chunk then select **per-chunk** → LLM gatekeeper on
the borderline queue only (Ollama small model *or* deferred Claude batch) → embed + store raw text +
provenance + `quality_score`. Thresholds are **reversible** because raw text + score are stored.
Ingest decides skip/drop/keep in one pass, then **embeds the survivors in a batch** (`plugins.BatchEmbedder`,
`embedding.batch_size`, default 32) so a large import costs dozens of round-trips, not one per chunk (#140).
Source text is **normalized once before chunking** (CRLF→LF, trailing spaces stripped, blank-line runs
collapsed, trimmed — `core.normalizeText`, #146): a pure idempotent function, so boundaries stay
content-defined; it fixes formatting only and never drops content words. **Chunks overlap** (#214): every
chunk after the first is prefixed with a bounded (≤ `overlapMax` = 256 B), sentence-aligned tail of the
previous chunk, so a fact straddling a boundary lands whole in at least one chunk. The overlap is a function
of local content, so the self-healing property holds — an edit's blast radius just grows by one chunk (the
one whose overlap changed); near-duplicate results the overlap creates are collapsed at retrieval (#217).
Chunking is **structure-aware** (#242): a boundary is never placed inside a fenced code block or a Markdown
table when the block fits within `maxSize`, so code/tables aren't halved mid-structure (which mangles both
rendering and the embedding); an oversized block instead begins its own chunk. Atomic regions are a pure
function of content, so self-healing is preserved.
`IngestOptions.DryRun` (CLI `kb import --dry-run`) runs chunk + select only — no embed, no write — and
reports what *would* happen (chunk count, kept/queued/dropped/skipped, would-delete), to preview a large or
wrongly-scoped import before committing (#142). `IngestOptions.OnProgress` emits a running
`IngestProgress{Doc, Embedded, ToEmbed, Stats}` between embed batches so a long import isn't a black box
(#139): the CLI renders `embedding <doc>: X/Y chunks` to stderr, auto-import logs large-doc completion. It's
opt-in — without a callback the single-shot batch path is unchanged.

> **Day-one:** the ingest script is *not* required. Prototype ingest goes **through Claude** (paste a
> link/export; Claude reads → selects → calls `remember`/`link`). Write connector automation only when
> ingest becomes a repeatable bulk/scheduled routine.

**Storage optimizations (apply progressively, by need — PRD §13):** selection (strongest lever) →
quantization (`halfvec` → int8 → binary + re-rank) → Matryoshka dim reduction (768→256) → hot/cold
tiering → **re-embed from stored raw text** on model upgrade (why raw text is mandatory).

**Retention on source deletion (intentional).** Editing a source updates its chunks (per-source
reconcile); **deleting a source file does NOT remove already-imported content** — Brainiac is a *memory*,
so what it learned persists even after the source disappears. Ingest only reconciles sources it still
sees; it never prunes vanished ones (#107, decided to keep). To drop content: `docker compose down -v`
(wipe all) or delete the specific rows in Postgres.
