#!/usr/bin/env bash
# Makes an empty migration named by the UTC time, so nobody picks a number
# and branches never clash (LEG-718), and prints its path.
#
#   new-migration.sh NAME     e.g. review_loop_draft; `task migration NAME=…`
set -euo pipefail

name=${1:-}
if [[ ! $name =~ ^[a-z0-9]+(_[a-z0-9]+)*$ ]]; then
  echo "usage: new-migration.sh NAME (lower case words joined by _, such as review_loop_draft)" >&2
  exit 2
fi
cd "$(dirname "$0")/.."
dir=internal/engine/store/migrations
for path in "$dir"/*.sql; do
  base=${path##*/}
  if [ "${base#*_}" = "$name.sql" ]; then
    echo "$path has the name $name already: choose another" >&2
    exit 1
  fi
done
path=$dir/$(date -u +%Y%m%dT%H%M%S)_$name.sql
cat >"$path" <<'SQL'
-- What this changes and why. If it needs a table or column another migration
-- makes, say which: one merged late can run after a later-named one. Make
-- tables and indexes IF NOT EXISTS: tests replay the newest migrations.
SQL
echo "$path"
