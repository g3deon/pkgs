#!/usr/bin/env bash
# Run from the repository root by `just check`.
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
