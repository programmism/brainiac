#!/usr/bin/env bash
# Daily backup: one consistent pg_dump covers graph + vectors + provenance
# (single DB, no cross-store sync — SYSTEM.md §16). Run from the repo root.
#
#   ./scripts/backup.sh [dest_dir]
#
# Schedule with cron, e.g. daily at 02:00:
#   0 2 * * * cd /path/to/brainiac && ./scripts/backup.sh >> backups/backup.log 2>&1
set -euo pipefail

DEST="${1:-backups}"
RETENTION="${BACKUP_RETENTION:-14}"
# The same floor the sidecar and its healthcheck use: below it a file is not a
# dump, whatever its name says.
MIN_BYTES="${BACKUP_MIN_BYTES:-200}"
PG_USER="${POSTGRES_USER:-brainiac}"
PG_DB="${POSTGRES_DB:-brainiac}"

# Load .env if present (for POSTGRES_* defaults).
[ -f .env ] && set -a && . ./.env && set +a

mkdir -p "$DEST"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
OUT="$DEST/brainiac-$STAMP.sql.gz"

echo "backup: dumping $PG_DB → $OUT"
# Write to a temp file and rename only on success. `pg_dump | gzip` hid a failed
# dump behind gzip's exit status and left a truncated file that looked like a
# backup; -Z makes pg_dump compress its own output, so its status is the status.
TMP="$DEST/.brainiac-$STAMP.part"
trap 'rm -f "$TMP"' EXIT
docker compose exec -T db pg_dump -U "$PG_USER" -d "$PG_DB" --clean --if-exists -Z 6 > "$TMP"
gzip -t "$TMP"
mv "$TMP" "$OUT"
trap - EXIT
echo "backup: wrote $(du -h "$OUT" | cut -f1)"

# Retention: keep the newest $RETENTION dumps — dumps, not files. Counting
# files let a truncated one from a failed run hold a slot and crowd out a real
# backup, so the floor decides what counts (#517). A file below it is also left
# out of the pruning: retention manages backups, and removing something that
# never was one is a separate, deliberate decision.
#
# Ordered by the timestamp in the name rather than by mtime, which a copy or a
# restore drill can rewrite.
usable=$(find "$DEST" -maxdepth 1 -name 'brainiac-*.sql.gz' -size +"${MIN_BYTES}"c 2>/dev/null | sort -r || true)
count=$(printf '%s' "$usable" | grep -c . || true)
if [ "$count" -gt "$RETENTION" ]; then
	printf '%s\n' "$usable" | tail -n +"$((RETENTION + 1))" | while read -r old; do
		[ -n "$old" ] || continue
		echo "backup: pruning $old"
		rm -f "$old"
	done
fi
