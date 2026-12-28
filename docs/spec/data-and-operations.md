# Data model & core operations

Chunks / nodes / edges, provenance, and the operation set every client forwards to.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 5. Data model (domain-neutral)

Three tables; vectors and graph in the same Postgres. Full DDL in `migrations/` (mirrors PRD Appendix A).

- **`chunks` (Layer 1)** — `id, text (raw, always stored), embedding halfvec(768), source_uri,
  source_locator jsonb, quality_score, tier(hot|cold), content_hash, discriminators jsonb, scope_key text,
  created_at, source_modified_at`. HNSW cosine index on `embedding WHERE tier='hot'`. `scope_key` (empty =
  global) carries the same identity scope as nodes so the retrieval lens can restrict search to a project +
  global (#119).
  - *Raw text is mandatory:* needed to answer, and to **re-embed on model change without re-reading
    sources** (§7 optimization).
- **`nodes` (Layer 2)** — `id, canonical_name, aliases[], type, summary text, summary_embedding halfvec(768), name_embedding halfvec(768),
  rollup text, status(current|historical), discriminators jsonb, scope_key text, created_at, last_confirmed_at`.
  `rollup` is a curated "current state of X" synthesis over a hub node's edge history (#198) — descriptive
  prose, not identity, so it never affects dedup.
  `summary` is the human-readable description; `summary_embedding` is derived from it and powers semantic
  dedup. Recall also uses `name_embedding`, derived from `type · canonical name · aliases`. Blank fields
  and aliases are omitted, and aliases are comma-separated in stored order. A stub with only a name
  contributes that name as its entire document input. Both vector columns have current-node HNSW indexes.
  The summary text is returned to clients so a recalled/looked-up entity can describe and cite itself (#181, Tier 3).
  **Node identity = `canonical_name` + `discriminators`**
  (the identity-bearing axes: `project`, `env`, …; empty = global/shared). `scope_key` is their canonical
  serialization (sorted `k=v;` pairs, written by the app) and keys idempotent upsert + dedup, so same-named
  entities in different projects stay distinct while universal ones accrue globally (#117, §12).
- **`edges` (Layer 2)** — `id, from_id, to_id, type, why, source_uri, source_locator, author, status,
  superseded_at, created_at, asserted_at, confidence, last_confirmed_at, confirmations`. `confidence` is 0..1 or
  NULL when nobody said; it separates a curator's assertion from a machine's suggestion, and a low
  value is what "proposed" means. Its writer is the pair review (§8); every other write leaves it NULL. `asserted_at` is when the claim was
  **made** — `link` defaults it to the write time and a caller may backdate it to a dated source;
  a repeat is a confirmation and never moves it. Recorded, not yet read: the ageing sweep still uses
  its existing rule. FK indexes on `from_id`/`to_id`. `superseded_at` (and the
  matching column on `nodes`) is the **valid-time** stamp — set when the row flips to historical — that lets
  memory be queried *as of* a past date (#200); NULL for current rows and for rows retired before valid-time
  existed.

**Confirmation is restatement.** Saving an entity or a relationship that memory already holds *is* the
confirmation: `remember` on an existing node, and `link` on an existing edge, each bump
`last_confirmed_at` and `confirmations`. Asking a writer to confirm by hand is why the column stayed
empty, and a restatement costs them nothing. A first save asserts, it does not confirm, so a brand-new
row has zero confirmations and no confirmation time. Rows that predate the count start at zero.

**Design rule:** every edge carries **`why` + provenance + author**. That triple is what makes this a
memory of *decisions*, not a fact dump. `core.Link` refuses an empty or whitespace-only `why`, and
`Capture` before creating the endpoints, so every way in meets the rule and a rejected capture leaves
nothing behind. It carries `ErrInvalidInput`: an adapter answers that as a bad request (#521).

**Relationship vocabulary:** `core.relationRegistry` declares each known edge type with its half-life,
and optionally its inverse and its arity. Every entry must say how long its kind of claim holds; naming
an inverse is a separate statement, so a type may be declared for its half-life alone (#510). It is
read-time only — `link` stores the type it was given — and open: an undeclared type is a valid edge
with no inverse, ageing as an observation and never pairing as a contradiction. Only types declared to
hold one target per source can contradict; the registry is wider than the tools suggest (§8.5). Verbs that name an operation (`supersedes`,
`same_as`, `retires`) are reserved and are not edge types; the registry maps each to its operation and
`link` **refuses** them, naming the operation to use. The refusal writes nothing, not even the
endpoints. Operations themselves (and import, which restores an export) write their edges directly and
are unaffected.

**Supersession, not deletion:** changed decisions add a `supersedes` edge and mark the old node/edge
`status='historical'`. "Why we changed our minds" is the most valued content for onboarding.

**`namespace_usage` (counters)** — `(project, nodes, chunks)`, an O(1) per-namespace row count maintained
in-transaction by triggers on `nodes`/`chunks` (#229). It exists so the write-time storage quota check
(#186) is a primary-key lookup instead of a `count(*)` aggregate that grows with the namespace. The triggers
mirror actual row INSERT/DELETE 1:1 — and an UPDATE trigger nets a re-scope that moves a row's generated
`project` (guarded by `HAVING sum(delta) <> 0`, so unrelated updates never touch the counter) — so the
counters stay exactly equal to `count(*)`; `count(*)` remains the source of truth for the migration's
backfill and reconciliation.

## 6. Core operation set (the shared API)

Every client calls these; no client reimplements them. Surfaced as MCP tools, REST endpoints, and CLI
commands — same functions underneath.

| Operation | Purpose |
|---|---|
| `search(query, k, filters)` | Vector search Layer 1 (hot tier) → chunks + provenance |
| `remember(node)` | Upsert node with semantic dedup check (flags dups, never auto-merges) |
| `link(from, type, to, why, source, author)` | Insert edge with rationale + provenance |
| `recall(query)` | Hybrid chunk search + graph traversal (incl. `supersedes` history) → chunks and graph with provenance |
| `supersede(old, new)` | Replacement-not-deletion |
| `move_node(id, project \| global)` | Relocate one entity to another project; edges follow, Layer 1 only (#483) |
| `flag_stale(edge)` / `confirm(edge)` | Staleness lifecycle |
| `propose_merges()` | Dedup candidates for consolidation |
| `consolidate(options)` | The librarian pass (§8) |
| `ingest(source, opts)` | connector → select → chunk → embed → store |
| `reembed` | Rebuild chunk embeddings from stored raw text |
| `reembed --nodes` | Rebuild name and summary embeddings from stored node fields |
| `health()` | Metrics (§9) |

**Re-embedding** is a CLI maintenance operation. Both modes use the configured document embedder
and apply its task prefix when enabled. The node mode rebuilds name vectors across all statuses and
scopes, including nodes without summaries. The summary pass preserves legacy summary vectors whose
original text was never stored. New graph writes populate name vectors when the embedder is available.
Alias changes invalidate the old vector in the metadata write, and a refresh writes its replacement
only while the input fields still match. Run the node sweep to backfill existing rows and retry missed
refreshes. See [operations](../operations.md#rebuild-embeddings) for the commands.

**Client surfaces.** Every operation above is reachable from the CLI. MCP carries the memory verbs
always, and — on a Layer-1 deployment only — the operator set (`health`, `system_status`, `graph`,
`logs`, `consolidate`, `merge`, `split`, `edge_status`), so an agent can diagnose and curate the memory
it writes into. Under hard isolation those are withheld, as the HTTP API already withholds the same
writes and `/logs` from a per-token principal. Destructive operations (`erase`, namespace
delete/handoff, retention sweep) are CLI-only on every deployment. `move_node` is Layer 1 too:
re-scoping the project axis crosses the isolation wall, which no principal may do even to its own
entity, so the tool refuses a principal rather than hiding from it.

**Retrieval flow (`recall`):** hybrid chunk search → entity nodes (whole-name and identifier matches and independent
`name_embedding` and `summary_embedding` neighbor lists, §10) → traverse the admitted entities' edges. Clients cite the provenance
returned with chunks and edges. The traversal carries the project lens: with a `project` asked for, an
edge is returned only when **both** of its endpoints are in that project or global, so a hub two
projects share does not hand one of them the other's facts (#484). The narrowing is in the query, ahead
of the per-node edge limit, so a busier project cannot crowd out another's edges. The same line hides a
direct edge between two projects from both of their scoped recalls; the write side cannot make one
anyway, since a project-scoped `link` resolves its endpoints in that project and then globally. An
unscoped recall narrows nothing and still sees every edge. Neighbour hints need no rule of their own —
a neighbour is computed within one `scope_key`. For compatibility, MCP always returns `evidence: []` and REST returns
`"EvidenceChunks": null`.

Each recalled node includes a `reason` of `mention` (whole name or alias in the query), `identifier`
(identifier in a name or alias), `name_semantic` (name embedding match), or `semantic` (summary embedding match). Vector results include cosine
`distance`, including zero.

**Dividing the edge budget.** A bundle carries at most a fixed number of edges. One is reserved for each
admitted entity and the rest go in rank order, so every admitted entity with an edge inside the lens
keeps at least one while the most relevant entity keeps its depth. The earlier first-come rule let one
entity take the whole budget and returned the lowest-ranked entities with nothing attached,
indistinguishable from entities that have none; an equal share for everyone overcorrects the other way. Each node reports `edges_shown`
and `edges_omitted`, with `edges_omitted_is_floor` when its fan-out reached the per-node fetch limit and
the count is a lower bound; the bundle sets `edges_truncated` when anything was left out. Order within
one entity is newest first. Each vector list applies the same configured absolute distance cutoff
and its own relative gap from its nearest hit. All lists use the same project lens and namespace wall.

**Holding the bundle to a size.** The budgets above count things, and counting bounds nothing while each
thing may grow: a bundle's measured size climbs while every count stands still. `core.MaxRecallBytes` caps
the answer in the unit `recall_log` measures — the JSON encoding of the bundle — the only unit in which the
log can confirm the cap holds. Over it, whole items go from the bottom of the ranking, least load-bearing
first: hints, relationships, passages, entities. The first passage and the first entity always survive, and
no text is cut mid-item. Relationships come off the tail, which holds depth above each entity's reserved
one, so the cut cannot undo the division above; per-entity counts are recomputed from what survived.
`bytes_truncated` is a different fact from `edges_truncated`, true alongside it, and set too when nothing
more may go. It runs after `scope_fallback`; `get_node`, `graph` and export do not share this path.

**Related entities (off by default).** With `retrieval.related_entities` on, the bundle carries a
separate `related_entities` section: entities near the admitted ones by summary-embedding distance,
each with that distance and the bundle entity it sits near. They are **never** merged into `edges` —
an edge carries a reason somebody wrote, a hint carries a number — and anything already in the bundle,
or already joined to it by a recorded edge, is left out. `retrieval.related_entities_max_distance`
is the cutoff, the section is bounded, and the computation is the shared one in §8.

Recall fuses the eligible lists by node ID. Each list contributes
`1 / (60 + rank)` per node, with ranks starting at 1. Equal scores keep first encounter order,
and each node keeps its first result record. Recall reads mentions, identifiers, name vectors, then
summary vectors. The eight-node cap applies after fusion, and edges are
traversed in the resulting order.

**Node identifiers.** Tokens such as `Fern-314` have an ASCII letter followed by zero or more ASCII
letters or digits, a hyphen, and one or more digits, at ASCII word boundaries. Matching is
case-insensitive. A generated `tsvector` extracts those tokens from canonical names and aliases,
and a partial GIN index covers current nodes. Each lookup requires the prefix and number together
as a phrase, and matches any of the query's identifiers. Queries with zero identifier tokens skip
this lookup. Recall can still return evidence from its other lists.

MCP `recall` and `get_node` return endpoint projects and stored lifecycle statuses alongside each
edge's names and own status. `from_project` and `to_project` are empty for global entities. A current
edge can touch a historical node. An `as_of` lookup filters relationships by valid time and reports
the stored endpoint statuses.

`get_node` returns the primary match in `node` and, for an ambiguous canonical name, all visible
current matches in `candidates`, including the primary match. A principal's read wall and explicit
project constrain candidates. Without a principal, a project lookup considers that project and
global matches. The exact project identity takes precedence, followed by the exact global identity.
Other lookups use the newest eligible match when no exact identity takes precedence. A lookup by
ID addresses that one entity, and `as_of` excludes candidates created after the given time.

**Recall telemetry.** Each `Core.Recall` call attempts one insert into `recall_log`, including empty
results and failed calls. The row records its timestamp, requested project (empty for an unscoped
call), SHA-256 of the trimmed query, success, retrieval latency in microseconds, and counts of chunks,
nodes, edges, and evidence chunks in the final bundle. `best_distance` is the nearest dense chunk's
cosine distance before filtering. It is NULL when no dense candidate is measured. `bundle_bytes` is the
UTF-8 byte length of the compact JSON serialization of `RecallResult`, measured before any adapter
formatting. A failed call has zero counts and NULL distance and size. A serialization failure leaves the
size NULL. Latency ends before measurement and insertion. The insert has a one-second timeout. Insert
failures emit a warning and preserve the recall outcome.

Operators can inspect the last 24 hours directly in Postgres. The NULL distance group includes calls
without a measured distance, and the success flag identifies failed calls in that group.

```sql
SELECT project, succeeded, round(best_distance::numeric, 1) AS distance_bucket,
       count(*) AS calls, sum(bundle_bytes) AS total_bytes,
       percentile_cont(0.95) WITHIN GROUP (ORDER BY bundle_bytes) AS p95_bytes
FROM recall_log
WHERE at >= now() - interval '24 hours'
GROUP BY project, succeeded, distance_bucket
ORDER BY project, succeeded, distance_bucket;
```

Lexical node lookup ranks each node by its longest matching canonical name or alias, measured in
alphanumeric characters. Ties favor a canonical name match, then ascending node ID. The lookup
applies this order before taking up to 32 nodes.

**Hybrid chunk search (`search` and `recall`).** Both vector and full-text candidates must have a
cosine distance at or below `retrieval.max_chunk_distance` (`RETRIEVAL_MAX_CHUNK_DISTANCE`, default
0.75). Full-text matches require a usable embedding and are filtered before the lexical candidate limit.
They retain their text rank for fusion and report their cosine distance in `distance`.
`retrieval.chunk_distance_gap` applies only to vector candidates.

**Capture flow (default, chat-driven):** human investigates → tells Claude to save it → Claude calls
`capture` (or `remember`/`link` separately). Capture records optional endpoint summaries, then uses
`link` to upsert endpoints and add the edge (with `why`, provenance, author) in one transaction.

The [agent instructions](../agent-memory.md) choose one canonical project name for reads and writes,
pair entity saves with an evidenced relationship, and ask agents to verify those links and review
duplicate warnings before ending a session.

When `link` creates an endpoint, it uses the canonical name alone as the fallback summary and embeds it
when an embedder is configured. The endpoint is `current` with no inferred type or aliases. Only a scoped
lookup miss requires embedding, and an embedding failure aborts the link before it can persist any new
endpoints. `remember` can replace the fallback summary and its vector while keeping the node ID and edges.

### Audit coverage

| Verb | Coverage before schema v2 | Recorded operations |
|---|---|---|
| `remember`, `link`, `rollup`, `supersede`, `disambiguate`, `merge`, `split` | Direct entries | Same operation names |
| `move_node` | None | `move_node`, with the entity and both ends of the move |
| `capture` | Component writes only | `capture` with the edge ID, plus the component entries |
| `consolidate` | None | `consolidate`, with target `report` or `refresh` |
| `edge_status` | None | `confirm`, `flag_stale`, `retire_edge` with the edge ID |
| `review_proposal` | None | `approve_node`, `reject_node`, `approve_edge`, `reject_edge` with the proposal ID |
| `add_document`, `ingest` | None | `add_document` with the source URI, `ingest` for a non-dry-run connector import |
| `search`, `recall`, `get_node`, `proposals`, `health`, `system_status`, `graph`, `logs` | None | MCP tool name for successful reads, without arguments or results |
| Namespace import, delete and handoff, node/source erasure, retention and cold-tier sweeps | Direct entries | Existing operation names |
| Source deletion sync and change application, extraction batch submit and poll, re-embedding and manual tier changes | None | `sync_deletions`, `apply_changes`, `submit_extraction_batch`, `poll_extraction_batches`, `reembed`, `set_chunk_tier` |

Audit entries are append-only and best-effort. The acting principal is the token's principal name,
or `operator` in Layer 1. Targets and namespaces are optional. Edge and proposal status calls
record an entry when an existing target is updated. The refresh entry is written after the stale
flags update, even if building the rest of the report then fails. HTTP access logs cover ordinary
REST reads, including health polling.

Each persisted and displayed row has a `schema_version`. Version 1 identifies legacy entries
and is the database default for old writers during rolling upgrades. The current writer explicitly
sets version 2. Compare coverage and fields using the row's version.
