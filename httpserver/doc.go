// Package httpserver is the HTTP edge of a G3deon program: routes, a JSON envelope, error answers
// decided by a fault's kind, one log line per request and security headers on every answer. A
// handler is a func(*Ctx) error that reads the request through the Ctx, answers with c.JSON or
// c.Page, and returns any error it gets; the engine underneath (the standard library's net/http) is
// never named by a handler, so it can be replaced without touching one.
//
// # Every answer is an envelope
//
// A body is {"data": ..., "error": null} or {"data": null, "error": {"code", "message", ...}}, and
// a page adds "meta": {"nextPageToken"}. A handler never picks a failure's status: it returns an
// error, and the kind of its fault picks it.
//
// # The chain
//
// Every request, matched or not, goes through the same steps in this order: a generated request ID
// (the X-Request-ID answer header and the log's correlationID), the security headers, recovery of a
// panic, the origins step (CORS, and the refusal of a cross-site write), routing, the Authenticator
// (matched project routes only), the middleware of the route's groups (the first given runs
// outermost), the handler. The request's one log line is written after the answer, whatever happened.
//
// # Status by kind
//
// The body's code is the fault's own number when its kind is the caller's doing (an expected
// fault), and the kind's number otherwise, so nothing from the inside leaves the server:
//
//	NotFound                      404
//	InvalidArgument               400
//	AlreadyExists, Aborted        409
//	Unauthenticated               401
//	PermissionDenied              403
//	FailedPrecondition            422
//	ResourceExhausted             429
//	Canceled                      499
//	DeadlineExceeded              504
//	Unavailable                   503
//	Unimplemented                 501
//	anything else, and a panic    500
//
// A wrong method, an unclean path and an oversized body are answered by the same rule: 404, 404
// and 400, never 405, a redirect or 413.
//
// # Behind a proxy
//
// Behind a proxy that rewrites Host, a browser that sends no Sec-Fetch-Site has its Origin compared
// with the rewritten Host, so a write it makes from an origin the server does not list is refused as
// cross-site: configure the proxy to keep the client's Host. Ctx.ClientIP trusts an
// X-Forwarded-For header only from the proxies in Config.TrustedProxies.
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
