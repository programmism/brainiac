# Repository index

The map for anyone — human or agent — who needs to find the right file fast. Every file listed here is
small on purpose: read the one you need, not the tree.

- **Why the system is the way it is:** [../SYSTEM.md](../SYSTEM.md) (index) → `docs/spec/*`
- **What was decided and when:** [decisions/log/INDEX.md](decisions/log/INDEX.md) (+ [INDEX-2.md](decisions/log/INDEX-2.md))
- **Project rules for contributors:** [../CLAUDE.md](../CLAUDE.md)

## I need to…

| Task | Read |
|---|---|
| Add or change a **connector** (Notion, Slack, GitHub, …) | [spec/plugins-and-ingestion.md](spec/plugins-and-ingestion.md) · `internal/plugins/<name>/` · `internal/connectors` |
| Add or change an **MCP tool** | [spec/architecture.md](spec/architecture.md) · `internal/mcpserver` (registration in `mcpserver.go`, handlers in `tools_*.go`) · the core file that owns the operation (below) |
| Change the **in-app help** (or any behaviour a user sees) | `internal/webui/static/help/` · [spec/architecture.md](spec/architecture.md) |
| Add or change a **REST endpoint** | `internal/server` · `cmd/http` |
| Add or change a **CLI command** | `cmd/cli` |
| Change **retrieval** (search, recall, ranking) | [spec/data-and-operations.md](spec/data-and-operations.md) · `internal/core/{search,recall}.go` — then measure it: [eval.md](eval.md) |
| Change **chunking or selection** | `internal/chunk` · `internal/plugins/density` |
| Change the **schema** | `internal/store/migrations/` (forward-only) · `internal/store` |
| Work on **dedup / conflicts / review queue** | [spec/consolidation.md](spec/consolidation.md) · `internal/core/{consolidate,extract,lifecycle}.go` |
| Work on **auth, tokens, isolation** | [security.md](security.md) · [decisions/log/security-1.md](decisions/log/security-1.md) · `internal/server` · `internal/core/principal.go` |
| Work on **deploy, images, env** | [spec/deployment.md](spec/deployment.md) · `docker-compose.yml` · `scripts/` |
| Debug a **running instance** | [runbook.md](runbook.md) · [operations.md](operations.md), [restore-drill.md](restore-drill.md) |
| Stand it up for the first time | [getting-started.md](getting-started.md) · [first-run.md](first-run.md) |

## Packages

Logic lives in `internal/core` **only**. `cmd/*`, `internal/server`, `internal/mcpserver` and
`internal/webui` are thin adapters — if you are about to add a rule to one of them, it belongs in core.

| Package | Owns |
|---|---|
| `internal/core` | All business logic: the operation set, retrieval, consolidation, ingest orchestration |
| `internal/store` | Every SQL statement, the pool, migrations (`migrations/`), vector access |
| `internal/model` | Domain types: chunks, nodes, edges, trust, tiers |
| `internal/chunk` | Content-defined chunking |
| `internal/doctext` | Turning a source file (pdf, docx, html, …) into text |
| `internal/plugins` | The four seams: connector, extractor, selector, embedder |
| `internal/plugins/<name>` | One implementation each: `notion`, `slack`, `github`, `gitlab`, `jira`, `confluence`, `gdrive`, `gmail`, `linear`, `markdown`, `ollama`, `anthropic`, `density` |
| `internal/connectors` | Builds a connector from config — the single construction switch |
| `internal/config` | The one YAML file + env overrides |
| `internal/server` | HTTP: REST API, health, the WebUI mount, the MCP-over-HTTP mount |
| `internal/mcpserver` | MCP tool definitions forwarding to core |
| `internal/webui` | Serves the embedded single-page UI |
| `internal/applog` `internal/logbuf` `internal/metrics` `internal/sysstat` | Logging, the in-memory log ring the UI reads, metrics, process/container stats |
| `internal/oauth` | OAuth refresh-token grant for connectors |
| `cmd/http` | The app binary: wiring, boot, migrations |
| `cmd/mcp` | The stdio MCP binary |
| `cmd/cli` | `kb` / `brainiac` operator commands |

## Core operations → file

| Operation | File in `internal/core` |
|---|---|
| `Search` · `Recall` · `GetNode` / `GetNodeAsOf` | `search.go` · `recall.go` (+ `recall_edges.go`, the edge budget) · `getnode.go` |
| `Remember` · `Link` · `Supersede` · `Rollup` · `Disambiguate` · `MoveNode` | `remember.go` · `link.go` · `supersede.go` · `rollup.go` · `disambiguate.go` · `move.go` (+ `rescope.go`, the shared scope write) |
| `Ingest` / `IngestText` · `ApplyChanges` / `SyncDeletions` | `ingest.go` · `watch.go` |
| `Consolidate` · `ApplyMerge` · `Split` · `ProposeMerges` | `consolidate.go` · `split.go` · `lifecycle.go` |
| `Confirm` · `FlagStale` · `RetireEdge` | `lifecycle.go` |
| `Proposals` · `Approve*` / `Reject*` · batch extraction | `extract.go` · `batch.go` |
| `Health` · `SystemMetrics` · `Graph` · `AuditLog` | `health.go` · `sysmetrics.go` · `graph.go` · `audit.go` |
| `Reembed` · tiering · retention · `Erase*` | `storage.go` · `erase.go` |
| Namespaces: export / import / delete / handoff | `export.go` · `import.go` · `namespace.go` |
| Eval (source recall@k, graph, empty bundles) | `eval.go` |

## Guides

| Guide | Answers |
|---|---|
| [getting-started.md](getting-started.md) | Install and run it the first time |
| [first-run.md](first-run.md) | The guided tour: save two facts, recall the rationale |
| [concepts-and-workflows.md](concepts-and-workflows.md) | What a node/edge/chunk is and how a session uses them |
| [agent-memory.md](agent-memory.md) | Wiring Brainiac as an agent's long-term memory |
| [api.md](api.md) | The REST surface |
| [deployment.md](deployment.md) · [managed-postgres.md](managed-postgres.md) · [laptop.md](laptop.md) | Where and how to host it |
| [operations.md](operations.md) · [runbook.md](runbook.md) | Backups, updates, incident steps |
| [updating.md](updating.md) | Moving to a new release, scheduling it, rolling back |
| [faq.md](faq.md) | The questions newcomers ask first |
| [security.md](security.md) | Tokens, isolation, what is exposed |
| [production-readiness.md](production-readiness.md) | The hardening history (resolved) |

## Conventions

- **Keep every file under 250 lines.** Split by feature, not alphabetically; a split commit moves code
  and changes nothing else.
- **A new rule goes in core**, with the adapters forwarding to it.
- **Document in the same PR**: update the owning spec file and add a decision-log entry.
- **Tests are DB-gated** and must run against a throwaway Postgres — see [../CLAUDE.md](../CLAUDE.md).
