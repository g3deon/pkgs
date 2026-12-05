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
