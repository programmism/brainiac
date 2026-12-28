# Architecture Decision Records

Two kinds of record live here.

- **[log/](log/INDEX.md)** — the dated decision log, one line each in the index, grouped by topic. The index is two halves, [INDEX.md](log/INDEX.md) and [INDEX-2.md](log/INDEX-2.md); each names the topics it holds. This is where every shipped change records *why*. Add new entries here.
- **ADRs (below)** — in-depth write-ups of research spikes, with the options weighed and rejected.

The living design is the spec: [../../SYSTEM.md](../../SYSTEM.md) → [../spec/](../spec/).

- [0001 — Core↔WebUI transport: REST + chi, MCP separate](0001-core-webui-transport.md) (#33)
- [0002 — Notion ingestion: native API connector](0002-notion-ingestion-path.md) (#32)
- [0003 — Cold-tier vector storage at scale](0003-cold-tier-at-scale.md) (#34)
- [0004 — Declarative partitioning rejected](0004-declarative-partitioning-rejected.md) (#418)
