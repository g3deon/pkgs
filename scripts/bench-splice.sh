#!/usr/bin/env bash
# Run from the repository root by `just _bench-splice`, which exports README and TABLE.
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
# getline reads the table as it is, and ENVIRON gives its path as it is: awk -v would take backslashes
# in either (a Windows path) as escapes.
awk -v start="$start" -v end="$end" '
    $0 == start { print; table = ENVIRON["TABLE"]; while ((getline line < table) > 0) print line; skipping = 1; next }
    $0 == end   { skipping = 0 }
    !skipping   { print }
' "$README" > "$out"
cat "$out" > "$README"
