#!/usr/bin/env sh
# Pin BRAINIAC_VERSION in a .env file to the version just started.
#
#   scripts/pin-version.sh <version> [env-file]
#
# `brainiac update` exports the pin into its own shell, and that export dies
# with the process: the next plain `docker compose up -d` reads the old value
# back out of .env and silently rolls the stand back onto the previous image,
# while the checkout, now on the new tag, says everything is fine.
#
# Writes a temp file and moves it into place — atomic, and portable, which
# `sed -i` is not: BSD sed wants an argument after -i and GNU sed refuses one.
# A file with no BRAINIAC_VERSION line gets one appended, which is the
# fresh-install case. A missing file is left alone rather than created: the
# stand's .env is the operator's, and inventing one would hide its absence.
set -e

version="${1:?usage: pin-version.sh <version> [env-file]}"
env_file="${2:-.env}"
[ -f "$env_file" ] || exit 0

tmp="$(mktemp "$env_file.XXXXXX")"
trap 'rm -f "$tmp"' EXIT
if grep -q '^BRAINIAC_VERSION=' "$env_file"; then
	awk -v v="$version" '/^BRAINIAC_VERSION=/ { print "BRAINIAC_VERSION=" v; next } { print }' \
		"$env_file" > "$tmp"
else
	cat "$env_file" > "$tmp"
	printf '%s\n' "BRAINIAC_VERSION=$version" >> "$tmp"
fi
mv "$tmp" "$env_file"
trap - EXIT
