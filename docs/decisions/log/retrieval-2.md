# Decision log — Retrieval & embeddings (continued)

Part of the [decision log](INDEX.md). See [earlier entries](retrieval.md).

### 2026-12-11 — Retrieve nodes by identifier and measure distance separation

Use a generated full-text index of identifier phrases in canonical names and aliases. The prefix
and number must match together, and ordinary prose skips the identifier lookup. Fuse its matches
with the existing node ranks using the same scope and lifecycle constraints.

Measure nearest distances before retrieval cutoffs on weak positives and absent answers. Compare
against near-domain, off-topic, and absent-identifier groups. The identifier gate only covers
queries with identifier tokens. The existing distance defaults are candidate filters.

### 2026-12-11 — Rank recall using node name embeddings

Embed stored type, name, and aliases as a second vector search input. Alias terms can carry
identifier meaning that a summary omits, and a name-only stub can now seed graph traversal.
Fuse the name ranks with the summary and mention ranks under the existing recall budget.
Apply the current vector retrieval thresholds per list. The name lane supplies ranking evidence.

Rebuild existing name vectors with the node re-embedding command. Invalidate outdated vectors
when aliases change, and check the input snapshot on refresh so a slow embed cannot overwrite a
newer identity vector. Keep semantic dedup on the summary vector.
