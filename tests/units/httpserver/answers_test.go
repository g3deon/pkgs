package httpserver_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

// serve mounts one route, GET /x, whose handler is h, and returns the server and its log.
func serve(t *testing.T, h httpserver.Handler) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Get("/x", h)
	return srv, buf
}

func TestJSON_Envelope(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error { return c.JSON(201, map[string]string{"id": "42"}) })

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 201 {
		t.Errorf("status = %d, want 201", res.Status)
	}
	if got := res.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if want := `{"data":{"id":"42"},"error":null}`; res.Body != want {
		t.Errorf("body = %q, want %q", res.Body, want)
	}
	if got := res.Header.Get("Content-Length"); got != strconv.Itoa(len(res.Body)) {
		t.Errorf("Content-Length = %q, want %d", got, len(res.Body))
	}
}

func TestJSON_Non2xx_Panics_Answers500(t *testing.T) {
	tests := []struct{ giveStatus int }{{404}, {204}}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.giveStatus), func(t *testing.T) {
			srv, _ := serve(t, func(c *httpserver.Ctx) error { return c.JSON(tt.giveStatus, "x") })

			wantCode(t, do(t, srv, "GET", "/x", ""), 500, 12)
		})
	}
}

func TestJSON_SecondAnswer_IsAnError(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error {
		if err := c.JSON(200, "first"); err != nil {
			return err
		}
		return c.JSON(200, "second")
	})

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 200 || dataString(t, res) != "first" {
		t.Errorf("answer = %d %q, want the first answer to stand", res.Status, res.Body)
	}
	line := oneLine(t, buf)
	if line["msg"] != "http.request.failed" || line["status"] != 200.0 || line["level"] != "ERROR" {
		t.Errorf("log = %v, want one ERROR http.request.failed with status 200", line)
	}
	if got := group(t, line, "error")["code"]; got != 90113.0 {
		t.Errorf("error.code = %v, want 90113", got)
	}
}

func TestJSON_EncodeFailureThenNil_AnswersTheFailure(t *testing.T) {
	// A handler that drops the error from c.JSON must not turn a failed answer into a 204.
	srv, buf := serve(t, func(c *httpserver.Ctx) error {
		_ = c.JSON(200, make(chan int))
		return nil
	})

	wantCode(t, do(t, srv, "GET", "/x", ""), 500, 12)

	line := oneLine(t, buf)
	if line["msg"] != "http.request.failed" || line["status"] != 500.0 {
		t.Errorf("log = %v, want one http.request.failed with status 500", line)
	}
	if got := group(t, line, "error")["code"]; got != 90109.0 {
		t.Errorf("error.code = %v, want 90109", got)
	}
}

func TestJSON_Unencodable_Answers500(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { return c.JSON(200, make(chan int)) })

	wantCode(t, do(t, srv, "GET", "/x", ""), 500, 12)

	line := oneLine(t, buf)
	if got := group(t, line, "error")["code"]; got != 90109.0 {
		t.Errorf("error.code = %v, want 90109", got)
	}
}

func TestPage(t *testing.T) {
	tests := []struct {
		name     string
		giveItem any
		giveTok  string
		wantBody string
	}{
		{"items", []int{1, 2}, "t2", `{"data":[1,2],"meta":{"nextPageToken":"t2"},"error":null}`},
		{"nil slice", []int(nil), "", `{"data":[],"meta":{"nextPageToken":""},"error":null}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := serve(t, func(c *httpserver.Ctx) error { return c.Page(tt.giveItem, tt.giveTok) })

			res := do(t, srv, "GET", "/x", "")

			if res.Status != 200 || res.Body != tt.wantBody {
				t.Errorf("answer = %d %q, want 200 %q", res.Status, res.Body, tt.wantBody)
			}
		})
	}

	t.Run("not a slice", func(t *testing.T) {
		srv, _ := serve(t, func(c *httpserver.Ctx) error { return c.Page(3, "") })

		wantCode(t, do(t, srv, "GET", "/x", ""), 500, 12)
	})
}

func TestNilWithoutAnswer_204(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error { return nil })

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 204 || res.Body != "" {
		t.Errorf("answer = %d %q, want 204 with no body", res.Status, res.Body)
	}
}

func TestError_ExpectedFault(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error {
		return fault.Wrap(fault.Fields{"items": "At least one item"}, errInvalidOrder, "orderID", 7)
	})

	res := do(t, srv, "GET", "/x", "")

	want := `{"data":null,"error":{"code":30104,"message":"The order is invalid","fields":{"items":"At least one item"}}}`
	if res.Status != 400 || res.Body != want {
		t.Errorf("answer = %d %q, want 400 %q", res.Status, res.Body, want)
	}
}

func TestError_StatusByKind(t *testing.T) {
	tests := []struct {
		name       string
		giveCode   fault.Code
		wantStatus int
	}{
		{"NotFound", fault.NotFound, 404},
		{"InvalidArgument", fault.InvalidArgument, 400},
		{"AlreadyExists", fault.AlreadyExists, 409},
		{"Unauthenticated", fault.Unauthenticated, 401},
		{"PermissionDenied", fault.PermissionDenied, 403},
		{"FailedPrecondition", fault.FailedPrecondition, 422},
		{"ResourceExhausted", fault.ResourceExhausted, 429},
		{"Canceled", fault.Canceled, 499},
		{"DeadlineExceeded", fault.DeadlineExceeded, 504},
		{"Unavailable", fault.Unavailable, 503},
		{"Unimplemented", fault.Unimplemented, 501},
		{"Internal", fault.Internal, 500},
		{"Aborted", fault.Aborted, 409},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := serve(t, func(c *httpserver.Ctx) error { return fault.New(tt.giveCode) })

			wantCode(t, do(t, srv, "GET", "/x", ""), tt.wantStatus, tt.giveCode.Number())
		})
	}
}

func TestError_Failure_SendsOnlyKind(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error {
		return fault.Wrap(fault.Fields{"x": "y"}, errUpstream, "token", "s3cr3t", fault.Metadata{"retryAfter": "5"})
	})

	res := do(t, srv, "GET", "/x", "")

	want := `{"data":null,"error":{"code":10,"message":"Unavailable"}}`
	if res.Status != 503 || res.Body != want {
		t.Errorf("answer = %d %q, want 503 %q", res.Status, res.Body, want)
	}
	if got := res.Header.Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want none for a failure", got)
	}
	if strings.Contains(res.Body, "s3cr3t") {
		t.Errorf("body %q leaks a context pair", res.Body)
	}
}

func TestError_PlainError_Internal(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error { return errors.New("pq: secret") })

	res := do(t, srv, "GET", "/x", "")

	want := `{"data":null,"error":{"code":12,"message":"Internal server error"}}`
	if res.Status != 500 || res.Body != want {
		t.Errorf("answer = %d %q, want 500 %q", res.Status, res.Body, want)
	}
	if strings.Contains(res.Body, "pq") {
		t.Errorf("body %q leaks the driver's text", res.Body)
	}
}

func TestError_RetryAfter(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error {
		return fault.New(errTooMany, fault.Metadata{"retryAfter": "30"})
	})

	res := do(t, srv, "GET", "/x", "")

	wantCode(t, res, 429, 30103)
	if got := res.Header.Get("Retry-After"); got != "30" {
		t.Errorf("Retry-After = %q, want 30", got)
	}
	if got := res.Env.Error.Metadata["retryAfter"]; got != "30" {
		t.Errorf("metadata.retryAfter = %q, want 30 (an expected fault's metadata is sent)", got)
	}
}

func TestPanic_AnswersInternal(t *testing.T) {
	tests := []struct {
		name      string
		givePanic any
	}{
		{"a string", "boom"},
		{"nil", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := serve(t, func(c *httpserver.Ctx) error { panic(tt.givePanic) })

			wantCode(t, do(t, srv, "GET", "/x", ""), 500, 12)
		})
	}
}

func TestPanic_AbortHandler_IsNotAnswered(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { panic(http.ErrAbortHandler) })

	res, err := srv.Test(httptest.NewRequest("GET", "/x", nil))
	if res != nil {
		defer res.Body.Close()
	}

	// The connection is cut with nothing written, and Fiber's Test reports that as an error; the
	// server itself stays up (a panic that left the chain would end the program).
	if err == nil {
		t.Errorf("Test = %v, want an error for a connection cut without an answer", res)
	}
	for _, line := range buf.Lines() {
		if e, ok := line["error"].(map[string]any); ok && e["code"] == 90108.0 {
			t.Errorf("log %v reports ErrPanic for an abort", line)
		}
	}
}

func TestErrorAfterAnswer_AnswerStands(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error {
		if err := c.JSON(200, "ok"); err != nil {
			return err
		}
		return fault.New(errUpstream)
	})

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 200 || dataString(t, res) != "ok" {
		t.Errorf("answer = %d %q, want the 200 answer to stand", res.Status, res.Body)
	}
	line := oneLine(t, buf)
	if line["msg"] != "http.request.failed" || line["status"] != 200.0 {
		t.Errorf("log = %v, want http.request.failed with status 200", line)
	}
}

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func TestSecurityHeaders_OnEveryAnswer(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	r := srv.Group("")
	r.Get("/ok", ok)
	r.Get("/boom", func(c *httpserver.Ctx) error { panic("boom") })
	want := map[string]string{
		"Strict-Transport-Security": "max-age=63072000; includeSubDomains",
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"Referrer-Policy":           "no-referrer",
		"Content-Security-Policy":   "default-src 'none'; frame-ancestors 'none'",
	}

	tests := []struct {
		name, giveTarget string
		wantStatus       int
	}{
		{"matched", "/ok", 200},
		{"unmatched", "/nope", 404},
		{"panic", "/boom", 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := do(t, srv, "GET", tt.giveTarget, "")

			if res.Status != tt.wantStatus {
				t.Fatalf("status = %d, want %d", res.Status, tt.wantStatus)
			}
			for name, value := range want {
				if got := res.Header.Get(name); got != value {
					t.Errorf("%s = %q, want %q", name, got, value)
				}
			}
		})
	}
}

func TestRequestID_Fresh(t *testing.T) {
	srv, _ := serve(t, ok)

	first := do(t, srv, "GET", "/x", "").Header.Get("X-Request-ID")
	second := do(t, srv, "GET", "/x", "").Header.Get("X-Request-ID")

	if !requestID.MatchString(first) || !requestID.MatchString(second) {
		t.Errorf("X-Request-ID = %q, %q, want 32 lowercase hex characters", first, second)
	}
	if first == second {
		t.Errorf("two requests share the X-Request-ID %q", first)
	}
}

func TestRequestID_ClientValueIgnored(t *testing.T) {
	srv, buf := serve(t, ok)

	res := do(t, srv, "GET", "/x", "", "X-Request-ID", "attacker")

	got := res.Header.Get("X-Request-ID")
	if got == "attacker" || !requestID.MatchString(got) {
		t.Errorf("X-Request-ID = %q, want a fresh 32-hex value", got)
	}
	if line := oneLine(t, buf); line["correlationID"] != got {
		t.Errorf("log correlationID = %v, want %q", line["correlationID"], got)
	}
}

func TestCtx_CorrelationID_MatchesHeader(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error { return c.JSON(200, c.CorrelationID()) })

	res := do(t, srv, "GET", "/x", "")

	if got, want := dataString(t, res), res.Header.Get("X-Request-ID"); got != want {
		t.Errorf("CorrelationID() = %q, want the header's %q", got, want)
	}
}

func TestSetHeader_AfterTheAnswer_DoesNothing(t *testing.T) {
	srv, _ := serve(t, func(c *httpserver.Ctx) error {
		if err := c.JSON(200, "ok"); err != nil {
			return err
		}
		c.SetHeader("Content-Type", "text/html")
		c.SetHeader("Vary", "X-Late")
		c.SetHeader("X-Late", "yes")
		return nil
	})

	res := do(t, srv, "GET", "/x", "")

	if got := res.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if res.Header.Get("X-Late") != "" || res.Header.Get("Vary") != "" {
		t.Errorf("headers = %v, want none set after the answer", res.Header)
	}
}
