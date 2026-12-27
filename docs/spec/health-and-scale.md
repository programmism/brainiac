# Health, scaling, evaluation

Metrics, capacity envelopes, and how retrieval quality is measured.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 9. Health, scaling, evaluation

**Metrics (from day one; ★ = load-bearing for scaling):** ★ vector index size vs RAM (healthy: index
< ½ RAM), ★ query p95 latency (< ~200 ms, rises on disk spill), recall@k on the golden set, chunk count
(hot/cold), node/edge count + edges/node, % edges stale-flagged, % nodes historical, ingest throughput,
open conflicts, capture rate (saves/week — adoption; friction kills the system).

**Scaling is observed, not theoretical.** The binding constraint is the vector index in RAM
(~3 KB/vector float32; halved with halfvec). Act when the index approaches ~½ RAM, **or** p95 climbs,
**or** golden-set recall degrades — not at an abstract row count. Rough tiers: 100–300K chunks = 4 GB
prototype OK; ~1M = first wall (move off 4 GB); ~10M = 32–64 GB node; ~100M = quantize + shard or a
dedicated vector DB.

**Operational (system) metrics — the WebUI "System" tab + `GET /api/system` (#132).** A point-in-time
snapshot so an operator sees when the deployment is approaching its allocated-resource ceiling — distinct
from the corpus "Health" tab above. Three sections, roll up to a `status` (`ok`/`warn`/`critical`) with
human-readable warnings; thresholds live in `core` (`SystemMetrics`) so every client agrees:
- **Container memory** — the cgroup limit vs current usage (`internal/sysstat`, best-effort: reads
  cgroup v2 then v1; reports `available:false` off-Linux, e.g. local dev, rather than a wrong number).
  This is the "am I hitting my `mem_limit`?" signal (the app runs under `mem_limit: 256m` in compose).
  Warn ≥ 85%, critical ≥ 95%.
- **Database** — `pg_database_size`, the ★ hot vector-index bytes, active connections vs `max_connections`
  (warn ≥ 80%), and pgx pool saturation (acquired vs size, warn ≥ 80%).
- **Process** — the Go runtime's own footprint: heap in-use/reserved, goroutines, GC cycles, CPU cores,
  uptime.
These are cheap catalog/runtime reads, not history; long-run time-series is a separate concern (Prometheus
scrapes `/metrics`). A DB read failure is non-fatal to the snapshot but downgrades `status` to `critical`.

**Logs — structured JSON to stdout, with the WebUI "Logs" tab + `GET /api/logs` as a convenience (#166,
#258).** Both log streams are **structured JSON on stdout** (Docker's json-file driver rotates it, so the
durable log survives a crash): the chi **access log** (one object per request, with `request_id`) and the
**application logger** — startup, migrations, auto-import, reload, and the ≥500 lines the server records.
The app logger is `internal/applog` (an slog JSON/text handler) which also **bridges the standard library
`log`**, so the many existing `log.Printf` call sites emit the same structured records without a rewrite.
Format and level are config (`logging.format` json|text, `logging.level` debug|info|warn|error; env
`LOG_FORMAT`/`LOG_LEVEL`). Both streams are still teed into a bounded in-memory ring (`internal/logbuf`, last
~2000 lines, no disk). The tab shows them newest-last with per-line and "Copy all" copy buttons plus
optional auto-refresh, so an operator can grab an error (e.g. a failed conflict resolution) without shell
access to the container. Lines are **redacted of obvious secrets** (PATs, `Bearer …`, `token=…`) at
capture time, so neither the API nor the UI echoes a credential. Same open-read posture as `/system`
(protect the whole surface via the reverse proxy); the endpoint is mounted only when the log sink is wired
(it is, in `cmd/http`). The MCP server is a separate stdio process and logs to its own stderr — outside
this viewer — but it now logs **structured JSON to stderr** (stdout is the stdio protocol channel) via the
same `internal/applog`.

**Evaluation.** Run the golden queries at notable growth steps and after model or threshold changes.
The [Eval workflow](../../.github/workflows/eval.yml) loads the synthetic Markdown corpus and seeds its
curated graph before running Recall. Graph positives include named entities and paraphrases without
entity names. The public set includes 20 off-topic queries and 30 plausible technical questions whose
answers are absent from the corpus. Report their empty-bundle rates independently so off-topic results
cannot mask false positives on nearby questions. The set also includes identifier lookups with
present and absent IDs, and twelve paraphrases as weak positives.

Each entry in the [golden JSON](../../eval/golden.example.json) has a `query` and optional expectations:

- `expected_sources` lists chunk source URIs. `--k` limits the returned chunks across all scopes.
  Recall@k counts source queries with at least one match, and mean source recall measures their
  average fraction of matching sources. `--min-recall` continues to gate source recall@k.
- `expected_nodes` lists exact canonical names in the returned nodes. `expected_edges` lists exact
  directed `{"from": "...", "type": "...", "to": "..."}` triples using canonical endpoint names and the
  stored type. The report counts node and edge matches independently across graph expectations.
- An entity the bundle admitted that has relationships inside the lens and was shown **none** of them
  fails its query on its own, and a non-zero count fails the run — there is no expectation to opt into,
  because no query wants that answer. The set seeds one shape whose fan-out the edge budget cannot hold
  (any two of its three entities already exceed it) so the division of that budget is exercised; the rest
  of the graph fits whole and never trims a bundle.
- `expected_empty: true` requires zero chunks, nodes and edges. These queries have no positive
  expectations. An optional `negative_group` labels a subset for separate reporting.
- `weak_positive: true` marks an answerable query for the distance comparison. It requires positive
  evidence expectations. Label these queries from the corpus before running the embedder.

For each negative group, Eval compares the closest chunk, name vector and summary vector distances
against the weak positives before any retrieval cutoffs. The report includes measured ranges, sample
counts and the fraction of measured positive-negative pairs where the positive is nearer (AUC, with
half credit for ties). The separation gap is the nearest negative minus the farthest weak positive.
A positive gap describes separation in that measured sample. A gap of zero or below means a single
distance cutoff cannot separate all measured cases in the expected direction. Repeat on larger
corpora with the same labels to see whether separation holds. Identifier queries also report token
and candidate counts. The comparisons are diagnostic and apply no additional retrieval gate.

Keep goldens derived from private memory outside the checkout, for example under
`~/.config/brainiac/eval/`, and pass their path with the existing `--golden` option. The checkout also
ignores `eval/local/` and `eval/*.local.json`.
