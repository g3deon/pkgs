# Error answers without messages, and the stage from `config`

Status: draft for the founder's approval (2026-12-06).

## Why

The frontend is translated (i18n): it owns every text a person reads and maps each fault code to it.
A server-written English message in the answer is then dead weight on the wire and a second source of
truth. Developers still need the message, in logs always and in the JSON while working locally.

Programs also need to know their stage for a few things (the logger's format, simulating a second
factor in development). Today only `config` knows it, privately.

## Goals

- In production an error answer carries the code, and `fields` and `metadata` when there are any; no
  `message`.
- In development an error answer also carries the message, and an unexpected fault shows what it
  really was.
- A program can read the stage `config` resolved, from the same place that chose the stage file.

## Non-goals

- Renumbering. `MMMEE` stays; each service chooses its module (`100`-`899`) and how it groups its errors
  inside it, when it is designed.
- Changing `fault`. `Define` keeps its message, used by logs, `err.Error()` and the development answer.
- Translating `fields` reasons (`Required`, `Too long`, `Wrong type`...). They stay fixed English tokens
  the frontend may map as keys.
- A new module for the stage.

## Anti-goals

- A production server that shows messages or causes because a setting was forgotten: off by default.
- Two answers to "which stage is this?": a reader that sees only the environment would miss an
  `APP_ENV` written in `.env`, the usual case in development.

## Approaches

For the stage:

- **A, chosen: `config` exposes the stage it resolved.** One source of truth, no new module.
- B: a `stage` module owning the rule (environment, then `.env`) that `config` imports. Splits the
  `.env` search, which depends on `configs/<service>`, across two modules.
- C: a `stage` module reading the environment only. Wrong in development when `APP_ENV` is in `.env`.

For turning messages on: a `httpserver.Config` setting (chosen) over `httpserver` reading `APP_ENV`
itself, which would tie it to `config`'s stage names and make it the only package reading the
environment on its own.

## Design

### `config` (`v0.2.0`)

- `type Stage string` with `Development`, `Test` and `Production` (`"development"`, `"test"`,
  `"production"`, the values `APP_ENV` already accepts) and `IsDevelopment`, `IsTest`, `IsProduction`.
- `Load` and `LoadPart` fill every top-level field of the target whose type is `config.Stage` with the
  stage they resolved, and those of an embedded struct or exported embedded `*struct` (as autoenv treats
  them), after autoenv, so no variable, tag or file key can change it. Any other `config.Stage` the
  target's type can hold (a section, unexported, a pointer, slice, array, map or channel, a struct that
  embeds itself) and a tagged one are refused with `ErrInvalidCall` before any file is read (Fable's
  reviews, 2026-12-06: an unset stage reads as "not production").
- Nothing else changes: still no default stage.

### `httpserver` (`v0.3.0`)

- `Config.DebugErrors bool` (`yaml:"debugErrors"`, no env tag, default `false`).
- `errorBody.Message` becomes `omitempty`; a new `Debug string` (`json:"debug,omitempty"`).
- Off (production):
  - expected fault: `{"code":10801}`, plus `fields` and `metadata` as today;
  - anything else: `{"code":12}` (the kind's number only).
- On (development):
  - expected fault: as off, plus `message`;
  - anything else: the fault's own code and message (not the kind's), plus `debug` holding
    `err.Error()` (pairs and cause). A plain error is `{"code":12,"message":"Internal server error","debug":"<its text>"}`.
- The status still comes from the kind only; `Retry-After` is unchanged.

```json
// off
{"data":null,"error":{"code":10802,"fields":{"items":"At least one item"}}}
{"data":null,"error":{"code":10}}
// on
{"data":null,"error":{"code":10802,"message":"The order is invalid","fields":{"items":"At least one item"}}}
{"data":null,"error":{"code":10805,"message":"The payment gateway is unavailable","debug":"10805 The payment gateway is unavailable gateway=stripe: dial tcp 10.0.0.5:443: connect: connection refused"}}
```

A program wires it from `dev.yml` (`http: {debugErrors: true}`) or from the stage
(`cfg.HTTP.DebugErrors = cfg.HTTP.DebugErrors && cfg.Stage.IsDevelopment()`, which needs both); `httpserver`
never imports `config`. `New` logs a warning when it is on.

### Docs

`docs/ERRORS.md` and `docs/CONVENTIONS.md`: the client gets codes, the frontend owns the texts, and
messages are for developers; `httpserver`'s doc and design updated.

## Constraints

- `debug` may carry a credential in a URL or DSN, a query, personal data or a stack, for anyone who
  reaches the server: the default keeps it off, the docs say to keep it on the developer's machine (a
  loopback address or published port), and `New` warns when it
  is on. Not limited to loopback peers: the founder needs it through Docker's port mapping (2026-12-06).
- A client that reads `error.message` today loses it in production; Atta's frontend does not (founder,
  2026-12-06).
- Tests first, under `tests/units/config` and `tests/units/httpserver`; redraw the picture.

## Left to the builder

- How `Load` finds `Stage` fields alongside `autoenv` (skipping them there, or filling them after).
- Test names and the exact doc wording.

## Lead engineer's calls

- The name `DebugErrors` (it shows more than messages) and yaml-only, so it lives in `dev.yml` and not
  in a stray environment variable.
- Development shows the real fault's code, not only the kind's.
- Advice, not enforced: a behavior such as simulating a second factor is its own setting in `dev.yml`
  (`twoFactor.simulate: true`), not an `if stage == development`, so it reads in review and a test can
  turn it on.
