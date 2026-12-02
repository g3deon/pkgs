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

// storeFault is the one place the library's error becomes a fault. The context's own fault wins over
// anything the store said (a request that fails because the context ended says "canceled" in the
// library's words), then the design's table by the store's error code and status. None of the
// library's error texts holds the secret, and the two that could echo something are dropped: a key the
// store refuses, and a body that is not an S3 error document (see notS3Document).
func storeFault(ctx context.Context, err error, op, k, v string) error {
	args := callPairs(op, k, v)
	if cerr := ctxFault(ctx, args...); cerr != nil {
		return cerr
	}
	var resp minio.ErrorResponse
	errors.As(err, &resp)
	code, status := resp.Code, resp.StatusCode
	cause := err
	if notS3Document(resp) {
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
	case isNotFound(err) && (op == "Stat" || op == "Get"):
		// Get's and Stat's own request: a Read never says a key is missing, since Get already did.
		return fault.Wrap(err, objectstore.ErrNotFound, "key", v)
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

// isNotFound is a store saying the key is not there: its code, or a 404 that came with none.
func isNotFound(err error) bool {
	var resp minio.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	return resp.Code == "NoSuchKey" || resp.Code == "NotFound" ||
		(resp.StatusCode == http.StatusNotFound && resp.Code == "")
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
