#!/usr/bin/env bash
# Restore a pg_dump produced by scripts/backup.sh. DESTRUCTIVE — replaces the
# contents of the target database. Run from the repo root.
#
#   ./scripts/restore.sh backups/brainiac-<stamp>.sql.gz
#   ./scripts/restore.sh --project brainiac-drill backups/brainiac-<stamp>.sql.gz
#
# --project is what makes a restore drill possible. Without it docker compose
# uses the default project, which on a stand is the live one — and the MCP
# server runs inside that stack, so restoring a real dump "just to check it"
# would overwrite the memory it was meant to protect.
set -euo pipefail

FORCE=0
PROJECT=""
while [ $# -gt 0 ]; do
	case "$1" in
		--force) FORCE=1; shift ;;
		--project|-p) PROJECT="${2:?--project needs a compose project name}"; shift 2 ;;
		--project=*) PROJECT="${1#--project=}"; shift ;;
		--) shift; break ;;
		-*) echo "restore: unknown option $1" >&2; exit 2 ;;
		*) break ;;
	esac
done
SRC="${1:?usage: restore.sh [--force] [--project NAME] <dump.sql.gz>}"
[ -f "$SRC" ] || { echo "restore: no such dump: $SRC" >&2; exit 1; }

# Read .env BEFORE the defaults, so a stand that renamed its user or database
# is honoured. The other way round, the defaults won and a custom user was
# silently ignored.
if [ -f .env ]; then
	set -a
	. ./.env
	set +a
fi
PG_USER="${POSTGRES_USER:-brainiac}"
PG_DB="${POSTGRES_DB:-brainiac}"

compose() {
	if [ -n "$PROJECT" ]; then
		docker compose -p "$PROJECT" "$@"
	else
		docker compose "$@"
	fi
}

where="the default compose project"
[ -n "$PROJECT" ] && where="compose project '$PROJECT'"
if [ "$FORCE" != "1" ]; then
	echo "restore: this will OVERWRITE database '$PG_DB' in $where, from $SRC"
	read -r -p "type 'yes' to continue: " confirm
	[ "$confirm" = "yes" ] || { echo "aborted"; exit 1; }
fi

gunzip -c "$SRC" | compose exec -T db psql -U "$PG_USER" -d "$PG_DB"
echo "restore: done ($where)"
