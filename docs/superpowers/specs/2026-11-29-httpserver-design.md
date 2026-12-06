# httpserver: design

Status: approved by the founder, 2026-11-29; the engine is Fiber v3, by the founder's choice the same day. A client hanging up is a benchmark finding, not a gate (and on Fiber it does not cancel the handler); statuses come only from fault kinds (no 405/413/415); uploads are JSON (founder).

## Intent

Every G3deon program that answers HTTP needs the same edge: routes, a JSON envelope, strict request
bodies, error answers decided by a fault's kind, one log line per request, security headers, allowed
origins, an authentication hook, update masks on `PATCH`, and a server that starts and stops cleanly.
`httpserver` is that edge, written once, so a handler only **decodes, calls one use case and writes
the answer**, and returns any error it gets (`references/http.md`, `references/errors.md`).

It wraps Fiber v3 (the faster of two engines, Fiber or the standard library's `net/http`, by a
benchmark kept in `tests/bench/httpserver`; the founder chose it, see "Engine: Fiber"), behind an API that names neither: a project never imports
the engine, so it can be replaced without touching a handler. Its errors are faults of module `901`.
Its first consumer is Atta's server (`atta/docs/superpowers/specs/2026-11-29-atta-server-design.md`):
an admin and runs API (SRV-4 to SRV-7) behind a token every request carries (PRX-2), driven by the
`atta` CLI and the app.

**Goals:** a handler that never sees the engine; one answer shape for success and failure; a failure
that never shows its module code, context, cause or driver text to a client; one log line per
request; strict input (unknown fields, trailing data, oversized bodies, unknown mask paths are `400`
naming what is wrong); a graceful stop with a deadline; no allocation-heavy surprises against the
engine underneath (the benchmark measures the shipped chain, not a bare engine).
**Non-goals:** TLS and HTTP/2 (TLS ends before the app, `references/http.md`; Atta's proxy, now in
the host project, ends it); static files and HTML; WebSockets and streaming; rate limiting (it needs a
shared store: built on `kvstore` later; `httpserver` only turns `retryAfter` metadata into
`Retry-After`); OpenTelemetry spans and metrics (`httpserver/otelhttpserver`, after the first
release); fx wiring (`httpserver/fxhttpserver`, after the first release); an HTTP client.
**Anti-goals:** a handler signature that holds `fiber.Ctx` or `http.ResponseWriter`; a status decided
anywhere but the error middleware; a client-chosen value (an `X-Request-ID`, an `Origin`, a path, a
field name, a mask) echoed unbounded into a log line or an answer; two ways to answer an error.

## What the guides ask, and where it lands

`references/http.md` and `references/errors.md` describe the package a project calls; this design
owns them. `CLAUDE.md` outranks the skill (the skill says so itself): its example's `fiber.Ctx`,
`fiber.Router` and "Fiber v3 on uber/fx" are superseded by "a project never depends on the library
underneath" and "fx is opt-in".

| The guide names | Here | |
|---|---|---|
| `httpserver.JSON(c, status, v)`, `{data, error}` | `c.JSON(status, v)` | built (a method, see calls) |
| `httpserver.Page` for lists, `{data, meta, error}` | `c.Page(items, nextPageToken)`, `meta` is `{"nextPageToken": ...}` (AIP-158) | built |
| `httpserver.Decode`: strict, `400` with a `body` field, bounded size | `c.Decode(&v)` | built |
| `httpserver.QueryInt` | `c.QueryInt(name, def)` | built |
| `httpserver.UpdateMask` on `fieldmask` (AIP-134) | `c.UpdateMask(&req)`, the four steps of the fieldmask design, plus a length cap | built |
| `httpserver.CorrelationID(c)`, generated, client's `X-Request-ID` ignored | `c.CorrelationID()` | built |
| Authentication resolved once into a principal; `PrincipalOf(c)` | `WithAuthenticator`, `c.Principal()` | built |
| `Authenticated()`, `Require(permission)` | same names | built |
| `Owner(c, ownerID, code)` | the use case checks ownership with the caller's ID from its input, the guide's other way | **dropped** (the principal's ID type is the project's) |
| The error middleware (`httpserver.Fail`): status from the kind, log once | built in, always on, not exported | built |
| `AsRoute`, fx lifecycle | `httpserver/fxhttpserver` | **deferred**: Atta does not use fx |
| Server span, `traceparent`, request metrics, `span.Err` | `httpserver/otelhttpserver`, `telemetry` | **deferred**: Atta does not use OpenTelemetry |
| Security headers set globally | built in, always on | built |
| CORS: exact `WEB_ORIGINS`, no `*`, `https://` only in production | `Config.Origins`; `*` refused; `http://` accepted only for a loopback host, so no stage is needed | built |
| Browser cross-site writes refused | built in | built |
| Client address from a proxy header only from trusted proxies | `Config.TrustedProxies`, `c.ClientIP()` | built |
| Rate limits answer `ResourceExhausted` with `retryAfter` and `Retry-After` | `Retry-After` from an expected fault's `retryAfter` metadata | built; the limiter **deferred** to `kvstore` |
| Tokens in headers, secrets compared in constant time | the project's `Authenticator`; `httpserver` reads no token | the project's |
| A contract test compares mounted routes with the OpenAPI document | `srv.Routes()` lists them | built |
| `/health` and `/ready`, logged at debug unless they fail | built in; ready checks by `WithReadyCheck` | built |
| Integration tests drive HTTP in memory ("Fiber's `Test`") | `srv.Test(req)` | built |
| `c.Location(...)` | `c.SetHeader("Location", ...)` | built |

## Approaches

The handler's shape decides whether the benchmark can choose at all.

| Approach | Trade-off | Outcome |
|---|---|---|
| **Own `*Ctx` and `Handler func(*Ctx) error`**; the engine, picked by the benchmark, lives in one unexported file | A handler sees only `httpserver` and `context`; the engine can change without a project noticing; the error path is the only way to answer a failure. Costs a small struct per request and keeps third-party middleware (Fiber's, chi's) out, which the guide wants anyway | **Recommended** |
| Expose Fiber (`fiber.Ctx`, `fiber.Router`), as the guide's example | Least code; every handler imports Fiber and its zero-copy rules (strings valid only during the request); replacing Fiber rewrites every handler | Rejected: breaks `CLAUDE.md`'s first rule |
| Expose `net/http` (`func(w, r) error`, `http.Handler`) | Standard types, every Go library composes; but Fiber could then sit under it only through a slow adaptor, so the benchmark could not choose, and a handler holding `w` can write a status the error middleware never sees | Rejected |

`net/http`'s `*http.Request`/`*http.Response` appear in exactly one place, `srv.Test`, because a test
speaks HTTP and those types belong to no engine (Fiber's own `Test` takes them too).

## The API

Module `go.g3deon.com/pkgs/httpserver`; standard library, `fault`, `fieldmask` and the engine,
`github.com/gofiber/fiber/v3` (17 modules in a program's build, against 1 for `net/http`). It takes a
`*slog.Logger` and does not import `logger`.

```go
// Config is the server's section of a program's configuration; config fills it. A zero field takes
// the default its tag names, so the zero Config is a working server.
type Config struct {
	Address         string        `env:"HTTP_ADDRESS" yaml:"address" default:":8080"`
	Origins         []string      `env:"WEB_ORIGINS" yaml:"origins"`
	TrustedProxies  []string      `env:"HTTP_TRUSTED_PROXIES" yaml:"trustedProxies"`
	BodyLimit       int64         `env:"HTTP_BODY_LIMIT" yaml:"bodyLimit" default:"1048576"`
	ReadTimeout     time.Duration `env:"HTTP_READ_TIMEOUT" yaml:"readTimeout" default:"15s"`
	WriteTimeout    time.Duration `env:"HTTP_WRITE_TIMEOUT" yaml:"writeTimeout" default:"30s"`
	IdleTimeout     time.Duration `env:"HTTP_IDLE_TIMEOUT" yaml:"idleTimeout" default:"60s"`
	ShutdownTimeout time.Duration `env:"HTTP_SHUTDOWN_TIMEOUT" yaml:"shutdownTimeout" default:"10s"`
}

type Server struct{ /* unexported */ }
type Option func(*options)

func New(cfg Config, logger *slog.Logger, opts ...Option) (*Server, error) // 90110 on a bad setting; panics on a nil logger
func WithAuthenticator(a Authenticator) Option
func WithReadyCheck(name string, check func(context.Context) error) Option

func (s *Server) Group(prefix string, mw ...Middleware) *Router
func (s *Server) Routes() []Route                                    // every mounted route, sorted by pattern then method
func (s *Server) Test(req *http.Request) (*http.Response, error)     // in memory, no listener, no socket deadline
func (s *Server) Start() error                                       // binds (90111), then serves in the background
func (s *Server) Addr() net.Addr                                     // the bound address after Start; nil before
func (s *Server) Shutdown(ctx context.Context) error                 // graceful; 90112 past the deadline
func (s *Server) Run(ctx context.Context) error                      // Start, wait for ctx, Shutdown

type Route struct{ Method, Pattern string }

type Handler func(c *Ctx) error
type Middleware func(next Handler) Handler

type Router struct{ /* unexported */ }
func (r *Router) Group(prefix string, mw ...Middleware) *Router
func (r *Router) Get(pattern string, h Handler, mw ...Middleware)
func (r *Router) Post(pattern string, h Handler, mw ...Middleware)
func (r *Router) Put(pattern string, h Handler, mw ...Middleware)
func (r *Router) Patch(pattern string, h Handler, mw ...Middleware)
func (r *Router) Delete(pattern string, h Handler, mw ...Middleware)

type Ctx struct{ /* unexported: the engine's request and response, the route, the principal */ }
func (c *Ctx) Context() context.Context
func (c *Ctx) Method() string
func (c *Ctx) Param(name string) string               // the path segment, percent-decoded; "" when the pattern has none
func (c *Ctx) Query(name string) string               // the first value; "" when absent
func (c *Ctx) QueryInt(name string, def int) (int, error)
func (c *Ctx) Header(name string) string
func (c *Ctx) SetHeader(name, value string)
func (c *Ctx) ClientIP() string
func (c *Ctx) CorrelationID() string
func (c *Ctx) Principal() Principal                   // nil when anonymous
func (c *Ctx) Decode(v any) error
func (c *Ctx) UpdateMask(v any) (fieldmask.Mask, error)
func (c *Ctx) JSON(status int, data any) error         // 200-299 except 204; panics on any other status
func (c *Ctx) Page(items any, nextPageToken string) error // 200; items is a slice; panics otherwise

type Principal interface{ Can(permission string) bool }
type Authenticator func(c *Ctx) (Principal, error) // nil, nil: anonymous
func Authenticated() Middleware
func Require(permission string) Middleware
```

A handler, as the guide's example becomes:

```go
func (h *OrderHandler) Register(r *httpserver.Router) {
	orders := r.Group("/api/v1/orders", httpserver.Authenticated())
	orders.Post("/", h.Create)
	orders.Get("/{id}", h.Get)
}

func (h *OrderHandler) Create(c *httpserver.Ctx) error {
	var req createOrderRequest
	if err := c.Decode(&req); err != nil {
		return err
	}
	caller := c.Principal().(auth.User) // the project's type; Authenticated refused anonymous callers
	out, err := h.create.Execute(c.Context(), usecases.CreateOrderInput{
		Order: req.toInput(), UserID: caller.ID, CorrelationID: c.CorrelationID(),
	})
	if err != nil {
		return err
	}
	c.SetHeader("Location", "/api/v1/orders/"+strconv.FormatInt(out.Order.ID, 10))
	return c.JSON(http.StatusCreated, present(out.Order))
}
```

### Routes

- A pattern is `/` or `/`-separated segments, each a literal (`A-Z a-z 0-9 . _ ~ -`) or a parameter
  `{name}` (`name` a letter then letters or digits). No trailing `/` (strict: `/orders/` is a `404`),
  no empty segment, no wildcard. A group's prefix follows the same rules or is `""`; the route `/`
  inside a group with a prefix is the prefix itself (`Group("/api/v1/orders").Post("/", ...)` serves
  `POST /api/v1/orders`).
- **Precedence is by shape, not by order** (the rule of Go's `ServeMux`): of two patterns of one
  method that can match one path, the one that matches a strict subset of the other's paths wins, so
  `/orders/count` beats `/orders/{id}` whichever was registered first. Two that match the same paths
  (`/a/{id}` and `/a/{key}`), or that overlap with neither more specific (`/a/{x}/b` and
  `/a/b/{y}`), panic at registration.
- A pattern segment may not be `.` or `..`. A request path that is not clean (an empty segment as in
  `/orders//1`, a `.` or `..` segment) is `90101`, never a redirect: an answer that is not the
  envelope would be the engine's, not ours (`ServeMux` redirects such paths on its own).
- Only `GET`, `POST`, `PUT`, `PATCH` and `DELETE` are served; any other method (`HEAD` included) is
  `90101`, except a CORS preflight. Routes are collected
  and handed to the engine when the server first starts or answers a `Test`; registering after that
  panics. Registration is program start, where a mistake must stop the program (as `fault.Define`).
- `GET /health` and `GET /ready` are mounted by `New`; a project route on either panics.
- Middleware runs outermost first: the group's (outer groups first), then the route's, then the
  handler.

### The request's chain

Fixed, in this order, for every request, matched or not:

1. **Request ID.** A new correlation ID, 16 bytes from `crypto/rand` as 32 lowercase hex characters,
   set as the response's `X-Request-ID`. A client's `X-Request-ID` is ignored (`config-and-logging.md`).
2. **Security headers**, on every answer, errors included:
   `Strict-Transport-Security: max-age=63072000; includeSubDomains`, `X-Content-Type-Options: nosniff`,
   `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`,
   `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'` (a JSON API loads nothing).
3. **Log and answer** (below): wraps everything after it, so it sees every error and every panic.
4. **Recovery.** A panic becomes `fault.New(ErrPanic, "panic", fmt.Sprint(v), "stack", <stack>)`.
5. **Origins** (below). A preflight is answered here, before routing.
6. **Routing.** No pattern for the path, or none for the method: `fault.New(ErrRouteNotFound,
   "method", m, "path", <path, cut to 256 bytes>)`. There is no `405`: statuses come only from kinds.
7. On a matched route: the **Authenticator** (when one is given), then the group and route middleware,
   then the handler.

### Answers

> 2026-12-06: error answers no longer carry `message` in production, only the code (`DebugErrors` adds
> it in development); the bodies below are the original design. See
> `docs/superpowers/specs/2026-12-06-error-codes-only-design.md`.

Every body is JSON, `Content-Type: application/json`, written once with its `Content-Length`. Keys
are always in this order and `fields`/`metadata` are left out when empty:

```json
{"data":{"id":"42"},"error":null}
{"data":[...],"meta":{"nextPageToken":"t2"},"error":null}
{"data":null,"error":{"code":10801,"message":"Order not found"}}
{"data":null,"error":{"code":10802,"message":"The order is invalid","fields":{"items":"At least one item"}}}
{"data":null,"error":{"code":12,"message":"Internal server error"}}
```

- `c.JSON(status, data)` for 200–299 except 204. Any other status panics (a bug: a failure's status
  comes from its fault, never from a handler), and the panic answers `500`.
- `c.Page(items, token)`: `200`; a nil slice is sent as `[]`; `meta.nextPageToken` is always present
  (`""` on the last page). Anything but a slice panics.
- A handler that returns `nil` having written nothing answers `204` with no body.
- A handler that wrote an answer and then returns an error: the answer stands, the error is logged
  (`http.request.failed` with the status already sent), nothing more is written.

**Errors** (errors.md's wire table):

| Error | Status | `code`, `message` | `fields`, `metadata` |
|---|---|---|---|
| Expected fault (kinds 1–8, 13) | its kind's | its own number and message | sent |
| Failure fault (kinds 9–12) | its kind's | its **kind's** number and message | never |
| Plain error, panic | 500 | `12`, `Internal server error` | never |

Statuses by kind: NotFound 404, InvalidArgument 400, AlreadyExists 409, Unauthenticated 401,
PermissionDenied 403, FailedPrecondition 422, ResourceExhausted 429, Canceled 499,
DeadlineExceeded 504, Unavailable 503, Unimplemented 501, Internal 500, Aborted 409. An expected
fault whose metadata has `retryAfter` also sets `Retry-After` to that value. Context pairs, causes and
`err.Error()` never reach an answer.

**The handler's time.** `c.Context()` is the request's context with a deadline of `WriteTimeout`
less a margin (`min(1s, WriteTimeout/10)`), so a handler is told it has run out of time. Fasthttp
arms the write deadline only when the handler returns, so an answer that is late still reaches the
client (the `net/http` build cut the connection at the deadline, which is why the margin was
there). When a handler returns with nothing answered and its context has
ended, the chain answers by the truth: the deadline is `DeadlineExceeded` (`504`, `error` in the
log); a context cancelled by anything else is `Canceled` (`499`, `warn`, nothing written), which on
Fiber happens only when a shutdown past its deadline cuts the connections, since **a client that
hangs up does not cancel the handler's context** (see "What Fiber cannot do"); what the handler
returned is the cause. An expected fault the handler returns itself stands, as it is its own, true answer.
`srv.Test` applies the same deadline. A request the engine refuses before the chain (a malformed
line or header, `400`; headers over 64 KiB, `431`; a request not read in time, `408`; a method token
Fiber does not know, such as `FOO`, `501`) is answered by Fiber in plain text with a fixed text (fasthttp's
own error quotes the request, so it is replaced by the status text), not an envelope, and is not logged. A body more than
256 KiB past `BodyLimit` is refused by fasthttp too, but its error goes through the chain: `90102`,
`maxBytes`, the request ID, the security headers, one log line, with the method, target and `Origin`
of the request that was sent (fasthttp resets a chunked request it refuses, so the engine keeps a
copy of the headers of each chunked request, under a weak key, for that case, and drops it when the request ends); the engine then closes the connection
with the rest unread, so **a client still sending may get a reset and lose that answer** (the
guarantee is the server's answer and its log line; a body inside the 256 KiB margin is always
answered).

### Logs

One line per request, written when the answer is done, through the injected logger, with
`...Context` calls:

- `http.request.completed` at `info` (`debug` for `/health` and `/ready`): `correlationID`,
  `method`, `route` (the pattern, `/api/v1/orders/{id}`, never the raw path), `status`, `duration`
  (a `time.Duration`, which `logger` writes as `16ms`).
- `http.request.failed`: the same pairs and `"error", err`; `warn` for an expected fault, `error` for
  a failure, a plain error or a panic (whose fault carries the stack). An unmatched request has
  `route` `""`; its `path` is in the fault's pairs, cut to 256 bytes.
- `http.request.aborted` at `warn` (`correlationID`) when a handler panics with `http.ErrAbortHandler`
  (a `net/http` convention, kept as the way to cut a connection): on Fiber the panic is never
  re-panicked past the engine, since a panic that left the chain would end the program; the engine
  closes the connection with no answer, so this is the request's only line. `srv.Test` returns an
  error for it (Fiber's "got empty response").
- A second `c.JSON`/`c.Page` that the handler ignores is still logged (`90113`; the first answer stands).
- The client's address is not logged (it is personal data and nothing here needs it).
- The server logs `http.server.listening` (`address`) at `info` after `Start` binds and
  `http.server.stopped` at `info` after `Shutdown`; a serving failure after `Start` is
  `http.server.failed` at `error`.

### Bodies

`c.Decode(&v)`:

- The `Content-Type` media type must be `application/json` (parameters ignored, malformed ones too:
  when the header does not parse, the text before the first `;`, trimmed and lowercased, is the type,
  so `application/json; charset=` is accepted).
- At most `BodyLimit` bytes are read; one more is `Too large` with metadata
  `{"maxBytes": "<limit>"}` (public: the client can act on it).
- `encoding/json` with unknown fields refused, then nothing but whitespace may follow the value.
- Every failure is `ErrInvalidBody` (`400`) with one entry in `Fields`:

| Body | `Fields` |
|---|---|
| wrong or missing `Content-Type` | `{"body": "Expected application/json"}` |
| empty, or the value `null` (top level only; `{"bill":null}` is a body) | `{"body": "Required"}` |
| over the limit | `{"body": "Too large"}` + metadata `maxBytes` |
| not JSON, cut short | `{"body": "Malformed JSON"}` |
| an unknown field | `{"body": "Unknown field"}`; the name, cut to 64 bytes, is the context pair `field` (logs only) |
| a value of the wrong type | `{"<path>": "Wrong type"}` (`ship.city`, the path of the type's own names, cut to 64 bytes; never a map key, a slice index or the client's spelling), or `{"body": ...}` when the whole value is. That is json v1 (Go 1.26, or `GOEXPERIMENT=nojsonv2`), where a type that decodes itself adds its own path (`premium.amountMinor`). On json v2 (Go 1.27's default) no field is named and the key is always `body`: the decoder's `Field` is not a reliable path (lead engineer, 2026-12-05, after the exact-rule check JZ-1 to JZ-10) |
| more after the value | `{"body": "Trailing data"}` |

- An error that a field's own `UnmarshalJSON`/`UnmarshalText` returns as a fault is returned
  unchanged (a domain type may validate itself).
- `v` that is not a non-nil pointer is `ErrEncoding` (`500`): a bug.
- A key that repeats is accepted and the last one wins (`encoding/json`'s rule).
- The limit is detected by a flag the body reader sets when it is crossed, not by looking for
  `http.MaxBytesError` in the decoder's error, so how a decoder wraps its errors cannot hide it.
- `encoding/json` matches names case-insensitively, so `{"NAME": ...}` fills `Name` tagged `name`;
  strictness here is "nothing unknown", not "exact case" (`encoding/json/v2` would fix it; not now).

### Update masks

`c.UpdateMask(&req)`, called after `c.Decode(&req)`, is the fieldmask design's four steps:

1. The `updateMask` query parameter, refused over **1024 bytes** before parsing (`ErrInvalidParameter`,
   `{"updateMask": "Too long"}`), so fieldmask's fault, which lists every bad path, stays bounded.
2. `fieldmask.Parse`; its `91601` is returned unchanged (malformed paths, `400`).
3. An empty mask (absent, `""`, `","`): `ErrInvalidParameter`, `{"updateMask": "Required"}`.
4. `mask.Keep(&req)`, its fault unchanged (`91601` unknown paths, `400`; `91602`/`91603` are bugs,
   `500`); the mask is returned and the handler, or the use case given it, asks `Covers`.

**A covered path under a nil parent.** With the mask `bill.city` and a body without `bill`, `Keep`
leaves `req.Bill` nil (fieldmask keeps a nil pointer nil) and `Covers("bill.city")` is true: the
client asked to set `bill.city` and sent nothing, which in AIP-134 means "clear it". The rule for
`PATCH` request types: **nest value structs (`Bill address`), not pointers**, so the parent is always
there and `req.Bill.City` reads `""`, the clear. A pointer is for a type where "absent" must differ
from "empty", and that handler checks `nil` itself before reading under it. A test pins
that `UpdateMask` leaves a nil parent nil and does not panic; the package's doc states the rule.

### Query parameters

`c.QueryInt(name, def)`: absent or `""` is `def`; anything `strconv.Atoi` refuses is
`ErrInvalidParameter`, `{<name>: "Not an integer"}`. Ranges are the use case's.

### Access

- The `Authenticator` runs on every matched route (not on a `404`), before the route's middleware. It
  reads what it needs from `c` (`c.Header("Authorization")`); no credential is `nil, nil`
  (anonymous); a bad one is the project's fault (an `Unauthenticated` code of its own module), which
  is answered like any error. Without `WithAuthenticator` every caller is anonymous.
- A nil `Principal`, or one holding a nil pointer, map, slice, function or channel (`return lookup(token)`
  with a `*User` that is nil for "no credential"), is anonymous.
- `Authenticated()`: anonymous is `ErrUnauthenticated` (`401`).
- `Require(p)`: anonymous is `ErrUnauthenticated`; `!Principal().Can(p)` is `ErrPermissionDenied`
  (`403`, pair `permission`).
- `Principal` is an interface so the project decides the caller's shape: services put an `int64` user
  ID and permissions behind it, Atta a named token. A handler takes it back with a type assertion.
- Someone else's resource answers its own "not found" (errors.md): that is the use case's check, with
  the caller's ID in its input.

### Origins

- `Config.Origins` is a list of exact origins, `scheme://host[:port]`, no path, no `*`. `https://`
  always; `http://` only when the host is `localhost`, `127.0.0.1` or `[::1]` (development), so the
  rule needs no stage and production cannot be given an insecure origin. An origin written with its
  scheme's default port (`https://x:443`, `http://x:80`) is refused (`reason` `"default port"`): a
  browser never sends it, so the exact comparison could not match.
- **Preflight** (`OPTIONS` with `Origin` and `Access-Control-Request-Method`): an allowed origin gets
  `204` with `Access-Control-Allow-Origin: <origin>`,
  `Access-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE`,
  `Access-Control-Allow-Headers: Authorization, Content-Type`, `Access-Control-Max-Age: 600`,
  `Vary: Origin`; any other origin is `ErrCrossOrigin` (`403`).
- **Any request with an allowed `Origin`** gets `Access-Control-Allow-Origin` and
  `Access-Control-Expose-Headers: X-Request-ID, Retry-After, Location`. No
  `Access-Control-Allow-Credentials`: tokens travel in headers, not cookies.
- **`Vary: Origin` is on every answer** when `Config.Origins` is not empty, with or without an `Origin`
  header, so a cache never hands an answer without `Access-Control-Allow-Origin` to an allowed origin.
  It is added, not set: `Ctx.SetHeader("Vary", ...)` also adds, so a handler's own `Vary` keeps it.
- **Cross-site writes** (`POST`, `PUT`, `PATCH`, `DELETE`) are refused with `ErrCrossOrigin` when
  `Sec-Fetch-Site` is present and neither `same-origin` nor `none`, or when it is absent and `Origin`
  is present and its host differs from `Host`, unless `Origin` is allowed. A request with neither
  header (the CLI, curl, another service) passes. This is the rule of Go's
  `http.CrossOriginProtection`, written here because the engine is not `net/http`.
- Behind a proxy that rewrites `Host`, the `Origin`-versus-`Host` fallback refuses writes from
  browsers that send no `Sec-Fetch-Site`: the proxy must keep the client's `Host`.
- The fault's pair `origin` is cut to 256 bytes.

### Client address

`c.ClientIP()` is the peer's IP. When the peer is in `TrustedProxies` (IPs or CIDR prefixes), it
walks `X-Forwarded-For` (every header line, in order) from the right and is the first entry that is
not in `TrustedProxies` either, written as an IP or as `ip:port`; when every entry is trusted it is
the leftmost. An entry that cannot be read, reached before any untrusted one, gives the peer; entries
to the left of the answer are never looked at, so a client's junk cannot hide an address (a client
controls only what is left of what the proxy appended). IPv4-mapped IPv6 reads as IPv4; a request with
no connection (`srv.Test` with `http.NewRequest`) has `""`.

### Health

`GET /health` answers `200 {"data":{"status":"ok"},"error":null}`. `GET /ready` runs every
`WithReadyCheck` in the order given, with the request's context; the first failure is
`fault.Wrap(err, ErrNotReady, "check", name)` (`503`, sent as `10 Unavailable`), else the same answer
as `/health`. Neither runs the Authenticator.

### Lifecycle

- `New` validates `cfg` (below) and returns a server with nothing bound.
- `Start` binds `Address` synchronously, so a taken port is an error at once (`ErrListen`, pair
  `address`, wrapping the cause), then serves in a goroutine. Calling it twice panics.
- `Shutdown(ctx)` stops accepting, waits for requests in flight until `ctx`'s deadline or
  `ShutdownTimeout`, whichever comes first; past it, it closes every connection and returns
  `ErrShutdownTimeout` (pair `timeout`: the bound waited; pair `reason` `"context ended"` instead
  when `ctx` was cancelled or had ended already and nothing was waited). After a forced close it
  returns once serving has stopped, not once the handlers have: one that ignores its context may
  still be running. Before `Start`, it returns `nil`.
- `Run(ctx)` is `Start`, then waits for `ctx` to end (a program passes
  `signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)`) or for serving to fail, then
  `Shutdown` with a fresh context; it returns `nil` on a clean stop. This is the whole lifecycle
  without fx; `fxhttpserver` will call `Start` and `Shutdown` from fx hooks.
- The engine's read timeout also bounds reading headers: the headers get `min(5s, ReadTimeout)` and
  the body the whole `ReadTimeout` from the end of the headers (fasthttp has no header timeout of its
  own, so its `ReadTimeout` is set to the short bound and its `HeaderReceived` answers with the whole),
  and the headers are at most 64 KiB (fasthttp's `ReadBufferSize`); `0` in `Config` means the
  default, not "none".

### Config checks

`New` refuses (`ErrInvalidConfig`, pairs `setting` (the `yaml` key) and `reason`, never the value): an
origin that is not as above (`reason`: `"not scheme://host[:port]"`, `"wildcard"`, `"default
port"`, `"http outside loopback"`); a trusted proxy that is neither an IP nor a CIDR prefix (`"not an IP or CIDR
prefix"`); a negative `BodyLimit` or timeout (`"negative"`).

## Engine: Fiber

The founder chose Fiber v3 (2026-11-29) after the benchmark below; the package was first built and
merged on `net/http`, and only `engine.go` changed to move it. The API above holds for either engine.
Only `engine.go` imports Fiber and fasthttp (`httpserver/go.mod` requires both); other files may use `http.StatusX`
constants, `http.ErrAbortHandler` and `Test`'s signature.

| Concern | On Fiber v3 |
|---|---|
| Routing | `app.Add` with routes sorted by shape (fewest `{}` first) so literal-first holds; `{id}` written `:id`; `StrictRouting`, `CaseSensitive`, `DisableHeadAutoRegister`. Every route handler and Fiber's `ErrorHandler` call the chain, so the route is the one Fiber matched (none for 404 and 405, whose `Allow` header is removed) |
| Param | `c.Params`, percent-decoded by the exchange (`UnescapePath` off: with it on, an encoded slash would split a segment before routing) |
| Strings kept after the handler | `Immutable` off; the exchange copies every string it hands out (method, path, header, query, param, header lines) |
| Path | read from `OriginalURL`, still escaped (an absolute-form target, `GET http://host/path`, has its scheme and authority removed): Fiber's `Path()` is already cleaned of `..`, `.` and `//`, which the chain's unclean check must see |
| Body limit | Fiber's `BodyLimit` is the limit plus 256 KiB (clamped, so a huge limit cannot overflow into Fiber's 4 MiB default); the exact limit is enforced where the body is read (the body is read raw, so a `Content-Encoding` is never inflated); a refusal past the margin goes through the chain as `90102` |
| Server settings | `WriteTimeout`, `IdleTimeout` from `Config`; `ReadTimeout` is `min(5s, Config.ReadTimeout)` for the headers and, through `HeaderReceived`, the whole `Config.ReadTimeout` for the body; `ReadBufferSize` 64 KiB bounds the headers; `SecureErrorLogMessage` on; fasthttp's logger is silent and Fiber's package logger is sent to `io.Discard`; no startup message |
| Peer | the connection's `RemoteAddr` (not `c.IP()`, which a proxy header can rewrite); the unspecified `0.0.0.0:0` of `Test`'s in-memory connection is no address, so `ClientIP` is `""` there |
| `Test` | `app.Test(req, fiber.TestConfig{Timeout: 0})` |
| Shutdown | `app.ShutdownWithContext(ctx)`, then, when it returns an error, every accepted connection closed and the handlers' contexts cancelled (fasthttp only stops waiting) |
| Panics | the chain recovers a handler's panic into a `500`; anything that still leaves it cuts the connection and is not re-panicked, because fasthttp does not recover a panic and it would end the program |

### What Fiber cannot do

What `net/http` did and the Fiber build does not; each has its test changed or removed.

- **A client that hangs up does not cancel the handler's context** (`disconnect_cancels: no`). The
  handler's context ends at its deadline (`WriteTimeout` less a margin) or when a shutdown past its
  deadline cuts the connections. The `499` "client left" path stays in the code (it answers a
  cancelled context), but a hang-up cannot reach it, so its two tests were removed:
  `TestHandlerContext_ClientGone_Is499Warn` and `TestClientHangsUp_Logs499Warn`. A handler whose
  work should stop when nobody waits for it needs its own bound.
- **An over-limit answer can be lost on the wire** when the body is more than 256 KiB past the limit
  (12 of 20 delivered at twice the limit in the benchmark): fasthttp refuses the request after the
  headers and closes the connection with the rest unread. Inside the margin the answer is always
  delivered (`TestBodyLimit_OverTheWire`, unchanged). What is guaranteed beyond it is the server's
  answer and its single `warn` line (`TestBodyLimit_FarPastTheLimit_RefusedAndLoggedOnce`, which
  accepts a transport error as the client's side). `Test` returns fasthttp's refusal as an error.
- **`http.ErrAbortHandler`** is `net/http`'s convention. On Fiber it closes the connection without
  an answer and logs `http.request.aborted`, and nothing is re-panicked; `srv.Test` returns an error
  instead of panicking (`TestPanic_AbortHandler_IsNotAnswered` and `..._IsLoggedAsAborted` now pin
  that).
- **A method token Fiber does not know** (`FOO`) is answered `501` in plain text before the chain,
  where `net/http` passed every method to it (`TestRoutes_UnknownMethodToken_AnsweredByTheEngine`).
  The methods Fiber knows and the package does not serve (`HEAD`, `OPTIONS`, `TRACE`) still get the
  envelope's `404`.
- **The body limit's refusal comes before routing**: a body more than 256 KiB past the limit, sent
  to a path that does not exist, gets the `400` (`90102`) and not the `404`, since fasthttp reads the
  body before any handler.
- **Modules:** 17 in a program's build against 1 for `net/http`; the cost of the choice, recorded.

## Benchmark: choosing the engine

`tests/bench/httpserver/` (its own module, holding both candidates) builds the same server on each:
the shipped chain written once against two small adaptors (request ID, security headers,
log-and-answer with a JSON `slog` handler on
`io.Discard` at `info`, recovery), `encoding/json` for both directions, strict decode, buffered single
write with `Content-Length`, each engine in the configuration that passes the gates and with the routing the package would ship
(for Fiber, routes registered most specific first; for both, unclean paths answered by the chain).
The envelope's numbers are written by the bench itself; it does not import `fault`. Requests go
over loopback TCP from a hand-rolled keep-alive client (one connection per goroutine) that checks the
status and the body's length on every iteration, so a wrong answer cannot win; an in-memory test
would compare Fiber's parser with no parser at all.

- **Gates** (a candidate that fails one is out): (1) `envelope_everywhere`: an unknown path, a wrong
  method, `/orders//1`, `/orders/../orders/1`, a panic and an over-limit body sent over the wire each
  answer the envelope with `90101`/`90101`/`90101`/`90101`/`12`/`90102`, never a redirect; (2) `strings_stable`: a path parameter, query value and header kept
  by 200 handlers are unchanged after all 200 requests; (3) `literal_beats_param`, registered
  parameter-first; (4) `param_decoded`: `/echo/a%20b` gives `a b`; (5) `graceful_shutdown`: a request
  in flight finishes `200` and new connections are refused; (6) `shutdown_deadline`: a 5 s handler
  and a 100 ms deadline return an error within 1 s; (7) `in_memory_test`: the in-memory call answers
  like the wire.
- **Findings** (reported, never ruling out): `disconnect_cancels` (a handler's context ends within
  1 s of the client closing its connection) and `modules` (the module count a program importing only
  that candidate's server compiles).
- Gates and findings are logged lines (`gate <engine> <name>: pass|FAIL <why>`), not test failures,
  under `TestGates`, as `just bench` expects.
- **Benchmarks:** `GetJSON` (`GET /orders/42`, a 5-field order), `PostJSON` (`POST /orders`, a
  ~300-byte body decoded strictly and echoed `201`), `ErrorPath` (`GET /orders/0`, a `NotFound`
  fault through the chain, `404`, a `warn` line), each serial and under `b.RunParallel`.
- **The winner** passes every gate and has the lowest geometric mean of the median `ns/op`
  (`-count 5`) of the three parallel benchmarks. Within 10% the candidates tie and the tie goes to
  fewer modules, that is `net/http`. If both fail a gate, stop and ask the founder.

### Results

Run 2026-11-29 with `just bench httpserver` (`tests/bench/httpserver`). Apple M5 (10 cores), 16 GiB,
macOS 27.0.1 (Darwin 27.0.0), `go1.26.0 darwin/arm64`, Fiber `v3.7.0` (fasthttp `v1.78.0`), the
standard library's `net/http` of that Go. The client and the server share the machine, so absolute
numbers are for comparison only. `go test -bench ./...` runs the two packages one after the other
(the `go` command forces benchmarks to run in series), so the engines never share the CPU.

**Gates** (the same lines under `TestGates`, with the final settings below):

```text
gate fiber envelope_everywhere: pass           gate nethttp envelope_everywhere: pass
gate fiber strings_stable: pass                gate nethttp strings_stable: pass
gate fiber literal_beats_param: pass           gate nethttp literal_beats_param: pass
gate fiber param_decoded: pass                 gate nethttp param_decoded: pass
gate fiber graceful_shutdown: pass             gate nethttp graceful_shutdown: pass
gate fiber shutdown_deadline: pass             gate nethttp shutdown_deadline: pass
gate fiber in_memory_test: pass                gate nethttp in_memory_test: pass
```

**Findings:**

| Finding | Fiber | net/http |
|---|---|---|
| `disconnect_cancels` (the handler's context ends within 1 s of the client closing) | **no** (`Ctx.Context()` is `context.Background()` unless set; a handler is not told within 1 s) | yes |
| `modules` (modules compiled by a program that starts only that server, the bench's own module counted) | 17 | 1 |
| `over_limit_delivery`, a body 1 byte over the limit: the answer the engine sent / the answer Go's `http.Client` received, of 20 | 20 / 20 | 20 / 20 |
| the same, a body twice the limit | 20 / **12** (4 to 8 of 20 lost across runs) | 20 / 20 |

`disconnect_cancels: no` is a recorded finding, not a gate (founder). Over-limit delivery: fasthttp
refuses a body past `BodyLimit` after reading the headers and closes the connection with the rest
unread; the operating system then resets it, and Go's client, still writing, can lose the `400`
that was sent. With Fiber's own `BodyLimit` set to exactly the limit, `envelope_everywhere` failed
on 3 to 7 of its 10 attempts for this reason (the answer was on the wire 30 of 30 times with a client
that reads while it writes). Allowing the server 256 KiB past the limit, and refusing in the chain,
makes the gate pass, the slack `net/http` is documented to drain before it closes; but it only moves
the point where the reset happens: at twice the limit Fiber still loses answers and `net/http` does
not.

**Each gate can fail** (checked before trusting a pass): with Fiber's `Immutable` off and no
copying, `strings_stable` fails (`187 of 200 kept triples changed, e.g. ["v8" "q6" "k6"]`); with the
unclean-path check removed, `envelope_everywhere` fails on `net/http` (`status 307, want 404
(Location "/orders/1")`) and on Fiber (`dot-dot segment: status 200, want 404`).

**Benchmarks**: median of `-count 5`, over two runs (so 10 samples each). `Parallel` is `b.RunParallel`
on 10 goroutines, one keep-alive connection each. `Fiber (copy)` is Fiber with `Immutable` off and
the adaptor cloning every string it returns (the `strings_stable` gate passes either way).

| Benchmark | net/http ns/op | Fiber ns/op | Fiber (copy) ns/op | net/http B/op, allocs | Fiber B/op, allocs | Fiber (copy) B/op, allocs |
|---|---|---|---|---|---|---|
| `GetJSON` serial | 28902 | 23406 | 23286 | 2825, 35 | 345, 9 | 314, 7 |
| `GetJSON` parallel | 11688 | 10534 | 10677 | 2834, 35 | 347, 9 | 316, 7 |
| `PostJSON` serial | 32902 | 28216 | 28226 | 5077, 64 | 2769, 34 | 2368, 31 |
| `PostJSON` parallel | 12701 | 11016 | 10876 | 5069, 64 | 2778, 34 | 2376, 31 |
| `ErrorPath` serial | 29140 | 23498 | 23394 | 2774, 36 | 297, 11 | 266, 9 |
| `ErrorPath` parallel | 11555 | 10932 | 10308 | 2784, 36 | 299, 11 | 268, 9 |

**Scores** (geometric mean of the three `Parallel` medians, ns/op): net/http **11971**, Fiber
**10825**, Fiber (copy) 10618. Per run, net/http over Fiber: 1.116 and 1.101 (final settings); 1.109
and 1.133 in two earlier runs with the over-limit slack not yet in place. Fiber's per-run scores
move by up to 5% between runs (single samples of one benchmark vary by up to 30%), so the gap is
real but its size is not known to better than a point or two.

**The rule's reading.** "Within 10%" is read two ways: as the time the faster saves, against the
slower's (`(slow - fast) / slow < 10%` ties), or as the slower being within 10% of the faster
(`slow <= 1.10 x fast`). Fiber in `Immutable` mode saves `(11971 - 10825) / 11971 = 9.6%`, which ties
under the first reading and loses by six tenths of a point under the second. Fiber in copy mode
(`Immutable` off, the strings copied by the adaptor), which also passes every gate, scores 10618 and
saves `(11971 - 10618) / 11971 = 11.3%`: net/http is 1.127 times slower, **outside the band under
both readings**. The benchmark's rule, applied as written to the best Fiber configuration, picks
Fiber.

**Winner: `net/http`, a ruling of the controller, not the rule's result.** Where the findings differ
the engines are not equal, and the controller chose `net/http` on them, overriding a narrow Fiber win:
one module instead of 17 in a program's `go.sum`, a handler's context that ends when the client
leaves (Fiber's does not), and over-limit answers that arrive at twice the limit too (20 of 20 against
12 of 20). Fiber's gain is in allocations (up to 8 times fewer bytes per request, 1.8 times on the
300-byte `POST`) and 9 to 11% of the time of a request that is already 12 µs over loopback. **The
founder chose Fiber (2026-11-29)**, valuing the gain over those findings; the switch is recorded in
"Engine: Fiber" above, with what the choice costs. The API hid the engine, so only `engine.go`
changed.

**Settings that passed the gates**

| | `net/http` (not chosen; the first build) | Fiber v3.7.0 (chosen by the founder; the benchmark's adaptor) |
|---|---|---|
| Server | `http.Server{ReadHeaderTimeout: 5s, ReadTimeout: 15s, WriteTimeout: 30s, IdleTimeout: 60s}`; its `ErrorLog` discarded | `fiber.Config{StrictRouting, CaseSensitive, DisableHeadAutoRegister, Immutable: true, ReadTimeout: 15s, WriteTimeout: 30s, IdleTimeout: 60s}`; `UnescapePath` off (the adaptor decodes each parameter itself). The package ships the benchmark's "copy" mode instead (`Immutable` off, the exchange clones each string), plus `ReadBufferSize` 64 KiB |
| Routing | `http.ServeMux` with `METHOD /a/{id}` patterns; `mux.Handler(r)` asked first, so an unmatched or wrong-method request is answered by the chain, never by the mux | `app.Add` with routes sorted most specific first (fewest `{}`), `{id}` written `:id`; `ErrorHandler` sends Fiber's 404, 405 and 413 through the chain |
| Unclean paths (`//`, `.`, `..`) | the chain refuses them before the mux can answer `307` | the chain refuses them from `OriginalURL`, since `Path()` is already normalized (without this a `..` path reached the handler) |
| Body limit | `http.MaxBytesReader` at the exact limit | `BodyLimit` = limit + 256 KiB (see over-limit delivery); the exact limit is enforced where the body is read |
| Test | the handler on an `httptest.ResponseRecorder` | `app.Test(req, fiber.TestConfig{Timeout: 0})` (no timeout) |
| Serve, stop | `Serve(ln)`; `Shutdown(ctx)`, then `Close()` when it returns an error | `Listener(ln, ListenConfig{DisableStartupMessage: true})`; `ShutdownWithContext(ctx)`, then every accepted connection closed when it returns an error, because fasthttp only stops waiting |

## Fault codes

Module `901`, added to `docs/ERRORS.md` (`### 901 httpserver`).

| Code | Var | Kind | Message | Details |
|---|---|---|---|---|
| `90101` | `ErrRouteNotFound` | `NotFound` | Route not found | pairs `method`, `path` (≤ 256 bytes) |
| `90102` | `ErrInvalidBody` | `InvalidArgument` | The request body is invalid | `Fields` as in "Bodies"; metadata `maxBytes` when too large; pair `field` (≤ 64 bytes) for an unknown field |
| `90103` | `ErrInvalidParameter` | `InvalidArgument` | A request parameter is invalid | `Fields{<parameter>: "Required" \| "Too long" \| "Not an integer"}` |
| `90104` | `ErrUnauthenticated` | `Unauthenticated` | Authentication required | |
| `90105` | `ErrPermissionDenied` | `PermissionDenied` | Permission denied | pair `permission` |
| `90106` | `ErrCrossOrigin` | `PermissionDenied` | Cross-origin request refused | pair `origin` (≤ 256 bytes) |
| `90107` | `ErrNotReady` | `Unavailable` | The service is not ready | pair `check`; wraps the check's error |
| `90108` | `ErrPanic` | `Internal` | A handler panicked | pairs `panic`, `stack` |
| `90109` | `ErrEncoding` | `Internal` | A value cannot be encoded or decoded as JSON | pair `type`; wraps the `encoding/json` error |
| `90110` | `ErrInvalidConfig` | `InvalidArgument` | Invalid HTTP server setting | pairs `setting`, `reason` |
| `90111` | `ErrListen` | `Internal` | Cannot listen on the address | pair `address`; wraps |
| `90112` | `ErrShutdownTimeout` | `DeadlineExceeded` | The server did not stop in time | pair `timeout` (the bound waited), or `reason` when the context had already ended |
| `90113` | `ErrAlreadyAnswered` | `Internal` | The request is already answered | |

`90101`–`90106` reach clients as they are; `90107`–`90109` reach them as `10` or `12`; `90110`–`90112`
are startup and shutdown errors that never reach a client; `90113` is a handler bug (a second `c.JSON` or `c.Page` after an answer; the first answer stands, the fault is logged).

## Files

```text
httpserver/go.mod          module go.g3deon.com/pkgs/httpserver, go 1.26.0; requires fault, fieldmask
                           (replace ../fault, ../fieldmask until tagged) and Fiber v3.7.0
httpserver/doc.go          the package's doc comment and its usage block (see "Examples")
httpserver/faults.go       the thirteen codes
httpserver/config.go       Config, its defaults and checks
httpserver/server.go       Server, New, options, Group, Routes, Test
httpserver/router.go       Router, Handler, Middleware, patterns and precedence
httpserver/ctx.go          Ctx: reading the request, ClientIP, CorrelationID, Principal
httpserver/answer.go       JSON, Page, the envelope, statuses by kind, error answers
httpserver/chain.go        request ID, security headers, log-and-answer, recovery
httpserver/decode.go       Decode, UpdateMask, QueryInt
httpserver/access.go       Principal, Authenticator, Authenticated, Require
httpserver/origins.go      CORS and cross-site writes
httpserver/health.go       /health, /ready
httpserver/lifecycle.go    Start, Addr, Shutdown, Run
httpserver/engine.go       the only file that imports the engine
tests/units/httpserver/    its own module (logs through logger.New): helpers_test.go, config_test.go, routes_test.go,
                           answers_test.go, logs_test.go, decode_test.go, mask_test.go,
                           access_test.go, origins_test.go, health_test.go, example_test.go
tests/integration/httpserver/  its own module, //go:build integration: lifecycle_test.go
                           (shutdown, the body limit over the wire, strings across keep-alive requests),
                           client_ip_test.go (a real listener on 127.0.0.1:0)
tests/bench/httpserver/    its own module: benchkit/, nethttp/, fiber/, probe/ (one tiny server per engine)
docs/ERRORS.md             the 901 section
docs/CONVENTIONS.md        the examples rule (created if missing); docs/README.md links it
```

Lifecycle, the body limit over the wire and the client address need a socket, so they are
integration tests (the unit suite touches no network); everything else runs in memory through
`srv.Test`. No `httpserver/httpservertest` package: `Test` needs the server's engine, so it is a
method, and there is no fake to offer.

## Examples (a rule for `docs/CONVENTIONS.md`)

pkg.go.dev shows only examples in the package's own folder, and pkgs keeps every test, examples
included, in `tests/`. Proposed rule, written into `docs/CONVENTIONS.md` by the plan's last task:

> Runnable examples live in `tests/units/<package>/example_test.go` (`Example`,
> `Example_<case>`, `Example<Type>_<Method>`), with `// Output:` whenever the output is
> deterministic, and run with the unit suite, so they cannot rot. pkg.go.dev cannot show them, so
> each package's `doc.go` carries one usage block of its main path, copied from its `Example`
> function, and names `tests/units/<package>/example_test.go`. A change to the `Example` changes the
> block in the same commit; a reviewer checks the two read alike.

`fault`, `fieldmask` and `logger` already follow it except for naming the example file; bringing them
in line is a one-line change each, left to whoever touches them next.

## Not in the first release

`httpserver/fxhttpserver` (an fx module: the `Server` as a provided value, `Start`/`Shutdown` on fx's
lifecycle, `AsRoute` to group handlers) and `httpserver/otelhttpserver` (a server span per request
named after the route pattern, `traceparent`, request metrics, `5xx` marking the span failed). Atta,
the first release's consumer, uses neither, so neither is built; each will be a module of its own so
`httpserver` never pulls in fx or OpenTelemetry. The chain leaves room: both wrap a `Middleware` or the
lifecycle calls that exist.

## Calls made by the lead engineer

- **Own `Ctx` and `Handler func(*Ctx) error`**, the engine in one file; the guide's free functions
  (`JSON`, `Decode`, `CorrelationID`, `PrincipalOf`, `QueryInt`, `UpdateMask`) become methods of
  `Ctx`; `Fail` is not exported.
- **Statuses only from kinds:** a wrong method is `404` (`90101`), not `405`; an oversized body is
  `400` (`90102`, `maxBytes`), not `413`; a wrong `Content-Type` is `400`, not `415`.
- `JSON` panics outside 2xx (and on 204); `nil` with nothing written answers `204`; an error after
  the answer is only logged.
- Patterns `{name}` (Go's and OpenAPI's), strict trailing slash, `ServeMux`'s precedence, ambiguous
  or duplicate patterns panic, no registration after the first `Start`/`Test`, five methods only
  (no `HEAD`); an unclean request path is `90101`, never a redirect.
- Correlation ID: 32 hex characters from `crypto/rand`.
- `Principal` is an interface with `Can`; `Owner` dropped; the Authenticator runs on matched routes
  only; anonymous passes until a guard.
- Origins: `*` refused, `http://` only on loopback hosts, no credentials header, Go's
  cross-origin-protection rule; preflight answered before routing.
- `/health` and `/ready` built in at fixed paths.
- `Config` defaults (`:8080`, 1 MiB, 15 s / 30 s / 60 s, 10 s to stop), `yaml` keys in camelCase,
  zero means default.
- Logs: the route pattern, never the raw path; an unmatched path cut to 256 bytes; unknown field
  names to 64; origins to 256; the client's address never logged; health at debug.
- `updateMask` capped at 1024 bytes; PATCH types nest value structs (the nil-parent rule).
- `srv.Test` as a method, with `net/http`'s request and response types; `srv.Routes()` for the
  contract test.
- Lifecycle `Start`/`Addr`/`Shutdown`/`Run`, no fx; lifecycle and client-address tests are
  integration tests over loopback.
- The benchmark's gates, findings, scoring and tie rule (fewer modules, so `net/http`; overridden by
  the founder, who chose Fiber); disconnect
  cancellation is a finding, not a gate (question 1).
- No `Cache-Control` among the security headers (the guide lists five; a project adds it per route).
- Test modules define faults only in module `301` (`30101`–`30199`).
- The examples rule above.

## Questions for the founder

1. **Should a client that goes away cancel the handler's context, as a gate?** Answered: a finding,
   not a gate, and the founder chose Fiber, which does not cancel it. If Atta runs a model call inside
   a request, the call needs its own bound; if runs are started and then polled (likely, since a run
   waits for approvals), it does not matter.
2. **Atta's job upload (SRV-5): JSON or the raw file?** As designed, a job file travels as a string
   inside a JSON body (`c.Decode`), within `BodyLimit`. A raw upload would add `c.Body() ([]byte,
   error)` (bounded the same way). Recommended: JSON, no `Body` until a caller needs bytes.
