# List the recipes.
default:
    @just --list

# Install the agents' skills: those skills-lock.json pins, and G3deon's private ones (g3, from g3deon/tools).
skills:
    g3 skills add base go

# Format, vet and test every Go module present, with the race detector.
check:
    #!/usr/bin/env bash
    set -euo pipefail
    # Untracked files count too, so a new file is formatted before it is added.
    files=$(git ls-files --cached --others --exclude-standard '*.go')
    if [ -n "$files" ]; then
        test -z "$(gofmt -l $files)" || { gofmt -l $files; echo "gofmt: files above need formatting"; exit 1; }
    fi
    for mod in $(find . -name go.mod -not -path './.claude/*' -not -path './.agents/*' -exec dirname {} \; | sort); do
        echo "== $mod"
        # go.mod and go.sum must be what `go mod tidy` writes (needs no cgo, so it runs before the skip).
        (cd "$mod" && go mod tidy -diff) || { echo "go mod tidy: $mod is not tidy"; exit 1; }
        # ncruces/go-sqlite3, a candidate of the SQLite benchmark, imports encoding/json/v2, which
        # GOEXPERIMENT=nojsonv2 (json v1, CI's second check) leaves out of the standard library.
        if [ "$mod" = ./tests/bench/sqlite ]; then
            case ",$(go env GOEXPERIMENT)," in
                *,nojsonv2,*) echo "   skipped: imports encoding/json/v2 (GOEXPERIMENT=nojsonv2)"; continue ;;
            esac
        fi
        # They are or import the cgo SQLite engine, which does not build without a C compiler.
        # (No `;;&` here: macOS's /bin/bash is 3.2.)
        case "$mod" in
            ./database/sqlite|./tests/integration/sqlite|./tests/bench/sqlite|./tests/bench/database)
                if [ "$(go env CGO_ENABLED)" = 0 ]; then
                    echo "   skipped: needs cgo (CGO_ENABLED=0)"
                    continue
                fi ;;
        esac
        case "$mod" in
            ./tests/integration/*)
                # Integration tests carry a build tag and run on their own, not in check.
                (cd "$mod" && go vet -tags integration ./...)
                continue ;;
            ./tests/bench/*)
                # Benchmarks take minutes and some need cgo: they run with `just bench`.
                (cd "$mod" && go vet ./...)
                continue ;;
        esac
        (cd "$mod" && go vet ./...)
        (cd "$mod" && go test -race -count=1 ./...)
    done

# Draw docs/progress.svg from one run of the unit suite and of the integration modules that need no
# server (PostgreSQL's needs one, so it is left out). Failing tests are drawn red; the picture is
# written anyway and the recipe then fails, so the red cells are seen. A package that ran no test
# makes the recipe fail without touching the old picture. Needs cgo, for SQLite.
progress:
    #!/usr/bin/env bash
    set -euo pipefail
    out=$(mktemp)
    trap 'rm -f "$out"' EXIT
    status=0
    {
        for mod in tests/units/*/; do
            (cd "$mod" && go test -race -count=1 -json ./... || true)
        done
        for mod in httpserver sqlite turso; do
            (cd "tests/integration/$mod" && go test -race -count=1 -json -tags integration ./... || true)
        done
    } | (cd tools && go run ./cmd/progress) > "$out" || status=$?
    # An empty file is a suite that did not run: keep the old picture.
    if [ -s "$out" ]; then
        cat "$out" > docs/progress.svg
    fi
    exit "$status"

# Run a benchmark module under tests/bench: its gates (they report, never fail), then its benchmarks.
bench pkg:
    cd tests/bench/{{pkg}} && go test -count=1 -v -run 'TestGates' ./... && go test -run '^$' -bench . -benchmem -count 5 ./...

# The raw output is kept in docs/bench/raw.txt. The README changes only if every module ran and the
# tool accepted the output. The cgo modules (those whose go.mod names sqlite) are skipped without a C
# compiler, as in check, and PostgreSQL's without POSTGRES_TEST_URL, where all its benchmarks skip
# and print nothing. Redis and Valkey likewise without REDIS_TEST_URL / VALKEY_TEST_URL, and RabbitMQ
# without RABBITMQ_TEST_URL (messaging's memory rows alone would reach the README), and MinIO without
# OBJECTSTORE_S3_TEST_URL (objectstore's S3 benchmarks would print only a SKIP line). Leave the
# machine idle meanwhile.
# Redraw the benchmark tables in README.md, between its bench markers (five runs of every module under tests/bench, minutes).
bench-readme:
    #!/usr/bin/env bash
    set -euo pipefail
    # Minutes of benchmarks are not worth running into a README that cannot take the table.
    {{just_executable()}} _bench-splice README.md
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
        docker run -d --rm --name "$m" -e MINIO_ROOT_USER=pkgsminio -e MINIO_ROOT_PASSWORD="$mpass" \
            -p 127.0.0.1::9000 'cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4' server /data >/dev/null
        containers="$containers $m"
        mport=$(docker port "$m" 9000/tcp | head -1 | sed 's/.*://')
        for _ in $(seq 1 60); do curl -sf -o /dev/null "http://127.0.0.1:${mport}/minio/health/ready" && break; sleep 1; done
        curl -sf -o /dev/null "http://127.0.0.1:${mport}/minio/health/ready"
        export OBJECTSTORE_S3_TEST_URL="http://pkgsminio:${mpass}@127.0.0.1:${mport}"
    fi
    # database/libsql's driver benchmarks run on sqld only; as integration-libsql, the image pinned by digest.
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
            pkgs=$(go list -f '{{{{.ImportPath}}|{{{{.Dir}}' ./... | while IFS='|' read -r path dir; do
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
    {{just_executable()}} _bench-splice README.md "$table"

# Put the file TABLE between the bench markers of README, keeping the markers; with no TABLE, only
# check that README has exactly one start marker before exactly one end marker. Changes nothing
# unless the check passes. (bench-readme's; `just _bench-splice README.md` runs the check alone.)
_bench-splice $README $TABLE="":
    #!/usr/bin/env bash
    set -euo pipefail
    start='<!-- bench:start -->'
    end='<!-- bench:end -->'
    # Exact lines only, and in order: an end marker before the start would swallow the rest.
    awk -v start="$start" -v end="$end" '
        $0 == start { starts++; if (!s) s = NR }
        $0 == end   { ends++;   if (!e) e = NR }
        END { exit !(starts == 1 && ends == 1 && s < e) }
    ' "$README" || { echo "$README: want one $start line, then one $end line" >&2; exit 1; }
    [ -n "$TABLE" ] || exit 0
    [ -s "$TABLE" ] || { echo "$TABLE: empty, nothing to put in $README" >&2; exit 1; }
    out=$(mktemp)
    trap 'rm -f "$out"' EXIT
    # getline reads the table as it is: awk -v would take its backslashes as escapes.
    awk -v start="$start" -v end="$end" -v table="$TABLE" '
        $0 == start { print; while ((getline line < table) > 0) print line; skipping = 1; next }
        $0 == end   { skipping = 0 }
        !skipping   { print }
    ' "$README" > "$out"
    cat "$out" > "$README"

# Run every integration module under tests/integration (SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL; libSQL only with LIBSQL_TEST_URL; Redis/Valkey only with REDIS_TEST_URL or VALKEY_TEST_URL; RabbitMQ only with RABBITMQ_TEST_URL; S3 only with OBJECTSTORE_S3_TEST_URL).
integration:
    #!/usr/bin/env bash
    set -euo pipefail
    for mod in $(find tests/integration -name go.mod -exec dirname {} \; | sort); do
        echo "== $mod"
        case "$mod" in
            tests/integration/postgres)
                if [ -z "${POSTGRES_TEST_URL:-}" ]; then
                    echo "   skipped: needs PostgreSQL (just integration-postgres starts one)"
                    continue
                fi ;;
            tests/integration/libsql)
                if [ -z "${LIBSQL_TEST_URL:-}" ]; then
                    echo "   skipped: needs sqld (just integration-libsql starts one)"
                    continue
                fi ;;
            tests/integration/redis)
                if [ -z "${REDIS_TEST_URL:-}" ] && [ -z "${VALKEY_TEST_URL:-}" ]; then
                    echo "   skipped: needs Redis or Valkey (just integration-redis starts both)"
                    continue
                fi ;;
            tests/integration/rabbitmq)
                if [ -z "${RABBITMQ_TEST_URL:-}" ]; then
                    echo "   skipped: needs RabbitMQ (just integration-rabbitmq starts one)"
                    continue
                fi ;;
            tests/integration/s3)
                if [ -z "${OBJECTSTORE_S3_TEST_URL:-}" ]; then
                    echo "   skipped: needs MinIO (just integration-s3 starts one)"
                    continue
                fi ;;
        esac
        (cd "$mod" && go test -race -count=1 -tags integration ./...)
    done

# Run the PostgreSQL integration tests against a throwaway server in Docker (version: an image tag).
integration-postgres version="18.7-alpine":
    #!/usr/bin/env bash
    set -euo pipefail
    name="pkgs-postgres-test-$$"
    docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 "postgres:{{version}}" >/dev/null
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

# Run the RabbitMQ integration tests against a throwaway broker in Docker (version: an image tag; flags: extra go test flags, e.g. -count=5).
[positional-arguments]
integration-rabbitmq version="4.3.4-alpine" *flags:
    #!/usr/bin/env bash
    set -euo pipefail
    # $1 is the version and the rest are go test's flags, passed on as they came ("-run 'A|B'" needs it).
    shift
    name="pkgs-rabbitmq-test-$$"
    docker run -d --rm --name "$name" -e RABBITMQ_DEFAULT_USER=test -e RABBITMQ_DEFAULT_PASS=test -p 127.0.0.1::5672 "rabbitmq:{{version}}" >/dev/null
    trap 'docker rm -f "$name" >/dev/null' EXIT
    # Wait on the log, not the CLI: a CLI run before the server's first start completes made the
    # container exit (seen 2026-12-01 on 4.3.4).
    for _ in $(seq 1 60); do
        docker logs "$name" 2>&1 | grep -q 'Server startup complete' && break
        sleep 1
    done
    docker exec "$name" rabbitmq-diagnostics -q check_port_connectivity >/dev/null
    port=$(docker port "$name" 5672/tcp | head -1 | sed 's/.*://')
    export RABBITMQ_TEST_URL="amqp://test:test@127.0.0.1:${port}/"
    cd tests/integration/rabbitmq && go test -race -count=1 -tags integration "$@" ./...

# Run the S3 integration tests against a throwaway MinIO in Docker (an image pinned by digest: the official ones are no longer published).
integration-s3:
    #!/usr/bin/env bash
    set -euo pipefail
    image='cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4'
    name="pkgs-minio-test-$$"
    user=pkgsminio
    pass=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
    docker run -d --rm --name "$name" -e MINIO_ROOT_USER="$user" -e MINIO_ROOT_PASSWORD="$pass" \
        -p 127.0.0.1::9000 "$image" server /data >/dev/null
    trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT
    port=$(docker port "$name" 9000/tcp | head -1 | sed 's/.*://')
    for _ in $(seq 1 60); do
        curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready" && break
        sleep 1
    done
    curl -sf -o /dev/null "http://127.0.0.1:${port}/minio/health/ready"
    export OBJECTSTORE_S3_TEST_URL="http://${user}:${pass}@127.0.0.1:${port}"
    cd tests/integration/s3 && go test -race -count=1 -tags integration ./...

# Run the libSQL integration tests against a throwaway sqld in Docker (an image pinned by digest: sqld 0.24.33, the one the engine is tested against).
integration-libsql:
    #!/usr/bin/env bash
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

# Run kvstore's driver tests against a throwaway Redis and a throwaway Valkey in Docker.
integration-redis redis="8.12.0-alpine" valkey="9.2.1-alpine":
    #!/usr/bin/env bash
    set -euo pipefail
    r="pkgs-redis-test-$$"
    v="pkgs-valkey-test-$$"
    trap 'docker rm -f "$r" "$v" >/dev/null 2>&1 || true' EXIT
    docker run -d --rm --name "$r" -p 127.0.0.1::6379 "redis:{{redis}}" >/dev/null
    docker run -d --rm --name "$v" -p 127.0.0.1::6379 "valkey/valkey:{{valkey}}" >/dev/null
    for _ in $(seq 1 60); do
        docker exec "$r" redis-cli ping >/dev/null 2>&1 && docker exec "$v" valkey-cli ping >/dev/null 2>&1 && break
        sleep 0.5
    done
    docker exec "$r" redis-cli ping >/dev/null
    docker exec "$v" valkey-cli ping >/dev/null
    export REDIS_TEST_URL="redis://127.0.0.1:$(docker port "$r" 6379/tcp | head -1 | sed 's/.*://')/0"
    export VALKEY_TEST_URL="redis://127.0.0.1:$(docker port "$v" 6379/tcp | head -1 | sed 's/.*://')/0"
    cd tests/integration/redis && go test -race -count=5 -tags integration ./...
