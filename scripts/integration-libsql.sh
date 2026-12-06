#!/usr/bin/env bash
# Run from the repository root by `just integration-libsql`.
set -euo pipefail
image='ghcr.io/tursodatabase/libsql-server@sha256:6dd3eb276d9d3604e4a48ac4a999a2e267814732d57d7e94c04ba71482333a67'
name="pkgs-libsql-test-$$"
docker run -d --rm --name "$name" -p 127.0.0.1::8080 "$image" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
port=$(docker port "$name" 8080/tcp | head -1 | sed 's/.*://')
for _ in $(seq 1 60); do
    curl -sf -o /dev/null "http://127.0.0.1:${port}/health" && break
    sleep 1
done
curl -sf -o /dev/null "http://127.0.0.1:${port}/health"
export LIBSQL_TEST_URL="http://127.0.0.1:${port}"
cd tests/integration/libsql && go test -race -count=1 -tags integration ./...
