# Decision log — Retrieval & embeddings

Part of the [decision log](INDEX-2.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-11 — Fuse node retrieval by reciprocal rank

Use the same rank-fusion algorithm for chunks and nodes so additional node lists can participate
without calibrating their scores against cosine distance. Agreement between mentions and eligible
summary matches raises a node before the bundle cap. Chunk freshness remains a chunk scoring input.

### 2026-12-11 — Graph and empty-bundle golden evaluation

Eval uses the Recall retrieval path once per query so it measures the chunks, nodes, and directed
relationships the client receives. Preserve the source recall gate for queries with expected sources.
Score graph expectations and empty bundles independently, and report off-topic and near-domain
negatives separately to expose false positives on plausible questions with missing answers. Seed the
public graph from the synthetic Markdown corpus and keep goldens derived from private memory outside
the checkout.

### 2026-12-10 — Name-derived fallback vectors for new link endpoints

`link` creates missing endpoints with their canonical names as fallback summaries. Embedding the name alone
lets the endpoint seed vector recall and keeps placeholder tokens out of vector comparisons. The endpoint
uses the normal current-node identity, and `remember` can replace the fallback with a description in place.
Embeddings are prepared outside the write transaction, then the endpoints and edge are saved atomically.
The change applies to newly created endpoints. Existing nodes retain their stored metadata.

### 2026-12-10 — Drop the edge-to-chunk lookup from recall

Exact matches between edge and chunk source URIs are rare. Recall uses chunk search
and edge provenance for citations, avoiding the extra lookup for each distinct edge
source URI. The generated MCP output schema still includes `evidence`, and the handler
returns an empty array. REST retains the legacy `EvidenceChunks` key with a null value.

### 2026-12-10 — Cosine cutoff for lexical chunk matches

Full-text matches could reintroduce chunks rejected by the absolute cosine cutoff during vector search.
Apply the existing `retrieval.max_chunk_distance` to full-text candidates before the text-rank limit
and fusion. A qualifying keyword match can still add a chunk that falls outside the vector arm's
relative gap or candidate pool. Lexical results report the cosine distance used for admission.

### 2026-12-10 — Rank lexical node mentions before limiting

The candidate cap could discard specific mentions because the database chose which 32 matches to
return. Rank each node by the longest name or alias that matches, measured in alphanumeric characters,
so a specific phrase can rank above a shorter mention. Break ties by preferring a canonical name match
and then by node ID so the candidate list is stable.

### 2026-12-10 — Explain recalled nodes and graph endpoints

MCP edge results carry each endpoint's project and lifecycle status so an agent can distinguish a
current relationship from a historical endpoint. A batched lookup by node ID also respects the
caller's read wall. Recall identifies the path that admitted each node and includes the cosine
distance for semantic hits. Ambiguous canonical names expose an optional `candidates` array
alongside the single `node` object so the inferred MCP output schema stays compatible.

### 2026-07-18 — Retrieval distance thresholds are config, not consts (#332, retrieval P2)

The four
retrieval gates — chunk `MaxRelevantDistance`/`ChunkDistanceGap` (Search) and node `MaxNodeDistance`/
`NodeDistanceGap` (Recall) — were package consts, so tuning them for a different embedding model/domain
meant a rebuild. Threaded them through `core.New` as `WithRetrievalThresholds(RetrievalThresholds{…})` with
the consts as defaults (a zero field keeps its default, so partial overrides are safe), and wired
`config.yaml`/env (`RETRIEVAL_MAX_CHUNK_DISTANCE`, `RETRIEVAL_CHUNK_DISTANCE_GAP`,
`RETRIEVAL_MAX_NODE_DISTANCE`, `RETRIEVAL_NODE_DISTANCE_GAP`) validated to cosine range [0,2] / gap ≥ 0.
Logic stays in core: `filterByDistance` now takes the thresholds and Recall reads `c.retrieval`; the
adapters (CLI/HTTP/MCP) just map config → the option. The consts remain the single source of truth for the
defaults (config zero = "use the default"), so nothing drifts. Unit tests: core (default/partial-override
plumbing feeds `filterByDistance`) + config (env parse + range validation). Per-query percentile-break
gating stays a stretch goal pending the eval harness (#29).

### 2026-07-17 — Calibrated (relative) chunk distance gating (#215, retrieval P1)

Chunk retrieval
gated on a **single absolute** cosine cutoff (`MaxRelevantDistance = 0.75`) — non-portable across
model/domain/query-length: a weak query with only mediocre matches still returned a long barely-relevant
tail. Added **relative** gating in `filterByDistance` — a chunk is also dropped once it sits more than
`ChunkDistanceGap` (0.15) behind the **best** (nearest) hit — so a strong query keeps its tight cluster
while a weak one is trimmed to its few genuinely-close hits. Mirrors the node gate already in recall.go
(`MaxNodeDistance` + `NodeDistanceGap`). Both gates are monotonic over the nearest-first list, so it still
returns a prefix. Pure unit test in `search_test.go` (absolute-only, relative-gap-dominates, weak-query
cluster). Eval-tunable (#29); making the thresholds **config** rather than consts (the issue's second
half) shipped in #332.

### 2026-07-17 — Sentence-overlap chunking (#214, retrieval P1)

The CDC chunker cut with **zero
overlap**, so a "why" spanning a boundary was halved and neither side won retrieval. `chunk.Split` now
layers a bounded, sentence-aligned overlap onto the content-defined cores: each chunk after the first is
prefixed with the previous core's trailing sentence(s), capped at `overlapMax` (256 B) and snapped to a
sentence terminator (`. ! ?` / newline), falling back to a word break so it never starts mid-word/mid-rune.
Split was refactored into `splitCores` (unchanged CDC boundaries) + an overlap layer, so the **self-healing
property is preserved** — the overlap is a function of the previous core's local content, so re-ingest
still re-embeds only the edited region; the only cost is the blast radius growing by one chunk (the one
whose overlap changed). Chunk **count is unchanged** (same cores), only text/hashes differ, so the write
path's hash-reconcile skip/delete logic is untouched — but the first ingest after this ships **re-embeds
every doc once** (new hashes). Near-duplicate results overlap can produce are already collapsed at
retrieval (#217), which makes the overlap safe to enable by default. Pure unit tests in
`internal/chunk/chunk_test.go` (overlap present + suffix-derived, boundary/rune safety, determinism,
self-heal ≤ 3 chunks). Parent-doc pointer expansion (the issue's alternative) stays a follow-up.

### 2026-07-15 — nomic task-instruction prefixes (#210, retrieval P0)

`nomic-embed-text` is trained
for asymmetric retrieval and requires `search_query:` / `search_document:` prefixes; we were embedding
both queries and documents raw, silently degrading recall corpus-wide and making query/doc cosine
distances non-comparable. Fix: the Ollama embedder now prefixes documents (`Embed`/`EmbedBatch` →
`search_document:`) and exposes `EmbedQuery` (→ `search_query:`) via the new `plugins.QueryEmbedder` seam;
core's search/recall use `embedQuery`. Prefixes default on by model name (`nomic-embed`), overridable via
`WithTaskPrefixes`, and a symmetric model that doesn't implement `QueryEmbedder` is unaffected.
**Operational:** existing vectors were stored *without* the document prefix — after upgrading, run
`brainiac reembed` to rebuild them (raw text is retained, so no re-ingest). The tuned distance cutoffs
(`MaxRelevantDistance`, `MaxNodeDistance`, `SemanticDupThreshold`) were measured in the un-prefixed regime
and should be re-calibrated against a real golden set (tracked in #216).

### 2026-07-15 — Temporal recall — "what did we think about X on date Y" (#200)

Added **valid-time**:
a `superseded_at timestamptz` on nodes + edges (migration `0008`), stamped `now()` on the flip to
historical and cleared on a flip back to current — done inside `UpdateNodeStatus`/`UpdateEdgeStatus`, so
**every** retire path (supersede, merge, split, retire-edge, extractor reject) records when, with no
per-call-site change. `Core.GetNodeAsOf(id|name, asOf)` returns the entity (nil if it didn't exist by
asOf) with only edges live at that instant — `created_at <= asOf AND (superseded_at IS NULL OR
superseded_at > asOf)`, excluding legacy rows retired before valid-time existed (superseded_at NULL +
historical). The column lives only in WHERE clauses — **not** on the model/DTO — so no scan ripple.
Surfaced: MCP `get_node` `as_of` (RFC3339 or YYYY-MM-DD), CLI `brainiac node --as-of DATE`. DB-gated test
in `internal/core/temporal_test.go`. Caveat documented: pre-migration historical rows are invisible to
as-of views.

### 2026-07-14 — Persist node summary text (Tier 3 of #181 — closes it)

A node's description was
embedded into `summary_embedding` and the prose thrown away, so "describe X" had no text to return and a
node could not cite itself; the only human-readable fields were name/aliases/type. Fix: a `summary text`
column (migration `0006`) stored on `remember` alongside the derived embedding, carried on `model.Node`
(JSON `summary`) through every read (`nodeCols` + `scanNode`), and surfaced on all clients — MCP
`nodeDTO.summary` (both `recall` and `get_node`), `GET /api/recall`/`/api/node` (raw node JSON), CLI
`recall`/`node`, WebUI entities card. **Backfill:** re-remembering with a description updates the text
**and** re-embeds it together (`store.UpdateNodeSummary`), so prose and vector never drift; nodes created
before this stay NULL until re-remembered. Completes the tiered #181 (Tier 1 rich node objects, Tier 2
`get_node`, Tier 3 summary text).

### 2026-07-14 — Recall returns node objects, not bare names (Tier 1 of #181)

`recall` surfaced
entity nodes as `canonical_name` strings on the agent/human clients (MCP `recallOut.Nodes []string`,
CLI `nodeNames`, WebUI), discarding aliases/type/discriminators/status even though the core carries
full `[]model.Node` — so a caller that recalled an entity couldn't read its aliases without a direct
Postgres query. Fix: a `nodeDTO {id, canonical_name, aliases, type, discriminators, status}` (mirrors
`edgeDTO`) is now emitted from MCP `recall`; the CLI renders `name [type] (aka: …)`; the WebUI shows
type + aliases in the entities card. HTTP `/api/recall` already returned full node JSON (unchanged).
Chunk/edge output untouched. Follow-ups tracked in #181: a `get_node` by-id/name lookup (Tier 2) and
persisting node summary **text** — today only its embedding is stored (Tier 3).

### 2026-07-14 — Recall node precision + lexical matching

`recall` retrieved entity nodes by
`summary_embedding` proximity only, with the chunk-tuned cutoff (`MaxRelevantDistance = 0.75`) and
`DefaultRecallNodes = 5`. On a corpus dominated by one domain, a query about a sparse entity admitted
~5 weakly-similar nodes; their edges (traversed for *every* admitted node, cap 100) then flooded the
bundle with off-topic rationale. Two root gaps: (1) names/aliases are **not embedded** (only a node's
`Summary` is), so a query that literally names an entity had no vector path to it; (2) the cutoff was
too lenient for short node summaries and edges were taken from all admitted nodes without a relevance
order. Fix (`recall.go`, `store.FindNodesByMention`): a **lexical path** admits nodes whose
`canonical_name` or any alias occurs as a whole word/phrase in the query (distance-independent, ranked
first), plus a **precision path** for vector hits — a dedicated node cutoff `MaxNodeDistance = 0.55`
(distinct from the chunk 0.75) **and** a relative gap `NodeDistanceGap = 0.10` from the best hit, with
`DefaultRecallNodes` 5→3 and `maxRecallEdges` 100→40, edges traversed in relevance order. Grounded in
measured nomic-embed distances (a named entity sits well under 0.5 vs unrelated nodes >0.55; a foreign
query bottoms out ~0.59). Result: a query naming an entity returns that entity + its own edges/aliases;
a foreign query returns empty. Chunk search (`search.go`) is untouched. DB-gated tests added
(`recall_test.go`); the chunk-based eval harness (#29) does not cover node recall — a node-recall metric
is a follow-up.

### 2026-07-14 — `get_node` — direct entity lookup (Tier 2 of #181)

Added a by-name (project-scoped,
then global) or by-id read that returns a node's full record (aliases, type, discriminators, status)
**plus its edges** — the "I already know this entity; give me its details and relationships" path that
`recall` (semantic discovery) didn't serve. `Core.GetNode` wraps existing store reads
(`GetNodeByCanonicalNameScoped` / `GetNodeByID` + `EdgesForNode`); exposed as the MCP `get_node` tool,
`GET /api/node?name=|id=[&project=]` (404 on miss), and CLI `brainiac node <name> [--id] [--project]`.
Complements Tier 1. Remaining: persist node summary **text** (Tier 3, #181).

### 2026-07-06 — Recall/search scope provenance (#143): the soft lens (#119) returns project + global,

so a query scoped to an empty project silently gets **global** results that read as if they belong to the
project. Made scope legible without changing the lens semantics: every search/recall hit now carries a
`scope` label (`model.ScopeLabel` → `"global"` | `"project:NAME"` | raw scope_key), derived from each
chunk/node's discriminators — `SearchChunks` now selects `discriminators` so chunk hits carry it like nodes
already did. `RecallResult` gained `Scope` (the requested scope) + `ScopeFallback`, set true when a scoped
query found nothing in-project and **every** returned result is global (the "0 in this project; showing
global" signal). Surfaced everywhere: WebUI scope badges + a fallback banner, CLI scope tags (project-only,
global stays unmarked) + a fallback line, MCP `scope` per chunk + `scope_fallback` in the recall summary.
Unit test (`ScopeLabel`) + DB-gated test (alpha hit=`project:alpha`, global=`global`; recall vs empty
project flags fallback, recall vs populated project does not). (#143)

### 2026-07-03 — Soft retrieval lens (#119, part of #113): `Search`/`Recall` (MCP + CLI + HTTP) gained an

optional **`project`** — when set, retrieval is scoped to that project **+ global** over *both* chunks and
nodes; when omitted, it spans all scopes (cross-project search, unchanged default). Chose **default-scoped-
when-project-known**: behavior only narrows when the caller opts in by naming a project, so nothing breaks
for callers that don't. Chunks gained `discriminators`/`scope_key` (migration 0005) so the lens covers
documents, not just the graph; `add_document`/`ingest`/`import` accept `project` to tag chunks.
`store.ScopeFilter` (empty = all scopes; `LensFor(project)` = {project, global}; `ExactScope` for dedup)
unifies node + chunk scoping. Instruction block tells agents to pass `project` on recall/search. It's a
**soft** lens — nothing hidden, widen by omitting the project; hard isolation is still #120. DB-gated test:
same text under alpha/beta/global → alpha lens returns alpha+global not beta; no-project spans all. (#119)

### 2026-07-01 — Retrieval/robustness bundle (#73/#74/#82/#84): recall traversal is bounded —

`EdgesForNode` takes a limit (50/node) + caps on total edges (100) and evidence (30), so a hub node
can't flood the bundle. **Embedding-dim validation**: `config.Validate` requires `dims == 768`
(`model.SchemaEmbeddingDims`) and `Ingest` rejects a wrong-length vector with a clear error (no opaque
pgvector failure). **Empty queries** short-circuit in `Search`/`Recall` (covers the MCP path). Evidence
join now filters to `tier='hot'` (cold chunks stay out of answers). (#73, #74, #82, #84)

### 2026-07-01 — Retrieval relevance floor (#70): `Search` and `Recall` now drop hits beyond a cosine

cutoff (`MaxRelevantDistance`, default 0.75) so off-topic queries no longer return confidently-cited
garbage chunks/nodes. Tunable against the eval harness (#29). (#70)

### 2026-07-01 — Eval harness (#29): `Core.Eval(golden, k)` runs a golden query set through `search`

and reports **recall@k** + mean source recall + per-query hits (PRD §18). `kb eval --golden <file> --k`
prints it; `eval/golden.example.json` shipped. Objective quality proof across growth/model/threshold
changes. DB-gated test. (#29)

### 2026-07-01 — Core ops recall + supersede (#13/#14): `Recall` composes vector search + node

proximity + edge traversal (incl. supersedes history) + join of raw chunks by `source_uri` into a
cited evidence bundle (`RecallResult`; §10). `Supersede` adds a `supersedes` edge (new→old) and marks
the old node historical, atomically (replacement not deletion, §11.2). Added store graph helpers
(`GetNodeByID`, `EdgesForNode`, `GetChunksBySourceURI`, `UpdateNodeStatus`, shared `scanEdge`).
**The capture→recall loop now works end-to-end** (DB-gated tests in CI). (#13,#14)

### 2026-07-01 — Core ops search/remember/link (#10/#11/#12): `Core` now holds `pool + embedder`.

`Search` embeds the query → cosine kNN. `Remember` upserts a node — exact-name is idempotent (aliases
merged); otherwise inserts and **flags** duplicate candidates by normalized name (strip non-alnum,
"Order Service"=="OrderService") and summary-embedding proximity (≤0.15 cosine), never auto-merging
(§11.1). `Link` creates the edge and any missing endpoint nodes in **one transaction** (capture flow,
§9). Added store node finders (`FindNodesByNormalizedName`, `FindSimilarNodes`, `UpdateNodeAliases`).
DB-gated core test (CI) covers create/idempotent/dedup/link/search. (#10,#11,#12)

### 2026-07-01 — Ollama embedder (#8): `internal/plugins/ollama` implements `plugins.Embedder` over

`POST /api/embeddings` (`{model,prompt}` → `{embedding}`), []float64→[]float32, non-2xx/empty = error
(caller queues on failure, §11). Injectable HTTP client; unit-tested via `httptest` (no Ollama needed).
