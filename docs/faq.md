# FAQ

**Do I need a GPU, an API key, or a cloud LLM?**
No. The only model is a small local embedder (`nomic-embed-text` via Ollama). Runs CPU-only on ~4 GB RAM. Nothing is sent to any cloud. **To scale up** — bigger corpora, higher QPS, or the optional local-LLM extractor — you *can* put Ollama on a GPU: `docker compose -f docker-compose.yml -f docker-compose.gpu.yml up -d` (see [deployment.md → Scaling](deployment.md#scaling-on-the-compute-axis--gpu-252)).

**Does it use an LLM to build the knowledge graph?**
No. The graph is filled by explicit `remember`/`link` calls — your agent in chat, or you via the CLI. So every relationship is deliberate and carries a real `why`, instead of being auto-extracted (and possibly hallucinated).

**Which agents can use it?**
Any [MCP](https://modelcontextprotocol.io) client — Claude Desktop/Code, Cursor, Cline, VS Code, or your own SDK. It's an open protocol, not Claude-specific.

**Is my data private?**
Yes — fully self-hosted. Text, vectors, and graph live in your Postgres; embeddings are computed locally. The app binds to `127.0.0.1` and writes are off unless you explicitly enable them.

**Can I use it as plain RAG, without the graph?**
Yes. `add_document` + `search`/`recall` gives you semantic search on its own; the graph is an optional second layer.

**What happens when a source document changes or is deleted?**
Edits **reconcile** (only changed chunks re-embed, thanks to content-defined chunking). Deleting a source file **keeps** its imported memory — a memory persists even if the source is gone.

**How do I keep different projects from getting mixed up?**
Pass a `project` when saving/recalling: same-named entities in different projects stay distinct and recall focuses on your project + global facts. Need finer identity (e.g. prod vs staging)? Add an axis reactively with `disambiguate`/`split`. Need a hard wall? Run a separate stack. See [multi-project](../README.md#multi-project-memory).

**How big can it get?**
It's tuned for a curated corpus on a small box. If the archive outgrows pgvector there's an escalation ladder (selection → quantization → tiering → external cold store) — see [ADR 0003](decisions/0003-cold-tier-at-scale.md).

**Windows?**
Use WSL, or run the underlying `docker compose` commands directly.
