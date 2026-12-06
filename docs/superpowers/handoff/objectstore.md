# objectstore: handoff for the shared files

Written 2026-12-01 (Task 14 of `docs/superpowers/plans/2026-12-01-objectstore.md`), for the founder to
apply **after merging** `feat/objectstore`. The branch does not edit `README.md`, `CLAUDE.md`,
`docs/ERRORS.md`, `docs/progress.svg`, `docs/bench/` or the `justfile`, because several packages were
built at once; each part below is text ready to paste. Other packages' handoffs (`kvstore`,
`messaging`, `notify`, `currency`) touch the same files: apply them one after another, in the order
the branches merge, and resolve any overlap by hand (every part here is a paragraph, a row or a whole
recipe, never a line-number patch).

## 1. Status

- Branch `feat/objectstore`, **not pushed, not merged, not tagged**.
- Three modules: `objectstore` (the port, `memory`, `objectstoretest`), `objectstore/local`,
  `objectstore/s3`; their tests in `tests/units/objectstore`, `tests/integration/s3`, and
  `tests/bench/objectstore`.
- The final Opus review is clean after 5 rounds; the blind round is done (125 tests in four files, all
  passing; its findings are fixed, see part 5).
- Verified for this handoff, on the branch's last commit: the unit suite passes with `-race`
  (213 top-level tests); `just integration-s3` (the recipe of part 6, run from a copy of the justfile)
  passes against MinIO in 8.5 s and leaves no container; `just integration` skips `tests/integration/s3`
  without the variable and runs the others; `just check` is green for the whole repository.
- Items 1 to 19 of the design's "Open for the founder" (list in part 5) were ruled by the lead engineer on the founder's delegation, 2026-12-06:
  each stands on its default.

## 2. Tag order

`fault` is already at `v0.1.0`. `objectstore/local` and `objectstore/s3` still require
`go.g3deon.com/pkgs/objectstore v0.0.0` through `replace ... => ..`, which Go ignores outside this
repository, so the core is tagged first and the two drivers are then switched to the real version.
(The test and benchmark modules keep their `replace` lines, but their own `require` lines must follow
the drivers to `v0.1.0`: with the drivers at `v0.1.0` and the tests at `v0.0.0`, `go` stops with
"updates to go.mod needed". Checked in a copy of the tree.)

```sh
# 1. The core, on main after the merge of feat/objectstore (its content is the branch's).
git switch main && git pull
git tag objectstore/v0.1.0
git push origin objectstore/v0.1.0

# 2. The drivers require the tagged core and lose their replace (needs the tag to be reachable:
#    if the proxy answers "unknown revision", retry with GOPROXY=direct).
for m in local s3; do
  (cd objectstore/$m \
    && sed -i '' 's#go.g3deon.com/pkgs/objectstore v0.0.0#go.g3deon.com/pkgs/objectstore v0.1.0#' go.mod \
    && sed -i '' '/^replace go.g3deon.com\/pkgs\/objectstore => \.\.$/d' go.mod \
    && go mod tidy)
done

# 3. The test and benchmark modules follow (their replace lines stay).
for m in tests/units/objectstore tests/integration/s3 tests/bench/objectstore; do
  (cd $m \
    && sed -i '' -E 's#(go.g3deon.com/pkgs/objectstore(/local|/s3)?) v0\.0\.0#\1 v0.1.0#' go.mod \
    && go mod tidy)
done

# 4. One commit on a branch.
just check
git switch -c chore/objectstore-v0.1.0
git add objectstore tests
git commit -m "chore(objectstore): the drivers require objectstore v0.1.0, ready to tag"
git push -u origin chore/objectstore-v0.1.0
```

Open the pull request and **merge it first**: a published Go tag cannot be moved once the proxy has
it, and a squash merge makes a new commit, so tagging the branch's commit would leave the tags off
`main`. Then, on `main`:

```sh
# 5. The drivers' tags, on the merged commit.
git switch main && git pull
git log -1 --oneline        # must be the merge of the pull request above
git tag objectstore/local/v0.1.0
git tag objectstore/s3/v0.1.0
git push origin objectstore/local/v0.1.0 objectstore/s3/v0.1.0
```

(On Linux drop the `''` after `sed -i`.) Then check, from an empty module, that the drivers install and
that the core pulls in neither `minio-go` nor `x/sys`:

```sh
d=$(mktemp -d) && cd "$d" && go mod init example.com/check
go get go.g3deon.com/pkgs/objectstore@v0.1.0 && go list -m all | grep -c -e minio -e golang.org/x/sys   # 0
go get go.g3deon.com/pkgs/objectstore/local@v0.1.0
go get go.g3deon.com/pkgs/objectstore/s3@v0.1.0
cat > main.go <<'EOF'
package main

import (
	_ "go.g3deon.com/pkgs/objectstore/local"
	_ "go.g3deon.com/pkgs/objectstore/s3"
)

func main() {}
EOF
go build ./... && go list -m all | grep pkgs/
```

The last `go list -m all | grep pkgs/` shows `fault`, `objectstore`, `objectstore/local` and
`objectstore/s3`, all at `v0.1.0`.

## 3. `docs/ERRORS.md`

Replace the two lines `### 914 objectstore` / `To be filled.` with this. It is the design's table as the
code defines it (`objectstore/faults.go`); the `op` list includes `Open`, `errorCode` is the `s3` pair
(not `code`), a HEAD answer carries `status` and no `errorCode`, and `Sealed text` is a reason of
`91411`. The `.superpowers/blind/objectstore-914.md` the blind testers read said the same in fewer
words and is superseded by this text.

````markdown
### 914 objectstore

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91401` | `ErrInvalidKey` | `InvalidArgument` | Invalid object key | `argument` (`key` or `prefix`), `reason`: the first rule broken, in this order `Empty`, `Too long`, `Invalid UTF-8`, `Control character`, `Backslash`, `Leading slash`, `Trailing slash`, `Empty segment`, `Dot segment`, `Segment too long`; a driver adds `Segment too long for a directory` (`local`) and `Refused by the store` (`s3`); never the key |
| `91402` | `ErrInvalidContentType` | `InvalidArgument` | Invalid content type | `reason`: `Too long`, `Not printable ASCII`, `Not a media type`; never the value |
| `91403` | `ErrNotFound` | `NotFound` | Object not found | `key` |
| `91404` | `ErrKeyConflict` | `FailedPrecondition` | The key is a parent or a child of another key | `key` (`memory` and `local`; `s3` does not check) |
| `91405` | `ErrBodyRead` | `InvalidArgument` | Cannot read the content to store | `key`; wraps the reader's error |
| `91406` | `ErrCanceled` | `Canceled` | The object store call was canceled | `op`, `key` or `prefix`; wraps the context's error |
| `91407` | `ErrTimeout` | `DeadlineExceeded` | The object store call timed out | `op`, `key` or `prefix`; wraps the context's error |
| `91408` | `ErrUnavailable` | `Unavailable` | The object store is unavailable | `op`, `key` or `prefix`; `errorCode` and `status` when the server answered (`s3`); wraps |
| `91409` | `ErrAccessDenied` | `Internal` | The object store refused access | `op`, `key` or `prefix`; `errorCode` and `status` when the server answered (`s3`); wraps |
| `91410` | `ErrStorage` | `Internal` | Object store failure | `op`, `key` or `prefix`; `reason` (`local`: `Not an object file`, `Corrupt object file`, `Closed`) or `errorCode` and `status` when the server answered (`s3`); wraps |
| `91411` | `ErrInvalidConfig` | `InvalidArgument` | Invalid object store setting | `setting` (the Go field's name: `Root`, `Endpoint`, `Region`, `Bucket`, `AccessKeyID`, `SecretAccessKey`, `PartSizeMiB`, `Concurrency`), `reason`: `Empty`, `Not a URL`, `Not http or https`, `Has credentials`, `Has a path`, `Not a region`, `Not a bucket name`, `Too long`, `Not printable ASCII`, `Sealed text`, `below the minimum`, `above the maximum`, `Part size times concurrency above 256 MiB`; never the value |
| `91412` | `ErrOpen` | `Internal` | Cannot open the object store | `local`: `root`, `reason` (`Does not exist`, `Not a directory`, `Not writable`, `Temporary directory is not a directory`; absent for any other failure); `s3`: `bucket`, `host`; wraps the cause |

`op` is `Put`, `Get`, `Stat`, `Delete`, `List`, `Read` (a failed `Read` of the reader `Get` returned) or
`Open` (the failures inside `ErrOpen`, which name neither `key` nor `prefix`). `key` names what a call
on one object was about and `prefix` what a `List` was about. A valid key appears in pairs because
debugging needs it, so a key never holds personal data: use IDs. A key or prefix that fails validation
never appears, nor does a refused content type.

The `s3` pair is named `errorCode`, not `code`, because `fault` reserves `code` (with `message`,
`metadata` and `cause`) for its own number and would store the pair as `!code`. It is the server's code,
and absent when the answer had none or was not an S3 error document (the cause is then a fixed text,
never the body, which a proxy's page may fill with request headers). The answer to a `HEAD` request
(`Stat`, and `Open`'s check of the bucket) has no body, so it carries `status` and no `errorCode`, its
cause is a fixed text (a `Stat`'s 404 included, whose fault is `ErrNotFound` with the fixed cause), and
it is mapped by status alone. `host` of `ErrOpen` is the endpoint's host (and port) only.

`91401`-`91405` can come from a client's input and may reach it as they are. `91406` and `91407` come
from the caller's own context. `91411` and `91412` stop startup and never reach a client. `91408`,
`91409` and `91410` are the program's and reach clients as `Unavailable` (10) or `Internal` (12).
`ErrAccessDenied` is `Internal` on purpose: refused credentials are the program's misconfiguration,
never a client's 403.

What never appears in a pair, an error's text or a log line: a secret (`SecretAccessKey`), the access
key ID, object contents, a content type that was refused, a key or prefix that was refused, a
setting's value.

One call picks its fault in this order: its arguments (the key or prefix, then the content type), then
the context (`ErrCanceled` or `ErrTimeout`, wrapping the context's own error), then, in a `Put`, the
body (`ErrBodyRead`, wrapping the reader's error), and only then the store's own faults.
````

## 4. `README.md`

**Package table**: add after the `ids` row.

````markdown
| `objectstore` | Bytes under a key, streaming both ways: the `Store` interface, an in-memory store and the conformance suite every driver passes |
| `objectstore/local` | A directory as an object store, which cannot be made to touch anything outside its root |
| `objectstore/s3` | Any S3-compatible store (tested on MinIO), on minio-go |
````

**Benchmarks section**: replace the paragraph before `<!-- bench:start -->` with:

````markdown
Every package has a benchmark module under [tests/bench](tests/bench); `just bench-readme` runs them
all and redraws the tables below (the raw output is [docs/bench/raw.txt](docs/bench/raw.txt)). Where
a package chose its library by benchmark, both candidates are shown (`sqlite/mattn`,
`httpserver/fiber`, `objectstore/miniogo`...). PostgreSQL's and S3's run against a local server in
Docker (PostgreSQL, MinIO).
````

After `just bench-readme` the tables between `<!-- bench:start -->` and `<!-- bench:end -->` gain four
blocks, in alphabetical order between `logger` and `password`. Their names and sizes were checked by
running `tools/cmd/benchtable` on this module's output under MinIO (`-benchtime 1x`):
**`objectstore/awssdk`** and **`objectstore/miniogo`** (the two candidates against MinIO, 11
benchmarks each: `S3/PutUnknown`, `PutKnown` and `Get` at three sizes, `Stat`, `List100`),
**`objectstore/pkgs`** (16: `memory` and `local` `Put`, `Get`, `Stat`, `List100`) and
**`objectstore/s3driver`** (8: the shipped driver's `Put` and `Get` at three sizes, `Stat`, `List100`).
Without MinIO the three S3 blocks are left out (their benchmarks print a SKIP line and the run still
succeeds), which is why part 6 makes the recipe start one.

**"More" table**, replace the `just integration` row and add one:

````markdown
| `just integration` | Integration tests (PostgreSQL's only with `POSTGRES_TEST_URL`, S3's only with `OBJECTSTORE_S3_TEST_URL`) |
| `just integration-s3` | The S3 integration tests against a throwaway MinIO in Docker |
````

**"Install"**: when the three tags exist, the sentence "the first fourteen are at `v0.1.0` today" needs
the current count (the three modules join it).

## 5. `CLAUDE.md`

**Row 18 of the table** (the text changes: the drivers' order and what the package is; the candidates
stay, the choice is in "State"):

````markdown
| 18 | `objectstore` (+ `local`, `s3`) | Bytes under a key: memory, a directory or any S3-compatible store (tested on MinIO), streaming both ways; one conformance suite every driver passes | AWS SDK v2, `minio-go` |
````

**"Tests" section**: replace "PostgreSQL's integration module needs a server and is left out." with
"PostgreSQL's and S3's integration modules need a server (PostgreSQL, MinIO) and are left out
(`just integration-postgres`, `just integration-s3`)." In the "Benchmarks" paragraph, after "it starts a
throwaway PostgreSQL in Docker", add "and, when `OBJECTSTORE_S3_TEST_URL` is unset, a throwaway MinIO
(Chainguard's image by digest)".

**"State" section**, a paragraph after `ids`'s (when the tags exist, add the three modules to the
paragraph that lists the modules tagged `v0.1.0` and correct its count):

````markdown
`objectstore` (18, 2026-12-01; design in `docs/superpowers/specs/2026-12-01-objectstore-design.md`, the
text for the shared files in `docs/superpowers/handoff/objectstore.md`) is `Store` (`Put`, `Get`, `Stat`,
`Delete`, `List`), one key rule and one content-type rule enforced the same in every driver, faults of
module `914`, and three modules: `objectstore` (the port, `memory` and `objectstoretest`, the
conformance suite every driver passes), `objectstore/local` (a directory, on `os.Root` and
`golang.org/x/sys/unix`, one file per object with a 512-byte header; Linux and macOS) and
`objectstore/s3` (any S3-compatible store, tested only on MinIO; AWS S3 and R2 are named as untested).
The S3 library is `minio-go`, chosen by the memory gate of `tests/bench/objectstore`: the AWS SDK was
faster (median score ratio 0.757 over three noisy runs) but its 64 MiB streaming `Put` peaked at
40.1 MiB of live heap against the 32 MiB gate, and the rule says a candidate that fails a gate loses
whatever its score (founder's call to overrule, item 14). The shipped small-object path reads a body
of up to one part and sends it as one `PUT` (minio-go alone makes three requests and allocates 17 MiB
even for 1 KiB), and a larger one as a multipart upload that peaks at 16.4 MiB. MinIO for the tests is
Chainguard's image pinned by digest (`cgr.dev/chainguard/minio@sha256:fdbc0d5b...`, the official ones
are no longer published). Built by agents with TDD, reviewed by Opus (the final review clean after five
rounds) and blind-tested; on branch `feat/objectstore`, not merged or tagged.
````

**"Blind tests" section**, add at its end:

````markdown
`objectstore` (2026-12-01) went through it in four files, 125 tests: core and `memory` 28, `local` 38,
`s3` offline 31 and `s3` on MinIO 28 (the last skip without `OBJECTSTORE_S3_TEST_URL`). They found:
`Open` accepted a `Secret` built with `NewSecret` that held a sealed `enc:` text (`UnmarshalText`
refused it); the answers to HEAD requests (`Stat`, `Open`'s check of the bucket) carried codes minio-go
invents (`AccessDenied`, `Conflict`); a prefix ending in `.` that MinIO refuses; `List`'s `Modified`
kept milliseconds where `Get` and `Stat` give seconds; and docs that disagreed with the code (the rule
for absolute symlinks in `local`, `%p` printing past `Secret`'s redaction, a retry rule that said 5xx
only when minio-go also retries `ExpiredToken`, 408, 429, 499 and 520: kept as it is, item 19). All
fixed; one blind test (`ExpiredToken`) was edited to the documented rule.
````

**Open founder items not yet ruled on** (design "Open for the founder"; each runs on its default). Put
them in the "Open, for the next session" list:

````markdown
- `objectstore`, items for the founder (design "Open for the founder"; the build follows each default):
  1. keys `a` and `a/b`: refused by `memory` and `local`, not checked by `s3`;
  2. a valid key appears in error pairs, so keys never hold personal data;
  3. `local`'s files: one per object with a 512-byte header, so a static server cannot serve them;
  4. left out of v1: copy, byte ranges, presigned URLs, conditional create, user metadata, folder
     listing, `StartAfter`, a size cap per `Put`;
  5. `s3` takes static keys only, no IAM roles;
  6. plain `http://` endpoints are accepted;
  7. an interrupted multipart upload may stay on the server (the doc asks for a lifecycle rule);
  8. `PartSizeMiB` 8 and `Concurrency` 2, a large `Put` holds up to 24 MiB, their product is at most
     256 MiB;
  9. `memory` has no size limit;
  10. MinIO for tests is Chainguard's image by digest;
  11. `s3` is tested only on MinIO (AWS S3 and R2 named as untested);
  12. settings are `OBJECTSTORE_S3_*` and `OBJECTSTORE_LOCAL_ROOT`, so one program cannot load two
      buckets from the environment;
  13. one units module with three packages, so the picture draws three boxes;
  14. the S3 library: minio-go by the memory gate, the AWS SDK faster (0.757) but 8 MiB over the gate;
  15. `local` depends on `golang.org/x/sys/unix`, so Linux and macOS only;
  16. `s3`'s `List` skips objects whose keys the rules refuse (the console's `dir/` markers);
  17. `Secret` is a struct around a pointer, not a string type, so a `Config` literal uses `NewSecret`;
  18. `s3.Open` takes a context and `local.Open` does not; `Close` differs by driver;
  19. `s3` retries minio-go's own list (`ExpiredToken` is tried 3 times), documented exactly.
````

## 6. `justfile`

Three changes: `integration` skips `tests/integration/s3` without `OBJECTSTORE_S3_TEST_URL`; a new
recipe `integration-s3`; and `bench-readme` starts a MinIO when the variable is unset. The texts are the
whole recipes, tried out in a copy of the justfile on this branch: `integration-s3` against the real
image; `integration` without the variable (skips S3) and under `with-minio.sh` (runs it, 7 s); and the
`bench-readme` trap's section with a stand-in `docker` (both containers removed on exit, whether the
script ends in success, in failure, or `docker run` itself fails). `bench-readme` is not run in full
by this handoff (minutes, and it rewrites the README).

The trap: the old recipe set `trap 'docker rm -f "$name" ...; rm -f "${table:-}"' EXIT` inside the
PostgreSQL branch, and a second trap for the table when it had not started a server. One `cleanup`
function now does all three (PostgreSQL's container, MinIO's, the table), installed once before
anything starts, and the container names are set before `docker run`:

```sh
cleanup() {
    [ -z "${name:-}" ] || docker rm -f "$name" >/dev/null 2>&1 || true
    [ -z "${minio:-}" ] || docker rm -f "$minio" >/dev/null 2>&1 || true
    rm -f "${table:-}"
}
trap cleanup EXIT
```

**`integration`** (replace the whole recipe, comment included):

```just
# Run every integration module under tests/integration (SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL; S3 only with OBJECTSTORE_S3_TEST_URL).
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
            tests/integration/s3)
                if [ -z "${OBJECTSTORE_S3_TEST_URL:-}" ]; then
                    echo "   skipped: needs MinIO (just integration-s3 starts one)"
                    continue
                fi ;;
        esac
        (cd "$mod" && go test -race -count=1 -tags integration ./...)
    done
```

**`integration-s3`** (new, after `integration-postgres`):

```just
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
```

**`bench-readme`** (replace the whole recipe, comment included):

```just
# The raw output is kept in docs/bench/raw.txt. The README changes only if every module ran and the
# tool accepted the output. The cgo modules (those whose go.mod names sqlite) are skipped without a C
# compiler, as in check, and PostgreSQL's without POSTGRES_TEST_URL, where all its benchmarks skip
# and print nothing; the S3 modules' without OBJECTSTORE_S3_TEST_URL, where they print a SKIP line (the
# recipe starts a PostgreSQL and a MinIO in Docker when those variables are unset). Leave the machine idle meanwhile.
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
    # One trap for everything the run creates: the PostgreSQL and MinIO containers, if it started
    # them (the names are set before `docker run`, so a failed start is cleaned too), and the table.
    cleanup() {
        [ -z "${name:-}" ] || docker rm -f "$name" >/dev/null 2>&1 || true
        [ -z "${minio:-}" ] || docker rm -f "$minio" >/dev/null 2>&1 || true
        rm -f "${table:-}"
    }
    trap cleanup EXIT
    if [ -z "${POSTGRES_TEST_URL:-}" ]; then
        # As integration-postgres: a throwaway server in Docker. Through Docker's network on macOS,
        # so PostgreSQL's times are not comparable with SQLite's and Turso's local files.
        name="pkgs-postgres-bench-$$"
        docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test -p 127.0.0.1::5432 postgres:18.7-alpine >/dev/null
        for _ in $(seq 1 60); do
            docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
            sleep 1
        done
        docker exec "$name" pg_isready -q -h 127.0.0.1 -U postgres
        port=$(docker port "$name" 5432/tcp | head -1 | sed 's/.*://')
        export POSTGRES_TEST_URL="postgres://postgres:test@127.0.0.1:${port}/postgres?sslmode=disable"
    fi
    if [ -z "${OBJECTSTORE_S3_TEST_URL:-}" ]; then
        # As integration-s3: a throwaway MinIO in Docker, pinned by digest. Through Docker's network
        # on macOS, so the S3 times are comparable only with each other, never with memory's or
        # local's. Without it the S3 benchmarks print a SKIP line and their tables are left out.
        image='cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4'
        minio="pkgs-minio-bench-$$"
        user=pkgsminio
        pass=$(head -c 24 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 24)
        docker run -d --rm --name "$minio" -e MINIO_ROOT_USER="$user" -e MINIO_ROOT_PASSWORD="$pass" \
            -p 127.0.0.1::9000 "$image" server /data >/dev/null
        minio_port=$(docker port "$minio" 9000/tcp | head -1 | sed 's/.*://')
        for _ in $(seq 1 60); do
            curl -sf -o /dev/null "http://127.0.0.1:${minio_port}/minio/health/ready" && break
            sleep 1
        done
        curl -sf -o /dev/null "http://127.0.0.1:${minio_port}/minio/health/ready"
        export OBJECTSTORE_S3_TEST_URL="http://${user}:${pass}@127.0.0.1:${minio_port}"
    fi
    mkdir -p docs/bench
    raw=docs/bench/raw.txt
    : > "$raw"
    failed=""
    for mod in tests/bench/*/; do
        mod=${mod%/}
        [ -f "$mod/go.mod" ] || continue
        echo "== $mod" >&2
        # stderr too: a build error is printed there. A module that fails does not stop the others.
        (cd "$mod" && go test -run '^$' -bench . -benchmem -count 5 ./...) >> "$raw" 2>&1 || failed="$failed $mod"
    done
    if [ -n "$failed" ]; then
        echo "bench-readme: failed:$failed (see $raw); README.md is untouched" >&2
        exit 1
    fi
    # The EXIT trap above removes the table too.
    table=$(mktemp)
    (cd tools && go run ./cmd/benchtable -go "$(go env GOVERSION)" -date "$(date +%F)") < "$raw" > "$table"
    {{just_executable()}} _bench-splice README.md "$table"
```

The script the plan kept in `.superpowers/objectstore/with-minio.sh` (ignored by git, so it does not
survive the merge; the two recipes above inline its logic). Keep it somewhere outside the repository to
run any other command under a throwaway MinIO, for instance
`with-minio.sh just bench objectstore` (the candidates' gates and benchmarks, one module):

```bash
#!/usr/bin/env bash
# Starts a throwaway MinIO, exports OBJECTSTORE_S3_TEST_URL, runs the command given, and always removes
# the container. Usage: with-minio.sh <command> [args...]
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
"$@"
```

## 7. Redraw after merging

1. Apply parts 3 to 6 and the tags of part 2.
2. `just progress`: draws `docs/progress.svg` with **three new boxes**, `objectstore` (60/60),
   `objectstore/local` (91/91) and `objectstore/s3` (62/62), checked by running `tools/progress` on this
   branch's test output. It runs the unit suite and the integration modules that need no server
   (`httpserver`, `sqlite`, `turso`), so **the 36 tests of `tests/integration/s3` are not drawn**:
   they need MinIO (`just integration-s3`).
3. `just bench-readme`, **after** the justfile change of part 6 (it starts PostgreSQL and MinIO in
   Docker, needs cgo, minutes; leave the machine idle). Four new blocks appear in the README (part 4).
   Commit `README.md`, `docs/progress.svg`, `docs/bench/raw.txt`.

## 8. Test counts

Counted on this branch (`go test -race -count=1 -json`, top-level tests). The earlier figure of 211
(`s3` 60) was two short: the total is 213 and `s3` is 62.

| Module and package | Top-level tests | Of them blind (`TestBlind*`) |
|---|---:|---:|
| `tests/units/objectstore` (`.`: core and `memory`) | 60 | 28 |
| `tests/units/objectstore/local` | 91 | 38 |
| `tests/units/objectstore/s3` (offline) | 62 | 31 |
| **units, total** | **213** (about 1050 subtests) | **97** |
| `tests/integration/s3` (MinIO) | 36: 8 of its own and 28 blind | 28 |

The blind round is 97 + 28 = 125 tests. All pass; the integration module passed against the pinned MinIO.

## 9. Benchmark numbers

From the design's Results (2026-12-01, Apple M5, Go 1.26.0, MinIO in Docker's VM with 2 CPUs and 4 GiB,
`-count 5`; the README tables after `just bench-readme` replace these with the shared format). The two
libraries' numbers compare only with each other, never with `memory`'s or `local`'s.

**The S3 library.** Gates, identical in the three runs: `roundtrip`, `not_found`, `no_secret` pass for
both; `streams` (a 64 MiB unknown-length `Put` under 32 MiB of live heap) is **FAIL for the AWS SDK**
(peak 40.1 MiB) and pass for minio-go (16.4 MiB). Score (geometric mean of eight medians) ratio AWS SDK
÷ minio-go: 0.698, 1.032 and 0.757, **median 0.757**; 0.976 on the median table. The AWS SDK had fewer
modules (12 against 19) and a 11.7 MB probe binary against 10.8 MB; Stat against a closed port failed in
88 ms (AWS SDK) and 988 ms (minio-go). minio-go wins by the gate, not by speed.

**The shipped small-object path** (minio-go, `PutUnknown`, before = the library's own path):

| Size | Before | After (shipped) |
|---|---|---|
| 1 KiB | 4.35 ms, 17.0 MB, 927 allocs | 2.13 ms, 100 KB, 323 allocs |
| 1 MiB | 7.71 ms, 17.3 MB, 1,638 allocs | 5.87 ms, 4.7 MB, 1,075 allocs |
| 32 MiB | 65.1 ms, 20.9 MB, 26,253 allocs | 73.9 ms, 54.6 MB, 26,293 allocs (59.2 ms, 37.7 MB after the final review's capped buffer growth) |

One `PUT` for a body under one part (0 B, 1 B, 1 KiB, 7 MiB); multipart from 8 MiB. Streaming peak 16.4 MiB;
`MaxBuffered` of the suite for `s3` is 25 MiB.

**The package's own API** (no server, medians):

| | `memory` | `local` |
|---|---|---|
| `Put` 1 KiB / 1 MiB / 32 MiB | 763 ns / 129 us / 2.13 ms | 8.9 ms / 9.6 ms / 41.7 ms |
| `Get` 1 KiB / 1 MiB / 32 MiB | 92 ns / 16.3 us / 590 us | 28.7 us / 124 us / 3.14 ms |
| `Stat` | 36 ns | 22 us |
| `List` of 100 keys | 3.5 us | 1.0 ms |

`local`'s `Put` is dominated by its two `fsync`s (on macOS `F_FULLFSYNC`): the price of durability.

## 10. Where the blind tests are

The four `blind_test.go` files (identifiers prefixed `blind`, tests `TestBlind*`, fault module `399`):

1. `tests/units/objectstore/blind_test.go` (core and `memory`, 28 tests)
2. `tests/units/objectstore/local/blind_test.go` (38)
3. `tests/units/objectstore/s3/blind_test.go` (`s3` offline, 31)
4. `tests/integration/s3/blind_test.go` (`s3` on MinIO, `//go:build integration`, 28)

What each tester was given (the `go doc -all` headers, the fault table, the procedure and how to
refresh a header) is in `.superpowers/blind/objectstore-README.txt`, next to the headers
`objectstore.txt`, `objectstore-memory.txt`, `objectstore-objectstoretest.txt`, `objectstore-local.txt`,
`objectstore-s3.txt` and `objectstore-914.md`. **`.superpowers/` is ignored by git**, so those files
exist only in this worktree
(`/Users/eliasrosario/.t3/worktrees/pkgs/feat-objectstore-6f67b53a3ac94e35/.superpowers/blind/`): copy
`objectstore*` into the main checkout's `.superpowers/blind/` if `CLAUDE.md`'s "kept in
`.superpowers/blind/`" is to stay true for this package. `objectstore-914.md` is superseded by part 3.
