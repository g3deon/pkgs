// Package httpserver is the HTTP edge of a G3deon program: routes, a JSON envelope, error answers
// decided by a fault's kind, one log line per request and security headers on every answer. A
// handler is a func(*Ctx) error that reads the request through the Ctx, answers with c.JSON or
// c.Page, and returns any error it gets; the engine underneath (Fiber v3, on fasthttp) is never named
// by a handler, so it can be replaced without touching one.
//
// # Every answer is an envelope
//
// A body is {"data": ..., "error": null} or {"data": null, "error": {"code", "fields", ...}}, and
// a page adds "meta": {"nextPageToken"}. A handler never picks a failure's status: it returns an
// error, and the kind of its fault picks it.
//
// An error carries the code (the fault's own number when it is expected, its kind's otherwise), plus
// "fields" and "metadata" when there are any, and no text: the frontend owns what a person reads and
// maps each code to it, so a message here would be a second source of truth. "message" and "debug"
// appear only with Config.DebugErrors, see "Debug errors".
//
// # The chain
//
// Every request, matched or not, goes through the same steps in this order: a generated request ID
// (the X-Request-ID answer header and the log's correlationID), the security headers, recovery of a
// panic, the origins step (CORS, and the refusal of a cross-site write), routing, the Authenticator
// (matched project routes only), the middleware of the route's groups (the first given runs
// outermost), the handler. The request's one log line is written after the answer, whatever happened.
//
// # Origins and credentials
//
// Config.Origins (env WEB_ORIGINS) is the exact list of browser origins allowed to read answers; a
// preflight from any other is refused (403, 90106) and a cross-site write from one is too. A preflight
// allows the headers Authorization and Content-Type, plus those named in Config.AllowHeaders (env
// HTTP_CORS_HEADERS, yaml allowHeaders), such as the X-CSRF-Token a single-page app sends: each must
// be a header name (RFC 9110's token), never "*", and a name already in the list is left out.
//
// Config.Credentials (env HTTP_CORS_CREDENTIALS, yaml credentials, off by default) is for a browser app
// on another origin that calls with cookies (fetch with credentials "include"). Every answer to a
// listed origin, preflight and error answers included, then carries Access-Control-Allow-Credentials:
// true, next to the origin itself in Access-Control-Allow-Origin, never "*". An origin not listed, and
// a request with no Origin, get neither. It needs Origins: New refuses it without any (setting
// credentials). A cookie crosses origins only inside one site, so keep the app and the API on
// subdomains of the same domain, set the cookie HttpOnly, Secure and SameSite=Lax or Strict, and have
// a CSRF check, with its header in AllowHeaders, on every cookie-authenticated write.
//
// # Status by kind
//
// The body's code is the fault's own number when its kind is the caller's doing (an expected
// fault), and the kind's number otherwise, so nothing from the inside leaves the server (with
// Config.DebugErrors off, its default; see Debug errors):
//
//	NotFound                      404
//	InvalidArgument               400
//	AlreadyExists, Aborted        409
//	Unauthenticated               401
//	PermissionDenied              403
//	FailedPrecondition            422
//	ResourceExhausted             429
//	Canceled                      499 (but a context a shutdown cut, below, writes nothing)
//	DeadlineExceeded              504
//	Unavailable                   503
//	Unimplemented                 501
//	anything else, and a panic    500
//
// A wrong method, an unclean path and an oversized body are answered by the same rule: 404, 404
// and 400, never 405 or a redirect, and never 413 unless a route asked for its own limit (below);
// Status is the one way a handler picks 413 or 415, for the fault it returns.
//
// The one exception is a request the engine refuses before the chain sees it: a malformed request
// line or header is answered by Fiber itself with a plain-text 400, headers over 64 KiB with a
// plain-text 431, a method it does not know with 501, a request that is not read within the time
// allowed with 408. Those texts are fixed and never quote the request. They are not envelopes and are
// not logged. A body more than 256 KiB past Config.BodyLimit is refused by the engine too, but the
// chain answers it like any body over the limit (400, 90102, one log line, the origins step, as
// the POST that was sent, even when the body was chunked); the engine then closes the connection with
// the rest of the body unread, so a client that is still sending may get a reset and lose the answer.
// A body inside that margin is always answered. The refusal comes before routing: a huge body sent to
// a path that does not exist gets that 400, not a 404.
//
// # Bodies that are not JSON
//
// A route that takes bytes (a file upload) opts in to a limit of its own with Router.BodyLimit (and
// Group, which passes it on): the route's limit replaces Config.BodyLimit for it, and no other route
// changes. The engine's cap is raised for those routes alone (by the same 256 KiB margin), so every
// other route keeps Config.BodyLimit and its 400 with 90102. The body is BUFFERED, not streamed: up to
// the route's limit it is held in memory before the chain runs, so it is read before the guards of the
// route have said yes. Size the limit for that, and rely on Config.ReadTimeout to bound a slow sender.
// A limit is 1 to math.MaxInt32 minus the margin; anything else panics at registration.
//
// Ctx.Body is the raw body as an io.Reader bounded by the route's limit (Config.BodyLimit on a route
// that asked for none); a read past the limit fails with ErrBodyTooLarge (90114) already marked 413,
// and Ctx.BodyExceeded says whether the body was over the limit. Ctx.Decode on such a route uses the
// route's limit too. The Content-Type is Ctx.Header("Content-Type"). A body past the limit and the
// margin is refused by the engine before it is read: that is the route's 413, with the caveat above
// that a client still sending may get a reset.
//
// Ctx.Stream answers a 2xx (not 204) with the bytes of a reader of a known size, with the headers the
// chain adds to every answer (security headers, request ID, CORS) and the one log line. The headers
// the handler wants (Content-Type, Content-Disposition) are set with Ctx.SetHeader before. The reader
// is read after the handler returns and closed if it is an io.Closer, so it must not depend on
// Ctx.Context, which ends with the handler. A failure while it is read cuts the connection: nothing
// can be answered by then.
//
// Status(err, 413) and Status(err, 415) mark a fault so that it is answered with that status instead
// of the one of its kind, in the normal envelope with the fault's own code. Only those two statuses are
// accepted (anything else panics), and only an expected fault honours the mark; an Internal one stays
// 500. Fault 90114, ErrBodyTooLarge, is the 413 of a route over its limit.
//
// # Time
//
// Ctx.Context ends a little before Config.WriteTimeout (a tenth of it, at most a second), on its own,
// so a handler is told when it has run out of its time. A handler that has answered nothing when its
// context ended is answered by the truth: 504 (an error in the log) for the deadline; an expected
// fault the handler returns itself still stands. The engine arms the write deadline when the handler
// returns, so an answer that is late still reaches the client.
//
// A request has Config.ReadTimeout to send its body, and at most five seconds of it (or all of
// ReadTimeout, when that is shorter) to send its headers.
//
// On this engine a handler's context ends only at that deadline or when a shutdown, past its own
// deadline, cuts the connections (then it is cancelled: 499, a warning, nothing written). A client
// that hangs up does not cancel it, because fasthttp does not tell a handler: work that should stop
// when nobody waits for it needs its own bound. A handler that ignores its context keeps running
// after the connection is cut, so every call it makes should take it.
//
// # Behind a proxy
//
// Behind a proxy that rewrites Host, a browser that sends no Sec-Fetch-Site has its Origin compared
// with the rewritten Host, so a write it makes from an origin the server does not list is refused as
// cross-site: configure the proxy to keep the client's Host. Ctx.ClientIP trusts an
// X-Forwarded-For header only from the proxies in Config.TrustedProxies, and reads it from the right.
//
// GET /ready runs every check on each request, with no credential: do not expose it to the public
// internet, or rate-limit it at the proxy.
//
// # Errors that carry fields
//
// An expected fault sends the Fields of the error it wraps too, because fault.FieldsOf walks the whole
// chain: wrapping an error that holds Fields in an expected fault of your own sends those fields to
// the client, so wrap only what may be seen.
//
// # Debug errors
//
// Config.DebugErrors (yaml "debugErrors", off by default) is for development. With it on, an expected
// fault's answer also carries "message", and an unexpected one carries its own code and message (not
// its kind's) and "debug", the whole err.Error(): pairs and causes, and for a panic its value and the
// goroutine's stack. Anyone who reaches the server reads it, without credentials: a URL or DSN in a
// cause with its password or key, a query, personal data in a pair, source paths in a stack. Turn it
// on from the development file only, keep such a server on the developer's machine (Address
// 127.0.0.1:8080, or in a container the published port: docker run -p 127.0.0.1:8080:8080), and treat
// staging, preview and tunnelled servers as production. New logs a warning (http.server.debug_errors) when it is on.
//
// It has no env tag, so config (which names variables by env tags only) reads no variable for it; a
// program that fills Config with autoenv.Load directly gets one derived from the field's name
// (HTTP_DEBUG_ERRORS under an HTTP section), which outranks the file. Requiring the stage too after
// config.Load keeps a production file copied from the development one from turning it on:
// cfg.HTTP.DebugErrors = cfg.HTTP.DebugErrors && cfg.Stage.IsDevelopment(). The status and
// Retry-After do not depend on it, and logs always have the full error.
//
// # Update masks
//
// A PATCH request type nests value structs (Bill address), not pointers: with the update mask
// "bill.city" and a body without "bill", UpdateMask leaves a nil *address nil while Covers("bill.city")
// is true, so a handler reading under the pointer must check it first. A value struct is always there
// and reads as the clear AIP-134 means.
//
// # Usage
//
// A program calls srv.Run(ctx), which serves until ctx ends and then lets the requests in flight
// finish; a test sends requests through srv.Test, which runs the same chain in memory.
//
//	log, err := logger.New(io.Discard, logger.Config{})
//	if err != nil {
//		panic(err)
//	}
//	srv, err := httpserver.New(httpserver.Config{Address: ":8080"}, log,
//		httpserver.WithAuthenticator(func(c *httpserver.Ctx) (httpserver.Principal, error) {
//			if c.Header("Authorization") == "Bearer secret" {
//				return caller{}, nil
//			}
//			return nil, nil // anonymous: a guard decides whether that is allowed
//		}))
//	if err != nil {
//		panic(err)
//	}
//	api := srv.Group("/api/v1", httpserver.Authenticated())
//	api.Post("/orders", func(c *httpserver.Ctx) error {
//		var in newOrder
//		if err := c.Decode(&in); err != nil {
//			return err
//		}
//		return c.JSON(201, in)
//	})
//
// Runnable examples: tests/units/httpserver/example_test.go.
package httpserver
