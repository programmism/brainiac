# Decision log — Deployment & release

Part of the [decision log](INDEX.md). Newest first. Spec: [../../../SYSTEM.md](../../../SYSTEM.md).

### 2026-12-28 — The pin belongs on the paths that know the answer

Two defects in the pin shipped hours earlier, found by review of the deploy it shipped on.

The rollback pins restored nothing and could make things worse. The success pin runs only after the
health gate, so on either failure path `.env` had not been written and still named what was running;
writing there changed a correct file. What it wrote was `${current:-latest}`, and `current` is
`git describe --exact-match`, empty whenever the checkout is not exactly on a tag — so a rollback
could write the literal `latest` over the operator's last-good pin. Under `set -e` a failing pin there
would also exit before `docker compose up -d` and cancel the rollback itself. Both are gone: leaving
`.env` alone is the correct rollback.

The "already up to date" path exited without pinning, so a drifted `.env` could not be repaired. The
deploy that shipped the pin showed the cost: the updater checks out the new tag partway through its
own run, so an update that changes the wrapper executes the old wrapper, and every stand crossing that
release keeps a stale pin. It now pins there too — both the checkout and the running image are on the
latest tag at that point, so the value is right by construction, and "run update once more" repairs a
drifted file however it drifted.

The line-cap check only looked at `*.go`, `*.md`, `*.html` and `*.sh`, so the extensionless wrapper
could pass the cap unnoticed. It is named explicitly now. (#519)

### 2026-12-28 — The version pin is written down, not just exported

`brainiac update` exported `BRAINIAC_VERSION` into its own shell and started the stack with it, and
never touched `.env`. The export died with the process, so the next ordinary `docker compose up -d`
read the old pin back out of the file and silently put the stand on the previous image — while the
checkout, now on the new tag, said everything was fine. It happened more than once in real use, and
the same root cause once left a working tree several tags behind the image it was running.

The updater now writes the file once the new image is healthy, so `.env` names what is actually
running. The write is its own script, `scripts/pin-version.sh`, for three reasons: the wrapper
was at the line cap, the rollback recipe in the operations guide needs the same operation by hand, and
a thing with its own entry point can be tested on its own.

It writes a temp file and moves it into place. `sed -i` is not portable — BSD sed wants an argument
after `-i` and GNU sed refuses one — and a move is atomic besides. An `.env` with no pin gets one
appended, which is the fresh-install case; a missing `.env` is left alone rather than created, because
the stand's `.env` is the operator's and inventing one would hide its absence. Checked in a copy of a
directory: replaced in place with the comment above it kept, appended when absent, missing file
untouched, and an empty version refused without leaving a temp file behind.

Note for the update that ships this: the updater checks out the new tag partway through its own run,
so `brainiac` changes on disk under the shell executing it. That hazard predates this change and is
unrelated to the pin, but a release that alters the wrapper is when it would show. (#515)

### 2026-07-21 — `brainiac update` checks the running image version, not just the git tag

The
up-to-date short-circuit compared only `git describe --exact-match` (the tag at HEAD) to the newest
tag, so a from-source build — or any checkout left sitting on the latest tag while running an older/
different image — was wrongly reported "already up to date" and the prebuilt-image pull was skipped.
Now it also compares the running app's reported version (`/brainiac version`) and only short-circuits
when both the checkout and the running image are on the latest tag; otherwise it proceeds to pull.

### 2026-07-17 — Managed / external Postgres guide + override (#253, deploy P2)

The compose hardcoded
the app's `DATABASE_URL` at `db:5432?sslmode=disable`, and there was no story for pointing at RDS / Cloud
SQL / Neon. Added `docker-compose.managed.yml` (same override pattern as the GPU file, #252): it reads
`DATABASE_URL` from `.env` (required, `:?`-guarded), drops the app→`db` dependency, and parks the bundled
`db`/`backup` services behind an inactive `profiles:` so they don't start. `docs/managed-postgres.md`
covers pgvector-on-managed, **TLS DSN modes** (`require` vs `verify-full` + `sslrootcert`), **pool sizing**
via the DSN's `pool_max_conns` (pgxpool reads it natively — no rebuild) kept under the instance's
`max_connections`, **PgBouncer** for many MCP-process pools, and skipping the bundled backup cron (the
provider handles PITR). Linked from `deployment.md` + `.env.example`. Docs/config only; base compose
unchanged (still what CI smoke-tests). This also documents the pgxpool tuning knob half of #232.

### 2026-07-17 — GPU compose override + scaling doc (#252, deploy P1)

GPU appeared in the docs only
as "you don't need one" — the *scale-to-strong-hardware* promise had no compute-axis story. Added
`docker-compose.gpu.yml`: a thin override that reserves an **NVIDIA GPU** for the Ollama service
(`deploy.resources.reservations.devices`, `driver: nvidia`) and lifts the 4 GB-box `mem_limit`/`cpus`
caps, applied with `-f docker-compose.yml -f docker-compose.gpu.yml`. Nothing else changes — app/DB/
migrations/`./brainiac` are identical; it only moves embedding (and the optional local-LLM extractor) onto
the GPU. Documented in `deployment.md` (a "Scaling on the compute axis — GPU" section with the toolkit
prerequisite and an `nvidia-smi` verify step) + a README FAQ entry. Deploy-config + docs only; the base
compose (unchanged) is still what CI smoke-tests.

### 2026-07-17 — Startup banner (#254, deploy P2)

First boot logged pieces (migrations, "listening
on …") but never the actionable summary a novice needs, so getting to the WebUI leaned on reading
`laptop.md`. `brainiac-http` now prints a one-block banner once it's up: the clickable **WebUI URL**
(`webURL` maps `:8080`/`0.0.0.0`/`::` to `localhost`), the health/ready endpoints, the WebUI write mode,
a hard-isolation note, and — the common first-run gotcha — whether the **embedder model is still
downloading / unreachable** (search-and-recall 503 until it's pulled, #250). The old standalone one-shot
embedder-warning block was folded into the banner so the caveat logs once, next to the URL. Pure `webURL`
unit test in `cmd/http/main_test.go`.

### 2026-07-16 — Publish prebuilt images to GHCR (#248)

The app image was compiled from source on the
target box on every `docker compose up` and every `brainiac update` (pull golang, download modules,
compile — minutes on weak hardware; rollback compiled twice) — the biggest gap between the "very easy /
weak hardware" promise and reality. Added `.github/workflows/release.yml`: on a semver tag it builds a
multi-arch (amd64+arm64) image and pushes `ghcr.io/programmism/brainiac:{version,latest}`. The base
`docker-compose.yml` now **pulls** `image: ghcr.io/programmism/brainiac:${BRAINIAC_VERSION:-latest}`;
building from source moved to `docker-compose.dev.yml` (used by CI smoke and local dev). `brainiac update`
now `docker compose pull`s the versioned image instead of rebuilding, keeping the health-gated rollback.
**Operational:** the GHCR package must be made public once (repo → Packages) for unauthenticated pulls; the
first release tag after this change publishes `:latest`.

### 2026-07-16 — Right-size compose memory to a real 4 GB (#249)

The `mem_limit` caps summed to
~4.25 GB (Ollama alone at 3 GB) against the advertised "4 GB box", so the proxy/backup profiles or a
model pull could OOM. Ollama is sized for the default embedder (nomic, ~1.5 GB peak) at `1536m`; the core
stack (db 768m + ollama 1536m + app 256m) is now ~2.5 GB, ~2.7 GB with proxy+backup — the "4 GB box" claim
is honest with headroom. Turning on the local-LLM extractor loads a chat model into the same Ollama and
needs the cap raised (documented in the compose comment).

### 2026-07-14 — `brainiac install` puts the wrapper on PATH (#176): the `brainiac` helper was runnable

only as `./brainiac` from the checkout. Added `install [dir]` / `uninstall [dir]` subcommands that
symlink it onto PATH (default `/usr/local/bin`, with PATH + writability checks and a sudo / `~/.local/bin`
fallback hint). The script now **resolves its own real path through symlinks** before `cd`-ing to the
checkout (a bare symlink would otherwise `cd` to `/usr/local/bin` and miss compose/.env/git). Because the
install is a symlink to the checkout copy, `brainiac update` (git checkout in place) keeps the installed
command current with no reinstall and no per-update system writes. Shell-only, `sh -n` clean; verified the
symlinked invocation resolves back to the real checkout. (#176)

### 2026-07-13 — `WEBUI_MODE` env override (#174): WebUI writes could not be enabled in a standard

`docker compose` deploy at all — `clients.webui` was settable only via `config.yaml`, but the shipped
image carries **no config.yaml** (config-less → `Default()` → `read-only`) and compose mounts none. So
every write button 404'd (`POST /api/edges/{id}/retire` → the unmounted-route JSON 404 from #168), with
no switch to flip. Added a `WEBUI_MODE` (`read-only`|`interactive`) env override in `applyEnvOverrides`,
passed through in compose; `WEBUI_MODE=interactive` + `AUTH_TOKEN` now enables writes with no config
file — consistent with `DATABASE_URL`/`AUTH_TOKEN`/`EXTRACTOR`. `.env.example` documents both are
required; config test covers the override. Secure by default unchanged (unset = read-only). (#174)

### 2026-07-13 — Update health gate waits on container health, not a fixed curl window: a real

v1.29.0→v1.30.2 update tripped a **false rollback** — the version was sound (a plain `up -d --build app`
came up healthy in seconds), but during the coordinated full-stack recreate the app didn't answer
`/readyz` within the fixed 120s (60×2s) curl window. Fix: the gate now polls the **app container's own
Docker health status** (`docker inspect .State.Health.Status`, the same `/brainiac healthcheck` Docker
uses), waits up to 180s (90×2s), treats `starting` as keep-waiting, breaks early on `unhealthy`, and
succeeds on `healthy`; it falls back to curl `/readyz` only when `app` declares no healthcheck. This
gates on the authoritative signal, so a slow first boot no longer reads as failure. Shell-only change to
the `brainiac` wrapper (`sh -n` clean); no binary/API/schema impact.

### 2026-07-07 — One-command health-gated update (#160): updating was manual (`git pull && docker compose

up -d --build`). Added `./brainiac update` (POSIX-sh wrapper case): refuse on a dirty tree → `git fetch
--tags` → pick the latest semver **release tag** (not `main` — never auto-deploy untested code) → checkout
+ `docker compose up -d --build` → poll `/readyz` (default `127.0.0.1:${HTTP_PORT:-8080}`, 60×2s) → **roll
back to the prior ref + rebuild on build failure or unhealthy**. Already-on-latest is a no-op; missing
`curl` skips the health gate with a warning. Scheduling is a **documented host cron/systemd recipe**, not
an in-app daemon — the runtime data (volumes) is untouched and migrations auto-apply, so the whole thing
stays a shell operation. README "Updating" rewritten. Not exercised by Go CI (shell); `sh -n`/`bash -n`
syntax-checked and logic-reviewed; the runtime path needs Docker (absent in the dev sandbox). (#160)

### 2026-07-01 — Laptop DX (#101): the image now builds all three binaries (`/brainiac` http,

`/kb`, `/brainiac-mcp`), so first use needs **no Go and no exposed ports** — run `docker compose exec
app /kb …` (the container already has DATABASE_URL + OLLAMA_URL) and point Claude Desktop at
`docker compose exec -T app /brainiac-mcp`. `./data:/data:ro` mount for `kb import --source markdown`;
`docker-compose.dev.yml` optionally exposes db/ollama for host tooling. Guide: `docs/laptop.md`;
Makefile `import`/`kb`/`mcp-config` helpers. (#101)

### 2026-07-01 — Ops & config hardening (#80/#85/#86 — M5 complete): compose gains per-service

`mem_limit`/`cpus` (sized to the 4 GB box) and json-file **log rotation** (via a shared anchor), plus a
**backup sidecar** (`--profile backup`, daily `pg_dump`, keeps 14). `config.Validate` now also requires
`embedding.provider/model/base_url`; `config.RedactedDSN` masks the password (used in the startup log).
`restore.sh --force` runs unattended. (#80, #85, #86)

### 2026-07-01 — M4 started. Reverse proxy + auth (#27): `Caddyfile` + a `caddy` compose service

(profile `proxy`) front the app's HTTP (WebUI + REST) with TLS + basic auth; MCP is stdio-only and
never exposed. Config via `SITE_ADDRESS`/`BASIC_AUTH_USER`/`BASIC_AUTH_HASH`. `docs/deployment.md`
documents prod setup (drop the app's host port so only Caddy is reachable). CI `caddy` job validates
the Caddyfile. Cold-tier escalation resolved via [ADR 0003](../0003-cold-tier-at-scale.md) (#34). (#27)

### 2026-07-01 — Gitignore gotcha fixed

An unanchored `ollama/` rule in `.gitignore` shadowed the
`internal/plugins/ollama` source package, so the embedder (#8, PR #46) merged with **no source files** —
CI stayed green only because nothing imported it yet. Caught when `cmd/mcp` imported it and CI failed
("no required module provides package"). Fix: root-anchor volume rules (`/ollama/`, `/data/`, `/pgdata/`,
`/build/`, `/dist/`) and add the package. Lesson: anchor volume/dir ignore rules with a leading `/`.

### 2026-07-01 — One-command Docker Compose deploy landed (M0 done): `Dockerfile` (multi-stage →

distroless static, ~small image), `docker-compose.yml` (db + ollama + ollama-pull + app), `.env.example`.
App auto-migrates on boot and exposes `/healthz` + `/readyz` (`internal/server`); container
`HEALTHCHECK` uses `/brainiac healthcheck`. A CI `smoke` job boots db+app and asserts `/readyz` db:ok —
self-verifying deploy without local Docker. Readiness gates on DB only; Ollama optional (§11). (#3)

### 2026-07-01 — Config system (`internal/config`): single YAML (PRD §19) + env overrides

(`DATABASE_URL`/`OLLAMA_URL`/`HTTP_ADDR` win over the file), `Default()` + `Validate()`; `config.yaml`
path via `BRAINIAC_CONFIG`. `config.example.yaml` shipped; `kb migrate` now reads config. Fully
unit-tested locally (no DB). yaml.v3 added. (#5)

### 2026-07-01 — Go module scaffolding landed: `internal/core` (sole logic home) + `internal/plugins`,

thin clients `cmd/cli` (binary `kb`), `cmd/http` (`brainiac-http`), `cmd/mcp` (`brainiac-mcp`),
zero external deps yet. `Makefile` (fmt/lint/test/build/up/down), golangci-lint v2, version via
`-ldflags`. Binaries ~2.4 MB. (#2)

### 2026-07-01 — Language set to Go

(was tentatively Python). The app has no in-process ML
(embeddings are Ollama-over-HTTP), so Python's ecosystem edge does not apply; Go wins on the two hard
requirements — single static binary / tiny image (deploy) and low RAM on the 4 GB box — and matches
goroutly. Stack: net/http+chi, pgx+pgvector-go, goose, cobra, Go MCP SDK. §3 updated. (#37)

### 2026-07-01 — Bootstrapped repo + full milestone backlog (#1–#35). Postgres/pgvector + Ollama +

Docker Compose. Rationale captured in §3. (#1)

---
