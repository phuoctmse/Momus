#!/bin/sh
# Compare two PostgreSQL images with every check switched on.
# Usage: scripts/postgres.sh OLD_IMAGE NEW_IMAGE
set -eu
[ $# -ge 2 ] || { echo "usage: $0 OLD_IMAGE NEW_IMAGE" >&2; exit 2; }
cd "$(dirname "$0")/.."
exec go run . \
  -e POSTGRES_PASSWORD=momus-only \
  -ready 'pg_isready -h 127.0.0.1 -U postgres' \
  -write "psql -U postgres -c 'create table momus(x int); insert into momus values (42)'" \
  -read "psql -U postgres -Atc 'select x from momus'" \
  -health 'pg_isready -U postgres' \
  "$@"
