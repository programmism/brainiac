# Decision log — Observability

Part of the [decision log](INDEX-2.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-09 — Hash queries in recall telemetry

Recall queries may quote private material. Store a SHA-256 digest of the trimmed query to group
repeats and compute distance and size distributions without retaining the query text. The digest is
deterministic and unkeyed, so guessed queries can be checked against it. Treat the table as operational
data. The project is stored as supplied for per-project reporting. Compact core-result JSON defines a
client-independent byte count and only its length is stored. Measure nearest dense distance before
the cutoff so the distribution includes queries with zero returned chunks. One best-effort insert per core
recall attempt covers all adapters and preserves the retrieval outcome on logging failure.

### 2026-07-18 — Request-id in 5xx app logs (#348, observability P2)

#258 put a `request_id` on every
JSON *access* log line, but the app's own ≥500 log (`writeError`'s `log.Printf`) carried none, so a 5xx
couldn't be correlated across the two logs. Added a `requestLogger` chi middleware (right after
`middleware.RequestID`) that binds `slog.With("request_id", GetReqID(ctx))` into the request context under a
private key, a `loggerFrom(ctx)` helper (falls back to `slog.Default()` outside a request), and routed
`writeError`/`handleCoreErr` through it (they now take the request `ctx`) — so a 5xx app log emits the same
`request_id` as its access-log line. Scoped to `internal/server` (core has no per-request logging, so no
core-wide threading was needed). Unit test (httptest): a 500 route's app log carries the handler's
`request_id`; a 4xx logs nothing server-side; `loggerFrom` never returns nil.

### 2026-07-18 — Snapshot-before-migrate + expand/contract discipline (#261, observability/ops P1)

Migrations are forward-only (no down scripts) and run automatically at app boot, so once a new image starts
the schema is migrated with no in-app way back — and a code-only rollback leaves the *old* binary on the
*new* schema. Added `scripts/update.sh` (+ `make update`): it takes a pre-migrate `pg_dump` into
`backups/pre-update/` **before** `docker compose pull && up -d`, waits for `/brainiac healthcheck`, and on
failure prints a rollback recipe (re-pin the previous `BRAINIAC_VERSION`, `restore.sh --force` the
pre-migrate dump, `up -d`) rather than auto-rolling-back. Documented **expand/contract** discipline in
`docs/operations.md`: every migration must be backward-compatible with the previous release (expand =
additive/nullable in release N; contract = drop/tighten in N+1), which is what makes the snapshot a real
rollback point instead of a one-way door. Shell is `bash -n`-checked; the deploy smoke test still guards
that boot-time migrations apply cleanly.

### 2026-07-18 — Structured JSON app logger + stdlib bridge (#258, observability P1)

The access-log
half of #258 already emitted JSON to stdout with a `request_id` (2026-07-17); the **application** logger was
still stdlib `log` in plain text on **stderr**, so the durable machine-parseable log covered requests but
not startup / migrations / auto-import / the ≥500 lines the server records. Added `internal/applog`: an
slog **JSON** (or `text`) handler writing to stdout, teed into the 2000-line ring, at a config level. It
**bridges the standard library `log`** (`log.SetOutput` → an slog info record per line, flags cleared), so
the many existing `log.Printf` call sites across `cmd/` and `internal/server` emit structured records with
no rewrite. Format/level are config (`logging.format`, `logging.level`; env `LOG_FORMAT`/`LOG_LEVEL`,
validated). The MCP process adopts it too but writes to **stderr** — stdout is its stdio protocol channel,
so app logs there must never touch it. Unit-tested (JSON/text render, level filter, ring tee, stdlib
bridge) + a config test for the new fields + validation. Deferred to a follow-up: threading a
request-scoped logger through core so *app* lines inside a request also carry the `request_id` (today only
the access log does).

### 2026-07-18 — Subsystem telemetry counters (#319, observability P1)

#259 shipped per-route HTTP
metrics but left the *subsystem* signals from its list unbuilt. Added them: the `metrics` registry gained
**counter** support (`SetCounter`, rendered as Prometheus `TYPE counter` so `rate()`/`increase()` work),
and `brainiac_ingested_chunks_total` + `brainiac_extract_failures_total` are exposed from process-lifetime
atomics on `Core` (incremented in `ingestDoc` per stored chunk / on each extraction failure). The
**consolidation queue depth** is a new gauge `brainiac_review_queue_depth` = proposed nodes+edges, added to
`HealthCounts` (one extra subquery). The embedding backlog was already `brainiac_chunks_cold`. A matching
`BrainiacHighExtractionFailureRate` alert (failures/ingested > 10%) + runbook entry tie this to #264.
Unit test for counter rendering (no DB) + DB-gated test (ingest bumps the counter, a proposed row shows in
the review queue). Closes the #259 follow-up.

### 2026-07-17 — Prometheus alert rules + operational runbook (#264, observability P2)

The app
exposed `/metrics` (per-route latency + error counts #259, graph-health gauges, container memory, vector
index size) but shipped **no alerts and no runbook** — operators had to invent both. Added
`deploy/monitoring/brainiac.rules.yml` (a Prometheus alert group: `BrainiacDown`, `HighErrorRate` from the
5xx ratio, `SlowSearchP95` via `histogram_quantile` on the per-route buckets, `VectorIndexExceedsHalfRAM`
and `MemoryNearLimit` tied to the ★ index-vs-RAM scaling ratio in §9/#256, and `HighStaleEdges` /
`HighHistoricalNodes` curation signals), a `prometheus-scrape.yml` wiring snippet, and `docs/runbook.md`
with per-alert first-response steps. Every threshold matches a documented scaling target; `/metrics` is
flagged unauthenticated (scrape internally, never public). Docs/config only — no app change.

### 2026-07-17 — Structured JSON access logs + request-id (part of #258, observability P1)

The HTTP
access log was chi's plain-text formatter teed to stderr + the 2000-line in-memory ring — lossy, and not
machine-parseable. Replaced it with a `jsonLogFormatter` that emits **one JSON object per request** to
**stdout** (Docker's json-file driver rotates it, so the durable request log survives crashes), teed to
the ring only as a WebUI convenience. Each line carries the chi **request-id** (`request_id`) for
cross-line correlation, plus `method`/`path`/`status`/`bytes`/`duration_ms`/`remote`/`ts`; the **path only**
is logged, never the query (which can carry secrets), verified by a unit test. The app's operational
`log.Printf` lines (startup, migrations, notices) stay plain on stderr for now — structuring those is a
tracked follow-up (#329).

### 2026-07-17 — Per-route latency + error-rate metrics (#259, observability P1)

The single latency
histogram lumped `/healthz`, `/metrics`, and static assets in with `/api/search`, polluting the p95
scaling signal, and there was no error counter. Added, alongside the unchanged overall histogram (kept for
existing dashboards): **`brainiac_http_route_duration_seconds{route}`** — a latency histogram per matched
route — and **`brainiac_http_requests_total{route,code}`** — a per-route, per-status request counter (the
error-rate signal). Cardinality is bounded by using chi's **matched route pattern** (e.g. `/api/search`,
`/api/edges/{id}/confirm`), not the raw path; unmatched paths collapse to `other`. The `metrics` package
stays router-agnostic — a `routeMetrics` middleware in `server` extracts the chi pattern and status (via a
`statusRecorder` that still forwards `Flush` for SSE) and calls `reg.ObserveRoute`. Unit tests in
`metrics` + `server` (no DB). The subsystem throughput/queue-depth/extraction-failure counters from the
issue need cross-layer core hooks and were split into a tracked follow-up (#319); #259's HTTP-metrics core
is done here.

### 2026-07-16 — Health metrics on `/metrics` + index-vs-RAM alert (#255, #256)

The corpus/graph
health signals (node/edge/chunk counts, edges-per-node, historical/stale %) existed only as on-demand
JSON on `/api/health`, so Prometheus saw almost nothing alertable. Registered them as gauges
(`brainiac_nodes_current`, `…_edges_stale`, `…_chunks_hot`, `…_percent_edges_stale`, …) via one
`c.Health()` query cached ~10s per scrape, plus `brainiac_container_mem_{limit,used}_bytes`. And the ★
scaling constraint — hot vector index vs RAM (§9) — is now thresholded in `deriveStatus`: warn at 50% of
the container memory limit, critical at 75%, so the system flags the wall before OOM instead of after.
Metric wiring lives in the server adapter (`registerHealthGauges`); the threshold lives in the core so
every client agrees.

### 2026-07-08 — In-app log capture + WebUI Logs tab (#166): motivated by a WebUI conflict-resolution

error that was invisible without container shell access. The HTTP process tees the standard logger **and**
the chi access log (via a replaced `accessLogger` middleware) through `io.MultiWriter(stderr, ring)`, where
the ring is a bounded, thread-safe `internal/logbuf.Buffer` (last ~2000 lines, in-memory, no disk).
`GET /api/logs` (open-read, same posture as `/system`; mounted only when the sink is set) serves them, and
a WebUI **Logs** tab renders them newest-last with per-line + "Copy all" copy buttons and optional
auto-refresh. **Secrets are redacted at capture** (`Redact`: PATs, `Bearer …`, `token=…`) so the viewer
can't leak a credential — a deliberate constraint since access logs carry request paths/queries. Chose
in-memory ring over a file/log-service to preserve the single-container, no-extra-infra ethos. Unit tests
for the buffer (ring/partial-line/redaction/concurrent) + a non-DB server test for `/api/logs` incl. the
redaction guarantee. Follow-up: use the tab to capture the real conflict error and fix that bug. (#166)

### 2026-07-04 — System metrics panel (#132): new read-only `GET /api/system` + a System tab in

the WebUI surfacing *operational* health, separate from the corpus "Health" tab — so an operator sees when
the deployment nears its allocated-resource ceiling. Logic in `core.SystemMetrics` (thin server + webui
adapters, per the core rule): container cgroup memory (new dep-free `internal/sysstat`, cgroup v2→v1,
best-effort — `available:false` off-Linux so dev on macOS degrades cleanly), DB size + connection/pool
saturation (`store.DBStatsFor` + `pgxpool.Stat`), and the Go process footprint. A `status`
(`ok`/`warn`/`critical`) with warnings rolls up from thresholds kept in core (mem 85/95%, conn & pool 80%),
so every client shows the same verdict. `Core` gained a `startedAt` for uptime. Point-in-time only — history
stays with the Prometheus `/metrics` scrape. Tests: DB-free `deriveStatus` table + `sysstat` graceful-off-
Linux, DB-gated `SystemMetrics` and `/api/system` end-to-end. (#132)

### 2026-07-01 — Observability + HTTP hardening (#75/#77/#87): request logging (`RequestID`+`Logger`);

a hand-rolled `internal/metrics` (latency histogram + pull gauges) exposed at **`/metrics`** (Prometheus
text, no heavy dep) with a `brainiac_vector_index_bytes` gauge (the ★ index-vs-RAM signal via
`pg_relation_size`); `/api/health` now includes `version`, `vector_index_bytes`, `latency_p50/p95_ms`;
`/healthz` includes `version`. Embedder outage → **503** (`core.ErrEmbed`) instead of 500; 5xx errors are
logged server-side and returned generically (no internal leak). Server `Read/Write/Idle` timeouts set.
Resolves the "★ metrics declared but unmeasured" gap. (#75, #77, #87)

### 2026-07-01 — Health metrics (#22): `Core.Health()` + `store.HealthCounts` (one round-trip) report

chunks (hot/cold), nodes (current/historical), edges (current/historical), edges-per-node, and %
historical (§14). `kb health` now prints them. REST `/health` exposes them in #20. Stale/conflict
metrics come with M3 consolidation. DB-gated test. (#22)
