# Consolidation

The librarian pass: dedup proposals, conflicts, staleness, review queue.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 8. Consolidation ("Librarian" pass)

Scheduled or on-demand; walks the graph (small), not the corpus. Drivable by Claude-in-chat or a local
Ollama LLM; reviewable in the WebUI consolidation queue.

**Extraction review queue (the `local-llm` extractor's gate, §7).** When the optional local extractor is
on, its output is written with a third node/edge status — **`proposed`** — alongside `current` and
`historical`. Every read (search, recall, graph, dedup) already filters `status = 'current'`, so proposed
rows are **invisible to the memory until approved**: a weaker local model can suggest structure without
polluting recall. Review is exposed on all three surfaces — WebUI **Proposals** tab, MCP `proposals` /
`review_proposal` tools, and `GET /api/proposals` + `POST /api/proposals/{nodes|edges}/{id}/{approve|reject}`.
**Approve** flips a row to `current` (approving an edge also promotes its endpoints, so a live edge never
dangles off an invisible node; if a current edge already covers that `(from,to,type)` the proposal is
retired instead); **reject** flips it to `historical` (kept as a record, never deleted). Provenance is
stamped `author=local-llm`. The gate is a config toggle — `extraction.review` (default `true`);
`review: false` writes extracted rows straight to `current` for an operator who trusts their model.

1. **Node dedup / canonicalization** — propose merges by name similarity or `summary_embedding`
   proximity, **within a single identity scope** (`scope_key`, #118); **human confirms** (auto-merge collapses real entities —
   always reversible, alias history kept). Without this the graph fragments into disconnected islands.
   Exact-name dedup lowercases names and keeps letters and digits. PostgreSQL uses its locale's
   `[:alnum:]` class, so use a locale that recognizes the scripts in your data. Go's batch resolver
   uses Unicode letters and digits. An empty normalized key is ignored. MCP `remember` returns each
   duplicate candidate's `node_id` for review and merge.
   **Cross-scope duplicates** are a separate, report-only finding with reason `cross-scope`. The pass
   groups current nodes with the same non-empty normalized canonical name and matching non-project
   discriminators when they span two or more projects, counting global as a project scope. This
   catches facts saved with and without a project while respecting axes such as `env`. The report
   is available to unwalled callers in the CLI, MCP, REST and WebUI. It leaves node identity and
   recall visibility intact and offers no merge action; the repair is decided pair by pair through
   `cross_scope_queue` and `review_pair`.
   A group every pair of which somebody has decided leaves the section, exactly as a merge group does,
   and stays while any one pair is open. Hiding it hides no unrepaired duplicate: a pair sharing a name
   takes only `merge`, which merges them, or `dismiss`, which says there was nothing to repair (#479).
1a. **Split candidates (the mirror of dedup)** — propose **splits** for a node whose current edges repeat a
   type at different targets: a signal it conflates two entities. The report lists the node with
   its edges; a human routes them with `Split(nodeID, axis, routes)` (CLI `kb split`, `POST /api/split`),
   which carves the node into scoped children (`{axis:value}`) and retires the emptied parent. Reversible.
   Reactive counterpart to `disambiguate` (which moves a whole node); together they cover both conflation
   shapes (#126/#127).
   A type the vocabulary declares to hold **many** targets is skipped: declaring it many-valued is the
   statement that a second target is a second fact, so a hub repeating it is not a question. An undeclared
   type still counts, because nothing has been said about it either way (#480).
   **Answering one** — `DismissSplit(nodeID, why)` (MCP `dismiss_split`, CLI `kb dismiss-split`) records
   that the node is one entity. It writes nothing to the graph and drops the node from the section for the
   types it repeats today; a type it has never repeated brings it back, another target on an answered type
   does not. That asymmetry is the point: an active hub gains targets daily, and an answer undone the same
   day is not an answer.
2. **Replacement, not deletion** — `supersedes` edge + `status=historical`.
3. **Staleness** — Consolidate auto-flags an edge "possibly stale, verify" when its source changed since we
   recorded it: a chunk for the edge's `source_uri` has `source_modified_at > COALESCE(last_confirmed_at,
   created_at)` (`store.FlagStaleBySource`, #147). Comparing against `last_confirmed_at` means a **confirmed**
   edge isn't re-flagged until the source changes *again* (no loop). Flags for review only — `Confirm` clears
   it; nothing is superseded automatically. Manual `flag_stale` still works alongside.
> **"Human" here means a reviewer, not a pipeline.** The invariant is that nothing merges, splits or
> retires itself: every change is an explicit call naming the ids. Since 2026-12-05 an agent on a
> Layer-1 deployment can make those calls over MCP, the same as a person in the WebUI. Destructive
> operations (erase, namespace deletion, retention sweep) remain CLI-only.

4b. **Nearest neighbours** — `core.Neighbors` is the one place neighbours are computed, with `k` and
   the distance ceiling as parameters. Reading and curation both call it; neither computes its own, or
   the two would drift and a reader would see associations no reviewer ever did. Neighbours stay inside
   the node's identity scope and inside the caller's wall, and a node without a summary embedding has
   none. `core.NeighborPairs` is the same computation folded to unordered pairs, nearest first. A
   neighbour is a measurement, never a relationship: an edge carries a reason, a neighbour a number.

5. **Freshness** — in place of a boolean age cutoff. A claim's freshness is 1 when asserted or last
   confirmed and halves over a half-life that depends on what is claimed: 180 days for an observation
   about how something behaves (also the default for an undeclared type), 365 for structure — what
   belongs to what, who owns it — and 730 for a decision, which stands until something replaces it.
   Each restatement stretches the half-life (`×(1 + log₂(1 + confirmations))`), so an often-repeated
   claim outlives a one-off. Below `core.StaleFreshness` (0.5) the relationship is listed for review.
   An age cutoff could say only "older than N": every edge crossed it on the same schedule whatever it
   claimed, and the whole backlog arrived at once. An undeclared type with no restatements still reaches
   the mark at exactly that old cutoff. Half-lives live in the relationship registry (§2), one place,
   and are read at query time, so a reclassification needs no migration and is reversible.

   The registry is **wider than the list the tools suggest**: a type may be declared only to say how
   long its claim holds, carrying no inverse, because naming an inverse is a second statement about
   what the type means. A vague type is left undeclared on purpose — nothing has been said about what
   it claims, so the observation default is the honest answer. Declaring a type also declares it
   many-valued, which keeps a hub that repeats it out of the split candidates (§11.3). The edges a
   reserved verb's operation writes get a half-life too (`core.reservedHalfLives`), since the verb
   itself must stay out of the registry.

4a. **Pair review** — the curation consumer of §8's neighbour computation. `core.NeighborQueue` lists
   near pairs that no current edge joins and nobody has decided about, nearest first; the cutoff is a
   parameter and its default **awaits wider validation** — it came off a small sample. Four outcomes:
   `merge`, `dismiss`, `contradicts`, `link`. Every one requires a `why`: a distance is not a reason to
   change the graph, and nothing is ever merged automatically — the reviewer names the survivor. Each
   decision is recorded in `reviewed_pairs`, so a dismissed pair does not come back — not to the queue
   and not to the report's merge candidates, which drop the pairs already answered (a group of more
   than two stays while any of its pairs is open). A `link` or
   `contradicts` outcome may state a `confidence`, which is where that column is written.

4b. **Cross-scope queue** — the same detector that reports same-named entities living in different
   project scopes, expanded into pairs a reviewer can answer. `core.CrossScopeQueue` lists the
   undecided ones, each side carrying its scope, and drops those already recorded in `reviewed_pairs`;
   the decision is the ordinary `review_pair` — `merge` or `dismiss`, since a pair that shares a name
   cannot take a `link`: `Link` resolves its ends by name and both would be the same node. Whole-corpus and unwalled, like the detector: a
   principal sees one namespace, and the question only exists across namespaces. A merge across scopes
   requires **one side to be global** (`core.mergeableScopes`): folding one project's entity into
   another project's would erase the distinction identity is built on, while project ↔ global is the
   copy this queue exists to repair. Which side survives is always named — merging a project node into
   the global one widens what its relationships hang off, and merging the other way narrows it.

4. **Conflict detection** — surface contradictions for human resolution, carrying the edge ids and a
   `reason`. Two kinds: **asserted**, an edge whose type states the disagreement (`contradicts`,
   `corrects`) and which describes one edge only; and **one target**, two current edges of a
   relationship declared to hold one target that reach different ones. Types that hold many targets
   are never paired — two targets there are two facts — and the registry's spelling folds are applied
   as the queue is read. Asserted conflicts lead the queue, ahead of anything inferred from arity.
   Node/edge `type` is **normalized on write** (`core.normalizeType`:
   case + separators folded, `writes-to`/`writesTo` → `writes_to`; synonyms untouched — #156) so a
   contradiction written with a different spelling still matches. Resolve by **retiring the losing edge**
   (`RetireEdge` → `status =
   historical`, the edge-level mirror of supersession): WebUI "keep « X »" buttons, `POST
   /api/edges/{id}/retire`, or CLI `kb retire-edge <id>`. Replacement, not deletion — recall still reaches
   the retired edge via history. Detection is automatic; resolution stays an explicit human action (#148).
5. **Rollups** — a node with many edges gets a "current state of X" summary linking to detailed history;
   creates the two reading levels (*what is now* over *how we got here*). Writing one answers the
   section: the node carries the time its rollup was written and is listed again only once it has an
   edge newer than that (#481). A retired edge does not re-list it.

The librarian pass is **mandatory, not optional** — skipping node dedup is the top failure mode (§11).

**Review order.** Within the merge section, normalized-name groups come first, larger groups first,
followed by semantic pairs from closest to farthest. The oldest member of a normalized-name group is
the proposed keeper. Conflict pairs from smaller source/type groups come before larger fan-outs, and
split candidates come first when the node has more repeated-type pairs of its own — a count the
candidate carries, since conflict detection now reports a far narrower set. Flagged edges go oldest check first; faded
relationships go least fresh first (§5). Orphans with a summary or rollup come before bare
nodes, newest first within each group. Rollups rank by current edge count, highest first. Stable IDs
break ties. None of these priorities changes an approval or the age cutoff.

**On a timer.** `CURATE_INTERVAL` runs the librarian pass in the server and logs what it found. It is
**off by default and proposes only**: a merge, a retirement or a split changes what the memory claims,
and a timer has no basis for any of those. The one write a pass makes is re-flagging edges whose source
changed, which records a fact about the source rather than a judgement about the claim. Turning it on
had to wait for freshness (§5): under a boolean age cutoff the first automatic pass would have emptied
the accumulated backlog into one unranked queue. The first pass over an unswept corpus is long anyway —
a backlog to work through, not that day's faults.

**Running it.** `core.Consolidate()` proposes; it never auto-applies. `core.ConsolidatePage()` applies
the same zero-based offset and limit to each ranked section. The default limit is 10 when paging, with
a maximum of 100. `counts` gives the full totals by section and `next_offset` is present while any
section has items beyond the page. A changed graph can shift the positions between requests.

- **WebUI:** Consolidate shows five items per section, with Previous and Next. The REST API returns a
  page when `limit` or `offset` is provided and the full ranked report when both are omitted.
- **MCP:** `consolidate` returns the first page by default. Keep the same `limit` and pass
  `next_offset` as `offset` to continue. Only pass `refresh: true` when you want to refresh stale flags.
- **CLI:** `kb consolidate` refreshes stale flags and prints the full report. Use
  `kb consolidate --limit 10 --offset 10 --refresh=false` to read the next page without refreshing flags.
  `kb merge --keep <id> --drop <id>` applies an approved merge (`Core.ApplyMerge`).
- **Schedule:** external cron, e.g. weekly `0 3 * * 0 kb consolidate` (matches `consolidation.schedule` in
  config). A scheduled run surfaces candidates for review; humans approve merges via the CLI or the WebUI
  consolidation queue (#25).
