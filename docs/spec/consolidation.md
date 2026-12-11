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
   recall visibility intact and offers no merge action.
1a. **Split candidates (the mirror of dedup)** — propose **splits** for a node whose current edges contradict
   (same `from`+`type`, different targets): a signal it conflates two entities. The report lists the node with
   its edges; a human routes them with `Split(nodeID, axis, routes)` (CLI `kb split`, `POST /api/split`),
   which carves the node into scoped children (`{axis:value}`) and retires the emptied parent. Reversible.
   Reactive counterpart to `disambiguate` (which moves a whole node); together they cover both conflation
   shapes (#126/#127).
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

4. **Conflict detection** — surface contradictions (same `from`+`type`, different targets) for human
   resolution, carrying both edge ids. Node/edge `type` is **normalized on write** (`core.normalizeType`:
   case + separators folded, `writes-to`/`writesTo` → `writes_to`; synonyms untouched — #156) so a
   contradiction written with a different spelling still matches. Resolve by **retiring the losing edge**
   (`RetireEdge` → `status =
   historical`, the edge-level mirror of supersession): WebUI "keep « X »" buttons, `POST
   /api/edges/{id}/retire`, or CLI `kb retire-edge <id>`. Replacement, not deletion — recall still reaches
   the retired edge via history. Detection is automatic; resolution stays an explicit human action (#148).
5. **Rollups** — a node with many edges gets a "current state of X" summary linking to detailed history;
   creates the two reading levels (*what is now* over *how we got here*).

The librarian pass is **mandatory, not optional** — skipping node dedup is the top failure mode (§11).

**Running it.** `core.Consolidate()` proposes; it never auto-applies. Surfaces:
- **CLI:** `kb consolidate` prints the report; `kb merge --keep <id> --drop <id>` applies an approved merge
  (`Core.ApplyMerge`), `supersede`/`link` handle the rest.
- **Schedule:** external cron, e.g. weekly `0 3 * * 0 kb consolidate` (matches `consolidation.schedule` in
  config). A scheduled run surfaces candidates for review; humans approve merges via the CLI or the WebUI
  consolidation queue (#25).
