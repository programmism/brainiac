# Decision log — Consolidation & extraction

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-28 — A half-life says what the claim means, not that the type exists

Almost every relationship aged at the same rate. `HalfLife` falls back to the 180-day observation, so
a declared `depends_on` and an undeclared `supersedes` were indistinguishable to the review queue, and
the per-type decay shipped in #363 was decay by one type.

The registry now classifies the types the memory is actually written with, by what the claim means. A
record of something that happened — one thing replaced another, an investigation found this — does not
drift, and ages like a decision; so does a rule somebody decided (`constrains` and its kin). What is
built from what (`implements`, `extends`, `refines`) is structure. How a system behaves now stays an
observation, the default that needs no entry — `depends_on` included, where the old behaviour was
already right.

Three consequences, stated rather than left to be found. The registry is now **wider than the list the
tools suggest**: what the system knows about a type it has seen is not what it recommends a writer
use, so the schema says "Suggested types" and its guard checks that direction only. The new entries
declare **no inverse** — that is a second statement about meaning, and reading one off usage would put
words in the writer's mouth; the well-formedness test now allows an empty inverse and instead requires
a half-life, which is what an entry is for. And a declared type is **many-valued**, so a hub that
repeats it leaves the split candidates (#480) — correct for all of these, and pinned by a test.

A vague type (`related_to`) stays undeclared on purpose: nothing has been said about what it claims.
The edges a reserved verb writes get a half-life of their own, because the verb must stay out of the
registry while its edges still age. The help page named types by hand; its guard now reads each one
out of the registry, proved by breaking it both ways. No migration — the registry is read at query
time. (#510)

### 2026-12-28 — A move is its own verb, and it may reach the global pool

An entity filed under the wrong project had to be corrected with a hand-written `UPDATE` against the
live database, twice. The issue said nothing else changes `scope_key`; that was wrong. An operator
could already re-scope the project axis with `disambiguate`, which is why the gap is not a missing
write but four smaller things: it cannot reach the global pool at all (`disambiguate` only adds axes,
and an empty value is rejected), nobody looking for "move this" finds a verb about conflated entities,
its refusal points at `merge`, which refuses project to project itself (#474), and nothing reports what
the move left behind.

`move_node` (MCP, `kb move`) names the operation. The target is either a project or the global pool and
must be said outright, because an omitted argument and an empty one decode the same, and the silent
reading of that mistake publishes an entity to every project. Relationships follow — they hold the
entity by id. Other axes (`env=prod`) survive: they say what the entity is, not where it is filed.
Layer 1 only, like the wall it crosses: a principal may not re-scope the project axis even on its own
node (#265).

It refuses when a current entity of that name is already there, and the refusal says why rather than
naming another verb: a move relocates one entity, it never folds two. Both verbs now share one scope
write, so that refusal cannot drift apart from `disambiguate`'s. A historical node is exempt — identity
uniqueness covers current rows only (0010), and the past version belongs beside the current one.

Saying only that would have left a dead end, which is the state the incident was actually in: the
failed link had already left a stub in the neighbour's project, so the name was taken and a merge
could not cross the two projects either. The refusal therefore names the route that works — move this
one to the global pool, merge them there, then move the survivor on — and a test replays all three
steps.

Two numbers come back, because nothing else would say: how many relationships now join two different
named projects (no write produces one, so each is an edge the move pulled away from its
neighbourhood), and whether the name also lives elsewhere — the move into the global pool is how two
project copies with no global side become a pair the cross-scope queue can repair. An edge to a global
entity is not a crossing, and counting it as one was the first version's mistake (#508): a project
link resolves its endpoint globally when the project has none, and the recall lens admits that edge.
(#483)

### 2026-12-17 — The cross-scope section answers to the same decisions

`cross_scope_queue` dropped the pairs recorded in `reviewed_pairs` from the day it was written. The
report printing the same groups did not, so one corpus had two surfaces that disagreed about it, and
the one question a reviewer had already answered — "these two share a name and are not the same
thing" — was the one that met them again on every pass.

The report now drops a group once every pair in it has been decided, and keeps it while any pair is
still open, the rule the merge groups already follow. Nothing unrepaired is hidden by this: a pair
that shares a name can only be decided `merge`, which merges them and empties the group on its own,
or `dismiss`, which is the statement that there was nothing to repair. (#479)

### 2026-12-16 — A split candidate is a question, and a question can be answered

The split section paired any relationship type a node repeats. Conflict detection had already stopped
doing that — on a type that holds many targets, two targets are two facts — but the split half kept
it, so every busy node was reported as a possible conflation, every pass, and none of them was one.

Two changes, and the second carries the weight. The detector now skips the types the vocabulary
declares many-valued; an undeclared type still counts, because nothing has been said about whether a
second target there is a second fact, and the reviewer is the one who knows. And an answer is now
recordable: `dismiss_split` says the node is one entity and writes nothing to the graph.

What brings a dismissed node back is deliberately narrow. The rollup section re-lists a node on any
newer edge, which is right for a summary that goes out of date. It would be wrong here: a hub gains a
target on its usual type every day, and the answer would be undone before it was read. So the
decision stores the types it answered for, and only a type the node has never repeated raises the
question again. (#480)

### 2026-12-16 — A written rollup answers the report

The rollup section listed every node with enough relationships and looked at nothing else, so writing
a rollup changed nothing a reviewer could see and the same hubs came back on every pass. The merge
candidates had just been taught to drop what somebody had answered; this is the same lesson one
section over.

A rollup is answered when it is written, and it goes out of date when the node gains a relationship
it never saw. The node now carries the time its rollup was written and leaves the section until an
edge newer than that exists. Retiring an edge also changes what the rollup should say and does not
bring the node back: the time of a retirement lives on the edge, and the query sees only current
ones. Rollups written before the column have no time and count as unanswered, which is the truth
about them. (#481)

### 2026-12-16 — A decided pair leaves the report

The pair review recorded a decision and the near-pair queue honoured it, but the consolidation report
did not: its merge candidates were computed without consulting `reviewed_pairs`, so a dismissed pair
was listed again on the next pass and the librarian's count never moved however much reviewing was
done. Reviewing that does not shorten the queue teaches a reviewer to stop reviewing.

The report now drops the candidates somebody has answered, on both paths that produce them — the
same-name groups and the near-duplicate pairs. A group of more than two stays while any of its pairs
is still open: "are these one entity" is not answered until each pair is. The WebUI, the MCP tool and
the CLI read the same report, so one place covers all three. (#476)

### 2026-12-16 — Cross-scope duplicates become a queue somebody can answer

The detector reported groups of the same name living in different project scopes and stopped there.
Every pass reported them again, and the one repair that matters — folding a project's copy back into
the shared entity — had no path through the curation surface.

The groups are now expanded into pairs (`cross_scope_queue`, `kb cross-scope`), each side carrying its
scope, minus the pairs already decided. The decision is the ordinary `review_pair`: the machinery for
"merge with a named survivor" and "dismiss, they really are different" already existed, and a second
one would have drifted from it.

A merge across scopes requires one side to be global. Folding one project's entity into another
project's erases the distinction identity is built on — they were separate because somebody said they
belong to different projects, and no merge can state otherwise. Project to global is a copy, which is
the case this queue exists for. Which side survives is named by a person, and the docs say what that
choice does: keeping the global node widens what the relationships hang off, keeping the project node
narrows it.

Layer 1 only, like the detector it reads: a principal sees one namespace, and the question only exists
across namespaces. (#474)

### 2026-12-16 — Count the queue from the report, not from the page

The first timed pass killed the server. `curatePass` read the section counts from `Counts`, which lives
on the report's embedded `*ConsolidationPage`; the whole-corpus entry point asks for no page and leaves
that pointer nil, so the log line dereferenced nil, and a panic in that goroutine took the process with
it. With the pass on a timer the container simply restart-looped. (#468)

The counts now come from the report's own sections, which exist on both paths. The trap is worth
naming: a paged report and an unpaged one are the same type, and only one of them has a page — a reader
that cannot say which it holds should use the sections.

Tests and CI stayed green through this because nothing ran the pass with an interval configured; the
one test asserted that an unconfigured stand starts nothing. The regression test now summarises an
unpaged report, which is exactly the expression that crashed.

### 2026-12-16 — The librarian runs on a timer, and still decides nothing

Nothing ran the regular pass, so the review queue only ever grew. `CURATE_INTERVAL` now runs it in the
server and logs the queue it found.

Off by default, and proposing only. A merge, a retirement or a split changes what the memory claims,
and a timer has no basis for any of those; the single write a pass makes is re-flagging edges whose
source changed, which records a fact about the source rather than a judgement about the claim. Nothing
destructive runs unattended, and the destructive sweeps stay CLI-only as before.

Shipping it switched off is the point. Under the old boolean age cutoff the first automatic pass would
have emptied the whole accumulated backlog into one unranked queue and "stale" would have stopped
meaning anything — which is why freshness had to land first. Even now the first pass over a corpus
nobody has swept is long, and both the log line and the docs say to read it as a backlog.

First-pass work that no detector covers, for whoever turns it on: entities that contradict each other
yet are both current, and supersedes that were started and never finished.

### 2026-12-16 — Freshness decays; it does not expire at 180 days

The staleness sweep asked one question: is this older than 180 days. Every edge in a corpus crosses
that line on the same schedule whatever it claims and however often anybody restated it, so the whole
backlog arrives at once and "stale" stops meaning anything.

Freshness replaces it. A claim is worth 1 when asserted or last confirmed and halves over a half-life
that depends on what it claims: 180 days for an observation about how something behaves, 365 for
structure, 730 for a decision, which stands until something replaces it rather than until it ages out.
Restatements stretch the half-life logarithmically, so a claim people keep repeating outlives one
nobody has mentioned since. Below 0.5 it is listed for review, least fresh first.

Half-lives live in the relationship registry, next to inverses and arity, and are read at query time —
the vocabulary stays in the core, the stored type strings are untouched, and three bands beat per-type
guesswork nobody could defend.

What this does not fix yet: a type the registry does not declare gets the observation half-life, and an
edge nobody has restated gets no stretch, so such an edge still crosses the review mark at exactly the
old cutoff. Most of a corpus looks like that until the declared vocabulary is in use, which means the
immediate gain is the ordering — least fresh first — rather than a smaller queue. The queue shrinks as
the vocabulary and the confirmations arrive, not on the day this lands.

Age now counts from the assertion rather than the row's creation, which is what the two columns were
separated for. This had to land before any automatic cleanup: a scheduler acting on "older than N"
would have swept decisions and observations with the same broom.

### 2026-12-16 — Pair review, and where `confidence` comes from

The curation consumer of the shared neighbour computation: a queue of near pairs that no current edge
joins and nobody has decided about, and four outcomes — merge, dismiss, contradicts, link.

Every outcome requires a `why`. A distance is a reason to look, never a reason to write, so a review
without one is refused and records nothing. Nothing merges automatically either: the reviewer names
the survivor. Decisions land in `reviewed_pairs`, because without that record a dismissed pair returns
on the next pass and the same two entities get re-decided for ever.

The review cutoff is a parameter at every entry point, and its default is flagged as awaiting wider
validation — it came off a small sample, and the author who proposed it disputed it in the same breath.

`confidence` on an edge arrives here and not before, with its writer: a reviewer stating how sure they
are. That is what the column is for — telling a curator's assertion from a machine's suggestion — and
a low value is what "proposed" means. Ordinary writes leave it NULL, which is the honest value for
every edge written before today. The queue and the review are Layer 1 only, like the other
whole-corpus curation.

### 2026-12-16 — One nearest-neighbour computation, two consumers

Associations are already in the embeddings that exist; what was missing was a place to compute them
once. `core.Neighbors` is that place, with `k` and the distance ceiling as parameters rather than
constants, and `core.NeighborPairs` folds the same result to unordered pairs for review.

Two computations were the thing to avoid. Reading and curation would have drifted apart as soon as
either tuned its own, and a reader would then be shown an association no reviewer had ever seen. The
ceiling is deliberately loose at this layer — it bounds the work — and each consumer narrows it.

A neighbour stays inside its node's identity scope, the rule the semantic merge pass already uses, and
inside the caller's wall, so a hint cannot name a node the caller is not allowed to see. A node with no
summary embedding has no neighbours and is nobody's. Nothing here writes an edge: a neighbour is a
number, an edge is somebody's reason, and the two are never mixed.
