#!/bin/sh
# Use only the development Compose database and loopback ports.
set -eu
case "$1" in
  integration) db=shasti_test ;;
  load) db=shasti_load ;;
  *) exit 2 ;;
esac
docker compose up -d db
for i in $(seq 1 30); do
  if docker compose exec -T db pg_isready -q -U shasti -d shasti; then break; fi
  sleep 1
done
if [ "$(docker compose exec -T db psql -XAt -U shasti -c "select 1 from pg_database where datname='$db'")" != 1 ]; then
  docker compose exec -T db createdb -U shasti "$db"
fi
password=$(sed -n 's/^POSTGRES_PASSWORD=//p' .env)
url="postgres://shasti:${POSTGRES_PASSWORD:-$password}@127.0.0.1:${POSTGRES_PORT:-15432}/$db?sslmode=disable"
if [ "$1" = integration ]; then
  TEST_DATABASE_URL="$url" go test -race -count=1 ./...
  exit
fi
docker compose up -d centrifugo mailpit
docker compose build api
port=${LOAD_PORT:-18081}
container=$(SHASTI_DATABASE=shasti_load docker compose run -d --rm --no-deps -p "127.0.0.1:$port:8080" api)
trap 'docker stop "$container" >/dev/null' EXIT
for i in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:$port/health" >/dev/null 2>&1; then break; fi
  sleep 1
done
DATABASE_URL="$url" go run ./cmd/load -api-port "$port" -ws-port "${CENTRIFUGO_PORT:-18000}" \
  -workers "${WORKERS:-64}" -games "${GAMES:-1000}" -turns "${TURNS:-1}"
