# Decision log — Retrieval & embeddings (continued)

Part of the [decision log](INDEX-2.md). See [earlier entries](retrieval.md).

### 2026-12-28 — The answer is budgeted in bytes, because counting things bounds nothing

The recall budgets counted entities, relationships and passages. None of them bounded what actually
arrives: the size of each thing is free to grow, and on a corpus in regular use the measured bundle
climbs while every count stands still. The entity budget is rarely the binding one, so it held nothing.
The value chosen holds the ceiling rather than reshaping ordinary answers; `recall_log.bundle_bytes`
is the thing to read before moving it.

`MaxRecallBytes` now caps the answer in the unit `recall_log` already measures — the JSON encoding of
the bundle. Any other unit would leave the log unable to confirm the cap works. It lives in the core
beside the other budgets, because every adapter answers from the same bundle and a cap in a client
would bind only that client.

Whole items go, from the bottom of the ranking, in a stated order of what the answer can least afford
to lose: a neighbour hint is a distance rather than a reason somebody wrote down, a relationship is
supporting evidence and already budgeted, a passage is often the answer, and an entity is what was
asked about. The first passage and the first entity always survive, so an answer that found something
never comes back empty. No text is cut mid-item: an item large enough to blow the cap by itself is a
data problem, and the trim says so rather than hiding it.

Relationships come off the tail on purpose. `collectEdges` deals every entity its reserved relationship
in a first pass, so the tail holds depth above the reserve and the cut cannot leave an admitted entity
looking as though it has none — the exact loss #73 was written to stop. The per-entity counts are
computed while that budget is divided, before this trim, so they are recomputed from what survived:
the help page promises those counts are true.

`bytes_truncated` is a different fact from `edges_truncated` and can be true beside it, so both are
reported. It is also set when the bundle is still over and nothing more may be cut — the case a reader
most needs told, and the one a first version of the flag missed until a test asked for it.

The trim runs after `scope_fallback` is computed: that flag reports where the matches came from, which
is a fact about retrieval rather than about what fit.

Pinned by tests that build bundles fat enough to hit the cap, which no real corpus does by accident,
and by one that goes through `Recall` itself — a guard on the function alone keeps passing after the
call is removed, which is exactly how a guard goes quiet. Proved by breaking both. The golden set is
unchanged before and after: its entities are small, so the cap never binds, which is the evidence that
normal answers are untouched rather than evidence the cap works. (#513)

### 2026-12-28 — The eval stand is written down, with its own ports and its own project

The edge-budget change shipped without an end-to-end run and was measured afterwards, because nothing
in the repo said how to run the golden set on a laptop. The recipe existed only in one session's
history.

[docs/eval.md](../../eval.md) now holds it, with `docker-compose.eval.yml` publishing Postgres on
55433 and Ollama on 11435. Both the override and `-p brainiac-eval` are required every time, and the
doc says why in the one sentence that matters: the default compose project on a developer machine is
the live stack, and the MCP server runs inside its `app` container, so seeding it would write into the
real memory and tearing it down would take that memory with it. The CI workflow does use the default
project — correctly, on a throwaway runner — so its comment now tells a reader not to copy it.

Two readings are written down because both have been misread. `empty bundles: 0/53` is the expected
state today, not a regression: the memory does not yet answer "I don't know", so every negative prints
a miss. And a before/after comparison does not reseed — rebuild the binary and run `eval` against the
same database, and the corpus, its vectors and the graph are identical, so the difference is the rule
and nothing else. The recipe was re-run end to end while writing this and reproduced #500's figures
exactly: recall@5 100%, 22/22 nodes, 16/19 edges, 0/53 empty. (#506)

### 2026-12-27 — The golden set can see how the edge budget is divided

The change that shares out the edge budget shipped with no end-to-end guard, and the reason was
measurable: run the golden set against the build before that change and the build after it, on one
database, and every number matches to the digit. Its whole curated graph holds fewer relationships than
a single bundle may carry, so no query it asks can produce a trimmed answer, and a rule about trimming
cannot be told from its absence.

Two parts fix that. The harness now reports any entity a bundle admitted that has relationships inside
the lens and was shown none of them, fails that query, and fails the run when the count is non-zero.
This needs no expectation in the file: there is no query for which showing an entity with none of its
relationships is the right answer, so it is an invariant rather than a per-case hope. And the seed grows
one shape the budget cannot hold — three entities whose fan-out is large enough that any two of them
already exceed it, so whichever is ranked last was previously shown nothing at all.

Verified against the old rule with the new harness: four queries report a starved entity and the run
exits non-zero. Against the current rule none do. The shape is deliberately off the corpus's domain, and
the existing numbers are unchanged with it seeded: source recall@k stays whole, every expected node is
still found, and the negatives report exactly as before.

### 2026-12-27 — The edge budget is shared out, not handed to whoever asks first

The bundle holds at most forty relationships. Until now they went to the admitted entities in rank
order, each taking as many as it had until the budget ran out, which is what #73 set down on
2026-07-01. That entry gave the reason as stopping a hub entity flooding the bundle, and the mechanism
was a per-entity fetch limit of fifty alongside a total cap of a hundred. The total was later lowered
to forty and the per-entity limit stayed at fifty, so the limit became larger than the whole budget
and one entity could again take all of it. The guard had been above what it guarded ever since.

What the read log showed was duller than a hub and more common. The budget bound a minority of reads,
and most of those happened in scopes holding no hub at all: a recall admits several entities, a handful
of ordinary fan-out already add up past the cap, and the lowest-ranked of them came back with nothing
attached. Nothing in the bundle distinguished that from an entity that has no relationships at all, so
a reader could not tell a trimmed answer from a thin one.

The budget is now shared: one relationship reserved for each admitted entity, then the rest handed out
in rank order exactly as before. Every admitted entity with a relationship inside the lens keeps at
least one, and the most relevant entity keeps its depth. Dealing the whole budget round by round was
tried first and rejected — on a realistic spread it cut the top-ranked entity to under half its
relationships in order to give single ones to the least relevant entity in the bundle, which pays for
a presence problem with a relevance one. One relationship is all it takes for an entity to stop
looking empty. No slot is added either way: the cap is unchanged, and only whose relationships fill it
changes. Each entity now reports how many of its relationships are shown and how many were left out,
and marks the count a floor when its fan-out ran past the fetch limit, so what is missing is stated
rather than inferred. Replaces #73 as the rule for dividing the budget; its per-entity fetch limit and
the cap itself stand.

Ordering within an entity is untouched, newest first. Relationships carry no embedding, so there is no
relevance signal to rank them by, and ranking by freshness would differ from newest-first only through
the half-lives of relationship types, which are about to change — two changes in one pass would hide
which one did the work.

### 2026-12-17 — A project's recall stays inside its project

Scoping picked which nodes a recall admitted and then stopped. The walk that follows those nodes'
edges took only the hard namespace wall, which is off on a Layer-1 deployment, so a `recall` asked for
project B that reached a global entity both projects write to came back with project A's nodes, A's
relationship and the sentence A's author wrote as the reason. The documented promise — that project
plus global, not other projects — held for the nodes and not for what they touch.

The traversal now carries the caller's lens beside the wall: both of an edge's endpoints must be in the
project asked for or in global. The two predicates are the same shape over the same column and mean
different things — the wall is the ceiling a deployment enforces, the lens is the narrowing this caller
asked for — so a walled principal is unaffected and an unscoped recall still sees every project, which
is the librarian's view and the one place it belongs.

The rule is the strict one — both ends in the project asked for or in global — which is the line the
write side already draws: a project-scoped `link` looks for its endpoints in that project and then in
global, never in another project. A direct edge between two projects therefore exists only where
history left one, and it is now hidden from both projects' scoped recall and visible to the unscoped
view, where such a thing belongs.

Narrowing in the query rather than over the returned rows is the part worth keeping: a hub whose fifty
newest edges belong to one busy project would otherwise spend the whole per-node limit before the other
project's single edge was ever considered. The neighbour hints needed no rule of their own — that
computation never leaves one `scope_key`. (#484)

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
