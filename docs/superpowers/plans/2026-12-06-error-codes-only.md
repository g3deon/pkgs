# Error answers without messages, and the stage from `config` — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Error answers carry codes only (messages and a `debug` text only when `DebugErrors` is on), and `config` exposes the stage it resolved.

**Architecture:** `config` gets a `Stage` type and fills any top-level `config.Stage` field of the target after autoenv. `httpserver` gets `Config.DebugErrors`, carried on the `Ctx` like `bodyLimit`, read in `answerError`. `fault` does not change.

**Tech Stack:** Go 1.27 (json v2 default; CI also runs `GOEXPERIMENT=nojsonv2`), standard `testing`, `just check`.

**Spec:** `docs/superpowers/specs/2026-12-06-error-codes-only-design.md`

## Global Constraints

- Follow `docs/CONVENTIONS.md` and the `g3deon-architecture` skill: tests under `tests/units/<package>/`, `-race`, comments say why, files `snake_case.go`.
- `fault` is not modified. `MMMEE` is not changed.
- `DebugErrors` defaults to `false`; tag exactly `yaml:"debugErrors"`, no `env` tag, no `default` tag.
- JSON keys of the error body, in order: `code`, `message` (omitempty), `fields` (omitempty), `metadata` (omitempty), `debug` (omitempty).
- Stage values exactly `"development"`, `"test"`, `"production"`.
- Each package module keeps requiring its siblings by version; test modules use their existing `replace`.
- No tags are created by this plan (tagging `config/v0.2.0` and `httpserver/v0.3.0` is the founder's call after review).

## Review Focus

1. `DebugErrors` off must never emit `message` or `debug`, for every kind, including answers the server makes before a handler runs (route not found, cross-origin, a panic) — Task 2 tests them.
2. `APP_ENV` only in `.env`, and with surrounding spaces (`" development "`): `Stage` must equal what chose the stage file (trimmed) — Task 1 tests both.
3. `CONFIG_DIR` set (no `.env` read): `Stage` comes from the environment only, like the file — Task 1 tests it.
4. A `config.Stage` field with an `env`/`yaml` tag, or a `stage:` key in the file, must not change the value: Load overwrites it after autoenv — Task 1 tests the env case.
5. Debug on with a wrapped chain (an expected fault wrapped by an unexpected one): code and message are the outermost fault's, `debug` is the whole `err.Error()` — Task 2 tests it.

---

### Task 1: `config.Stage`

**Files:**
- Create: `config/stage.go`
- Modify: `config/load.go` (`Load`, `LoadPart`, `stageInput`), `config/locate.go` (`stageFile` returns the stage too), `config/doc.go` (a "# The stage" section)
- Test: `tests/units/config/stage_test.go`

**Interfaces:**
- Produces: `type Stage string`; `const Development Stage = "development"`, `Test Stage = "test"`, `Production Stage = "production"`; `func (s Stage) IsDevelopment() bool`, `IsTest() bool`, `IsProduction() bool`.
- `Load` and `LoadPart` set every exported top-level field of the target struct whose type is exactly `config.Stage`, after autoenv fills it and before `refuseSealed`. Nested structs are not searched (documented).

- [ ] **Step 1: Write the failing tests** in `tests/units/config/stage_test.go`, reusing `tree` and the helpers of `helpers_test.go`:
  - `TestStage_Methods`: each constant answers true only to its own `Is…`; `Stage("")` answers false to all three.
  - `TestLoad_Stage_FromEnvironment`: `APP_ENV=test` via `config.WithEnvironment`, target `struct{ Env config.Stage }` → `Env == config.Test`.
  - `TestLoad_Stage_FromDotenv`: `APP_ENV=development` only in `.env` → `config.Development`.
  - `TestLoad_Stage_Trimmed`: `APP_ENV=" production "` → `config.Production`.
  - `TestLoad_Stage_ConfigDir`: `CONFIG_DIR` absolute, `APP_ENV=production` in environment, a `.env` saying `development` in a parent is ignored → `config.Production`.
  - `TestLoad_Stage_TagCannotOverride`: field `Env config.Stage \`env:"STAGE_OVERRIDE"\`` with `STAGE_OVERRIDE=production` and `APP_ENV=test` → `config.Test`.
  - `TestLoadPart_Stage`: section target with a `config.Stage` field → filled.
  - `TestLoad_Stage_NestedNotFilled`: a `config.Stage` inside a nested struct stays `""`.

- [ ] **Step 2: Run** `cd tests/units/config && go test -race -run 'Stage' ./...` — Expected: FAIL (`config.Stage` undefined).

- [ ] **Step 3: Implement** `config/stage.go` (type, constants, methods); make `stageFile` return `(path string, stage Stage, err error)`, keep the stage on `stageInput`, and set the fields with `reflect` in `fill` after `autoenv.Load`. The value set is the trimmed `APP_ENV` already validated by `stageFile`.

- [ ] **Step 4: Run** `cd tests/units/config && go test -race ./...` — Expected: PASS (whole module, not only the new tests).

- [ ] **Step 5: Commit**

```bash
git add config tests/units/config
git commit -m "feat(config): Stage, the stage Load resolved"
```

### Task 2: `httpserver.Config.DebugErrors`

**Files:**
- Modify: `httpserver/config.go` (field), `httpserver/ctx.go` (`debugErrors bool` next to `bodyLimit`), `httpserver/chain.go:49` (copy it from `s.cfg`), `httpserver/answer.go` (`errorBody`, `answerError`), `httpserver/doc.go` (body shape, the setting)
- Modify tests that assert `"message"` in answers: `tests/units/httpserver/answers_test.go`, `routes_test.go`, `example_test.go`, `blind_test.go`, `decode_fuzz_test.go`, `helpers_test.go` (as needed)
- Test: `tests/units/httpserver/debug_errors_test.go`

**Interfaces:**
- Produces: `Config.DebugErrors bool` with tag `yaml:"debugErrors"`.
- `errorBody` becomes `Code int json:"code"`, `Message string json:"message,omitempty"`, `Fields`, `Metadata`, `Debug string json:"debug,omitempty"`.
- `answerError` rule:
  - expected fault: `code` = its number, `fields`, `metadata`; `message` = its message only when on.
  - otherwise, off: `code` = kind's number only.
  - otherwise, on: `code` = `fault.CodeOf(err).Number()`, `message` = its message, `debug` = `err.Error()` (a plain error: 12, "Internal server error", its text).
  - Status (`statusOf(kind)`) and `Retry-After` unchanged.

- [ ] **Step 1: Write the failing tests** in `debug_errors_test.go` with `newServer` from `helpers_test.go` and the faults it defines; compare exact bodies:
  - `TestDebugErrors_Off_Expected`: `errOrderNotFound` → 404 `{"data":null,"error":{"code":30101}}`.
  - `TestDebugErrors_Off_Fields`: `fault.Wrap(fault.Fields{"items":"At least one item"}, errInvalidOrder)` → 400 `{"data":null,"error":{"code":30104,"fields":{"items":"At least one item"}}}`.
  - `TestDebugErrors_Off_Unexpected`: `fault.Wrap(errors.New("dial refused"), errUpstream)` → 503 `{"data":null,"error":{"code":10}}`; a plain `errors.New` → 500 `{"data":null,"error":{"code":12}}`.
  - `TestDebugErrors_Off_Server`: unknown route → `{"data":null,"error":{"code":90101}}`; a panicking handler → `{"data":null,"error":{"code":12}}`; body has no `message` nor `debug` key.
  - `TestDebugErrors_On_Expected`: `errOrderNotFound` → `{"data":null,"error":{"code":30101,"message":"Order not found"}}`.
  - `TestDebugErrors_On_Unexpected`: the upstream case → 503 `{"data":null,"error":{"code":30102,"message":"Upstream down","debug":"30102 Upstream down: dial refused"}}`; plain error → 500 `{"data":null,"error":{"code":12,"message":"Internal server error","debug":"<its text>"}}`.
  - `TestDebugErrors_On_WrappedExpected`: `fault.Wrap(fault.New(errOrderNotFound), errUpstream)` → code 30102, `debug` equal to `err.Error()`.
  - `TestDebugErrors_Metadata`: `errTooMany` with `fault.Metadata{"retryAfter":"30"}` off and on → `Retry-After: 30` both times, metadata present both times.

- [ ] **Step 2: Run** `cd tests/units/httpserver && go test -race -run DebugErrors ./...` — Expected: FAIL (`DebugErrors` undefined).

- [ ] **Step 3: Implement** the field, the `Ctx` copy and `answerError`'s rule above; update `doc.go`'s description of the body and of the setting (development only; `debug` may hold a query, a host or a value).

- [ ] **Step 4: Update the existing tests** that expect `"message"` with the setting off (drop the key), keeping each test's intent; example outputs in `example_test.go` updated.

- [ ] **Step 5: Run** `cd tests/units/httpserver && go test -race ./... && GOEXPERIMENT=nojsonv2 go test -race ./...` — Expected: PASS on both.

- [ ] **Step 6: Commit**

```bash
git add httpserver tests/units/httpserver
git commit -m "feat(httpserver): error answers carry codes; DebugErrors adds message and debug"
```

### Task 3: Docs, picture and the whole check

**Files:**
- Modify: `docs/ERRORS.md` (intro: clients get codes, the frontend owns texts, messages are for developers and `DebugErrors`), `docs/CONVENTIONS.md` (same rule where answers/faults are described), `README.md:820` (example answer), `docs/superpowers/specs/2026-11-29-httpserver-design.md` (body shape, a dated note pointing at this spec), `tests/bench/httpserver/benchkit/chain.go:108` only if it fails to build or asserts the message, `docs/progress.svg` (redrawn), `CLAUDE.md` (one sentence in State: 2026-12-06, codes-only answers and `config.Stage`, untagged)

- [ ] **Step 1: Edit the docs** above; no `"message"` left in a production example answer.
- [ ] **Step 2: Run** `just check` — Expected: exit 0 (if cgo is missing, say which modules were skipped).
- [ ] **Step 3: Run** `just progress` — Expected: `docs/progress.svg` rewritten, no failing box.
- [ ] **Step 4: Commit**

```bash
git add docs README.md CLAUDE.md tests/bench/httpserver
git commit -m "docs: codes-only error answers, DebugErrors and config.Stage"
```
