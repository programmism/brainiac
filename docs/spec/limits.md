# Failure modes & open questions

Graceful degradation when a dependency is down, and what is still undecided.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 11. Failure modes & graceful degradation

| Failure | Effect | Mitigation |
|---|---|---|
| Ollama down | No new embeddings; existing search works | Queue ingest; graph capture unaffected |
| Index spills to disk | Slow search | Quantize / add RAM / tier (§7, §9) |
| Bad merge in dedup | Two real entities collapsed | Merges human-approved + reversible (alias history kept) |
| Stale knowledge served | Wrong "why" | Staleness flags + provenance let the reader verify vs source |
| Graph fragments (no dedup) | Disconnected islands, weak recall | Librarian pass is mandatory |
| Logic duplicated in a client | Claude vs WebUI disagree | All logic in core; clients call core only |
| 4 GB OOM on large corpus | Crash | Prototype tier only; size up before real load |

## 12. Open questions

- ~~Notion ingestion path~~ — **resolved**: native API connector, see [ADR 0002](../decisions/0002-notion-ingestion-path.md) (#32).
- ~~Core↔WebUI transport~~ — **resolved**: REST (net/http+chi), MCP separate, see [ADR 0001](../decisions/0001-core-webui-transport.md) (#33).
- ~~Cold-tier tech if the archive outgrows pgvector~~ — **resolved**: escalation ladder (selection →
  quantization → Matryoshka → tiering → external cold store), see [ADR 0003](../decisions/0003-cold-tier-at-scale.md) (#34).
- Whether to ever introduce a local consolidation LLM, or keep all LLM work in Claude-in-chat. **Partly
  resolved (#164):** the *extraction* half is now a local-optional Ollama chat model (opt-in, review-gated,
  §7/§8); consolidation itself still runs in Claude-in-chat.
- **Multi-project / multi-team memory** (#113) — reframed as two independent axes:
  - **Identity** (should same-named entities merge) — **resolved & partly shipped**: identity = `canonical_name` +
    a declared **discriminator** set (`project`, `env`, …; empty = global), so same-named entities in different
    projects stay distinct without any wall (#117 shipped; the agent passes its `project` per call as the
    discriminator, #116 shipped; Consolidate scoped to identity, #118 shipped). Any axis is expressible
    (`project`/`env`/`client`, #125 shipped); the intended UX is **reactive** — introduce an axis only when a
    real conflation appears (#126 `disambiguate` op shipped; #127 tangled-node split + librarian detector,
    shipped), not a declared-upfront vocabulary. Descriptive **facets** are not identity.
  - **Visibility** (should you see across projects) — **soft by default**: one graph, a per-project recall/search
    lens over chunks + nodes that widens on demand (#119 shipped — pass `project` to scope, omit to span all).
    **Hard** isolation (read-scope + security) is now an opt-in Layer 2 for privacy/compliance/multi-tenant —
    **foundation shipped** (#185, part of #120): one server serves many namespaces behind a **per-token
    principal** wall, enforced in the core. Follow-ups tracked separately: per-namespace quotas (#186),
    export/backup (#187), whole-namespace delete + handoff (#188), WebUI read-auth (#189). Off by default
    (no principals ⇒ Layer 1, unchanged).
