# Decision log — Security & isolation (1/2)

Part of the [decision log](INDEX-2.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-07-18 — Encryption key rotation (#403 part 2, security P2)

The single process cipher became a
**keyring**: each ciphertext is tagged with a key id (`$brainiac$aesgcm256$<keyid>$…`, keyid = first 8 hex
of the key's SHA-256), writes use the **primary** key, and reads select the key by id from a ring holding
the primary plus any **retired** keys. `SetChunkCiphers(primary, retired…)` (config `ENCRYPTION_KEY` +
`ENCRYPTION_KEYS_RETIRED`) so an operator can rotate the key while data under the old one still decrypts.
`kb reencrypt` (`store.ReencryptAll`) then migrates chunk text, edge why, and node summary/rollup onto the
primary — skipping values already under it — after which the retired key can be dropped. The historical
single-key format (literal id `v1`) is still read, mapped to the primary. No default behavior change
(unset key = plaintext). Completes #403.

### 2026-07-18 — Encrypt node summary + rollup at rest (#403 part 1, security P2)

Extends the encryption
seam (#377/#399) to `nodes.summary` and `nodes.rollup`. Writes encrypt at all three sites (`InsertNode`,
`UpdateNodeSummary`, `UpdateNodeRollup`); reads decrypt at all three (`scanNode`, `FindSimilarNodes`, and
the consolidation node scan) via `decryptInto`. `summary_embedding` is computed from the plaintext summary
in the core before the store sees the row (verified: node embeddings are only ever written by
InsertNode/UpdateNodeSummary from a core-computed vector; `Reembed` only touches chunks), so node
similarity search is unaffected; consolidation's rollup generation reads the decrypted summary. Empty
stays NULL. No search cost (node text isn't FTS'd). Key rotation is the remaining half of #403.

### 2026-07-18 — Encrypt edge rationale (`why`) at rest (#399, security P2)

Extends the #377 encryption
seam from chunk text to the edge `why` (decision rationale — often the most sensitive free text, e.g. "we
chose X because the customer threatened to churn"). Reuses the same `ENCRYPTION_KEY`/cipher: `InsertEdge`
encrypts `why` (empty stays NULL — `encryptText` now leaves "" untouched, preserving nullable-column
semantics) and the single central `scanEdge` decrypts it (every edge read, incl. `ListProposedEdges`,
goes through `scanEdge`, so one site covers all reads). `why` is neither embedded nor indexed, so there's
**no search cost** (unlike chunk text's FTS caveat). Off by default. Node `summary`/`rollup` encryption
(entangled with consolidation's rollup generation) and key rotation are follow-up #403.

### 2026-07-18 — Optional app-level chunk-text encryption at rest (#377, security P2)

Defense-in-depth
on top of the recommended full-volume encryption (#371). Opt-in `ENCRYPTION_KEY` (base64 32-byte AES-256;
unset = OFF = plaintext, exactly as before). When set, `InsertChunk` stores the `text` column
AES-256-GCM encrypted (random nonce, sentinel-prefixed) and every chunk-text read decrypts transparently
(`SetChunkCipher` installs a process-wide cipher in the store; `encryptText`/`decryptText` at the write +
5 read sites). `content_hash` and the embedding are computed from **plaintext** in the core before the
store sees the row, so vector search and dedup are unaffected. The sentinel prefix makes decrypt a safe
passthrough for plaintext rows, so enabling the key on an existing DB needs **no migration** (old rows
stay readable; new writes are encrypted). **Caveat:** the lexical/FTS path (#0012) indexes the stored
column, so it can't match *encrypted* chunks — retrieval degrades to vector-only for them; the primary
(dense) path is unaffected. Losing the key makes encrypted text unrecoverable. Node/edge field encryption
and key rotation are a follow-up (#399).

### 2026-07-18 — Node-level trust + per-call document trust (#375, security P2)

Two additions completing
#367's trust story. (1) **Per-call trust:** `Core.IngestTextWithTrust(…, trust)` and the MCP `add_document`
`trust` arg let a client mark a *specific* pushed document trusted without a per-source config entry;
empty/omitted stays untrusted (fail-closed, #273), and an invalid value is rejected. Plain `IngestText`
is unchanged (untrusted). (2) **Node-level trust:** a node accrues from many sources, so its trust is
*derived*, not stored — `deriveNodeTrust` marks a node untrusted only when it has ≥1 current edge and
*every* current edge is untrusted (a single trusted current edge, or no current edges, ⇒ trusted).
Surfaced as `NodeDetail.Trust` and on the MCP `get_node` result (`"trust":"untrusted"`, omitted when
trusted, via `untrustedTag`). No migration (computed from live edges); no default behavior change.

### 2026-07-18 — At-rest encryption posture documented (#371, security P2)

All durable state — graph,
`halfvec` embeddings, provenance, and the `pg_dump` backups — lives in the single Postgres data volume, so
at-rest protection is a **storage-layer** concern, not an app one. `docs/security.md` now documents the
supported posture as the answer: encrypt the DB volume (LUKS/dm-crypt, encrypted cloud block device, or a
managed-Postgres provider's default encryption) + encrypted off-box backups. App-level column encryption
(encrypting `why`/chunk `text` with an app key) is deliberately not built in — it breaks FTS/vector
indexing and adds key management — and is tracked as opt-in follow-up #377. Also corrected the stale
"right-to-erasure is a roadmap item" note (shipped in #272/#363). Docs-only.

### 2026-07-18 — Edge trust propagation from source chunks (#367, security P2)

#273 tagged chunk trust
and forced untrusted extraction through review, but once an operator approved such an edge it became a live
"fact" with no marker of its untrusted origin — a recalled edge whose `why` came from a poisoned document
looked identical to a human-captured one. Added a `trust` column on **edges** (expand migration `NOT NULL
DEFAULT 'trusted'`, in the shared `edgeCols`/`scanEdge` so every reader gets it): the extractor stamps
`untrusted` when the source chunk was untrusted (reusing the `forceReview` signal), chat-captured `Link`
edges default trusted. Surfaced on the MCP `recall`/`get_node` edge DTO (`"trust":"untrusted"`, omitted when
trusted), so a client can weigh an untrusted-origin relationship as data, not fact. `docs/security.md`
gained concrete client-prompt hardening guidance. DB-gated test (an extractor edge from an untrusted source
is `untrusted` and stays so after approval; a trusted source's edge is `trusted`). Node-level trust
(murkier — a node can have many sources) and per-call `add_document` trust remain in follow-up #375.

### 2026-07-18 — Historical-row retention sweep (#363, security/ops P2)

Supersede/merge keep rows, so
under the keep-everything default the superseded churn (historical nodes/edges) grows unbounded. Added an
**opt-in** retention pass: `store.PurgeHistoricalOlderThan(cutoff)` + `core.SweepRetention(maxAge)` +
`kb sweep-retention`, config `retention.max_age` (Go duration, env `RETENTION_MAX_AGE`; empty/0 = disabled,
validated positive). It only ever touches `status='historical'` rows with a known valid-time
(`superseded_at IS NOT NULL AND superseded_at < cutoff`) — **current** rows and pre-valid-time historical
rows (superseded_at NULL, #200) are never affected. FK-safe: aged historical **edges** go first (nothing
references an edge), then aged historical **nodes with no remaining edge reference**, so a live `supersedes`
edge pointing at an old node is never orphaned (a still-referenced historical node is kept until its edges
age out). Audited (`sweep_retention`). DB-gated test (aged historical node/edge purged; current rows and a
still-referenced historical node kept; counts exact). **At-rest encryption** (or documented volume-
encryption reliance) — the other half of the original #363 — moves to follow-up #371.

### 2026-07-18 — Per-source trusted config (#361, security P2)

#273 made all ingested content untrusted
by default (fail-closed) with `trusted` reachable only via an unset `IngestOptions.Trust`, so nothing could
actually be marked trusted. Added `sources[].trust` (env `<TYPE>_TRUST`, e.g. `GITHUB_TRUST=trusted`;
validated `trusted`/`untrusted`) and a `Config.SourceTrust(type)` resolver, wired into `opts.Trust` at both
ingest dispatch sites (CLI `import`, MCP `importFunc`). An operator can now vouch for a vetted source — its
chunks are stored trusted, skipping the forced extraction review and the untrusted flag in recall — while
everything else stays untrusted. Config unit test (env applies, unset resolves to "", invalid rejected);
the trust mechanism itself is covered by #273's DB-gated tests. **Node/edge trust propagation** (a recalled
node from an untrusted-sourced extraction carrying that provenance) and **client-prompt hardening guidance**
remain in follow-up #367.

### 2026-07-18 — Per-fact hard-delete / right-to-erasure (#272, security P2)

Supersede/merge keep rows
and only whole-namespace `DeleteNamespace` hard-deleted, so GDPR erasure at fact granularity was
impossible. Added `core.EraseNode(id)` — a real DELETE of a node **and all its edges** (edges first, since
the `from_id`/`to_id` FKs have no `ON DELETE CASCADE`, in one transaction so no dangling edge survives) —
and `core.EraseSource(source_uri)` — purges every chunk + edge from a document. `EraseNode` is
**wall-checked** (a principal may only erase within its own namespace, via `assertNodeWritable`);
`EraseSource` is **operator-only** (rejected under a principal), since a source's rows span namespaces and
edges aren't namespace-scoped. Both are **audited** (`erase_node`/`erase_source`). Exposed via `kb erase
--node <id>` / `--source <uri>` (destructive → confirmation prompt unless `--force`); deliberately **not**
an MCP tool, so an agent can't erase mid-conversation. DB-gated test (node + its edge gone, other node
survives; source chunk purged; cross-namespace + under-principal erasure forbidden). Follow-up #363:
retention policy (auto-purge aged historical rows) + at-rest encryption (or documented volume-encryption
reliance).

### 2026-07-18 — Chunk trust tagging + forced review for untrusted extraction (#273, security P2)

Bulk-
ingested document text is untrusted input — the optional extractor consumes it, and recalled chunk text
reaches downstream agents, both **indirect prompt-injection** vectors — yet `EXTRACTION_REVIEW=false` let
extracted nodes/edges from *any* source write live. Added a `trust` column on chunks (`model.Chunk.Trust`,
expand migration `NOT NULL DEFAULT 'trusted'` to grandfather existing rows). Ingest is **untrusted by
default (fail-closed)** — connector `Ingest` and `IngestText` both leave it untrusted; trusted is explicit
opt-in via `IngestOptions.Trust` (per-source config is the follow-up #361). Untrusted content **forces
extraction through the review queue** (`extractedStatus(forceReview)`), so it can never auto-write live
facts regardless of the review setting. Trust is surfaced through retrieval (`ChunkHit.Trust`, and the MCP
`search`/`recall` chunk DTO shows `"trust":"untrusted"`) so a client treats recalled text as data, not
instructions. Bounded to the write + retrieval-read sites (InsertChunk, SearchChunks/Lexical); other chunk
scans leave `Trust` empty. DB-gated core tests (trust tag persisted + surfaced in search; untrusted forces
`proposed` while trusted honors review-off). Follow-up #361: per-source trusted config, node/edge trust
propagation, and client-prompt hardening guidance.

### 2026-07-17 — TLS posture + basic-auth is not the tenant boundary (#271, security P1)

Layer-1
reads are fully open (protection depends on the proxy), the shipped Caddy used a **single shared**
`basic_auth` credential, and `SITE_ADDRESS` could be `:80` — so bearer/basic-auth crossed the wire in
cleartext. Hardened the Caddyfile: added an **HSTS** header (`Strict-Transport-Security`, so a browser that
has seen HTTPS won't downgrade) and reframed `:80` as **local-dev only** with a prominent warning that the
shared `basic_auth` is a **coarse network gate, not the multi-tenant boundary** — the per-team boundary is
**Layer-2 principals** (`principals:`, per-token namespace isolation, #120), which a single shared
credential can't provide. Docs updated to match (`security.md` threat #2 + hardening checklist,
`.env.example`). No app-code change — the app can't see the upstream TLS; this is proxy hardening + an
operator-posture correction. The `caddy` CI job validates the Caddyfile.

### 2026-07-17 — Transaction-wrap Remember (#222, core P1)

`Remember`'s dedup snapshot,
`checkNodeQuota`, and `InsertNode` ran as three separate pool statements — non-atomic, so a racing writer
could slip between the count and the insert and push a namespace over its `max_nodes` quota, and the
behavior diverged from `Link`, which already counts inside its own tx. Wrapped dedup-check + quota + insert
in a single `store.WithTx`, so the count Remember sees is the count it inserts against. The summary
**embed stays outside the tx** (a network round-trip must not hold a transaction open). The idempotent
create-race recovery (reuse the winner on `ErrNodeExists`, #220) now re-reads *inside* the same tx — safe
because `InsertNode` uses `ON CONFLICT DO NOTHING RETURNING`, which returns zero rows without aborting the
transaction. Audit fires only on a real create (unchanged) and after commit. No schema or API change;
covered in CI by the existing DB-gated create/quota/dedup/idempotency tests (`quota_test.go`,
`node_identity_test.go`, `audit_test.go`, …).

### 2026-07-17 — Request rate limiting + embed-concurrency cap (#270, security P1)

Storage quotas
cap rows, not request rate, and the shipped Caddyfile has none — so one token (or open Layer-1 reads)
could pin the shared Ollama/DB, since **every `/api/search` triggers an embed**. Two independent, opt-in
controls: **(1) Per-client rate limiting** — a token-bucket middleware on the `/api` group
(`http.rate_limit_rps` + `rate_limit_burst`, or `HTTP_RATE_LIMIT_RPS`/`_BURST`). A "client" is the
resolved principal (Layer 2), else a hash of the bearer token, else the source IP — so the limiter sits
*after* `principalAuth` and never keys on a raw secret. Over-budget requests get `429` + `Retry-After`;
idle full buckets are pruned ≤ once/min so the map stays bounded under open reads. **(2) Embed-concurrency
cap** — `embedding.max_concurrency` / `EMBED_MAX_CONCURRENCY` bounds in-flight embed round-trips to Ollama
via a semaphore *inside* the ollama embedder (`WithMaxConcurrency`), so a bulk ingest plus many concurrent
searches can't overrun the box regardless of request rate. Both default **off** (0 = unlimited),
Layer-1/Layer-2 behavior otherwise unchanged. Unit tests (no DB): `rateLimiter.allow` with an injected
clock, a `429` middleware test, and a peak-in-flight assertion for the embed cap. Rate limiting still
*also* belongs at the proxy for network-level abuse; this adds the app-level, per-identity half #186 left
out. Config/auth layer only — no migration.

### 2026-07-16 — Token lifecycle: entropy floor, hash-at-rest, expiry, hot revocation (#269, security P1)

Principal bearer tokens were free-form and long-lived; revocation meant editing config and restarting the
whole stack (which also kills the MCP server). Five changes, all at the config/auth layer (no DB — tokens
live in config, not a table): **(1) Entropy floor** — a plaintext principal token must be ≥ `MinTokenLen`
(32 chars = 128 bits); **(2) `brainiac token gen`** — prints a 256-bit random hex token; **(3) Hash-at-rest**
— a principal may set `token_sha256:` (the SHA-256 of its token) instead of the secret, so a leaked
config.yaml holds no live credential; the presented bearer token is hashed and constant-time compared.
`brainiac token hash` produces the value. Exactly one of `token` / `token_sha256` is required; uniqueness is
checked on the *hash* so a plaintext token and another's hash of it still collide. **(4) Per-token expiry**
— an optional RFC3339 `expires:`, enforced per request against the wall clock, so expiry is "hot" (no
restart). **(5) Hot revocation/rotation** — a `revoked: true` flag plus a `SIGHUP` handler in the HTTP
server that reloads config and atomically swaps the principal roster (`config.PrincipalAuthenticator`,
behind an `atomic.Pointer`); a reload that fails validation or empties the roster is rejected, so isolation
never silently drops. Auth moved from a `map[token]→Principal` matched at boot to a
`server.PrincipalMatcher` resolving `(token, now)→Principal` per request — the seam that makes expiry and
hot reload possible. MCP resolves its process principal through the same authenticator (honors
hash/expiry/revoked at start-up). Unit tests (no DB) in `internal/config/config_test.go`; the entropy floor
is the only breaking change for existing configs with short tokens. Closes the "token lifecycle" roadmap
item flagged in [security.md](../../security.md).
