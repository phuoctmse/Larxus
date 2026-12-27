#!/bin/sh
set -eu
[ $# -ge 2 ] || { echo "usage: $0 OLD_IMAGE NEW_IMAGE" >&2; exit 2; }
cd "$(dirname "$0")/.."
exec go run . \
  -e POSTGRES_PASSWORD=larxus-only \
  -ready 'pg_isready -h 127.0.0.1 -U postgres' \
  -write "psql -U postgres -c 'create table larxus(x int); insert into larxus values (42)'" \
  -read "psql -U postgres -Atc 'select x from larxus'" \
  -health 'pg_isready -U postgres' \
  "$@"
