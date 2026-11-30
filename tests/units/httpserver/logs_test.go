package httpserver_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

func TestLog_Completed(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Get("/orders/{id}", func(c *httpserver.Ctx) error { return c.JSON(200, c.Param("id")) })

	res := do(t, srv, "GET", "/orders/42", "")

	line := oneLine(t, buf)
	if line["msg"] != "http.request.completed" || line["level"] != "INFO" {
		t.Errorf("msg, level = %v, %v, want http.request.completed, INFO", line["msg"], line["level"])
	}
	if line["correlationID"] != res.Header.Get("X-Request-ID") {
		t.Errorf("correlationID = %v, want the header's %q", line["correlationID"], res.Header.Get("X-Request-ID"))
	}
	if line["method"] != "GET" || line["route"] != "/orders/{id}" || line["status"] != 200.0 {
		t.Errorf("method, route, status = %v, %v, %v, want GET, /orders/{id}, 200", line["method"], line["route"], line["status"])
	}
	if d, _ := line["duration"].(string); !strings.HasSuffix(d, "s") {
		t.Errorf("duration = %v, want text ending in s", line["duration"])
	}
	if _, has := line["error"]; has {
		t.Errorf("a completed line carries an error: %v", line["error"])
	}
}

func TestLog_Failed_Expected_Warn(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { return fault.New(errOrderNotFound) })

	do(t, srv, "GET", "/x", "")

	line := oneLine(t, buf)
	if line["msg"] != "http.request.failed" || line["level"] != "WARN" || line["status"] != 404.0 {
		t.Errorf("msg, level, status = %v, %v, %v, want http.request.failed, WARN, 404", line["msg"], line["level"], line["status"])
	}
	if got := group(t, line, "error")["code"]; got != 30101.0 {
		t.Errorf("error.code = %v, want 30101", got)
	}
}

func TestLog_Failed_Failure_Error(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { return fault.New(errUpstream) })

	do(t, srv, "GET", "/x", "")

	line := oneLine(t, buf)
	if line["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", line["level"])
	}
	if got := group(t, line, "error")["code"]; got != 30102.0 {
		t.Errorf("error.code = %v, want 30102", got)
	}
}

func TestLog_Panic_HasStack(t *testing.T) {
	srv, buf := serve(t, func(c *httpserver.Ctx) error { panic("boom") })

	do(t, srv, "GET", "/x", "")

	line := oneLine(t, buf)
	if line["level"] != "ERROR" {
		t.Errorf("level = %v, want ERROR", line["level"])
	}
	e := group(t, line, "error")
	if e["code"] != 90108.0 || e["panic"] != "boom" {
		t.Errorf("error.code, error.panic = %v, %v, want 90108, boom", e["code"], e["panic"])
	}
	if stack, _ := e["stack"].(string); stack == "" {
		t.Errorf("error.stack is empty")
	}
}

func TestLog_Unmatched_PathCut(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})

	do(t, srv, "GET", "/"+strings.Repeat("a", 1000), "")

	line := oneLine(t, buf)
	if line["route"] != "" {
		t.Errorf("route = %v, want empty for an unmatched request", line["route"])
	}
	if path, _ := group(t, line, "error")["path"].(string); len(path) != 256 {
		t.Errorf("error.path has %d bytes, want 256", len(path))
	}
}

func TestLog_OneLinePerRequest_Concurrent(t *testing.T) {
	srv, buf := serve(t, ok)
	const n = 50
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			// Not do(): t.Fatal is for the test's own goroutine. The first requests also race to
			// freeze the routes.
			res, err := srv.Test(httptest.NewRequest(http.MethodGet, "/x", nil))
			if err != nil {
				t.Errorf("srv.Test: %v", err)
				return
			}
			res.Body.Close()
		})
	}
	wg.Wait()

	lines := buf.Lines()
	if len(lines) != n {
		t.Fatalf("log has %d lines, want %d", len(lines), n)
	}
	ids := map[string]bool{}
	for _, line := range lines {
		ids[fmt.Sprint(line["correlationID"])] = true
	}
	if len(ids) != n {
		t.Errorf("%d distinct correlationIDs, want %d", len(ids), n)
	}
}
