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

# Run a benchmark module under tests/bench: its gates (they report, never fail), then its benchmarks.
bench pkg:
    cd tests/bench/{{pkg}} && go test -count=1 -v -run 'TestGates' ./... && go test -run '^$' -bench . -benchmem -count 5 ./...

# Run every integration module under tests/integration (real engines on temporary files, no Docker).
integration:
    #!/usr/bin/env bash
    set -euo pipefail
    for mod in $(find tests/integration -name go.mod -exec dirname {} \; | sort); do
        echo "== $mod"
        (cd "$mod" && go test -race -count=1 -tags integration ./...)
    done
