# List the recipes.
default:
    @just --list

# Install the agents' skills at the versions skills-lock.json pins.
skills:
    npx --yes skills experimental_install -a claude-code --frozen-lockfile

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
        # They are or import the cgo SQLite engine, which does not build without a C compiler.
        # (No `;;&` here: macOS's /bin/bash is 3.2.)
        case "$mod" in
            ./database/sqlite|./tests/integration/sqlite|./tests/bench/sqlite)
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

# Run every integration module under tests/integration (SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL).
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
