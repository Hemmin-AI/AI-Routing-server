#!/bin/sh
# Guardrails for released migration files:
#  - already released *.sql files must not be modified, deleted, or renamed
#  - new migrations must not contain destructive statements unless the file
#    contains the marker "-- destructive-approved: <reason>"
set -eu

BASE_REF="${1:-}"
if [ -z "$BASE_REF" ]; then
  echo "usage: check-migrations.sh <base-ref>" >&2
  exit 2
fi

TMP=$(mktemp)
trap 'rm -f "$TMP"' EXIT
git diff --name-status "${BASE_REF}...HEAD" -- internal/migrations > "$TMP" || true
cat "$TMP"

while IFS="$(printf '\t')" read -r status path extra; do
  [ -n "${status:-}" ] || continue
  case "$path" in
    internal/migrations/*.sql) ;;
    *) continue ;;
  esac
  case "$status" in
    A)
      if grep -qiE '(^|;)[[:space:]]*(DROP[[:space:]]+(TABLE|COLUMN)|TRUNCATE|ALTER[[:space:]]+TABLE[^;]*ALTER[[:space:]]+COLUMN[^;]*TYPE)' "$path" 2>/dev/null; then
        if ! grep -qi 'destructive-approved:' "$path"; then
          echo "error: destructive statement in new migration ${path}; add '-- destructive-approved: <reason>' after review" >&2
          exit 1
        fi
      fi
      ;;
    M|D|R*)
      if git cat-file -e "${BASE_REF}:${path}" 2>/dev/null; then
        echo "error: released migration file ${path} was modified/deleted (${status}); add a new migration instead" >&2
        exit 1
      fi
      ;;
  esac
done < "$TMP"
echo "migration guardrails OK"
