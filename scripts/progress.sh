#!/usr/bin/env bash
# Run from the repository root by `just progress`, which explains it.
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
