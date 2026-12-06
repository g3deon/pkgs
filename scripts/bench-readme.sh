#!/usr/bin/env bash
# Run from the repository root by `just bench-readme`, which explains it. The splice runs as bash
# scripts/bench-splice.sh, not through just again: a second just would drop the --shell of the first
# (a Git for Windows installed outside its default path).
set -euo pipefail
# Minutes of benchmarks are not worth running into a README that cannot take the table.
README=README.md TABLE= bash scripts/bench-splice.sh
# A run that skipped a module would rewrite the README without its table: every module runs.
if [ "$(go env CGO_ENABLED)" = 0 ]; then
    echo "bench-readme: needs cgo for SQLite (CGO_ENABLED=0); README.md is untouched" >&2
    exit 1
fi
containers=""
table=""
trap '[ -z "$containers" ] || docker rm -f $containers >/dev/null 2>&1; [ -z "$table" ] || rm -f "$table"' EXIT
if [ -z "${POSTGRES_TEST_URL:-}" ]; then
    # As integration-postgres: a throwaway server in Docker. Through Docker's network on macOS,
    # so PostgreSQL's times are not comparable with SQLite's and Turso's local files.
    name="pkgs-postgres-bench-$$"
    docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 postgres:18.7-alpine >/dev/null
    containers="$containers $name"
    for _ in $(seq 1 60); do
        docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
        sleep 1
    done
    docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
    port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
    export POSTGRES_TEST_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
fi
# kvstore's candidates and driver: a package whose servers are all missing prints no benchmark,
# and benchtable refuses it.
if [ -z "${REDIS_TEST_URL:-}" ]; then
    r="pkgs-redis-bench-$$"
    docker run -d --rm --name "$r" -p 127.0.0.1::6379 redis:8.12.0-alpine >/dev/null
    containers="$containers $r"
    for _ in $(seq 1 60); do docker exec "$r" redis-cli ping >/dev/null 2>&1 && break; sleep 0.5; done
    docker exec "$r" redis-cli ping >/dev/null
    export REDIS_TEST_URL="redis://127.0.0.1:$(docker port "$r" 6379/tcp | head -1 | sed 's/.*://')/0"
fi
if [ -z "${VALKEY_TEST_URL:-}" ]; then
    v="pkgs-valkey-bench-$$"
    docker run -d --rm --name "$v" -p 127.0.0.1::6379 valkey/valkey:9.2.1-alpine >/dev/null
    containers="$containers $v"
    for _ in $(seq 1 60); do docker exec "$v" valkey-cli ping >/dev/null 2>&1 && break; sleep 0.5; done
    docker exec "$v" valkey-cli ping >/dev/null
    export VALKEY_TEST_URL="redis://127.0.0.1:$(docker port "$v" 6379/tcp | head -1 | sed 's/.*://')/0"
fi
# messaging's RabbitMQ rows; as integration-rabbitmq. Through Docker's network on macOS, so
# their times are not comparable with the memory rows' either.
if [ -z "${RABBITMQ_TEST_URL:-}" ]; then
    q="pkgs-rabbitmq-bench-$$"
    docker run -d --rm --name "$q" -e RABBITMQ_DEFAULT_USER=test -e RABBITMQ_DEFAULT_PASS=test -p 127.0.0.1::5672 rabbitmq:4.3.4-alpine >/dev/null
    containers="$containers $q"
    for _ in $(seq 1 60); do docker logs "$q" 2>&1 | grep -q 'Server startup complete' && break; sleep 1; done
    docker exec "$q" rabbitmq-diagnostics -q check_port_connectivity >/dev/null
    export RABBITMQ_TEST_URL="amqp://test:test@127.0.0.1:$(docker port "$q" 5672/tcp | head -1 | sed 's/.*://')/"
fi
# objectstore's S3 candidates and driver; as integration-s3, a MinIO pinned by digest. Through
# Docker's network on macOS, so the S3 rows are comparable only with each other.
if [ -z "${OBJECTSTORE_S3_TEST_URL:-}" ]; then
    m="pkgs-minio-bench-$$"
    mpass=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
    # Git Bash would turn the container path "/data" into C:/Program Files/Git/data; MSYS_NO_PATHCONV stops that for this command alone.
    MSYS_NO_PATHCONV=1 docker run -d --rm --name "$m" -e MINIO_ROOT_USER=pkgsminio -e MINIO_ROOT_PASSWORD="$mpass" \
        -p 127.0.0.1::9000 'cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4' server /data >/dev/null
    containers="$containers $m"
    mport=$(docker port "$m" 9000/tcp | head -1 | sed 's/.*://')
    for _ in $(seq 1 60); do curl -sf -o /dev/null "http://127.0.0.1:${mport}/minio/health/ready" && break; sleep 1; done
    curl -sf -o /dev/null "http://127.0.0.1:${mport}/minio/health/ready"
    export OBJECTSTORE_S3_TEST_URL="http://pkgsminio:${mpass}@127.0.0.1:${mport}"
fi
# libsql's drivers; as integration-libsql, an sqld pinned by digest. Through Docker's network on macOS,
# so its times compare only with each other. A candidate that needs the golibsql tag is not run here.
if [ -z "${LIBSQL_TEST_URL:-}" ]; then
    l="pkgs-libsql-bench-$$"
    docker run -d --rm --name "$l" -p 127.0.0.1::8080 'ghcr.io/tursodatabase/libsql-server@sha256:6dd3eb276d9d3604e4a48ac4a999a2e267814732d57d7e94c04ba71482333a67' >/dev/null
    containers="$containers $l"
    lport=$(docker port "$l" 8080/tcp | head -1 | sed 's/.*://')
    for _ in $(seq 1 60); do curl -sf -o /dev/null "http://127.0.0.1:${lport}/health" && break; sleep 1; done
    curl -sf -o /dev/null "http://127.0.0.1:${lport}/health"
    export LIBSQL_TEST_URL="http://127.0.0.1:${lport}"
fi
mkdir -p docs/bench
raw=docs/bench/raw.txt
: > "$raw"
failed=""
for mod in tests/bench/*/; do
    mod=${mod%/}
    [ -f "$mod/go.mod" ] || continue
    echo "== $mod" >&2
    # Only the packages that define a Benchmark: a package with none (currency's baseline is
    # measured by TestMemory) prints only its ok line, and benchtable refuses that as a table
    # that was never measured. One whose benchmarks all skip (PostgreSQL without a server) is
    # still run, so benchtable's refusal of it stands.
    # stderr too: a build error is printed there. A module that fails does not stop the others.
    (
        cd "$mod"
        pkgs=$(go list -f '{{.ImportPath}}|{{.Dir}}' ./... | while IFS='|' read -r path dir; do
            grep -qs '^func Benchmark' "$dir"/*_test.go && echo "$path"
        done)
        [ -n "$pkgs" ] || { echo "$mod: no package defines a Benchmark"; exit 1; }
        go test -run '^$' -bench . -benchmem -count 5 $pkgs
    ) >> "$raw" 2>&1 || failed="$failed $mod"
done
if [ -n "$failed" ]; then
    echo "bench-readme: failed:$failed (see $raw); README.md is untouched" >&2
    exit 1
fi
# The EXIT trap above removes the containers it started and the table.
table=$(mktemp)
(cd tools && go run ./cmd/benchtable -go "$(go env GOVERSION)" -date "$(date +%F)") < "$raw" > "$table"
README=README.md TABLE="$table" bash scripts/bench-splice.sh
