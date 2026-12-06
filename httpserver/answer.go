package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strconv"

	"go.g3deon.com/pkgs/fault"
)

// envelope is every body. The keys are always in this order, and Meta is left out unless a page sets it.
type envelope struct {
	Data  any        `json:"data"`
	Meta  *pageMeta  `json:"meta,omitempty"`
	Error *errorBody `json:"error"`
}

type pageMeta struct {
	NextPageToken string `json:"nextPageToken"`
}

type errorBody struct {
	Code int `json:"code"`
	// Message and Debug are developer text: both are empty, and so left out, unless Config.DebugErrors is on.
	Message  string            `json:"message,omitempty"`
	Fields   map[string]string `json:"fields,omitempty"`
	Metadata map[string]string `json:"metadata,omitempty"`
	Debug    string            `json:"debug,omitempty"`
}

// JSON answers with data in the envelope. A failure's status comes from its fault, never from a
// handler, so any status but a 2xx other than 204 is a bug and panics (the chain answers 500).
func (c *Ctx) JSON(status int, data any) error {
	if status < 200 || status > 299 || status == http.StatusNoContent {
		panic(fmt.Sprintf("httpserver: JSON status %d: a failure's status comes from its fault", status))
	}
	return c.answer(status, envelope{Data: data})
}

// Page answers 200 with a slice and the token of the next page ("" on the last). A nil slice is sent
// as [] so a client never has to tell it from an empty one; anything but a slice panics.
func (c *Ctx) Page(items any, nextPageToken string) error {
	v := reflect.ValueOf(items)
	if v.Kind() != reflect.Slice {
		panic(fmt.Sprintf("httpserver: Page items are a %T, not a slice", items))
	}
	if v.IsNil() {
		items = []struct{}{}
	}
	return c.answer(http.StatusOK, envelope{Data: items, Meta: &pageMeta{NextPageToken: nextPageToken}})
}

func (c *Ctx) answer(status int, env envelope) error {
	if c.status != 0 {
		// Kept on the Ctx too: a handler that ignores this error is still a handler with a bug.
		c.failed = fault.New(ErrAlreadyAnswered)
		return c.failed
	}
	body, err := json.Marshal(env)
	if err != nil {
		// Kept on the Ctx too: a handler that drops this error and returns nil must not get a 204.
		c.failed = fault.Wrap(err, ErrEncoding, "type", fmt.Sprintf("%T", env.Data))
		return c.failed
	}
	c.write(status, body)
	return nil
}

// write is the one place a response is sent: the body is already complete, so Content-Length is exact.
func (c *Ctx) write(status int, body []byte) {
	if status != http.StatusNoContent {
		c.x.setHeader("Content-Type", "application/json")
		c.x.setHeader("Content-Length", strconv.Itoa(len(body)))
	}
	c.x.send(status, body)
	c.status = status
}

// answerError is the only place a status is chosen for an error, and it sends the least the error
// allows. The client owns the texts a person reads and maps the code to them, so by default only the
// code leaves: an expected fault is the caller's own mistake, so its code, fields and metadata help;
// anything else is ours, and only its kind's number leaves. With Config.DebugErrors the message joins
// them, and an unexpected fault shows its own code and message and, in debug, the whole chain (pairs
// and cause), which may hold a query, a host or a value: development only.
func answerError(c *Ctx, err error) {
	if c.status != 0 {
		return
	}
	code := fault.CodeOf(err)
	kind := code.Kind()
	var body errorBody
	switch {
	case code.Expected():
		body = errorBody{Code: code.Number(), Fields: fault.FieldsOf(err), Metadata: fault.MetadataOf(err)}
		if c.debugErrors {
			body.Message = code.Message()
		}
		if after := body.Metadata["retryAfter"]; after != "" {
			c.x.setHeader("Retry-After", after)
		}
	case c.debugErrors:
		body = errorBody{Code: code.Number(), Message: code.Message(), Debug: err.Error()}
	default:
		body = errorBody{Code: kind.Number()}
	}
	// Strings and numbers only: encoding cannot fail.
	data, _ := json.Marshal(envelope{Error: &body})
	c.write(statusOf(kind), data)
}

// clientClosedRequest is nginx's "client closed request": net/http has no constant.
const clientClosedRequest = 499

func statusOf(kind fault.Code) int {
	switch kind {
	case fault.NotFound:
		return http.StatusNotFound
	case fault.InvalidArgument:
		return http.StatusBadRequest
	case fault.AlreadyExists, fault.Aborted:
		return http.StatusConflict
	case fault.Unauthenticated:
		return http.StatusUnauthorized
	case fault.PermissionDenied:
		return http.StatusForbidden
	case fault.FailedPrecondition:
		return http.StatusUnprocessableEntity
	case fault.ResourceExhausted:
		return http.StatusTooManyRequests
	case fault.Canceled:
		return clientClosedRequest
	case fault.DeadlineExceeded:
		return http.StatusGatewayTimeout
	case fault.Unavailable:
		return http.StatusServiceUnavailable
	case fault.Unimplemented:
		return http.StatusNotImplemented
	}
	return http.StatusInternalServerError
}
