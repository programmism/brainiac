# Decision log — Security & isolation (2/2)

Part of the [decision log](INDEX-2.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-10 — Version audit rows and cover all MCP verbs

Attribute composite capture to its own verb while retaining its component writes, log both
consolidation modes, and record edge and proposal status changes. MCP reads record the operation
and actor without copying query text or returned data. Existing and rolling-upgrade legacy
writer rows get version 1 via the column default. The current writer inserts version 2
explicitly so readers can compare audit entries within the applicable schema.

### 2026-07-16 — Write audit log (#267, security P0)

A company memory of sensitive data must answer
"who created/changed/deleted X" for compliance and insider-threat review. Added an append-only `audit_log`
table (migration `0013`) and a best-effort `c.audit(ctx, op, target, namespace)` (swallows its own errors
so it never fails the write it records) called from every mutation — remember, link, supersede,
disambiguate, split, merge, delete/handoff namespace, rollup, import. The acting identity is the
principal's name, or `operator` for an unscoped Layer-1 write. Read surface: `Core.AuditLog` + CLI
`brainiac audit`. Reads are not audited (higher volume, lower risk — a follow-up); true per-*human*
identity beyond the per-token principal is also future work.

### 2026-07-15 — Enforce the isolation wall on all by-id mutations (#265, security P0)

The Layer-2
wall was enforced on reads and on name-scoped writes, but the by-id mutations — `Supersede`,
`Disambiguate`, `Split`, `ApplyMerge`, and proposal `ApproveNode`/`RejectNode` — had **no** principal
check, so a principal could re-scope, supersede, or merge a node in another namespace by guessing its id
(cross-namespace takeover). Fix: `assertNodeWritable(ctx, db, id)` loads the node and rejects
(`ErrForbiddenNamespace`) when `node.project != principal.Write`; every by-id mutation now calls it. Plus a
principal may not re-scope the **`project`** axis (via disambiguate's `add` or split's `axis`) — that moves
an entity across the wall. Operators (no principal) are unaffected. DB-gated test in
`internal/core/mutation_wall_test.go`.

### 2026-07-15 — Namespace import/restore (#196)

Completes the #187 export round-trip: load a
`brainiac export` JSON bundle back into a namespace. Nodes are upserted via `Remember` (a same-name entity
already in the target is reused — no forked identity — and summaries are re-embedded); edges reconnect by
remapping endpoint ids old→new (an edge whose endpoint left the bundle is skipped and counted); chunks are
re-embedded from their retained text. Target defaults to the bundle's own namespace; a principal may import
only into its own write namespace. CLI `brainiac namespace import --in FILE [--project X]`. DB-gated tests
in `internal/core/import_test.go`.

### 2026-07-15 — Whole-namespace delete + handoff (#188, part of #120 — last follow-up)

`DeleteNamespace(project)` removes a namespace's nodes + edges + chunks in one tx (edges touching a
namespace node go first, to satisfy the FK and because a half-namespace edge is meaningless). An operator
deletes any namespace; a principal only its own write namespace. `HandoffNamespace(from, to)` re-scopes
every node + chunk from one project to another (a rename / ownership transfer) — edges follow their
endpoints by id, untouched, mirroring `UpdateNodeScope`/new `UpdateChunkScope`. Handoff is **operator-only**
(a principal renaming its own namespace would lock itself out) and **requires an empty target**, so it
never silently collides two same-named entities into one identity. This avoided the "principal-scoped
id-based curation" prerequisite by operating at namespace granularity, not per-id — merge/split/supersede
stay operator-only. CLI `brainiac namespace delete --project X --yes` / `namespace handoff --from X --to Y`.
DB-gated tests in `internal/core/namespace_test.go`. **Completes the #120 follow-up set** (#186 quotas,
#187 export, #188 delete/handoff, #189 WebUI auth).

### 2026-07-15 — Per-namespace export (#187, part of #120)

A namespace backup/hand-off:
`Core.ExportNamespace(project)` dumps all nodes + edges + chunks in one project as portable JSON, reusing
the Layer 2 wall predicate as the `WHERE` (`store.Export{Nodes,Edges,Chunks}`). Edges follow the same
**both-endpoints** rule as reads, so an export never carries a dangling reference outside the namespace.
Embeddings are omitted — recomputable from the retained raw text on import (§7), keeping the JSON small and
model-agnostic. Access: an operator (Layer 1) exports any namespace by name; a principal only one in its
read-set (a foreign name → `ErrForbiddenNamespace`, never a silent empty). Surfaced as CLI
`brainiac export --project X [--out FILE]`. Import/restore is a separate follow-up.

### 2026-07-15 — WebUI auth under hard isolation (#189, part of #120)

With principals on, every
`/api` read is walled, but the WebUI only sent its token on *writes* — so the search/graph tabs 401'd and
the token bar only appeared in write mode. Fix: `getJSON` now sends `Authorization: Bearer <token>` on
reads too (a harmless ignored header in Layer 1); `/api/capabilities` stays **public** even under isolation
(booleans only, no memory data — `principalAuth` allow-lists it) and gained `auth_required`, so the WebUI
shows the token bar and prompts for a token before it has one, then refreshes the active tab once saved.
Thin-adapter change only.

### 2026-07-15 — Layer 2 hard isolation — foundation (#185, part of #120)

Turned "hard isolation = a
separate stack per team" into **one server, many namespaces, per-token wall** — the only shape that adds
value over running a second stack (a shared graph + shared/global layer behind a per-caller wall). Model:
a bearer token → a `Principal{Read: []namespace, Write: namespace}`; namespace = the `project`
discriminator value (**no migration** — reuses the Layer 1 identity columns). Decisions: (1) enforcement
lives in the **core**, not an HTTP filter — a `Principal` rides on `context.Context` (`core.WithPrincipal`,
set by HTTP `principalAuth` per request and by the MCP process from config), and `readScope`/`pinWrite` are
the single choke points; a compiler-forced `store.Wall` on every multi-row read (`SearchChunks`,
`FindNodesByMention`, `FindSimilarNodes`, `EdgesForNode`, `GraphSnapshot`, `GetChunksBySourceURI`) means a
future read can't silently skip the wall. (2) Wall predicate is on `discriminators->>'project'` (not the
exact `scope_key`) so it walls multi-axis rows (`project=A;env=prod`) correctly; `$wall IS NULL` is the
Layer-1 sentinel. (3) **Edges** have no scope column → an edge is visible only when **both** endpoints are
in the wall, so a cross-namespace edge is hidden. (4) Single-node `get_node` lookups post-filter in core
(row fetched but withheld) so an id/name guess across the wall reads as "not found", never a leak. (5)
**Secure global default** — a namespace-scoped principal sees global only if its read-set explicitly lists
it. (6) **Write-pin** — remember/link/ingest force the `project` axis to the principal's single write
target; a caller naming another namespace is rejected (`ErrForbiddenNamespace`), not silently redirected.
(7) Under isolation the HTTP surface requires a principal token for **reads too**, and the operator-only
id-based curation write group is not mounted (crosses namespaces; deferred to #188). Off by default: no
`principals:` configured ⇒ Layer 1, byte-identical (proven by `TestNilPrincipalIsLayer1`). DB-gated tests
in `internal/core/isolation_test.go`. Follow-ups: #186 quotas, #187 export, #188 delete/handoff, #189 WebUI
read-auth.

### 2026-07-09 — WebUI write actions fixed (#168): a conflict-resolution (and any other write) button

threw a cryptic "invalid JSON" error. Root cause chain: default `clients.webui=read-only` ⇒ write
endpoints unmounted; the WebUI rendered action buttons regardless; clicking POSTed to an unmounted route ⇒
chi's plain-text 404 ⇒ the WebUI's `post()` blindly ran `r.json()` ⇒ parse error. (Even interactive would
have 401'd — `post()` sent no bearer token.) Fix: (1) `/api` now returns **JSON** for NotFound/
MethodNotAllowed so the API is uniformly JSON; (2) `GET /api/capabilities` (`{writable}`, no DB) lets the
UI gate its controls — read-only shows a hint instead of dead buttons; (3) a **token field** in the UI
(paste `AUTH_TOKEN` → localStorage → `Authorization: Bearer` on writes), chosen over embedding the secret
in the page or trusting the proxy, keeping secure-by-default; (4) a hardened `post()` that surfaces
non-2xx/non-JSON as a readable message (401 → "paste the AUTH_TOKEN"). Non-DB server tests for
capabilities + the JSON-404 guarantee. To actually act in the WebUI: set `clients.webui=interactive` +
`AUTH_TOKEN`, then paste that token in the UI. (#168)

### 2026-07-01 — Secure by default (#69, last P0): the app binds host-localhost only

(`127.0.0.1:8080` in compose) — not the LAN. **Write endpoints are off by default**: mounted only when
`clients.webui=interactive` AND `AUTH_TOKEN` is set, then gated by `Authorization: Bearer` (constant-time
compare); merge body capped at 64 KiB. Reads stay open (protect via the Caddy proxy). `server.New` takes
an `Options{Writable, AuthToken}`. DB-gated test: `/api/merge` is 401 without the token, 200 with. (#69)

### 2026-07-01 — Test isolation fix

DB-backed tests across packages share one Postgres and each
`TRUNCATE` — `go test ./...` runs packages in parallel, so they stomped each other (intermittent
failures like "recall nodes missing"). CI now runs `go test -race -count=1 -p 1 ./...` (packages
serialized). Lesson: shared-DB tests must not run concurrently.
