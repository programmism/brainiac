# Architecture & technology

What Brainiac is, the Core/Plugins/Clients split, and every technology choice with its rejected alternative.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 1. What Brainiac is

A **self-hosted, general-purpose memory platform**. It stores not just *what* exists but *why it is this
way* — decisions, trade-offs, rejected alternatives, who and when. Two layers in one Postgres:

- **Layer 1 — semantic search (vectors):** pgvector over curated text chunks. Grows with the corpus.
- **Layer 2 — curated graph (nodes/edges):** every edge carries a `why`, provenance, and author. Grows
  with human effort. Small, never the bottleneck.

Knowledge is captured **through conversation with Claude** ("save what we found: A writes to B; we
rejected sync because of peak load") — Claude parses the structure and calls the core. There is **no
expensive extraction LLM in the default pipeline**. Embeddings run **locally on Ollama**. No cloud-LLM
bill.

Reference (v1) deployment: an engineering team knowledge base over Notion + repos. But the core is
domain-neutral — new domains come from swapping **plugins** and **config**, not forking the code.

## 2. Architecture — Core + Plugins + Clients

Three parts with sharp boundaries. This separation is the single most important design rule.

```
 CLIENTS   Claude/MCP        WebUI            CLI          (thin adapters, NO business logic)
                └──────────── all call ────────────┘
                              │  CORE API  (single home of all logic)
 CORE      operations: search · remember · link · recall · supersede ·
 (stable)  consolidate · ingest · flag_stale · confirm · propose_merges · health
           data model (chunks/nodes/edges) · storage · graph algorithms
                │ uses plugins                         │ persists
 PLUGINS   connectors · extractors · selectors ·   Postgres + pgvector (one DB, two layers)
 (swappable) embedders                                 │ embeddings
                                                    Ollama (local)
```

- **Core (stable — build it well, once).** Data model, storage, the operation set, retrieval, the
  consolidation engine. Knows about *chunks, nodes, edges, provenance* — never about "Notion" or any
  domain.
- **Plugins (swappable — grow over time).** Four seams: connectors, extractors, selectors, embedders.
- **Clients (thin adapters).** MCP (Claude), HTTP/REST (WebUI), CLI. They translate user intent into
  core operations and render results — **no logic of their own**.

**Anti-pattern we forbid:** putting `search`/`remember`/`recall` logic inside the MCP server. The moment
the WebUI needs the same behavior it would be reimplemented and the two would drift. All logic lives in
the core; MCP and WebUI both call it. The MCP server is ~50 lines of tool definitions forwarding to core.

**The one rule that protects the project (premature generalization kills projects):**
1. Build the core monolithically and well for the reference domain (Notion + engineering).
2. Draw the four plugin boundaries as interfaces from the start, but implement **one variant each**.
3. Add a second connector (Markdown/Git) only when actually needed — it reveals where the abstraction
   leaks *before* we declare it stable. Generalize against a real second use case, never a hunch.

## 3. Technology decisions (and why)

> Each decision records the alternative(s) rejected and the reason, so future changes are informed.

| Area | Choice | Why (and what we rejected) |
|---|---|---|
| **Language** | **Go 1.25+** | The app is an HTTP server + Postgres + Ollama-over-HTTP + MCP tools — **no in-process ML**, so Python's data/embedding-ecosystem edge does not apply here. Go wins on the two hard requirements: a single static binary in a tiny distroless image (trivial deploy) and ~20–50 MB RAM on the shared 4 GB prototype box (OS + Postgres + Ollama). Also matches the goroutly stack. Rejected: Python (heavier RAM/image, separate stack; its only edge — the mature MCP SDK + reference memory server — is easily ported); TS (viable, heavier than Go). |
| **Core shape** | Module `github.com/programmism/brainiac`; package `core` is the sole home of logic | PRD §3.1. Clients (`cmd/mcp`, `cmd/http`, `cmd/cli`) forward to `core`; they never hold logic. |
| **Database** | **Postgres 16 + pgvector** (`pgvector/pgvector:pg16`) | One DB, two layers. `recall` combines chunk search and graph traversal. Consolidation queries both layers in the same database. Rejected: graph-in-JSON + separate vector store (cross-store glue, sync risk). |
| **DB access** | **pgx** + **pgvector-go**, raw SQL in a thin repository layer (`internal/store`, functions take a `DBTX` so they run in or out of a tx) | Repositories are the only place SQL lives. Embeddings are sent as **text cast with `::halfvec`** (via `pgvector.HalfVector.String()`) rather than registering the type on connect — registration would fail on a fresh DB before the `vector` extension exists (boot chicken-and-egg). Rejected: heavy ORM (hides vector SQL, fights pgvector operators). |
| **Migrations** | Forward-only SQL files run by a **tiny embedded runner** (`internal/store`, `embed.FS`, applied on boot + `kb migrate`) | ~60 LOC, zero external migration dep, tracked in `schema_migrations`, each file atomic. Schema is stable as we scale (add indexes, quantize — we don't reshape), so a full framework (goose) is unwarranted. |
| **Vectors** | `halfvec(768)` + HNSW on hot tier | nomic-embed-text = 768 dims; halfvec halves RAM at negligible loss. Room to go int8/binary later (§7). |
| **Embeddings** | **Ollama `nomic-embed-text`** (~270 MB, 768-dim) | The genuinely-free workhorse; light on CPU. Embedder is a plugin, so not bound to Ollama. |
| **HTTP API** | **net/http** (stdlib routing, Go 1.22+) + **chi** middleware | Serves WebUI + generic REST. Thin adapter over core; minimal deps. |
| **MCP server** | Official **Go** MCP SDK (fallback `mark3labs/mcp-go`) | Tool shapes referenced from `modelcontextprotocol/servers` *memory* server; we replace its flat-jsonl store with core/Postgres and add the vector ops it lacks. |
| **CLI** | **cobra** | `kb import/refresh/consolidate/reembed/health/migrate` for operators + cron. |
| **Config** | Single **YAML** (`config.yaml`) via `yaml.v3` + env for secrets | All domain specificity in one file (PRD §19). Same engine, different domain = different YAML. |
| **WebUI v1** | Static HTML+JS (`index.html` plus a script per surface) embedded via `embed.FS` and served by the Go app (read-only). Tabs for search, recall and browse; an entity page at `#node/<id>` that every result links to; a capture form (entity, relationship) when the deployment is interactive; a Help section (`static/help/*.html`, prose, no API calls) explaining the system and the verbs — **a change that alters behaviour updates it in the same PR** | PRD §6.2 phasing — removes 80% of "I don't want the terminal" in a few evenings. Interactive (React/Svelte) + graph (Cytoscape/react-force-graph) come later. |
| **Reverse proxy** | **Caddy** (auto-TLS + auth) | Fronts MCP + WebUI; Postgres never exposed (PRD §16). |
| **Deploy** | **Docker Compose**, one command; app image = distroless/static with the Go binary | See §4 — the headline requirement. |
| **CI** | GitHub Actions: `gofmt` + `golangci-lint` + `go test` with a pgvector service container | Gate every PR. |

If any decision here changes, edit this table and add a dated line to §10 (Decision Log).
