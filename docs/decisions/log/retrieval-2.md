# Decision log — Retrieval & embeddings (continued)

Part of the [decision log](INDEX.md). See [earlier entries](retrieval.md).

### 2026-12-16 — Related entities, in their own section and off by default

Recall only ever returned what somebody had written down, so an entity nobody had linked was
unreachable even when the embeddings put it right next to the answer. The bundle can now carry a
`related_entities` section built from the shared neighbour computation.

It is a separate section and stays one. Merging hints into `edges` would hand a reader a guess in the
shape of a recorded fact: an edge carries somebody's reason, a hint carries a distance and nothing
else. The tool schema and the agent instructions both say so, and the section is named in the recall
summary line so it cannot pass unnoticed.

Off unless a deployment turns it on, with its own cutoff — tighter than the neighbour computation's,
because a guess printed beside recorded facts has to earn the space. Entities already in the bundle,
or already joined to it by an edge, are left out: the reader has the fact itself. The section is
bounded, so it stays a sidebar.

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
