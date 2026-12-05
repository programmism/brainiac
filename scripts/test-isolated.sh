#!/usr/bin/env bash
# Run the whole suite against a throwaway Postgres — never the live stack (CLAUDE.md).
# Starts pgvector on a spare port, runs the DB-gated tests, tears the container down.
#
#   ./scripts/test-isolated.sh                 # whole suite
#   ./scripts/test-isolated.sh ./internal/core # one package
set -euo pipefail

NAME="${NAME:-brainiac-test-db}"
PORT="${PORT:-55432}"
PKGS=("${@:-./...}")

cleanup() { docker stop "$NAME" >/dev/null 2>&1 || true; }
trap cleanup EXIT

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --rm --name "$NAME" \
	-e POSTGRES_USER=postgres -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=brainiac_test \
	-p "$PORT:5432" pgvector/pgvector:pg16 >/dev/null

echo "waiting for postgres on :${PORT}"
for _ in $(seq 1 60); do
	# -h 127.0.0.1 forces a TCP check: during initdb the entrypoint runs a temporary
	# server on the unix socket only, and a socket pg_isready passes while the real
	# listener is still down, so tests then fail to connect.
	docker exec "$NAME" pg_isready -U postgres -h 127.0.0.1 >/dev/null 2>&1 && break
	sleep 1
done

# TZ=UTC mirrors CI. Some temporal tests compare Go's wall clock against timestamps
# Postgres writes, with margins of ~15 ms, so they fail on a host whose timezone
# differs from the container's, and can still flake on the clock skew between the
# host and the Docker VM. That is a test-portability bug, not a product one — don't
# let it masquerade as your change (#451).
# -p 1 serializes packages: the DB-backed tests share one database and TRUNCATE.
TZ=UTC DATABASE_URL="postgres://postgres:postgres@localhost:$PORT/brainiac_test?sslmode=disable" \
	go test -count=1 -p 1 "${PKGS[@]}"
