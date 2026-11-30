// Package httpserver is the HTTP edge of a G3deon program: routes, a JSON envelope, error answers
// decided by a fault's kind, one log line per request and security headers on every answer. A
// handler is a func(*Ctx) error that reads the request through the Ctx, answers with c.JSON or
// c.Page, and returns any error it gets; the engine underneath (the standard library's net/http) is
// never named by a handler, so it can be replaced without touching one.
//
// Behind a proxy that rewrites Host, a browser that sends no Sec-Fetch-Site has its Origin compared
// with the rewritten Host, so a write it makes from an origin the server does not list is refused as
// cross-site: configure the proxy to keep the client's Host.
//
// A PATCH request type nests value structs (Bill address), not pointers: with the update mask
// "bill.city" and a body without "bill", UpdateMask leaves a nil *address nil while Covers("bill.city")
// is true, so a handler reading under the pointer must check it first. A value struct is always there
// and reads as the clear AIP-134 means.
package httpserver
