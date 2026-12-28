# Running the golden set locally (#506)

The retrieval-quality gate ([`.github/workflows/eval.yml`](../.github/workflows/eval.yml)) runs weekly
and on demand. This is how to run the same thing on your own machine — before a change to retrieval,
ranking or a budget, not after it.

## Why an override file

The eval needs Postgres and Ollama reachable from the host. The dev override publishes them on the
standard ports, which is the stack you are probably already running: the default compose project is
the live one, **and the MCP server runs inside its `app` container**. Pointing the eval at it would
seed the real memory, and tearing it down would take that memory with it.

So the eval has its own override and its own project name. Both are required, every time:

- [`docker-compose.eval.yml`](../docker-compose.eval.yml) — Postgres on `55433`, Ollama on `11435`;
- `-p brainiac-eval` — a project of its own, with its own volumes.

## The run

```bash
# A function, not a variable: zsh and fish do not word-split an expanded
# variable, so `$COMPOSE up -d db ollama` would try to run one long command name.
evalc() { docker compose -p brainiac-eval -f docker-compose.yml -f docker-compose.eval.yml \
          --env-file .env.example "$@"; }

evalc up -d db ollama
evalc up ollama-pull               # one-shot; pulls the embedder into this project's volume (~2 min)

go build -o /tmp/kb ./cmd/cli
export DATABASE_URL='postgres://brainiac:brainiac@localhost:55433/brainiac?sslmode=disable'
export OLLAMA_URL='http://localhost:11435'

/tmp/kb migrate
/tmp/kb import --source markdown --path eval/corpus
bash eval/seed-graph.sh /tmp/kb
/tmp/kb eval --golden eval/golden.json --k 5
```

Add `--min-recall 0.6` to make it exit non-zero below the floor, the way CI does.

## Reading the result

```
recall@5: 100.0%  ·  mean source recall: 100.0%  (10 source queries, 85 total)
graph recall: 22/22 nodes  ·  16/19 edges
empty bundles: 0/53
```

`empty bundles` counts the negatives that correctly came back with nothing. **0/53 is the expected
reading today**, not a regression: the memory does not yet answer "I don't know", which is why every
negative prints a `[MISS] expected empty` line. Watch the number for movement, not for being zero.

The distance tables below the counts say which negatives are hard. Off-topic and absent-identifier
questions separate cleanly from the positives on the chunk path (AUC 1.000, a positive gap); the
near-domain ones — right subject, no answer in the corpus — overlap on every path. That overlap is
the open problem, so do not read a clean AUC on the easy negatives as a threshold worth setting.

## Comparing two rules

For a before/after on one change, **do not reseed between runs**. Rebuild the binary and run `eval`
again against the same database:

```bash
go build -o /tmp/kb ./cmd/cli   # with the change
/tmp/kb eval --golden eval/golden.json --k 5
```

The corpus, its embeddings and the graph are identical byte for byte, so any difference is the rule
you changed and nothing else. (This is how the edge-budget split in #500 was measured.)

## Teardown

Name your own project. Never run `down -v` on the default one.

```bash
docker compose -p brainiac-eval -f docker-compose.yml -f docker-compose.eval.yml down
docker volume rm $(docker volume ls -q --filter name=brainiac-eval_) 2>/dev/null
```

Dropping the volumes means the next run pulls the embedder again. Keep them to skip that, and then
skip the seeding too: the corpus and the graph are already in that database, `migrate` is a no-op,
and re-running `seed-graph.sh` would add a second copy of every relationship. Go straight to `eval`.
