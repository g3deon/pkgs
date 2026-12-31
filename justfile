# One shell on every OS: bash. On Windows that is Git for Windows' (its default path), because a bare
# `bash` there is WSL's, and just finds neither `sh` nor the `cygpath` that shebang recipes need. Settings
# cannot read the environment, so a Git installed elsewhere is chosen on the command line instead:
#   just --shell 'D:/Tools/Git/bin/bash.exe' --shell-arg -euc <recipe>
# Anything longer than a command lives in scripts/, run with `bash scripts/<name>.sh`: inside Git Bash
# that `bash` is Git's own (it comes first on its PATH), and no recipe needs a shebang.
set shell := ["bash", "-euc"]
set windows-shell := ["C:/Program Files/Git/bin/bash.exe", "-euc"]

# List the recipes.
default:
    @just --list

# Download the dependencies of every Go module.
install:
    find . -name go.mod -not -path './.claude/*' -not -path './.agents/*' | xargs -n1 dirname | xargs -P8 -I{} go -C {} mod download

# Install the agents' skills: those skills-lock.json pins, and G3deon's private ones (g3, from g3deon/tools).
skills:
    g3 skills add base go

# Run the unit tests of every package, without the race detector: the quick ones.
test:
    ls -d tests/units/* | xargs -P4 -I{} go -C {} test ./...

# Apply gofmt. Git also lists the files deleted but not staged yet, which gofmt cannot open.
format:
    git ls-files -z --cached --others --exclude-standard '*.go' | xargs -0 sh -c 'for f do shift; [ ! -f "$f" ] || set -- "$@" "$f"; done; [ $# -eq 0 ] || gofmt -w "$@"' sh

# Format, vet and test every Go module present, with the race detector.
check:
    bash scripts/check.sh

# Draw docs/progress.svg from one run of the unit suite and of the integration modules that need no
# server (PostgreSQL's needs one, so it is left out). Failing tests are drawn red; the picture is
# written anyway and the recipe then fails, so the red cells are seen. A package that ran no test
# makes the recipe fail without touching the old picture. Needs cgo, for SQLite.
progress:
    bash scripts/progress.sh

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
    bash scripts/bench-readme.sh

# Put the file TABLE between the bench markers of README, keeping the markers; with no TABLE, only
# check that README has exactly one start marker before exactly one end marker. Changes nothing
# unless the check passes. (bench-readme's; `just _bench-splice README.md` runs the check alone.)
_bench-splice $README $TABLE="":
    bash scripts/bench-splice.sh

# Run every integration module under tests/integration (SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL; libSQL only with LIBSQL_TEST_URL; Redis/Valkey only with REDIS_TEST_URL or VALKEY_TEST_URL; RabbitMQ only with RABBITMQ_TEST_URL; S3 only with OBJECTSTORE_S3_TEST_URL).
integration:
    bash scripts/integration.sh

# Run the PostgreSQL integration tests against a throwaway server in Docker (version: an image tag).
integration-postgres version="18.7-alpine":
    bash scripts/integration-postgres.sh {{ quote(version) }}

# Run the RabbitMQ integration tests against a throwaway broker in Docker (version: an image tag; flags: extra go test flags, e.g. -count=5).
[positional-arguments]
integration-rabbitmq version="4.3.4-alpine" *flags:
    bash scripts/integration-rabbitmq.sh "$@"

# Run the S3 integration tests against a throwaway MinIO in Docker (an image pinned by digest: the official ones are no longer published).
integration-s3:
    bash scripts/integration-s3.sh

# Run the libSQL integration tests against a throwaway sqld in Docker (an image pinned by digest: sqld 0.24.33, the one the engine is tested against).
integration-libsql:
    bash scripts/integration-libsql.sh

# Run kvstore's driver tests against a throwaway Redis and a throwaway Valkey in Docker.
integration-redis redis="8.12.0-alpine" valkey="9.2.1-alpine":
    bash scripts/integration-redis.sh {{ quote(redis) }} {{ quote(valkey) }}
