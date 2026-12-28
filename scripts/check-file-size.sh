#!/usr/bin/env bash
# Fail when a source or doc file grows past the line cap (CLAUDE.md "File size: 250 lines").
# Long files force every reader — human or agent — to load context they don't need.
#
#   ./scripts/check-file-size.sh            # check the tree
#
# Files listed in .filesize-allow are exempt: the backlog of pre-existing offenders.
# The list is a ratchet — once a file is split, drop its line (the check enforces that).
set -euo pipefail

CAP="${CAP:-250}"
ALLOW_FILE="${ALLOW_FILE:-.filesize-allow}"

allowed() { grep -qxF "$1" "$ALLOW_FILE" 2>/dev/null; }

fail=0
checked=()
while IFS= read -r f; do
	f="${f#./}"
	n=$(wc -l <"$f" | tr -d ' ')
	checked+=("$f")
	if [ "$n" -gt "$CAP" ] && ! allowed "$f"; then
		echo "::error file=$f::$n lines > $CAP — split it by feature, or add it to $ALLOW_FILE with a reason"
		fail=1
	fi
done < <(git ls-files '*.go' '*.md' '*.html' '*.sh' 'brainiac' | grep -v '^vendor/')

# Ratchet: an allow-listed file that now fits must leave the list.
if [ -f "$ALLOW_FILE" ]; then
	while IFS= read -r line; do
		case "$line" in '' | '#'*) continue ;; esac
		if [ ! -f "$line" ]; then
			echo "::error::$ALLOW_FILE lists $line, which no longer exists — drop the line"
			fail=1
		elif [ "$(wc -l <"$line" | tr -d ' ')" -le "$CAP" ]; then
			echo "::error::$line is now under $CAP lines — drop it from $ALLOW_FILE"
			fail=1
		fi
	done <"$ALLOW_FILE"
fi

[ "$fail" = 0 ] && echo "file size: OK (${#checked[@]} files, cap $CAP)"
exit "$fail"
