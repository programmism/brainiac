# Decision log — Clients (MCP / CLI / WebUI / docs)

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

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

### 2026-07-21 — Opt-in HTTP (streamable) MCP transport (#440)

The MCP server was stdio-only
(`cmd/mcp` → `StdioTransport`), and the documented deploy runs it as `docker compose exec app
/brainiac-mcp` — a subprocess **inside** the app container. Every `docker compose up -d` / `brainiac
update` recreates that container, killing the subprocess in every client; MCP clients do **not** auto-
restart stdio servers (they *do* auto-reconnect HTTP/SSE ones), so each session had to manually
reconnect. Fix: serve the same tool surface over **streamable HTTP** at `POST/GET /mcp` on the app's
chi router (`mcp.NewStreamableHTTPHandler` wrapping `mcpserver.New`), so clients register an HTTP
transport that reconnects on its own. Opt-in via `HTTP.mcp` / `MCP_HTTP` (off by default; stdio stays
the default transport), gated by the existing `bearerAuth(AUTH_TOKEN)` (it exposes write tools; the app
binds localhost). Fail-closed config: `MCP_HTTP` requires `AUTH_TOKEN` and is **Layer-1 only** — rejected
when hard-isolation principals are configured, since a single-principal HTTP surface would bypass the
per-request isolation the `/api` routes enforce (#120/#185). v1 omits the `ingest` tool over HTTP
(`nil` importFn; stdio/CLI keep it). Follow-ups: per-connection principal from the bearer token, and
ingest parity. Register: `claude mcp add --transport http brainiac http://localhost:8088/mcp --header
"Authorization: Bearer $AUTH_TOKEN"`.

### 2026-07-18 — One-shot `capture` macro + verb tiering (#281, DX P1)

The write surface exposed
`remember` + `link` as co-equal primitives, so recording an everyday decision meant two calls (create
entity, create entity, link) and a mental model of nodes-vs-edges before you could save anything. Added a
**`capture`** MCP verb that wraps the core (optional `Remember` for each endpoint's one-line summary, then
`Link` for the relationship + `why`) into a single call — both entities created and linked at once, the
simplest path to memory. Docs (`concepts-and-workflows.md`) now split the verbs into **everyday**
(`capture`/`search`/`recall`, with `remember`/`link` as the finer writes underneath) and **advanced
curation** (`disambiguate`/`supersede`/`rollup`/`as_of`) that the consolidation pass and operators own —
agents shouldn't reach for them mid-conversation. Pure logic stays in the core (`capture` composes existing
`Remember`/`Link`, no new business logic in the adapter); covered by the DB-gated MCP round-trip test
(capture → recall sees the edge; the optional summary makes the entity searchable).

### 2026-07-17 — First-run tutorial + troubleshooting (#276, product-docs P0)

Onboarding stopped at
"it's running" — no end-to-end example, no troubleshooting, and MCP setup looked like it needed a
hand-edited absolute path. Added `docs/first-run.md`: a 10-minute CLI-only walkthrough (`up` → `remember`
two nodes → `link` with a `--why` → `recall` the rationale back out → optional bulk `import` → wire MCP),
a **troubleshooting table** (model-still-downloading / `/readyz` 503, the `embedding.dims` schema-mismatch
error, embedder-unreachable, port-busy, MCP-not-connected, writes-off-by-default), and an **MCP verify
step** — pointing at `./brainiac mcp-config` (which already emits the absolute path via `$(pwd)`, so no
hand-editing) plus a "ask Claude to recall" check. Linked from README + laptop.md. Screenshots can't be
rendered in CI, so they're tracked as a capture-on-deploy checklist in `docs/images/README.md` (the
tutorial reserves the filenames). Docs-only.

### 2026-07-14 — Wrapper help no longer says "kb" (#178): running `brainiac` (bare) or `brainiac help`

forwarded to the in-container CLI, whose cobra help is hardcoded to `Use: "kb"` — so the help talked
about `kb` even though the user invoked `brainiac`. Two fixes: (1) the wrapper now has its **own** `help`
(also `-h`/`--help`, and the bare invocation) listing the wrapper verbs plus the forwarded CLI verbs;
(2) the CLI's root command name is read from **`BRAINIAC_CLI_NAME`** (default `kb`), and the wrapper
forwards CLI commands with `BRAINIAC_CLI_NAME=brainiac`, so sub-command help renders `brainiac search …`
when invoked through the wrapper while a direct `/kb` in the container stays `kb`. Verified both paths;
shell `sh -n` clean, CLI test covers the env-driven name. (#178)

### 2026-07-07 — Repo hygiene (#162): dropped a stray ~18 MB `mcp` binary committed by accident

(1df475c) — it was the whole repo size, unused (Docker builds from source), no secrets (only Go build
paths). Hardened `.gitignore` to exclude bare root-level build artifacts (`/mcp`, `/http`, `/cli`, `/kb`,
…) so `go build ./cmd/...` in the root can't sneak one in again (official builds go to `/bin` or `/out`).
History purge (for size) is a separate optional step. Prep for making the repo public. (#162)

### 2026-07-07 — Type normalization + seed vocabulary (#156, phase 1): node/edge `type` was free text, so

separator/case variants of one intent (`writes_to` / `writes-to` / `writesTo`) became **distinct types** —
fragmenting the graph and, worse, letting conflict detection (same `from`+`type` → different targets)
silently miss contradictions written differently. Added `core.normalizeType` (camelCase→snake, any run of
space/`.`/`-`/`_` → single `_`, lowered, trimmed; pure + idempotent), applied on `link`/`remember`. It
folds **case + separators only** — never synonyms, so it can't merge two genuinely-distinct types
(`publishes_to` stays distinct). Chose soft normalization + a **non-binding seed vocabulary** (in the agent
instruction block, MCP tool schemas, and `concepts-and-workflows.md`) over a hard vocabulary, which would
fight Brainiac's domain-neutrality. New-writes-only (no retro migration of existing rows). Tests: unit
(`normalizeType` cases + idempotency) + DB-gated (two edges typed `writes-to` and `writesTo` now surface as
one conflict). Alias maps (`publishes_to`→`writes_to`) remain a possible later step; see #156. (#156)

### 2026-07-07 — Concepts & Workflows guide (#152): reference docs (MCP tool descriptions, CLI help,

README) were good but there was no *task-oriented* guide — the curation verbs
(`consolidate/merge/split/retire-edge/confirm/disambiguate/supersede`) were scattered, worst for the
CLI/WebUI operator hitting the consolidation queue cold. Added `docs/concepts-and-workflows.md`: the
two-layer mental model, a verb cheat-sheet (what/when), the consolidation queue decoded, and a
scenario→action table. Linked from README. Docs-only; the WebUI inline-help counterpart is #153. (#152)

### 2026-07-02 — Project tagging at capture (#116, part of #113): `remember`/`link` (MCP + CLI) gained

an optional **`project`** — the agent, which knows its working context, passes the project it's in, and it
becomes the identity discriminator `{project: …}` (empty = global). Decided **agent-passes-in-call** over a
per-MCP-registration default: one Brainiac serves many projects/agents, and the memory instruction already
nudges the agent to tag saves. `Link` now resolves/creates **both endpoints within that scope** (scoped
`ensureNode`). Universal facts (a vendor, a standard) omit `project` and stay global. Instruction block +
`./brainiac instructions` updated to tell agents to tag by project. This activates the #117 machinery;
richer multi-axis discriminators (env/client) remain supported at the core level. DB-gated MCP test: same
name + different `project` → distinct nodes; same project → idempotent. (#116)

### 2026-07-02 — Agent-memory docs (#111 follow-up): documented how to make Brainiac any MCP agent's

long-term memory** — connect the stdio MCP server (Claude Desktop/Code, Cursor, Cline, custom SDK) and
paste an agent-agnostic **memory instruction** (recall-before-answering + save findings/decisions
proactively) globally or per-project. New `./brainiac instructions` prints that block; `docs/agent-memory.md`
covers connect + instruct + global-vs-per-project. **Per-project scoping is a soft convention today**
(source_uri prefixes + a `project:` note); **hard isolation = namespaces is future** (#113, PRD §21) —
until then run a separate stack per project.

### 2026-07-01 — Graph visualization (#26, M3 complete): `GET /api/graph?limit` (`store.GraphSnapshot`

→ `Core.Graph`, edges filtered to returned nodes) + a WebUI Graph tab. Chose a **compact built-in
force-directed SVG renderer** (~60 lines) over a heavy lib/CDN (Cytoscape) to keep the WebUI a
single embedded page with **no build step and no external runtime dependency** (self-hosted/offline
ethos); a richer lib can replace it later for large graphs. DB-gated `/api/graph` test. (#26)

### 2026-07-01 — REST API (#20, ADR 0001): `internal/server` now uses chi and mounts read-only

`/api/health`, `/api/search?q&k`, `/api/recall?q` over core (alongside `/healthz`/`/readyz`); `cmd/http`
builds the core and passes it in. Writes stay on MCP/CLI (WebUI is read-only). Added `json` tags to
`model` (embeddings are `json:"-"`, never sent). DB-gated httptest covers search/health + missing-param
400. Added chi. (#20)

### 2026-07-01 — cobra CLI (#16, M1 complete): `kb` exposes `migrate`, `health`, `search`, `recall`,

`remember`, `link`, `supersede` over core, plus `import/refresh/consolidate/reembed` stubs that error
with their issue ref. Command tree unit-tested; errcheck configured to ignore `fmt.Fprint*` (CLI output
errors aren't actionable). **M1 done — capture→recall works from Claude (MCP) and the CLI.**

### 2026-07-01 — MCP server (#15): `internal/mcpserver` exposes search/remember/link/recall/supersede

as typed MCP tools (official Go MCP SDK v1.6.1, `AddTool[In,Out]` with auto JSON-schema) forwarding to
core — no logic in the client. `cmd/mcp` wires config→pool→migrate→Ollama embedder→core→stdio (logs to
stderr to keep the protocol stream clean). DB-gated round-trip test uses the SDK's in-memory transport
(real client→MCP→core: remember→link→recall). **Claude can now capture and recall via MCP.** (#15)

### 2026-07-01 — Read-only WebUI (#21, M2 done): `internal/webui` embeds a single static page

(`embed.FS`) with Search / Recall / Health tabs (vanilla JS → `/api/*`); mounted by `server` as a
catch-all after the API/health routes. UI is a client only — all logic stays in core. Unit tests cover
embed serving + server mount. (#21)
