# Brainiac — System Specification (index)

> **This is the map, not the whole spec.** Open the one file your task needs; each is under 250 lines.
> Keep the spec current in the *same* PR as the change — code says *what*, the spec says *why*.

**Status:** M0–M5 complete (roadmap + production-readiness hardening; see
[docs/production-readiness.md](docs/production-readiness.md), now a resolved history). The full roadmap
shipped: capture→recall core (MCP + CLI), ingestion + density selection, Notion **and** Markdown
connectors (plugin seams frozen), interactive WebUI, the librarian pass, reverse proxy + auth, daily
backups, recall@k eval, storage optimizations. Work is now maintenance + evolution, tracked in the
product-evaluation epics (#202–#209, roadmap #283). **Source of truth for requirements:** the Memory
Platform PRD (v2); this spec records how *we* realize it.

## Spec sections

Section numbers (§) are stable and cited from code comments.

| § | File | Read it when |
|---|---|---|
| §1–§3 | [spec/architecture.md](docs/spec/architecture.md) | You need the Core/Plugins/Clients rule, or why a technology was chosen (and what was rejected). |
| §4 | [spec/deployment.md](docs/spec/deployment.md) | You touch Compose, images, env, migrations on boot, or anything a user runs to stand it up. |
| §5–§6 | [spec/data-and-operations.md](docs/spec/data-and-operations.md) | You touch chunks/nodes/edges, provenance, or the operation set clients forward to. |
| §7 | [spec/plugins-and-ingestion.md](docs/spec/plugins-and-ingestion.md) | You add or change a connector, extractor, selector, embedder, or the ingest pipeline. |
| §8 | [spec/consolidation.md](docs/spec/consolidation.md) | You work on dedup proposals, conflicts, staleness, or the review queue. |
| §9 | [spec/health-and-scale.md](docs/spec/health-and-scale.md) | You work on metrics, capacity, or retrieval-quality evaluation. |
| §10 | [decisions/log/INDEX.md](docs/decisions/log/INDEX.md) (+ [INDEX-2.md](docs/decisions/log/INDEX-2.md)) | You want the history: every dated decision, by topic. |
| §11–§12 | [spec/limits.md](docs/spec/limits.md) | A dependency is down, or you hit something deliberately undecided. |

## Everything else

- **[docs/INDEX.md](docs/INDEX.md)** — map of the repository: which package owns what, where each
  operation lives, which guide answers which question. Start here when you don't know where to look.
- **[docs/decisions/](docs/decisions/README.md)** — in-depth ADRs for research spikes, alongside the
  dated decision log.

## Changing the spec

- Edit the section file that owns the subject; keep each under 250 lines.
- Record the decision: append `### YYYY-MM-DD — Title (#issue)` to the matching topic file in
  [docs/decisions/log/](docs/decisions/log/INDEX.md) and add its line to the index half that holds the topic.
- Don't restate a section in another file — link to it.
