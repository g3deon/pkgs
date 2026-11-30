package httpserver_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

func TestJSON_SecondAnswerIgnored_IsStillLogged(t *testing.T) {
	// A handler that drops the error of the second answer must not hide the bug from the log.
	srv, buf := serve(t, func(c *httpserver.Ctx) error {
		_ = c.JSON(200, "first")
		_ = c.JSON(200, "second")
		return nil
	})

	res := do(t, srv, "GET", "/x", "")

	if res.Status != 200 || dataString(t, res) != "first" {
		t.Errorf("answer = %d %q, want the first answer to stand", res.Status, res.Body)
	}
	line := oneLine(t, buf)
	if line["msg"] != "http.request.failed" || line["level"] != "ERROR" || line["status"] != 200.0 {
		t.Errorf("log = %v, want one ERROR http.request.failed with status 200", line)
	}
	if got := group(t, line, "error")["code"]; got != 90113.0 {
		t.Errorf("error.code = %v, want 90113", got)
	}
}

func TestPanic_AbortHandler_IsLoggedAsAborted(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { panic(http.ErrAbortHandler) })

	func() {
		defer func() { _ = recover() }()
		_, _ = srv.Test(httptest.NewRequest("GET", "/x", nil))
	}()

	line := oneLine(t, buf)
	if line["msg"] != "http.request.aborted" || line["level"] != "WARN" {
		t.Errorf("log = %v, want one WARN http.request.aborted", line)
	}
	if id, _ := line["correlationID"].(string); !requestID.MatchString(id) {
		t.Errorf("correlationID = %v, want 32 hex characters", line["correlationID"])
	}
}

// slow is a handler that waits for its context to end, which is all a handler past its time does,
// and then returns what it is told to.
func slow(ended chan<- error, ret error) httpserver.Handler {
	return func(c *httpserver.Ctx) error {
		<-c.Context().Done()
		ended <- c.Context().Err()
		return ret
	}
}

func TestHandlerContext_EndsBeforeTheWriteDeadline(t *testing.T) {
	tests := []struct {
		name    string
		giveRet error
	}{
		{"returns nil", nil},
		{"returns a failure of its own", errors.New("driver: operation was canceled")},
		{"returns the context's error", context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, buf := newServer(t, httpserver.Config{WriteTimeout: 400 * time.Millisecond})
			ended := make(chan error, 1)
			srv.Group("").Get("/x", slow(ended, tt.giveRet))

			start := time.Now()
			res := do(t, srv, "GET", "/x", "")

			if got := <-ended; !errors.Is(got, context.DeadlineExceeded) {
				t.Errorf("handler context ended with %v, want DeadlineExceeded", got)
			}
			if took := time.Since(start); took >= 400*time.Millisecond {
				t.Errorf("the handler's context ended after %v, want before the 400ms write deadline", took)
			}
			wantCode(t, res, 504, 9)
			line := oneLine(t, buf)
			if line["msg"] != "http.request.failed" || line["level"] != "ERROR" || line["status"] != 504.0 {
				t.Errorf("log = %v, want one ERROR http.request.failed with status 504", line)
			}
		})
	}
}

func TestHandlerContext_ExpectedFaultAfterTheDeadlineStands(t *testing.T) {
	// The handler's answer is its own and true; only a failure that may come from the deadline is
	// replaced by it.
	srv, _ := newServer(t, httpserver.Config{WriteTimeout: 400 * time.Millisecond})
	ended := make(chan error, 1)
	srv.Group("").Get("/x", slow(ended, fault.New(errOrderNotFound)))

	wantCode(t, do(t, srv, "GET", "/x", ""), 404, 30101)
}

func TestHandlerContext_ClientGone_Is499Warn(t *testing.T) {
	tests := []struct {
		name    string
		giveRet error
	}{
		{"returns nil", nil},
		{"returns a failure of its own", errors.New("driver: operation was canceled")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, buf := newServer(t, httpserver.Config{})
			ctx, hangUp := context.WithCancel(context.Background())
			defer hangUp()
			srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
				hangUp()
				<-c.Context().Done()
				return tt.giveRet
			})

			res, err := srv.Test(httptest.NewRequest("GET", "/x", nil).WithContext(ctx))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()

			line := oneLine(t, buf)
			if line["msg"] != "http.request.failed" || line["level"] != "WARN" || line["status"] != 499.0 {
				t.Errorf("log = %v, want one WARN http.request.failed with status 499", line)
			}
		})
	}
}
