# kvstore: handoff to the founder

**Done:** merged to `main` and tagged `kvstore/v0.1.0` and `kvstore/redis/v0.1.0` 2026-12-01;
`kvstore/redis` requires `kvstore` v0.1.0 with no `replace`. The rest of this file is the record of the handoff.

Branch `feat/kvstore` (worktree `.t3/worktrees/pkgs/feat-kvstore-*`), cut from `main` at `bb7ec3f`.
Not pushed, not merged, not tagged. Built 2026-12-01 by the founder's process: an Opus designer, Sonnet
implementers with TDD, an Opus review of Tasks 1–4 (Tasks 5 and 6 were reviewed in the first final
round), six rounds of Opus final review (the last with no findings), a blind round (two Opus testers
on `go doc -all` only, a Sonnet fixer) and benchmarks. A few small findings (Task 3's, the fourth
round's one sentence) were fixed by the controller rather than a Sonnet agent. Both blind testers saw
the names of sibling test files in a directory listing; neither opened them.

Design: `docs/superpowers/specs/2026-12-01-kvstore-design.md` (its "Results" section holds the
benchmark verdict). Plan: `docs/superpowers/plans/2026-12-01-kvstore.md`.

## What was built

- `go.g3deon.com/pkgs/kvstore` (standard library + `fault` v0.1.0, no `replace`): `kvstore.Store` with
  five methods (`Get`, `Set`, `SetIfAbsent`, `Increment`, `Delete`), every write with a TTL, eight
  faults of module 910; `kvstore/memory` (injectable clock, no goroutine, swept on writes);
  `kvstore/kvstoretest` (the conformance suite, 40 cases, run on memory and on both servers, and a
  fake clock).
- `go.g3deon.com/pkgs/kvstore/redis`: the driver on `github.com/valkey-io/valkey-go` v1.0.80, one
  endpoint, `REDIS_URL` from the environment only. `Increment` is one Lua script (INCR, then PEXPIRE
  only when the key has no TTL), so a counter's expiry is atomic on the server. Tested against Redis
  8.12.0 and Valkey 9.2.1 (`-race -count=5`) and once against Redis 6.2.24.
- Tests: `tests/units/kvstore` (66 tests, 39 of them blind, 2 examples), `tests/units/redis` (34, 21
  blind; a fake RESP server, no Docker), `tests/integration/redis` (28, 17 blind, 1 example; skips
  without servers), `tests/bench/kvstore` (3 candidate clients + the package's own API on memory and
  both servers).

## After merging, in this order

### 1. `docs/ERRORS.md`

Replace `### 910 kvstore` / `To be filled.` with:

```markdown
### 910 kvstore

Pairs never hold a key, a value, the URL, a user name or a password. `op` is one of `get`, `set`,
`setIfAbsent`, `increment`, `delete`, `open`; `reply` is only an error code from a closed list, and `ERR`
for any other (a reply's text can repeat a command's arguments).

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91001` | `ErrInvalidArgument` | `InvalidArgument` | Invalid key-value store argument | `op`, `reason`: `Empty key`, `Key too long`, `Value too large`, `TTL not positive` |
| `91002` | `ErrNotCounter` | `FailedPrecondition` | The value is not a counter | `op`, `reason`: `Not an integer`, `Overflow` |
| `91003` | `ErrClosed` | `FailedPrecondition` | The key-value store is closed | `op` |
| `91004` | `ErrCanceled` | `Canceled` | The key-value store call was canceled | `op`; wraps the context's error |
| `91005` | `ErrTimeout` | `DeadlineExceeded` | The key-value store did not answer in time | `op`; wraps the context's error |
| `91006` | `ErrUnavailable` | `Unavailable` | The key-value store is unavailable | `op`, `host` (open only), `reply`, or wraps the network error |
| `91007` | `ErrCommand` | `Internal` | A key-value store command failed | `op`, `reply` |
| `91008` | `ErrInvalidConfig` | `InvalidArgument` | Invalid key-value store setting | `setting` (`URL`), `reason`: `Empty`, `Invalid URL` |

`91001` can come from a client's input (a key built from a header) and reaches it as it is; the rest
are the program's. `kvstore/memory` returns `91001`–`91005`, the driver `kvstore/redis` any of them.
```

(The module table already has the `910 kvstore` row.)

### 2. `justfile`

Three changes, verbatim. **Required before the next `just bench-readme`**: without them,
`tools/benchtable` refuses `tests/bench/kvstore`'s server packages (`ErrNoBenchmarks`) and the
recipe fails without touching the README. What was tested: the container and trap block of
`bench-readme` ran on its own in a throwaway justfile on 2026-12-01 (PostgreSQL, Redis and Valkey
started, their URLs were exported, the trap removed the containers and the table file); the full
`bench-readme` with the change has not run. `integration-redis` does what `.superpowers/with-redis.sh`
did for every integration run of the build.

In `integration`, change the comment to `# Run every integration module under tests/integration
(SQLite on temporary files; PostgreSQL only with POSTGRES_TEST_URL; Redis/Valkey only with
REDIS_TEST_URL or VALKEY_TEST_URL).` and add this case after the `postgres` one:

```bash
            tests/integration/redis)
                if [ -z "${REDIS_TEST_URL:-}" ] && [ -z "${VALKEY_TEST_URL:-}" ]; then
                    echo "   skipped: needs Redis or Valkey (just integration-redis starts both)"
                    continue
                fi ;;
```

Add this recipe:

```just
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
```

`bench-readme` must start both servers when their variables are unset. `tools/benchtable` refuses a
package that printed no benchmark line (`ErrNoBenchmarks`; checked on 2026-12-01 with
`tests/bench/postgres` and no server). With both variables unset, `kvstore/valkeygo`, `rueidis`,
`goredis` and `redis` would print none.

In `bench-readme`, replace the block from `if [ -z "${POSTGRES_TEST_URL:-}" ]; then` through its
`fi`, and the later `table=$(mktemp)` / `[ -n "${name:-}" ] || trap ...` lines, with one trap for
every container:

```bash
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
```

…and before the `benchtable` call, `table=$(mktemp)` alone. The recipe's comment adds: "Redis and
Valkey likewise without REDIS_TEST_URL / VALKEY_TEST_URL." The container and trap block was
smoke-tested on its own in a throwaway justfile; the full `bench-readme` with the change has not run.

### 3. `README.md`

Add two rows to the packages table, after `ids`:

```markdown
| `kvstore` | Short-lived shared values that always expire (revocations, rate-limit counters, idempotency markers), in memory for tests |
| `kvstore/redis` | The Redis or Valkey store, on valkey-go; a counter's expiry is atomic on the server |
```

### 4. Benchmark tables and `docs/bench/`

After step 2, run `just bench-readme` on an idle machine. It adds `kvstore/memory`, `kvstore/redis`
and the three candidates (`kvstore/valkeygo`, `kvstore/rueidis`, `kvstore/goredis`) to the README's
tables and `docs/bench/raw.txt`. Their server numbers go through Docker's 2-CPU VM, like
PostgreSQL's.

### 5. `docs/progress.svg`

Run `just progress`. Nothing to change in the recipe: it already takes every `tests/units/*` module,
so it adds the `kvstore` and `redis` boxes. `tests/integration/redis` needs servers and stays out, as
PostgreSQL's does.

### 6. `CLAUDE.md`

- Row 16 of the table:
  `| 16 | \`kvstore\` (+ \`redis\`) | Short-lived shared values: revocations, counters, markers; every value expires. Memory for tests, Redis or Valkey (one Lua script makes a counter's expiry atomic) | \`valkey-go\` (chosen by \`tests/bench/kvstore\`), \`rueidis\`, \`go-redis\` v9 |`
- In "State", after `ids`:
  `\`kvstore\` (16, 2026-12-01; design in \`docs/superpowers/specs/2026-12-01-kvstore-design.md\`):
  five methods, every write with a TTL, faults of module \`910\`, \`memory\` and \`kvstoretest\` in the
  core module; the driver \`kvstore/redis\` on \`valkey-go\` (median ratio 1.04 against rueidis's 1.09
  and go-redis's 1.44, which also allocates 9–14 times per call against 1–4), tested against Redis
  8.12, Valkey 9.2 and once Redis 6.2. Built by Sonnet agents, reviewed by Opus (six final rounds),
  blind-tested.`
- The founder's rulings on the open items below.

### 7. Tags

`kvstore/redis` requires `go.g3deon.com/pkgs/kvstore v0.0.0` with `replace => ..` (the plan's rule
while a sibling is untagged). In order:

1. Tag `kvstore/v0.1.0` and push the tag (`go mod tidy` in step 2 resolves it through the proxy).
2. In `kvstore/redis/go.mod`, require `go.g3deon.com/pkgs/kvstore v0.1.0` and remove the `replace`;
   `go mod tidy`; commit.
3. Tag `kvstore/redis/v0.1.0`.

The test and bench modules keep their `replace` lines.

## Open for the founder

The build follows the default of each item (the design's "Open for the founder").

1. **valkey-go or rueidis.** They are the same code at v1.0.80 and tied on speed (within 1.10).
   Default: **valkey-go**, which every tie-break also chose.
2. **`REDIS_URL`: environment only, or also sealable in a stage file.** Default: **environment only**
   (an `env` tag and no `yaml` tag, as `DATABASE_URL`).
3. **Faults never name the key.** Default: **never**; they carry `op` only.
4. **Size limits.** Default: **a key of 1 to 1024 bytes, a value of at most 1 MiB**, on both stores.
5. **Key prefix in the driver.** Default: **none**; callers name their keys, and services that share
   a server use database numbers or ACL users.
6. **Cluster or Sentinel.** Default: **one endpoint only** (`ForceSingleClient`).

New since the design, to confirm:

7. **The benchmark ran on a loaded machine.** Other sessions were building in parallel, with load
   averages of 10–18. The Opus review recomputed every number and found the verdict holds under every
   load-resistant scoring: go-redis stays more than 1.10 behind, and valkey-go and rueidis tie. Its
   `Increment` rows also predate the two script changes below. A rerun on an idle machine, rotating the
   package order, would tighten the numbers (`.superpowers/with-redis.sh bash -c 'cd tests/bench/kvstore && go test -run "^$" -bench . -benchmem -count 5 ./goredis ./rueidis ./valkeygo'`).
   Default: **keep the verdict**; `just bench-readme` will publish fresh numbers anyway.
8. **The Increment script changed after the final reviews** (lead engineer's calls, recorded in the
   design). The first line is `if redis.replicate_commands then redis.replicate_commands() end`. It
   then checks `PTTL == -1` instead of `PEXPIRE ... NX`. With this, Redis 6.x, and Redis 5.0–6.2 with
   `lua-replicate-commands no`, can no longer leave a counter without an expiry. The guarded script
   was run on Redis 6.2.24 (both settings), 8.12.0 and Valkey 9.2.1; an earlier version was also
   probed on 4.0, 5.0 and 7.0. Nothing older was run.
9. **A `Get` with no deadline against a dead server** waits as long as valkey-go retries. The doc
   tells callers to give every call a deadline, and that a revocation check should treat
   `ErrUnavailable` as revoked (fail closed). Default: **document, don't cap**.

## Notes

- `just check` passed at every commit. Late in the build, `tests/units/password`'s
  `TestBlindContextEndsWhileWaiting` failed twice in three runs with a load average of about 30. It is
  a timing test, this branch does not touch `password`, and it passes alone. Run `just check` again on
  an idle machine before merging.
- No container is left running. The helper `.superpowers/with-redis.sh` (ignored by git) does what
  `just integration-redis` will do.
