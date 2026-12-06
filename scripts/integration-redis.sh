#!/usr/bin/env bash
# Run from the repository root by `just integration-redis [redis] [valkey]`.
set -euo pipefail
redis=$1
valkey=$2
r="pkgs-redis-test-$$"
v="pkgs-valkey-test-$$"
trap 'docker rm -f "$r" "$v" >/dev/null 2>&1 || true' EXIT
docker run -d --rm --name "$r" -p 127.0.0.1::6379 "redis:$redis" >/dev/null
docker run -d --rm --name "$v" -p 127.0.0.1::6379 "valkey/valkey:$valkey" >/dev/null
for _ in $(seq 1 60); do
    docker exec "$r" redis-cli ping >/dev/null 2>&1 && docker exec "$v" valkey-cli ping >/dev/null 2>&1 && break
    sleep 0.5
done
docker exec "$r" redis-cli ping >/dev/null
docker exec "$v" valkey-cli ping >/dev/null
export REDIS_TEST_URL="redis://127.0.0.1:$(docker port "$r" 6379/tcp | head -1 | sed 's/.*://')/0"
export VALKEY_TEST_URL="redis://127.0.0.1:$(docker port "$v" 6379/tcp | head -1 | sed 's/.*://')/0"
cd tests/integration/redis && go test -race -count=5 -tags integration ./...
