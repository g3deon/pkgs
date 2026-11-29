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
        (cd "$mod" && go vet ./...)
        (cd "$mod" && go test -race -count=1 ./...)
    done
