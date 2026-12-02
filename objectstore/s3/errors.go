package s3

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/minio/minio-go/v7"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// ctxFault is nil while ctx is live, and otherwise the fault for how it ended, wrapping the
// context's own error. args are the call's pairs (op, then key or prefix).
func ctxFault(ctx context.Context, args ...any) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, objectstore.ErrTimeout, args...)
	default:
		return fault.Wrap(err, objectstore.ErrCanceled, args...)
	}
}

// callPairs are the pairs every fault of a call carries: its op, and what it was about (k is "key" or
// "prefix"; "" for none, which is Open's).
func callPairs(op, k, v string) []any {
	if k == "" {
		return []any{"op", op}
	}
	return []any{"op", op, k, v}
}

// errNotS3Answer is the cause of a fault whose answer was not an S3 error document.
var errNotS3Answer = errors.New("the answer was not an S3 error document")

// errHeadAnswer is the cause of a fault whose request was a HEAD: its answer has no body, so there is
// no store code to tell, and the library's code and message for it are its own inventions.
var errHeadAnswer = errors.New("the answer to a HEAD request has a status and no body")

// isHead is whether op is made with a HEAD request: Stat's, and Open's check of the bucket.
func isHead(op string) bool { return op == "Stat" || op == "Open" }

// storeFault is the one place the library's error becomes a fault. The context's own fault wins over
// anything the store said (a request that fails because the context ended says "canceled" in the
// library's words), then the design's table by the store's error code and status. None of the
// library's error texts holds the secret, and the three that could echo or invent something are
// dropped: a key the store refuses, a body that is not an S3 error document (see notS3Document), and
// the code and message the library makes up for an answer to a HEAD request, which has no body: only
// its status is known, so a HEAD is mapped by status alone.
func storeFault(ctx context.Context, err error, op, k, v string) error {
	args := callPairs(op, k, v)
	if cerr := ctxFault(ctx, args...); cerr != nil {
		return cerr
	}
	var resp minio.ErrorResponse
	errors.As(err, &resp)
	code, status := resp.Code, resp.StatusCode
	cause := err
	if isHead(op) && status != 0 {
		code, cause = "", errHeadAnswer
	} else if notS3Document(resp) {
		// What the library took for a code is the status line, and its message is the body.
		code, cause = "", errNotS3Answer
	}

	// What the server answered, when it did: fault keeps the key "code" for its own number and would
	// store that pair as "!code", so the store's code is "errorCode".
	answer := args
	if code != "" {
		answer = append(slices.Clone(answer), "errorCode", code)
	}
	if status != 0 {
		answer = append(slices.Clone(answer), "status", status)
	}
	switch {
	case refusedKey(code):
		argument := "key"
		if k == "prefix" {
			argument = "prefix"
		}
		return fault.New(objectstore.ErrInvalidKey, "argument", argument, "reason", "Refused by the store")
	case notFound(code, status) && (op == "Stat" || op == "Get"):
		// Get's and Stat's own request: a Read never says a key is missing, since Get already did.
		return fault.Wrap(cause, objectstore.ErrNotFound, "key", v)
	case accessDenied(code, status):
		return fault.Wrap(cause, objectstore.ErrAccessDenied, answer...)
	case unavailable(err, code, status):
		return fault.Wrap(cause, objectstore.ErrUnavailable, answer...)
	}
	return fault.Wrap(cause, objectstore.ErrStorage, answer...)
}

// notS3Document is an answer that was not an S3 error document: for a body it cannot parse, minio-go
// sets the code to the HTTP status line ("400 Bad Request") and the message to up to 1 KiB of the body,
// which a proxy's page may fill with anything, request headers included.
func notS3Document(resp minio.ErrorResponse) bool {
	return resp.StatusCode != 0 && strings.HasPrefix(resp.Code, strconv.Itoa(resp.StatusCode)+" ")
}

// isNotFound is a store saying the key is not there, in the answer to a request with a body (Delete's).
func isNotFound(err error) bool {
	var resp minio.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	return notFound(resp.Code, resp.StatusCode)
}

// notFound is a store saying the key is not there: its code, or a 404 that came with none.
func notFound(code string, status int) bool {
	return code == "NoSuchKey" || code == "NotFound" || (status == http.StatusNotFound && code == "")
}

func refusedKey(code string) bool {
	switch code {
	case "KeyTooLongError", "InvalidObjectName", "XMinioInvalidObjectName", "XMinioInvalidResourceName":
		return true
	}
	return false
}

func accessDenied(code string, status int) bool {
	switch code {
	case "AccessDenied", "SignatureDoesNotMatch", "InvalidAccessKeyId", "ExpiredToken", "InvalidToken":
		return true
	}
	return status == http.StatusUnauthorized || status == http.StatusForbidden
}

// unavailable is a store that is down, overloaded or unreachable: by its code, by a 5xx status that
// says so, or by a failure of the network itself (a refused or dropped connection, a timeout, a body
// cut short).
func unavailable(err error, code string, status int) bool {
	switch code {
	case "SlowDown", "ServiceUnavailable", "InternalError", "RequestTimeout":
		return true
	}
	switch status {
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF)
}
