// Package httpserver is the HTTP edge of a G3deon program: routes, a JSON envelope, error answers
// decided by a fault's kind, one log line per request and security headers on every answer. A
// handler is a func(*Ctx) error that reads the request through the Ctx, answers with c.JSON or
// c.Page, and returns any error it gets; the engine underneath (the standard library's net/http) is
// never named by a handler, so it can be replaced without touching one.
package httpserver
