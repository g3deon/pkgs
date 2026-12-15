package httpserver_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

var (
	rawBadMedia = fault.Define(30201, fault.InvalidArgument, "Not a supported type")
	rawBroken   = fault.Define(30202, fault.Internal, "Broken")
	rawLocked   = fault.Define(30203, fault.PermissionDenied, "Locked")
)

const (
	rawPlain = 1024
	rawLimit = 2 << 20
)

func rawServer(t *testing.T, cfg httpserver.Config) *httpserver.Server {
	t.Helper()
	cfg.BodyLimit = rawPlain
	srv := blindServer(t, cfg)
	up := srv.Group("/v1").BodyLimit(rawLimit)
	up.Post("/upload", func(c *httpserver.Ctx) error {
		b, err := io.ReadAll(c.Body())
		if err != nil {
			return err
		}
		return c.JSON(200, map[string]any{"n": len(b), "type": c.Header("Content-Type")})
	})
	up.Post("/json", func(c *httpserver.Ctx) error {
		var in struct{ Name string }
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, len(in.Name))
	})
	// Not opted in: the same body, the engine's own limit.
	srv.Group("/v1").Post("/plain", func(c *httpserver.Ctx) error {
		b, err := io.ReadAll(c.Body())
		if err != nil {
			return err
		}
		return c.JSON(200, len(b))
	})
	return srv
}

func rawPost(path string, n int) *http.Request {
	req := blindReq("POST", path, "")
	req.Body = io.NopCloser(bytes.NewReader(make([]byte, n)))
	req.ContentLength = int64(n)
	req.Header.Set("Content-Type", "application/octet-stream")
	return req
}

func TestRouteBodyLimit_ABodyBeyondTheEnginesMarginIsReadOnTheRouteThatAskedForIt(t *testing.T) {
	srv := rawServer(t, httpserver.Config{})
	const n = 600 << 10 // past BodyLimit and its 256 KiB margin

	resp, body := blindSend(t, srv, rawPost("/v1/upload", n))
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"n":`+strconv.Itoa(n)) ||
		!strings.Contains(string(body), "application/octet-stream") {
		t.Fatalf("opt-in route: %d %s", resp.StatusCode, body)
	}
	// The same size on a route that did not ask is the engine's refusal, as before.
	if r, err := srv.Test(rawPost("/v1/plain", n)); err == nil {
		r.Body.Close()
		t.Errorf("a route without a limit of its own accepted %d bytes (status %d)", n, r.StatusCode)
	}
}

func TestRouteBodyLimit_ExactlyTheLimitIsReadAndOneMoreIs413(t *testing.T) {
	srv := rawServer(t, httpserver.Config{})

	resp, body := blindSend(t, srv, rawPost("/v1/upload", rawLimit))
	if resp.StatusCode != 200 {
		t.Fatalf("exactly the limit: %d %.200s", resp.StatusCode, body)
	}
	resp, body = blindSend(t, srv, rawPost("/v1/upload", rawLimit+1))
	if resp.StatusCode != 413 || blindErrCode(t, body) != 90114 || !bytes.Contains(body, []byte(`"maxBytes":"`+strconv.Itoa(rawLimit)+`"`)) {
		t.Errorf("one over: %d %s, want 413 with 90114 and maxBytes", resp.StatusCode, body)
	}
	resp, body = blindSend(t, srv, rawPost("/v1/json", rawLimit+1))
	if resp.StatusCode != 400 && resp.StatusCode != 413 {
		t.Errorf("Decode over the route's limit: %d %.200s", resp.StatusCode, body)
	}
}

func TestRouteBodyLimit_DecodeUsesTheRoutesLimit(t *testing.T) {
	srv := rawServer(t, httpserver.Config{})
	big := `{"name":"` + strings.Repeat("x", 4*rawPlain) + `"}`

	resp, body := blindSend(t, srv, blindReq("POST", "/v1/json", big))
	if resp.StatusCode != 200 {
		t.Errorf("opt-in Decode of 4 KiB: %d %s", resp.StatusCode, body)
	}
}

func TestRouteBodyLimit_ThePlainRouteStillAnswers400Never413(t *testing.T) {
	srv2 := blindServer(t, httpserver.Config{BodyLimit: rawPlain})
	srv2.Group("/v1").Post("/json-plain", func(c *httpserver.Ctx) error {
		var in struct{ Name string }
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, len(in.Name))
	})
	big := `{"name":"` + strings.Repeat("x", 4*rawPlain) + `"}`
	resp, body := blindSend(t, srv2, blindReq("POST", "/v1/json-plain", big))
	if resp.StatusCode != 400 || blindErrCode(t, body) != 90102 {
		t.Errorf("%d %s, want 400 with 90102", resp.StatusCode, body)
	}
	resp, body = blindSend(t, srv2, rawPost("/v1/json-plain", rawPlain+1))
	if resp.StatusCode != 400 {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

func TestRouteBodyLimit_APastTheCapBodyIs413OverTheWireOnTheRouteAndStill400Elsewhere(t *testing.T) {
	cfg := httpserver.Config{Address: "127.0.0.1:0"}
	srv := rawServer(t, cfg)
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Shutdown(t.Context()) })
	base := "http://" + srv.Addr().String()

	// The headers alone say the body is past the cap, so the engine answers before any of it is sent, and
	// no reset can eat the answer.
	refused := func(path string, n int) (int, string) {
		conn, err := net.Dial("tcp", srv.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\n\r\n", path, n)
		res, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	post := func(path string, n int) (int, string) {
		res, err := http.Post(base+path, "application/octet-stream", bytes.NewReader(make([]byte, n)))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(b)
	}
	if status, body := refused("/v1/upload", rawLimit+300<<10); status != 413 || !strings.Contains(body, `"code":90114`) {
		t.Errorf("route past its cap: %d %s, want 413 with 90114", status, body)
	}
	if status, body := refused("/v1/plain", rawPlain+300<<10); status != 400 || !strings.Contains(body, `"code":90102`) {
		t.Errorf("plain route past its cap: %d %s, want 400 with 90102", status, body)
	}
	// Streamed in the cap's margin and answered on the route.
	if status, body := post("/v1/upload", 700<<10); status != 200 {
		t.Errorf("route within its limit over the wire: %d %s", status, body)
	}
}

func TestRouteBodyLimit_AMultipartFormIsReadFromBody(t *testing.T) {
	srv := blindServer(t, httpserver.Config{BodyLimit: rawPlain})
	srv.Group("/v1").BodyLimit(rawLimit).Post("/form", func(c *httpserver.Ctx) error {
		_, params, err := mimeParams(c.Header("Content-Type"))
		if err != nil {
			return err
		}
		mr := multipart.NewReader(c.Body(), params)
		var names []string
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			n, _ := io.Copy(io.Discard, p)
			names = append(names, p.FormName()+":"+strconv.FormatInt(n, 10))
		}
		return c.JSON(200, names)
	})
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	// The file first, and the field after it: the order the client sent is the order Body returns.
	fw, _ := w.CreateFormFile("file", "a.pdf")
	_, _ = fw.Write(bytes.Repeat([]byte("a"), 300<<10))
	_ = w.WriteField("category", "other")
	_ = w.Close()
	req := blindReq("POST", "/v1/form", "")
	req.Body = io.NopCloser(&buf)
	req.ContentLength = int64(buf.Len())
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, body := blindSend(t, srv, req)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `{"data":["file:307200","category:5"]`) {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

func TestBodyLimitOption_BadLimitsPanicAndGroupsInherit(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	for _, bad := range []int64{0, -1, 1 << 40} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("BodyLimit(%d) did not panic", bad)
				}
			}()
			srv.Group("/x").BodyLimit(bad)
		}()
	}
	limited := srv.Group("/a").BodyLimit(rawLimit)
	limited.Group("/b").Post("/c", func(c *httpserver.Ctx) error {
		_, err := io.Copy(io.Discard, c.Body())
		if err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})
	resp, _ := blindSend(t, srv, rawPost("/a/b/c", 600<<10))
	if resp.StatusCode != 200 {
		t.Errorf("a group made from a limited router lost the limit: %d", resp.StatusCode)
	}
}

func TestStatus_413And415CarryTheFaultsOwnCode(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	g := srv.Group("")
	g.Get("/unsupported", func(c *httpserver.Ctx) error {
		return httpserver.Status(fault.Wrap(fault.Fields{"why": "x"}, rawBadMedia), 415)
	})
	g.Get("/broken", func(c *httpserver.Ctx) error { return httpserver.Status(fault.New(rawBroken), 413) })
	g.Get("/locked", func(c *httpserver.Ctx) error {
		return httpserver.Status(fault.Wrap(fault.Fields{"f": "r"}, rawLocked), 413)
	})
	g.Get("/nil", func(c *httpserver.Ctx) error { return httpserver.Status(nil, 413) })

	resp, body := blindSend(t, srv, blindReq("GET", "/unsupported", ""))
	if resp.StatusCode != 415 || blindErrCode(t, body) != 30201 || !bytes.Contains(body, []byte(`"why":"x"`)) {
		t.Errorf("415: %d %s", resp.StatusCode, body)
	}
	// A failure of ours stays a 500 whatever a handler marks, and shows only the kind.
	resp, body = blindSend(t, srv, blindReq("GET", "/broken", ""))
	if resp.StatusCode != 500 || blindErrCode(t, body) != 12 {
		t.Errorf("marked internal: %d %s", resp.StatusCode, body)
	}
	resp, body = blindSend(t, srv, blindReq("GET", "/locked", ""))
	if resp.StatusCode != 413 || blindErrCode(t, body) != 30203 || !bytes.Contains(body, []byte(`"f":"r"`)) {
		t.Errorf("413: %d %s", resp.StatusCode, body)
	}
	resp, _ = blindSend(t, srv, blindReq("GET", "/nil", ""))
	if resp.StatusCode != 204 {
		t.Errorf("Status(nil) is nil: %d", resp.StatusCode)
	}
	for _, status := range []int{400, 404, 418, 500, 0} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Status(err, %d) did not panic", status)
				}
			}()
			httpserver.Status(fault.New(rawBadMedia), status)
		}()
	}
}

type closeCounter struct {
	io.Reader
	closed atomic.Int32
}

func (c *closeCounter) Close() error { c.closed.Add(1); return nil }

func TestStream_AnswersBytesWithTheChainsHeadersAndOneLogLine(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{Origins: []string{"https://app.example.test"}})
	payload := bytes.Repeat([]byte("0123456789"), 5000)
	reader := &closeCounter{Reader: bytes.NewReader(payload)}
	srv.Group("/v1").Get("/blob", func(c *httpserver.Ctx) error {
		c.SetHeader("Content-Type", "application/pdf")
		c.SetHeader("Content-Disposition", `attachment; filename="a.pdf"`)
		return c.Stream(200, reader, int64(len(payload)))
	})
	srv.Group("/v1").Get("/chunked", func(c *httpserver.Ctx) error {
		c.SetHeader("Content-Type", "text/plain")
		return c.Stream(200, strings.NewReader("hello"), -1)
	})
	srv.Group("/v1").Get("/twice", func(c *httpserver.Ctx) error {
		_ = c.Stream(200, strings.NewReader("x"), 1)
		return c.Stream(200, strings.NewReader("y"), 1)
	})

	req := blindReq("GET", "/v1/blob", "", "Origin", "https://app.example.test")
	resp, body := blindSend(t, srv, req)
	h := resp.Header
	if resp.StatusCode != 200 || !bytes.Equal(body, payload) {
		t.Fatalf("%d, %d bytes", resp.StatusCode, len(body))
	}
	if h.Get("Content-Type") != "application/pdf" || h.Get("Content-Length") != strconv.Itoa(len(payload)) ||
		h.Get("Content-Disposition") != `attachment; filename="a.pdf"` || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("X-Request-Id") == "" || h.Get("Content-Security-Policy") == "" || h.Get("Access-Control-Allow-Origin") != "https://app.example.test" {
		t.Errorf("headers = %v", h)
	}
	if reader.closed.Load() != 1 {
		t.Errorf("the body was closed %d times, want once", reader.closed.Load())
	}
	line := oneLine(t, buf)
	if line["status"] != float64(200) || line["route"] != "/v1/blob" {
		t.Errorf("log line = %v", line)
	}

	resp, body = blindSend(t, srv, blindReq("GET", "/v1/chunked", ""))
	if resp.StatusCode != 200 || string(body) != "hello" || resp.Header.Get("Content-Type") != "text/plain" {
		t.Errorf("chunked: %d %q %v", resp.StatusCode, body, resp.Header)
	}
	// A second answer is the programmer's error, and the first stands.
	resp, body = blindSend(t, srv, blindReq("GET", "/v1/twice", ""))
	if resp.StatusCode != 200 || string(body) != "x" {
		t.Errorf("twice: %d %q", resp.StatusCode, body)
	}
}

func TestStream_ARefusedStatusPanicsIntoA500(t *testing.T) {
	srv := blindServer(t, httpserver.Config{})
	srv.Group("").Get("/bad", func(c *httpserver.Ctx) error { return c.Stream(204, strings.NewReader(""), 0) })
	srv.Group("").Get("/err", func(c *httpserver.Ctx) error { return c.Stream(404, strings.NewReader(""), 0) })
	for _, p := range []string{"/bad", "/err"} {
		resp, _ := blindSend(t, srv, blindReq("GET", p, ""))
		if resp.StatusCode != 500 {
			t.Errorf("%s: %d, want 500", p, resp.StatusCode)
		}
	}
}

func mimeParams(contentType string) (string, string, error) {
	media, params, err := mime.ParseMediaType(contentType)
	return media, params["boundary"], err
}
