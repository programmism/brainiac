# Deployment

The one-command Docker Compose target, images, env, and what "easy to deploy" forbids.

Part of the [system specification](../../SYSTEM.md). Section numbers (§) are stable — code and docs cite them.

## 4. Deployment — "very easy to deploy" is a hard requirement

The product must be trivial to stand up. The target is:

```bash
git clone https://github.com/programmism/brainiac
cd brainiac
cp .env.example .env      # sane defaults; only secrets to set
docker compose up         # → healthy stack: db + ollama + app
```

Compose (`docker-compose.yml`) brings up:
- **`db`** — `pgvector/pgvector:pg16`, named volume, `pg_isready` healthcheck.
- **`ollama`** — local embeddings; healthchecked via `ollama list`.
- **`ollama-pull`** — one-shot: pulls the embedding model once Ollama is healthy, then exits (idempotent).
- **`app`** — the Go service, a single static binary in a **distroless** image (built from `Dockerfile`).
  On boot it loads config, connects to Postgres, **applies migrations idempotently**, then serves. It
  hard-depends only on `db` (`condition: service_healthy`); Ollama is optional (graceful degradation).

**Self-verification (the app proves its own state):**
- `GET /healthz` — liveness (200 while serving).
- `GET /readyz` — readiness: gates on the DB (`503` if unreachable); reports the embedder as
  `ok`/`unreachable`/`not-configured` but never fails on it (§11). Returns JSON `{"db","embedder"}`.
- Container `HEALTHCHECK` runs `/brainiac healthcheck` (probes `/healthz`; no shell needed in distroless).
- **CI `smoke` job** boots `db + app` via compose, waits for `/readyz` to report `db: ok`, and thereby
  verifies end-to-end that the image builds, the app starts, and migrations apply. This is how we
  validate deploy without local Docker.

**Updating.** `app` is built from the checkout, so an update is get-new-code + rebuild. `./brainiac update`
(#160) does it safely in one command: refuse on a dirty tree → fetch tags → checkout the **latest release
tag** (never `main`) → `docker compose up -d --build` → wait for the **app container's Docker health
status** to reach `healthy` (the container's own `/brainiac healthcheck`, falling back to curl `/readyz`
only if `app` has no healthcheck) → **roll back to the prior ref on failure**. Gating on container health
(not a fixed curl window) means a slow first boot sits in `starting` rather than tripping a false
rollback. Already-latest is a no-op. Scheduling is left to host cron/systemd (a documented recipe), not an
in-app daemon — the update path is a shell operation, kept out of the binary.

Design constraints for deploy:
- **No manual steps** beyond editing `.env`. Model pull + schema migration are automatic and idempotent.
- **Healthchecks + `depends_on: condition: service_healthy`** so the app never races an unready DB.
- **Prototype tier runs on 4 GB** (PRD §12): keep Ollama `num_ctx` small, use `keep_alive` so the
  embedder and any pipeline LLM are not co-resident.
- Production adds **Caddy** (TLS + auth) in front and a **daily `pg_dump`** — see the M4 backlog.
