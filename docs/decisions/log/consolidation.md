# Decision log — Consolidation & extraction

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-16 — One nearest-neighbour computation, two consumers

Associations are already in the embeddings that exist; what was missing was a place to compute them
once. `core.Neighbors` is that place, with `k` and the distance ceiling as parameters rather than
constants, and `core.NeighborPairs` folds the same result to unordered pairs for review.

Two computations were the thing to avoid. Reading and curation would have drifted apart as soon as
either tuned its own, and a reader would then be shown an association no reviewer had ever seen. The
ceiling is deliberately loose at this layer — it bounds the work — and each consumer narrows it.

A neighbour stays inside its node's identity scope, the rule the semantic merge pass already uses, and
inside the caller's wall, so a hint cannot name a node the caller is not allowed to see. A node with no
summary embedding has no neighbours and is nobody's. Nothing here writes an edge: a neighbour is a
number, an edge is somebody's reason, and the two are never mixed.

### 2026-12-16 — A conflict needs an arity or an assertion

Pairing every repeated source and type with two targets treated an ordinary fan-out as a
contradiction, and most of what the queue offered was not one. Conflict detection now has two
sources, both narrow.

A **one-target** conflict pairs current edges only for relationship types the registry declares to
hold one target per source. For a many-target type, two targets are two facts, so nothing is paired.
An undeclared type is never paired either: without a declaration there is no way to tell the two
apart. The query folds spellings through the registry, so edges written with different spellings of
one type still pair while the stored string is left alone.

An **asserted** conflict is an edge whose own type says the ends disagree (`contradicts`, `corrects`).
It describes a single edge, so it carries no second target or edge id, and it leads the queue: a
statement outranks an inference. Each row now carries the reason it was surfaced.

Split candidates keep their existing rule and are still proposed from any repeated type — a node with
one type aimed at several targets may still conflate two entities, whatever the type's arity. Their
ranking no longer borrows the conflict tally, which would now be zero for nearly all of them; each
candidate carries its own pair count instead.

### 2026-12-16 — One relationship registry, with declared inverses

Conflict detection treats every repeated `from` + `type` with two targets as a contradiction, which is
only true for relationships that hold one target. Declared the vocabulary in one place in the core:
each type with its inverse, its arity, and the spelling variants that fold into it. Both directions of
a pair are listed, because arity is a property of a direction — a holder owns many things, a thing has
one owner.

The registry is consulted at **read** time only, so `link` keeps storing the type string it was given
and no stored row is rewritten; this extends the shallow write-time fold of #156 rather than replacing
it. The vocabulary stays **open** — an undeclared type remains a valid edge, it just carries no inverse
and is never paired as a contradiction, since without a declaration a second target cannot be told from
a second fact.

Verbs that name an operation (`supersedes`, `replaces`, `same_as`, `duplicate_of`, `retires`) are
reserved: they map to the operation that records them and are deliberately absent from the relationship
set, so the two can never overlap. A test asserts that, and another ties the types named in the MCP tool
schemas back to the registry so a client cannot grow its own list. This supersedes the non-binding seed
vocabulary of #156 for relationships; entity types remain a non-binding seed.

### 2026-12-11 — Rank and page the consolidation queue

The seven review sections have different signals, so each uses its own ranking instead of a score
shared across unlike candidates. Rank the complete candidate lists before taking a page, with stable
ID tie-breaks. Return full totals and a continuation offset that works even if some sections finish
early. Remove the rollup query's fixed cap so the tail can be reviewed. The core owns ranking and
paging, and the WebUI, MCP and CLI keep their existing review actions.

### 2026-12-11 — Report duplicates across project scopes

Consolidate reports `cross-scope` groups when current nodes share a non-empty normalized name and
the same discriminators apart from `project`. This surfaces facts saved globally and in a project,
and the same name saved in separate projects. Each finding carries the nodes' scopes for review.
Merge proposals retain their single-scope rule from #118. Project identity and recall visibility
remain independent of these findings. The report section is available to unwalled callers.

### 2026-12-11 — Keep non-ASCII letters in dedup keys

ASCII-only keys collapsed unrelated Cyrillic names to the same empty string. The normalized-name
checks in `remember` and `consolidate` use PostgreSQL's locale-aware `[:alnum:]` class. Go's batch
resolver keeps Unicode letters and digits, and both paths skip empty keys. MCP `remember` exposes
candidate node IDs so a reviewer can pass them to `merge` directly. Use `supersede` for replacements
so the operation records the relationship and retires the replaced node together.

### 2026-07-18 — Async batch-extraction infrastructure: separable submit/poll + job ledger (#383 part 1,

ingestion P2).** #326's `BatchExtract` *blocks* (submit → internal poll loop → fetch), so it can't back a
true async job. Split it: `Extractor.CreateBatch(items)` submits and returns the provider batch id
immediately, and `FetchBatchResults(id)` is a single **non-blocking** check — `(nil,false,nil)` while
processing, `(results,true,nil)` once ended — so a caller owns the polling cadence (`BatchExtract` now
layers its blocking loop over these). Migration 0022 adds an `extraction_batches` job ledger
(provider_batch_id + lifecycle status submitted→ended→applied/failed) with store CRUD
(`InsertExtractionBatch`, `SetExtractionBatchStatus`, `ExtractionBatchesByStatus`) — the work queue a
background poller reads. Additive: nothing writes the ledger yet, so no default behavior changes. Wiring
the ingest submit path (with a custom_id↔chunk mapping), the background poller that applies results to the
graph, the scheduler, and cross-doc entity resolution are follow-up #420.

### 2026-07-17 — Orphan + age-based staleness sweeps in Consolidate (#263, observability P2)

Staleness
only fired when a *source chunk changed* (`FlagStaleBySource`), so **chat-captured** edges (no `source_uri`)
and edges whose **source vanished** never aged out; and there was no sweep for **orphan** (edgeless) nodes
left behind after their relationships were retired/superseded. Added two read-only sweeps to the
`ConsolidationReport`: **`Aging`** — current, unflagged edges whose `COALESCE(last_confirmed_at, created_at)`
predates `EdgeStaleAge` (180 days), catching time-decayed decisions regardless of source; and **`Orphans`**
— current nodes with no current edge on either end. Both are **proposals only** (the report never mutates,
#262) — surfaced in `/api/consolidate` JSON and the `brainiac consolidate` CLI (with `confirm`/`retire-edge`/
link/delete hints). New store queries `FindAgingEdges`/`FindOrphanNodes`; DB-gated test (orphan surfaces,
linked nodes don't; a fresh edge isn't aging, a 365-day-old one is).

### 2026-07-15 — Rollups: "current state of X" on hub nodes (#198)

Rollup *candidates* (hub nodes with
many edges) were already surfaced in the Consolidate tab; this adds the rollup itself — a `rollup text`
column on nodes (migration `0007`), set via `Core.Rollup(nodeID, text)`, distinct from the identity
`summary` and never touching dedup. A principal may roll up only a node in its own namespace. Surfaced on
`get_node`, recall node objects, MCP (`nodeDTO.rollup` + a `rollup` tool), CLI (`brainiac rollup <name>
--text …` and shown in `brainiac node`), and the WebUI entities card. DB-gated tests in
`internal/core/rollup_test.go`. (Migration numbered `0007` per the convention — one past the highest
existing prefix.)

### 2026-07-08 — Pluggable local-LLM extractor (#164): made the `Extractor` seam real. An optional

Ollama chat model (`extraction.default: local-llm` / `EXTRACTOR=local-llm`, model required) turns
ingested hot chunks into nodes/edges via structured outputs (`/api/chat` + JSON schema), so a beefy
self-hosted box can auto-extract while a weak box keeps the free chat-driven path (default, unchanged).
Runs best-effort per chunk after the chunk reconcile (chunks are provenance and must persist even if
extraction fails). Chose a **review-by-default gate** over direct writes — a local model is weaker than
Claude — implemented as a third status **`proposed`**: extracted rows are invisible to every read (all
reads already filter `status='current'`) until a human approves them (WebUI Proposals tab, MCP
`proposals`/`review_proposal`, `GET/POST /api/proposals/...`). `extraction.review: false` writes live
`current` for a trusted model. Provenance `author=local-llm`. Nodes carry no unique constraint so
approval never collides; an approved edge promotes its endpoints and retires itself if a current edge
already covers the triple. Unit tests for the extractor (httptest); DB-gated core tests for the
propose→approve/dedup/review-off flows. Partially answers the §"open questions" item on a local
consolidation LLM — the *extraction* half is now local-optional; consolidation stays as-is. (#164)

### 2026-07-07 — Consolidate tab inline help (#153): the WebUI consolidation queue rendered five

sections (merge / conflicts / splits / stale / rollups) with no explanation, so a new operator had to
guess what a "keep « X »" or "Confirm" button meant. Added a one-line muted explainer under each section
header (what it is + what the action does). Static helper text, no deps, single-file WebUI style
preserved. Pairs with the concepts guide (#152). (#153)

### 2026-07-07 — Actionable graph conflicts (#148): `FindConflicts` already detected contradictions

(same `from`+`type`, different targets) but they were a **dead end** — read-only in the WebUI, and the
only resolution path (`supersede`) operates on *nodes*, which is wrong for an edge conflict (it would mark
a target node historical, corrupting its use elsewhere). Added edge-level resolution: `store.UpdateEdgeStatus`
+ `Core.RetireEdge(edgeID)` mark the losing edge `historical` (mirror of node supersession; recall still
reaches it via history — replacement, not deletion). Conflicts now carry both edge ids (`FindConflicts`
selects `e1.id, e2.id`; `Conflict` gains `EdgeA`/`EdgeB`). Surfaced: WebUI "keep « X »" buttons per side +
a rendered **Split candidates** section (was never shown), `POST /api/edges/{id}/retire`, CLI
`kb retire-edge <id>` and edge ids in the `conflicts` output. Still propose-not-apply: detection automatic,
retire an explicit human action. DB-gated test: two conflicting edges → retire one → conflict gone, loser
historical + reachable via history, missing id errors. (#148)

### 2026-07-07 — Recency-based staleness detection (#147): SYSTEM.md §8.3 specified the only *automatic*

"this might be outdated" signal — flag an edge when `source_modified_at > edge.created_at` — but it was
never implemented; `flagged_stale` was set purely by hand. Added `store.FlagStaleBySource`: Consolidate
now flags current edges whose source has a chunk with `source_modified_at > COALESCE(last_confirmed_at,
created_at)`. Comparing against `last_confirmed_at` (not just `created_at`) means a confirmed edge isn't
re-flagged until the source changes again — no re-flag loop. It reuses the existing Stale list + Confirm
action, so no new UI. This is the **one write** the librarian pass makes, and it's review-only (reversible
via Confirm, never alters meaning or supersedes) — consistent with "propose, not apply". Closes the
spec/code drift. DB-gated test: aged edge + newer source → flagged; Confirm → not re-flagged; source
changes again → re-flagged. (#147)

### 2026-07-04 — Tangled-node split + detector (#127): the mirror of merge, completing reactive

disambiguation. **Detector** (`store.ProposeNodeSplits`, surfaced in the Consolidate report as `Splits`):
flags nodes whose current edges contradict (same `from`+`type`, ≥2 targets) — a likely conflation.
**Op** `Split(nodeID, axis, routes)` (CLI `kb split`, `POST /api/split`; not MCP — edge-id routing is
review UX like `merge`): carves the node into scoped children `{axis:value}`, repoints each routed edge to
its child (collision-safe via `store.RepointEdgeEndpoint` — a colliding edge is retired, not duplicated),
and retires the parent if no current edges remain. Handles the case `disambiguate` (#126) can't: facts
belonging to *different* values, not the whole node. Decisions: children get **no** summary_embedding
(the parent's was the conflated one — misleading; re-summarize later); detector uses the contradictory-edge
signal only (the "two source clusters" signal is deferred, fuzzier). DB test: contradictory Config →
candidate → split into env=prod/env=staging children (one edge each), parent retired. (#127)

### 2026-07-03 — Reactive disambiguation (#126): new op `Disambiguate(nodeID, axes)` (MCP tool +

`kb disambiguate` CLI) — the reactive way to configure discriminators. When you notice one entity conflates
two things, you add the axis that separates them (`env=prod`) onto the existing node; its scope_key is
rewritten in place and its edges/facts move with it (they reference it by id — no routing). A later save of
the other variant becomes a distinct entity. Guard: if a current node already occupies the target
`(name, scope)`, it errors and points to `merge` (never silently folds). It's the mirror of Consolidate's
merge (merge collapses wrong duplicates; disambiguate separates a wrongly-conflated one). Store gained
`UpdateNodeScope`. Instruction block + tools list teach the move ("introduce an axis only when you see a
conflation, don't over-tag"). Splitting a genuinely *tangled* node (facts belonging to different values)
needs per-edge routing + a librarian detector — deferred to #127. DB test: re-scope preserves id+edges,
old scope emptied, staging variant distinct, collision errors. (#126)

### 2026-07-03 — Generic discriminators (#125): capture accepts arbitrary identity axes, not just

`project` — `remember`/`link` take a `discriminators` map (MCP) / repeatable `--disc key=value` (CLI),
merged with `project` (sugar; the flag wins on conflict) via `core.Discriminators`. `model.ValidateDiscriminators`
rejects empty or `;`/`=`-bearing keys/values (they'd corrupt the `k=v;` `scope_key` and let a crafted single
pair collide with a multi-pair set). Enables finer identity (`env=prod` vs `env=staging`) and unlocks the
**reactive** model (#126): live on `project`, introduce an axis only when you actually see a conflation —
no upfront vocabulary. DB-free tests (scope_key order-independence, validation, merge) + DB test (env axis
yields a distinct node; invalid disc rejected). (#125)

### 2026-07-02 — Consolidate respects identity scope (#118, part of #113): `ProposeNodeMerges` now groups

duplicate-name candidates by `(scope_key, normalized_name)` instead of name alone, so Consolidate never
proposes merging same-named entities across projects — closing the loop opened by #117/#116 (otherwise the
librarian pass would re-merge what scoped identity kept apart). Same-project duplicates still group as
before. DB-gated test: `OrderService{alpha}` vs `Order Service{beta}` → no proposal; two `Pay Service` in
the same project → one group. (#118)

### 2026-07-02 — Scoped node identity (#117, part of #113): a node's identity is now `canonical_name` +

a **discriminator** set (identity axes like `project`/`env`; empty = **global/shared**), not name alone.
Migration 0004 adds `discriminators jsonb` + a canonical `scope_key` (sorted `k=v;`, app-written); upsert
and dedup (`GetNodeByCanonicalNameScoped`, `FindNodesByNormalizedName`, `FindSimilarNodes` all scope-keyed)
key on `(scope_key, canonical_name)`. Effect: same-named entities in different projects stay distinct and
accrue their own facts; universal entities (empty discriminators) accrue globally. **Backward-compatible**:
discriminators default to `{}`/global, so existing nodes and callers behave exactly as before until #116
auto-populates `project` from context. Recall reads across all scopes (`store.AnyScope`) — the soft
per-project lens is #119; Consolidate scoping is #118. DB-gated test: two `Config{project:…}` stay distinct,
same-scope re-remember is idempotent, global `Config` is a third identity. (#117)

### 2026-07-01 — Interactive WebUI consolidation queue (#25): REST gains write endpoints

`GET /api/consolidate`, `POST /api/merge`, `POST /api/edges/{id}/confirm|flag-stale`; the WebUI adds a
Consolidate tab with per-group **Merge** buttons and per-edge **Confirm** buttons (batch review — the
highest-value screen). All actions call core; nothing bypasses it. DB-gated httptest covers
consolidate→merge. (#25)

### 2026-07-01 — CLI consolidate (#35): `kb consolidate` prints the librarian report (merge groups /

conflicts / stale / rollups); `kb merge --keep --drop` applies an approved merge. Scheduling is external
cron (`0 3 * * 0 kb consolidate`) per config `consolidation.schedule` — documented in §8. (#35)

### 2026-07-01 — M3 started. Consolidation core (#23/#24): migration 0002 adds `edges.flagged_stale`.

Lifecycle ops `FlagStale`/`Confirm`/`ProposeMerges`; `Consolidate()` runs the librarian pass returning
merge groups (normalized-name dups), conflicts (same from+type, different target), stale-flagged edges,
and rollup candidates (≥5 edges) — all human-reviewable, nothing auto-applied. `ApplyMerge` folds a
duplicate into a keeper (repoint edges, merge aliases, mark historical — reversible), atomic. Health
gains `% edges stale`. DB-gated test covers the whole flow. (#23,#24)
