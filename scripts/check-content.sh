#!/usr/bin/env bash
# Content lint: keeps machine- and account-specific values out of the tree.
#
# Credentials, absolute home paths, private network addresses, intranet
# hostnames and issue-tracker keys are all things that either do not belong in
# a portable repository or go stale the moment someone else clones it. Use a
# synthetic value instead. Anything beyond these universal shapes is deployment
# -specific and belongs in the local word list, not here.
#
#   check-content.sh --generic [path...]   built-in rules only (CI; default: whole tree)
#   check-content.sh --staged              built-in rules + local word list, staged content
#   check-content.sh --stdin               built-in rules + local word list, stdin
#   check-content.sh path...               built-in rules + local word list, these files
#
# The word list is per-deployment, so it lives outside the tree:
# LOCAL_TERMS_FILE, else ~/.config/brainiac/local-terms.txt — one
# case-insensitive extended regex per line, '#' comments and blanks ignored.
# Outside --generic a missing list is an error, never a silent pass.
#
# A line may opt out with a trailing `lint-ok: <why>` marker, and a whole file
# with `lint-ok-file: <why>` in its first 10 lines — for deliberate examples
# (a redactor's own fixtures, say), never to silence a real value.
set -uo pipefail

TERMS_FILE="${LOCAL_TERMS_FILE:-$HOME/.config/brainiac/local-terms.txt}"
DOMAINS_FILE=".github/allowed-email-domains"
OPT_OUT='lint-ok:'
OPT_OUT_FILE='lint-ok-file:'
MODE=tree
GENERIC_ONLY=0
case "${1:-}" in
  --generic) GENERIC_ONLY=1; shift ;;
  --staged)  MODE=staged; shift ;;
  --stdin)   MODE=stdin; shift ;;
esac
[ "$MODE" = tree ] && [ $# -gt 0 ] && MODE=files

# Built-in rules: name|POSIX extended regex.
RULES=(
'credential|i|(AKIA|ASIA)[0-9A-Z]{16}'
'credential|i|(ghp_|gho_|ghu_|ghs_|ghr_|github_pat_)[A-Za-z0-9_]{20,}'
'credential|i|-----BEGIN [A-Z ]*PRIVATE KEY-----'
'credential|i|eyJ[A-Za-z0-9_-]{15,}\.eyJ[A-Za-z0-9_-]{15,}\.'
'home path||/(Users|home)/[a-z][a-z0-9._-]{1,30}/'
'intranet host|i|[a-z0-9-]+\.(internal|corp|intranet|lan|localdomain)([^a-z0-9.-]|$)'
'private address|i|(^|[^0-9.])(10\.[0-9]{1,3}|192\.168|172\.(1[6-9]|2[0-9]|3[01]))\.[0-9]{1,3}\.[0-9]{1,3}'
)
# Issue-tracker keys (ABC-1234); these prefixes are public standards, not trackers. lint-ok: the shape is the rule.
TRACKER_RE='(^|[^A-Za-z0-9_-])[A-Z]{2,6}-[0-9]{3,6}([^0-9]|$)'
TRACKER_OK='^(RFC|ISO|IEC|UTF|SHA|AES|RSA|ADR|HTTP|HTTPS|TLS|SSL|CVE|ANSI|IEEE|PEP|JSON|XML|SQL|API|URL|URI|JWT|UUID|AWS|GCP|GB|KB|MB|TB)$'
# Documentation placeholders are not real locations.
PLACEHOLDER='(example\.(com|org|net)|your-site|your-instance|my-site|//site\.|acme|placeholder|<[a-z-]+>|\{\{)'

hits=0
emit() { printf '%s:%s: %s: %s\n' "$1" "$2" "$3" "$(printf '%.160s' "$4")" >&2; hits=$((hits + 1)); }

ALLOWED_DOMAINS=''
[ -f "$DOMAINS_FILE" ] && ALLOWED_DOMAINS="$(grep -vE '^[[:space:]]*(#|$)' "$DOMAINS_FILE" | tr -d ' \t' | paste -sd'|' -)"

scan_text() { # $1 = display name; text on stdin
  local name="$1" body n line addr key entry rule pat
  body="$(cat)"
  printf '%s\n' "$body" | head -10 | grep -qF -- "$OPT_OUT_FILE" && return 0
  body="$(printf '%s\n' "$body" | grep -vF -- "$OPT_OUT" || true)"
  [ -n "$body" ] || return 0
  local flag
  for entry in "${RULES[@]}"; do
    rule="${entry%%|*}"; flag="${entry#*|}"; pat="${flag#*|}"; flag="${flag%%|*}"
    while IFS=: read -r n line; do
      [ -n "$n" ] || continue
      printf '%s' "$line" | grep -qEi -- "$PLACEHOLDER" && continue
      emit "$name" "$n" "$rule" "$line"
    done < <(printf '%s\n' "$body" | grep -nE ${flag:+-i} -- "$pat" || true)
  done
  while IFS=: read -r n line; do
    [ -n "$n" ] || continue
    for key in $(printf '%s' "$line" | grep -oE '[A-Z]{2,6}-[0-9]{3,6}'); do
      printf '%s' "${key%%-*}" | grep -qE -- "$TRACKER_OK" || emit "$name" "$n" "tracker id" "$key"
    done
  done < <(printf '%s\n' "$body" | grep -nE -- "$TRACKER_RE" || true)
  while IFS=: read -r n line; do
    [ -n "$n" ] || continue
    printf '%s' "$line" | grep -qEi -- "$PLACEHOLDER" && continue
    for addr in $(printf '%s' "$line" | grep -oEi '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}'); do
      if [ -z "$ALLOWED_DOMAINS" ] || ! printf '%s' "${addr#*@}" | grep -qEi "^($ALLOWED_DOMAINS)$"; then
        emit "$name" "$n" "email domain" "$addr"
      fi
    done
  done < <(printf '%s\n' "$body" | grep -nEi '[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}' || true)
  if [ -n "$TERMS" ]; then
    while IFS=: read -r n line; do
      [ -n "$n" ] || continue
      printf '%s' "$line" | grep -qEi -- "$PLACEHOLDER" && continue
      emit "$name" "$n" "word list" "$line"
    done < <(printf '%s\n' "$body" | grep -nEi -- "$TERMS" || true)
  fi
}

TERMS=''
if [ "$GENERIC_ONLY" -eq 0 ]; then
  if [ ! -r "$TERMS_FILE" ]; then
    echo "check-content: no word list at $TERMS_FILE" >&2
    echo "  Create it (one case-insensitive regex per line), or set LOCAL_TERMS_FILE." >&2
    echo "  Run with --generic to use the built-in rules alone." >&2
    exit 2
  fi
  TERMS="$(grep -vE '^[[:space:]]*(#|$)' "$TERMS_FILE" | paste -sd'|' -)"
fi

case "$MODE" in
  stdin) scan_text '<stdin>' ;;
  staged)
    while IFS= read -r f; do
      git show ":$f" 2>/dev/null | grep -qI . || continue
      git show ":$f" | scan_text "$f"
    done < <(git diff --cached --name-only --diff-filter=ACMR) ;;
  tree)
    while IFS= read -r f; do
      grep -qI . "$f" 2>/dev/null && scan_text "$f" < "$f"
    done < <(git ls-files) ;;
  files)
    for f in "$@"; do scan_text "$f" < "$f"; done ;;
esac

if [ "$hits" -gt 0 ]; then
  echo "check-content: $hits finding(s). Use a synthetic value, or mark a deliberate example with '$OPT_OUT <why>'." >&2
  exit 1
fi
exit 0
