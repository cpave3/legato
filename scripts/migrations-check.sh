#!/usr/bin/env bash
# Keeps a database that ran one build's migrations openable by the next
# (LEG-718). It fails when, in internal/engine/store/migrations:
#   - a migration is neither one of the frozen numbered ones nor named by a
#     UTC timestamp (`task migration` names it);
#   - a numbered migration is not the file the manifest
#     testdata/numbered_migrations.sha256 pins;
#   - two migrations share the name after their number or timestamp;
#   - a migration a REF has is edited, renamed or removed: databases that ran
#     it will not run it again, and know it by its name.
#
#   migrations-check.sh REF...
#
# Each REF is read where this branch left it (the merge base), so a REF that
# moved on is not compared. Run by .github/workflows/ci.yml with the latest
# release tag and, on a pull request, its base branch; tested by
# cmd/legato/migrations_check_test.go.
set -euo pipefail
export LC_ALL=C

store=internal/engine/store
dir=$store/migrations
manifest=$store/testdata/numbered_migrations.sha256
timestamped='^[0-9]{4}(0[1-9]|1[0-2])(0[1-9]|[12][0-9]|3[01])T([01][0-9]|2[0-3])[0-5][0-9][0-5][0-9]_[a-z0-9_]+\.sql$'

if [ $# -eq 0 ]; then
  echo "usage: migrations-check.sh REF..." >&2
  exit 2
fi

status=0
fail() {
  echo "$1" >&2
  status=1
}

numbered=$(awk '{print $2}' "$manifest")
current=$(cd "$dir" && ls | grep '\.sql$')

while IFS= read -r name; do
  if [[ ! $name =~ $timestamped ]] && ! grep -qxF "$name" <<<"$numbered"; then
    fail "migration $name is not named by a UTC timestamp: numbers are frozen, make it with \`task migration NAME=…\`"
  fi
done <<<"$current"

if ! changed=$(cd "$dir" && sha256sum --check --quiet "../testdata/$(basename "$manifest")" 2>&1); then
  fail "numbered migrations are frozen and must match $manifest:"$'\n'"$changed"
fi

while IFS= read -r slug; do
  [ -n "$slug" ] || continue
  sharing=$(grep -E "^[^_]+_${slug//./\\.}\$" <<<"$current" | tr '\n' ' ')
  fail "migrations ${sharing}share the name $slug: give the new one another"
done < <(sed 's/^[^_]*_//' <<<"$current" | sort | uniq -d)

for ref in "$@"; do
  if ! base=$(git merge-base HEAD "$ref" 2>/dev/null); then
    echo "migrations-check.sh: $ref is not a commit this branch has history with" >&2
    exit 2
  fi
  while read -r _ _ blob path; do
    name=${path##*/}
    case $path in
      *.sql) ;;
      "$manifest") ;;
      *) continue ;;
    esac
    if [ ! -f "$path" ]; then
      fail "$name is removed or renamed, but $ref has it: databases that ran it know it by that name"
    elif [ "$(git hash-object "$path")" != "$blob" ]; then
      if [ "$path" = "$manifest" ]; then
        fail "$name is edited, but $ref has it: the numbered migrations are frozen"
      else
        fail "migration $name is edited, but $ref has it: databases that ran it will not run it again; add a new one"
      fi
    fi
  done < <(git ls-tree "$base" "$dir/" "$manifest")
done
exit $status
