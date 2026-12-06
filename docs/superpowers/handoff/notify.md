# notify: handoff to the founder

Branch `feat/notify` (worktree `feat-notify-…`), merged to `main` on 2026-12-01 at the founder's
request (no PR) and tagged `v0.1.0` (see "Tags"). Built on 2026-12-01 as
the founder's process asks: an Opus design and plan, Sonnet implementers with TDD, an Opus review of
every task and six rounds of an Opus final review (the last says "No findings"), a blind round
(three Opus testers that saw only `go doc -all`, `docs/ERRORS.md`, `docs/CONVENTIONS.md` and the
draft 912 section below; a fixer then fixed the code), and a benchmark module. `just check` passes.

- Design: `docs/superpowers/specs/2026-12-01-notify-design.md` (status "Draft": built on the
  defaults of its "Open for the founder" section).
- Plan: `docs/superpowers/plans/2026-12-01-notify.md`.

## What was built

| Module | Path | What it is |
|---|---|---|
| `go.g3deon.com/pkgs/notify` | `notify/` | `Email`, `Template`, `Receipt`, the ports `EmailSender` and `TemplateSender`, shared `Validate`, the twelve faults of module 912; `notify/notifytest.Recorder` for tests |
| `go.g3deon.com/pkgs/notify/email` | `notify/email/` | SMTP submission on `net/smtp`: STARTTLS or implicit TLS (TLS 1.2+, no skip-verify), AUTH PLAIN/LOGIN only over TLS, its own MIME (quoted-printable, RFC 2047, folding), deadlines, a 1 MiB read cap, `ErrMaybeSent` after the final dot |
| `go.g3deon.com/pkgs/notify/whatsapp` | `notify/whatsapp/` | Meta's WhatsApp Cloud API template messages (Graph `v27.0` by default) on `net/http`: no redirects, 64 KiB answer cap, Meta codes mapped to faults, `ErrMaybeSent` once the request headers left |
| tests | `tests/units/notify`, `tests/units/email`, `tests/units/whatsapp` | 41, 94 and 58 test and example functions (25, 33 and 23 of them blind); 501, 421 and 569 passing results counting subtests; no real send (an in-process SMTP server, `httptest` TLS servers) |
| benchmarks | `tests/bench/notify` | 13 benchmarks of the package's own API against local servers; no gates |

## Tags (done 2026-12-01, at the founder's request)

| Tag | Commit |
|---|---|
| `notify/v0.1.0` | `1298b3d` |
| `notify/email/v0.1.0` | `9d7b835` |
| `notify/whatsapp/v0.1.0` | `9d7b835` |

Done in the order the repository needs: `notify` first; then `replace go.g3deon.com/pkgs/notify => ..`
was deleted from both drivers and `go mod tidy` run (commit `1653762`, they require `notify` and
`fault` at `v0.1.0`); then the two drivers were tagged. All three resolve from an empty module
(`go list -m go.g3deon.com/pkgs/<module>@v0.1.0`). The test and bench modules keep their `replace`
lines, as every other one does. Nothing is left to tag.

## What was added to the shared files, and what is left

Done 2026-12-02 at the founder's request: the README rows, `docs/progress.svg` and the benchmark
tables. `docs/ERRORS.md` (912) and the `CLAUDE.md` lines were added later; nothing is left. The design's six
open points were ruled by the lead engineer on the founder's delegation, 2026-12-06: each stands on its default.

### `README.md`: three rows in the package table (done)

```markdown
| `notify` | A message to a person: the email and WhatsApp-template ports, shared validation, a recorder for tests |
| `notify/email` | Email over SMTP submission (any server: Postfix, SES, Mailgun, Gmail…), TLS required |
| `notify/whatsapp` | WhatsApp template messages through Meta's Cloud API |
```

### `docs/progress.svg` (done)

`just progress` drew three new boxes, all green: `notify` 41/41, `email` 94/94, `whatsapp` 58/58 (the
tool names a test module by its directory).

### The README's benchmark tables (done)

`just bench-readme` ran on 2026-12-02 and wrote `tests/bench/notify`'s table (and the tables the
README lacked for `currency`, `kvstore` and `messaging`). It could not finish at first:
`tests/bench/currency/baseline` has only `TestMemory`, prints only its `ok` line, and `benchtable`
refuses a package with no benchmark line. The recipe now passes `go test -bench` only the packages that
define a `Benchmark` (commit `af8a039`); a package whose benchmarks all skip is still run, so the
refusal of a database without a server stands. The README's numbers are that run's (the send benchmarks
are 10 to 25 % faster than below); for reference, `just bench notify` on this branch (Apple M5,
darwin/arm64, go1.26.0, 2026-12-01, median of 5 runs; loopback servers, so the send numbers are mostly
the network stack):

| Benchmark | Time/op | Bytes/op | Allocs/op |
|---|---:|---:|---:|
| `EmailValidate/small` | 148 ns | 0 B | 0 |
| `EmailValidate/limits` | 1.58 ms | 0 B | 0 |
| `TemplateValidate/small` | 69 ns | 0 B | 0 |
| `TemplateValidate/limits` | 312 µs | 3.41 KiB | 3 |
| `RecorderSendEmail` | 230 ns | 704 B | 3 |
| `RecorderSendEmail_parallel` | 362 ns | 704 B | 3 |
| `SendEmail/none/small` | 257 µs | 26.0 KiB | 122 |
| `SendEmail/none/64KiB` | 1.08 ms | 436 KiB | 200 |
| `SendEmail/starttls/small` | 668 µs | 157 KiB | 984 |
| `SendEmail/starttls/64KiB` | 1.66 ms | 586 KiB | 1090 |
| `SendTemplate/1param` | 69.3 µs | 12.8 KiB | 123 |
| `SendTemplate/10params` | 72.3 µs | 13.6 KiB | 123 |
| `SendTemplate/parallel` | 26.7 µs | 13.0 KiB | 121 |

The STARTTLS handshake costs about 0.4 ms per small message (`starttls/small` − `none/small`): the
saving a connection pool would buy, kept out of v1 (the design's Approaches).

### `docs/ERRORS.md`: replace "### 912 notify / To be filled." with

Module `912`, defined once in `notify/faults.go` and used by both drivers, as the database engines
share `904`. No pair or text holds an address, a phone number, a name, a subject, a body, a
parameter, a token, a password, a username, a remote reply or a response body.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91201` | `ErrInvalidMessage` | `InvalidArgument` | The message is invalid | `field`, `reason` (both drivers; the check is the core's) |
| `91202` | `ErrInvalidConfig` | `InvalidArgument` | Invalid notify setting | `setting`, `reason`; the email driver's `From` and `FromName` wrap `91201` |
| `91203` | `ErrCanceled` | `Canceled` | Sending was canceled | wraps `context.Canceled`; `stage` when the send started (email: the stage it was at; WhatsApp: `request`), none when the context had ended before the call |
| `91204` | `ErrTimeout` | `DeadlineExceeded` | Sending timed out | `stage` as for `91203`; wraps `context.DeadlineExceeded`. WhatsApp's own timer of the connection (the dial's or the handshake's) has `stage=request` and wraps a known cause (a dial `*net.OpError`) or nothing |
| `91205` | `ErrUnavailable` | `Unavailable` | The message service is unavailable | email: `stage`; for a `4xx` reply also `status` and `enhanced`; otherwise wraps a network error, a hang-up or, after the handshake completed, a TLS alert or record-header error, with no `reason`. WhatsApp: an answer has `status`, `metaCode` and `fbtraceID` (as known) and no `stage`; no answer has `stage=request`, `reason=connection failed` and wraps a dial error, a system error number or the end of a stream, or nothing |
| `91206` | `ErrRateLimited` | `Unavailable` | The message service is limiting the rate | WhatsApp only (email never gives it): `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91207` | `ErrUnauthorized` | `Internal` | The message service refused the credentials | email: `stage`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91208` | `ErrRecipientRefused` | `Internal` | The message service refused a recipient | email: `stage` (`rcpt`), `index`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` and no `index` |
| `91209` | `ErrRejected` | `Internal` | The message service refused the message | email: `stage`, `status`, `enhanced`. WhatsApp: `status`, `metaCode`, `fbtraceID`, no `stage` |
| `91210` | `ErrTLS` | `Internal` | Cannot secure the connection to the message service | `stage` (email: `tls`, `starttls` or `auth`; WhatsApp: `request`) and `reason`; email's `454` (`STARTTLS refused`) also has `status` and `enhanced`. During the handshake it wraps at most a TLS alert, a record-header or ECH error, `http.ErrSchemeMismatch` (WhatsApp) or the network error or hang-up that stopped it (email); never a certificate error, and never a TLS error that came after the handshake completed (that is `91205`) |
| `91211` | `ErrProtocol` | `Internal` | The message service answered unexpectedly | `reason`. Email: `stage`, and `status` and `enhanced` with `unexpected reply code`. WhatsApp: `status` and no `stage`, except `encode`, which has `stage=request` |
| `91212` | `ErrMaybeSent` | `Unavailable` | The message may have been sent | Email: `stage=dataEnd`, and `status` and `enhanced` when the reply to the final dot fits nowhere; no `reason`. WhatsApp: `stage=response`, and `reason=connection broken` when there is no cause to wrap. Wraps the context's error or the connection's (email: a network error, a hang-up or a TLS error, since the handshake can have completed), or nothing |

- **Reaching a client.** `91201` and `91203` reach a client as they are (their kinds are
  expected). `91202` has an expected kind too, but stops startup and never meets a request. The
  others reach a client as their kind only: `10`/503, `12`/500 or `9`/504.
- **Worth a retry later:** `91204`, `91205` and `91206`. `91212` is not, unless sending twice is
  harmless. The rest need a person or a different message.
- **Translating.** A program that wants a client to know that, for example, "this number has no
  WhatsApp" translates `91208` into its own expected domain fault (question 2).

### `CLAUDE.md` (suggested lines)

- Row 19 of the table keeps its wording; the "State" paragraph gains: "`notify` (19, 2026-12-01;
  design in `docs/superpowers/specs/2026-12-01-notify-design.md`) is the core (ports, validation,
  `notifytest.Recorder`, faults of module 912) and two drivers, `notify/email` on `net/smtp` and
  `notify/whatsapp` on Meta's Cloud API (Graph `v27.0`), built on the defaults of the design's open
  points; blind-tested and reviewed by Opus; merged to `main` and tagged `v0.1.0` (the three modules)
  2026-12-01."

## Open for the founder (the build follows each default)

The design's section "Open for the founder" has the full text; in short:

1. **SMTP library.** Default: the standard library's `net/smtp`, with our own AUTH, MAIL FROM, EHLO
   guard, deadlines, read cap and MIME (about 390 of the email driver's 978 non-comment lines).
   Alternative: `wneessen/go-mail` (contexts, OAuth/XOAUTH2, its own MIME; one more module). Choose
   it the day a provider requires OAuth.
2. **Which provider failures reach a client.** Default: none; every SMTP/Meta refusal has an
   unexpected kind, so an anonymous caller cannot learn whether a mailbox or number exists. Only
   `91201`, `91202`, `91203` have expected kinds; a program translates the rest into its own faults.
3. **Plain SMTP in development.** Default: `Security: none` only to a loopback host and only without
   credentials (Mailpit), as `telemetry` allows `http://` only to loopback.
4. **Graph API version.** Default: a setting, `WHATSAPP_API_VERSION=v27.0` (newest on 2026-12-01,
   checked against Meta's changelog); each `pkgs` release moves the default.
5. **Template parts in v1.** Default: body text parameters (positional or named) and URL-button
   parameters; header media and quick replies later.
6. **Email in v1 leaves out** attachments, `Bcc` and non-ASCII (SMTPUTF8) addresses.

Calls the lead engineer took during the build (each in the design, each reversible):

- WhatsApp: once the request's headers have left, a failure with no answer is `ErrMaybeSent`, even
  if the body was not fully written: under HTTP/2 `net/http` can deliver the body after
  `RoundTrip` returned, so the reverse would sometimes report "not sent" for a sent message.
- No fault wraps a certificate error (x509 errors quote the certificate's names, chosen by whoever
  presents it) or any text a server wrote; causes are a closed list per driver.
- Every address in a header is written as `<a@b>` (no client decodes `=?` inside it); a name or
  subject holding `=?` is always encoded.
- The email driver stops at a refused `EHLO` (no `HELO` fallback) and sends a bare `MAIL FROM:<…>`
  (no `BODY=8BITMIME`/`SMTPUTF8` for a 7-bit message).
- Meta codes `2` and `133004` are `ErrUnavailable` (Meta's page calls them temporary).
- An environment proxy is honoured (`HTTPS_PROXY`); net/http bounds a CONNECT proxy by a minute
  and a SOCKS5 proxy's handshake not at all (the send itself still returns at its deadline).
- Redaction: `Config` and `Sender` print secrets as `[redacted]` through `fmt`, `slog` and JSON;
  a `Config` held in an unexported field, or printed with `%p`, still shows them (Go's `fmt` calls no
  method there); both `Sender`s keep their secrets in closures, so they print none anywhere.

## Blockers

None. No credential was needed or stored: every test and benchmark talks to in-process servers.
