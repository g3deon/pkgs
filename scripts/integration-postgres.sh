#!/usr/bin/env bash
# Run from the repository root by `just integration-postgres [version]`.
set -euo pipefail
version=$1
name="pkgs-postgres-test-$$"
docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 "postgres:$version" >/dev/null
trap 'docker rm -f "$name" >/dev/null' EXIT
# Over TCP: the image's first start runs a temporary server on the socket only, then restarts.
for _ in $(seq 1 60); do
    docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
    sleep 1
done
docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
export POSTGRES_TEST_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
cd tests/integration/postgres && go test -race -count=1 -tags integration ./...
