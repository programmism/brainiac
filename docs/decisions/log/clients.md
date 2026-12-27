# Decision log — Clients (MCP / CLI / WebUI / docs)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-28 — The app explains itself, in the app (#501)

The interface taught nothing. A newcomer met ten tabs, a token field and a force-directed graph, with
no page saying what the memory is, what the verbs do, or which tab was theirs; the spec and this log
are written for contributors. A **Help** tab now sits on the reading side of the tab bar, with seven
pages: what the system is, putting things in, getting things out, when it is wrong, the librarian, why
a fact ages, and the tabs themselves.

The prose lives in `internal/webui/static/help/*.html`, one file per page, fetched by `help.js` and
rendered into the section. Three reasons, in order. `index.html` is the last entry in `.filesize-allow`
and anything appended there grows the one file the cap already forgives. Help is text, and text edited
as text stays editable by whoever notices it is wrong — not as a string inside a script. And a page per
topic keeps each under the line cap as the system grows.

Keeping it current is the part that will decay first, so it is not left to discipline. Three tests hold
it: `internal/webui` serves every page `help.js` offers, `internal/core` builds its expected sentences
out of the constants the help quotes (the recall budget, the per-entity fetch limit, the three
half-lives, the review threshold), and `internal/mcpserver` checks that every verb the help teaches is
a registered tool and is still explained on the page that claims it. The expectations are built from
the constants rather than written beside them, since a literal keeps passing after the constant moves.
Each guard was checked by breaking what it guards. Change the budget and the help test fails in the
same PR, which is the point.

Styles are scoped under `#help` in their own stylesheet: the page's global rules right-align the last
cell of every table and uppercase every `h3`, which is right for a metrics table and wrong for prose.

### 2026-12-17 — Writing to the memory from the browser (#491)

The WebUI could read everything and add nothing: capture was MCP- and CLI-only, so anyone without an
agent or a terminal was a spectator. `POST /api/remember` and `POST /api/link` close that, in the
existing write group — mounted only on an interactive deployment with a token, like every other write.

Three choices worth keeping. A link without a `why` is refused at the edge, not stored empty: the
reason is what makes an edge checkable a year later, and a form is exactly where it gets skipped.
The duplicate candidates `remember` returns are shown as a question with a fold-in button, so the
answer is the person's and the merge stays the reversible operation it already was — nothing is
auto-merged, as everywhere else. And a verb an operation owns (`supersedes`) comes back as a 400
carrying the core's own message, which names the operation to use instead.

`author` defaults to `webui` when the form names nobody: the token is shared, so it records where the
claim came in, not who wrote it. Multi-user identity stays out of scope.

### 2026-12-17 — A page per entity, and a browse tab to reach it

The list from #489 gave the WebUI something to show; it did not give a reader anywhere to go. Every
name in a result was dead text, so following a thought — this hub, then what it relates to, then that
— meant typing a new query each hop. Reading a graph that way is not reading a graph.

Every entity name is now a link to `#node/<id>`: a page with the record, the aliases, the summary and
the rollup, then the relationships split by direction, each with its `why` and its source. Retired
relationships are counted but folded away behind a toggle, because the current picture is what a
reader wants first and the history is what they want second. Search is the one surface with no link:
it ranks chunks, and a chunk does not name the entity it came from.

The route lives in the location hash, so an entity page can be linked to, reloaded and reached with
the browser's own Back button. Leaving it restores the tab it was opened from rather than calling
`history.back()`, which would throw a reader who followed a link into the app straight back out of
it. The new code is a sibling script, `browse.js`, not more of `index.html`. (#490)

### 2026-12-17 — Listing the entities, for a reader with no question yet

Every way into the memory needed a question first: search ranks chunks for a query, recall answers a
why, `node` wants the name of something you already know. A person opening the WebUI, or an agent
asked what the memory even holds, had nothing to call — and a knowledge base you cannot browse reads
as empty.

`ListNodes` lists the entities themselves: newest first, narrowed by project, by type, or by a
case-insensitive substring of a name or alias, each row carrying the number of relationships it
currently has — the cheapest honest signal of a hub, a leaf or an orphan. `GET /api/nodes` and
`kb nodes` are the two adapters; the WebUI's own browse tab is a separate change.

Two deliberate choices. It is a filter, not a search: no embedding, no ranking, no spelling tolerance,
because a reader scanning a list wants a stable order, not a judgment. And it is keyset-paged on
(created_at, id) rather than offset-paged, so a write landing between two pages cannot make a row
repeat or disappear from the walk. The lens and the wall apply exactly as in recall. (#489)

### 2026-12-16 — A project fact may point at a global entity

`link` resolved both endpoints inside the caller's scope, so an agent working in a project could not
point a project fact at a shared entity — a vendor, a standard, a tool stored once without a project.
The global node was invisible to the call, a second node with the same name was created beside it, and
the entity's neighbourhood split in two: half its relationships on the shared node, half on the clone.

An endpoint is now looked for in the caller's scope first and globally second, and only then created.
The project's own node always wins, so a project that has its own `Gateway` keeps meaning that one, and
nothing resolves the other way: a global link never reaches into a project, because a global claim has
no business borrowing one project's entity. A walled caller reaches global only when global is inside
its read wall; a tenant that cannot see a shared entity cannot hang a claim on it either (#472).

This replaces the rule recorded on 2026-07-02 (#116) that `link` resolves and creates both endpoints
within one scope. What it cost — a project fact that mentions a shared thing silently grew a private
copy of it — outweighs what it bought. The risk it accepted in return is real and named here: a project
that means something of its own by a name the global pool already uses, and has not yet saved it, will
attach to the shared entity. The repair is `remember` in the project, which from then on wins. (#470)

### 2026-12-16 — `link` refuses the verbs that name an operation

Writing `replaces` or `same_as` as an ordinary edge records half of what happened: the graph says a
replacement occurred while both sides stay current, and a merge leaves two live nodes. `link` now
refuses the reserved verbs from the relationship registry and names the operation that records them
properly — `supersede`, `merge`, `retire_edge`. The refusal writes nothing, not even the endpoints a
link would otherwise create.

The guard sits on the link path only. `supersede` writes its own edge directly, as does `import`, which
restores an export and must not re-judge history. Extraction writes directly too, so extractor output
is not guarded here.

### 2026-12-11 — Keep agent memory writes linked

The pasteable agent instructions use a stable project name across checkouts, record an evidenced
relationship with each entity save, and verify links at the end of the session. Agents inspect
duplicate warnings before choosing a repair. The guide and `brainiac instructions` carry the same text.

### 2026-12-06 — Content lint for machine- and account-specific values (#463)

`scripts/check-file-size.sh` kept files readable; nothing checked what was *in* them. Absolute home
paths, private network addresses, intranet hostnames, credential-shaped strings, issue-tracker keys
and stray email domains all read fine on the machine that wrote them and are wrong everywhere else.

`scripts/check-content.sh` is the content half, built like the size check: one script, run from CI and
from git hooks. Built-in rules (`--generic`) are universal shapes and are what CI enforces. Anything
narrower is per-deployment, so it goes in a word list the script reads from outside the tree
(`LOCAL_TERMS_FILE`, else `~/.config/brainiac/local-terms.txt`) — keeping a machine's vocabulary out of
a repository other people clone. Outside `--generic` a missing list is an error, not a silent pass:
a check that quietly does nothing is worse than no check.

Hooks (`make hooks` → `core.hooksPath=.githooks`) cover the two surfaces CI cannot: staged content
before it exists as a commit, and the message, which no diff pass sees. `pre-commit` also pins
authorship to `.github/allowed-email-domains`, so every checkout commits under the same identity.

Deliberate examples opt out per line (`lint-ok:`) or per file (`lint-ok-file:`) with a reason — a
redactor's own fixtures have to be token-shaped. Documentation placeholders are recognised and skipped,
so the usual `example.com` / `your-site` spellings need no marker.

### 2026-12-05 — Every file under the cap: the allow-list is down to the WebUI bundle (#454)

The 250-line cap landed in #449 with an allow-list of 27 files that predated it. Those are now split
(#455–#461), and `.filesize-allow` holds one entry: `internal/webui/static/index.html`, exempt because
a single embedded page is a recorded decision (§3).

Every split was a pure move, verified by comparing the token multiset of the old file against the new
ones — the check caught two section markers that a naive cut dropped. Files were grouped by what a
reader comes for, not alphabetically: a connector keeps its type, options and `Fetch`/`Watch` together
and moves the wire calls out; `internal/core/ingest.go` separates the loop, one document, and embedding.

Two test-harness bugs surfaced on the way, both pre-existing and both fixed in #459. `test-isolated.sh`
waited on a unix-socket `pg_isready`, which passes while initdb's temporary server is up and the real
TCP listener is not. `TestReencryptAll` truncated only chunks although `ReencryptAll` also walks
`edges.why`, so it broke as soon as a test encrypting edges sorted ahead of it — file order is part of
the contract between tests that share a database.

The cap is now enforced for new files by CI alone; the allow-list ratchet refuses a line for a file
that is already under it.

### 2026-12-05 — Operator tools on MCP: the WebUI's operator surface for agents (#450)

The WebUI could do eight things MCP could not — `health`, `system_status`, `graph`, `logs`,
`consolidate`, `merge`, `split`, and the edge lifecycle (confirm / flag-stale / retire) — so curating or
diagnosing the memory meant a human opening a browser. The core already owned every one of them; only
the thin MCP adapter was missing. Added them as tools, with `edge_status` folding the three lifecycle
verbs into one action enum (fewer tools, less context per session) and `consolidate` returning full
counts plus a bounded sample per section (default 10) so one call answers "is there anything to do"
without paging the graph.

**Layer 1 only.** `addOperatorTools` returns early when a principal is bound: the reports count the
whole corpus, edges are not namespace-scoped, and the HTTP API already withholds the same writes and
`/logs` from a per-token principal (#268). `logs` additionally needs a log ring, which only the HTTP
process has — the stdio binary logs to its own stderr — so it registers only when one is passed.

**Destructive operations stay off MCP**, as decided for `erase` (2026-07-18, #272): `erase`,
namespace delete/handoff and the retention sweep remain CLI-only, so an agent cannot delete memory
mid-conversation. This decision widens the agent surface to *review and repair*, not removal.

**It is a deliberate reversal** of the earlier line that the curation verbs are "operator" verbs an
agent does not touch mid-conversation. What that line protected — nothing destructive, nothing silently
automatic — still holds: every one of these tools either reads, or applies a change a caller asked for
by id, and all of them stay reversible (merge keeps aliases, retire keeps history).

`mcpserver.New` now takes an `Options` struct (`Import`, `Principal`, `Logs`) instead of positional
arguments, which is what let the log sink in without a fourth parameter. Tests cover the gating in both
directions and a DB-backed round-trip through flag → consolidate → confirm → merge → retire.

Still open: `ingest` remains unregistered over the HTTP transport, because the import dispatcher and the
OCR shell-out live in `cmd/mcp`. Sharing them is a separate change.
