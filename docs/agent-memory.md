# Making Brainiac an agent's memory

Brainiac is a **long-term memory any MCP agent can share** — it consults it for
advice and saves new findings itself. It's not Claude-specific: MCP is an open
protocol, so Claude Desktop, Claude Code, Cursor, Cline, VS Code, or your own
agent (built on any MCP SDK) can all use it.

Two ingredients:
1. **Connect** the `brainiac` MCP server to the agent.
2. **Instruct** the agent (globally or per-project) to *use* the memory — recall
   before answering, and save findings/decisions as they happen.

## 1. Connect the MCP server
The server runs inside the container; agents launch it over stdio:
```
command: docker
args:    ["compose","-f","/ABSOLUTE/PATH/TO/brainiac/docker-compose.yml","exec","-T","app","/brainiac-mcp"]
```
`./brainiac mcp-config` prints this JSON. Put it wherever your agent registers MCP
servers:
- **Claude Desktop / Claude Code:** `claude_desktop_config.json` (or `claude mcp add`).
- **Cursor / Cline / VS Code / others:** their MCP servers config — same `command`+`args`.
- **Custom agent:** any MCP client SDK; spawn the same command as a stdio server.

(Everything runs in-container, so no Go and no exposed ports. A network/HTTP MCP
transport for remote agents is a future addition; today it's stdio.)

Tools exposed: `recall`, `search`, `remember`, `link`, `get_node` (fetch one entity's
full record + relationships, incl. an `as_of` date for its past state), `rollup`
(record a "current state of X" summary on a hub entity), `supersede`, `disambiguate`
(re-scope an entity when it conflates two things), `add_document` (store text the
agent read elsewhere), `ingest` (bulk import via a connector), and `proposals`/
`review_proposal` (review the local-extractor queue, when enabled).

On a Layer-1 deployment (no per-token principals) the agent also gets the operator set:
`health`, `system_status`, `graph` and `logs` to see the state of the memory and the
process, and `consolidate`, `merge`, `split` and `edge_status` to act on what the
librarian pass finds. Destructive operations are deliberately absent — `erase`,
namespace deletion and the retention sweep stay in the CLI.

## 2. The memory instruction (paste into the agent's system prompt / rules)
Use it **globally** (applies to every conversation) or per-project:
- **Claude:** account-level *Custom Instructions* = global; a *Project*'s custom
  instructions = scoped to that project.
- **Claude Code:** `~/.claude/CLAUDE.md` = global; `./CLAUDE.md` = per-repo.
- **Cursor/Cline/etc.:** global rules vs per-workspace rules.

```
You have a persistent memory provided by the `brainiac` MCP server. Treat it as
your long-term memory, shared across all sessions.

Choose `project` in this order: the project's canonical name supplied by the user,
the name configured in the project rules, the repository name from the local
`origin` URL (last path component, without `.git`), then the primary checkout's
root name or the workspace root name outside Git. Reuse that name across branches,
worktrees, and sessions. Pass it to `recall`/`search` for project questions and reuse
it on writes that take `project`. Omit `project` for general or cross-project
recall and for writes of universal facts. If the owner of a project-specific fact
is unclear, defer the write.

Before answering anything non-trivial (how or why something works, a decision, a
fact about our systems, projects, or past choices), first call `recall` (or
`search`) to check what is already known, and ground your answer in it — cite the
source_uri of each claim. If nothing relevant is found, say so briefly, then answer.
When recall surfaces an entity and you need its full record (aliases, type, summary,
and every relationship), call `get_node`; for a hub entity with a long history, read
its `rollup` for the current-state summary before replaying every edge.

Save decisions, rationale, and non-obvious findings as you learn them.
- Give every entity you save at least one meaningful relationship. Use `capture`
  to save a related pair in one call when both share a project (or are both global)
  and need no extra identity discriminators. If you use `remember` for the canonical
  name, type, and summary, follow it with `link` as part of the same save. Use the
  endpoints' shared `project` and any shared identity discriminators on `link`.
  A link from a project fact to a global entity — a vendor, a standard, a shared
  tool — works: pass the project, and an endpoint the project does not have is
  resolved against the global pool rather than copied into the project.
  Include `why` and add `source_uri` and `author` when known. If you have no evidence
  for a relationship yet, defer the entity write.
- Reuse canonical names and existing snake_case types such as `service`,
  `decision`, or `depends_on`. Recall first if an entity may already exist.
- Use `add_document` with the text and a stable `source_uri` when a passage should
  be findable verbatim later.

When `remember` reports duplicate candidates, use `get_node` to inspect the saved
node by ID and look up each candidate by name in the same project. Compare identity
discriminators, summaries, and relationships. Apply `merge` only for confirmed
duplicates in the same scope. Keep distinct entities separate and flag unclear
matches for review.

Use the repair that matches the evidence. `link` refuses these verbs — writing
`replaces` or `same_as` as a plain relationship would record half of what happened,
so it names the operation instead:
- `supersede` replaces an outdated decision and preserves its history.
- `disambiguate` moves a whole node under one identity value, such as `env=prod`.
- `move_node` relocates a node filed under the wrong project, or into the global pool.
- `merge` folds two nodes for the same entity in the same scope into one keeper.
- `split` separates a node whose relationships belong to distinct entities. Route
  each relationship to the child it describes. Add identity axes when a real
  conflation calls for them. When the report offers a split candidate that is
  simply a busy entity, say so with `dismiss_split` and a why: the node then
  stops being listed for the relationship types it repeats today.
If the repair tool is unavailable, report the proposed repair for operator review.

Restating a relationship you relied on is not waste: `link` on one already there
records a confirmation, which is how a claim keeps its freshness. For an entity,
re-`remember` it by name alone — passing a reworded summary replaces the one
stored, and a paraphrase is not an improvement.

`neighbor_queue` lists near pairs nobody has decided about, `cross_scope_queue`
lists the same name current in two projects, and `review_pair` records the
decision for either: merge, dismiss, contradicts or link. Every one needs a why,
and no pair is merged for you. State a `confidence` when you link one, low when
you are proposing rather than asserting.

Where a recall bundle carries `related_entities`, treat each one as a lead, not a
fact: it is an embedding distance with no recorded relationship and no reason
behind it. Check it before relying on it, and if it holds, `link` it with a why
so the next reader gets the fact instead of the guess.

To record that two saved facts clash without retiring either yet, link them with
`contradicts` (or `corrects`, when one supersedes the other's detail but both stand).
The review queue reads those first. When a relationship comes from a dated source,
pass `asserted_at` so it is not counted as asserted today.

Before ending a substantive session, review what you saved. Check that every
saved entity has a confirmed relationship. Add any missing links you can support
and review any remaining duplicate warnings. Briefly report what you saved and
which links or repairs still need evidence or review.
```
`./brainiac instructions` prints this block so you can pipe it into a rules file.

## Global vs per-project memory
One Brainiac serves many projects. How they share and stay distinct is built in
around one idea: **identity** (does a saved entity collide with a same-named one)
and **visibility** (what surfaces on recall) are separate.

- **Global memory (default):** save without a `project` and it's shared — one pool
  for universal facts (a vendor, a standard, a shared tool). Recall without a
  `project` spans everything.
- **Per-project memory (built in):** pass `project` when saving and recalling.
  - **Distinct identity:** `Config` saved globally, in project *alpha*, and in
    *beta* accrues facts in three separate entities. Consolidate can flag these
    under `cross-scope` when their normalized names and other identity axes
    match. The finding is report-only; `cross_scope_queue` turns it into pairs and
    `review_pair` decides one, after which it leaves both surfaces. Merge candidates
    come from within a single identity scope.
  - **Focused recall:** `recall`/`search` with a `project` return that project **+
    global**, not other projects; omit `project` to look across everything. The
    graph walk obeys the same line: an edge of a shared global entity is returned
    only when its other end is in that project or global too.
- **Finer axes (when a project alone isn't enough):** identity takes extra
  discriminators beyond `project` — e.g. `env=prod` vs `env=staging` for the same
  service. Pass them on `remember`/`link` (`discriminators` over MCP, repeatable
  `--disc key=value` on the CLI). Introduce an axis reactively: work with `project`
  until you actually see two things conflated, then add the axis that tells them
  apart. Keep the set small — these are identity keys, not descriptive tags.
- **Per-project isolation (hard, future):** the above is a *soft* lens (nothing is
  hidden — widen by omitting `project`). True separate memories with an enforced
  wall (privacy/compliance) are a future opt-in — see
  [issue #113](https://github.com/programmism/brainiac/issues/113) / #120. Until
  then, run a **separate Brainiac stack** per team if you need hard isolation.

## How it behaves
Tool calls are model-driven: the instruction strongly nudges the agent, but it
decides when to call. You can always steer explicitly — *"check your memory about
X"*, *"save what we just figured out"*, *"why did we choose X?"*. Duplicate entities
can be merged later in the WebUI **Consolidate** tab (or `./brainiac consolidate`).
