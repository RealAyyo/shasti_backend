#!/bin/sh
# Apply all migrations to an isolated schema in a local PostgreSQL 16 test container.
set -eu
db=${1:-$(docker compose ps -q db)}
test -n "$db"
schema="shasti_check_$(openssl rand -hex 8)"
sql() {
  docker exec -i "$db" psql -X -q -v ON_ERROR_STOP=1 -U shasti -d shasti_test "$@"
}
test "$(sql -Atc 'select current_database()')" = shasti_test
sql -c "create schema $schema"
trap 'sql -c "set client_min_messages=warning; drop schema $schema cascade"' EXIT
{
  echo "BEGIN; SET LOCAL search_path=$schema;"
  echo "SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='30s';"
  cat internal/auth/schema.sql internal/db/games.sql internal/db/social.sql internal/db/blitz.sql internal/db/accounts.sql internal/db/formations.sql internal/db/turn_clocks.sql internal/db/analytics.sql
  echo 'COMMIT;'
  echo "SET search_path=$schema; ALTER TABLE games VALIDATE CONSTRAINT games_participants;"
} | sql
docker exec "$db" pg_dump -U shasti -d shasti_test -n "$schema" --schema-only --no-owner --no-acl |
  sed -E -e "/^--/d" -e '/^\\(un)?restrict/d' -e '/^[[:space:]]*$/d' -e "s/$schema/shasti_snapshot/g"
