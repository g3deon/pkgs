//go:build integration

package httpserver_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

// syncBuffer is the logger's writer: requests and the lifecycle log from their own goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

// lines decodes every JSON line written so far.
func (s *syncBuffer) lines() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for raw := range strings.SplitSeq(s.b.String(), "\n") {
		if raw == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			panic("log line is not JSON: " + raw)
		}
		out = append(out, m)
	}
	return out
}

// find returns the lines whose msg is msg.
func (s *syncBuffer) find(msg string) []map[string]any {
	var out []map[string]any
	for _, l := range s.lines() {
		if l["msg"] == msg {
			out = append(out, l)
		}
	}
	return out
}

// newServer builds a server on a free loopback port, with a debug JSON log in the returned buffer.
// Nothing is started.
func newServer(t *testing.T, cfg httpserver.Config, opts ...httpserver.Option) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	if cfg.Address == "" {
		cfg.Address = "127.0.0.1:0"
	}
	buf := &syncBuffer{}
	log, err := logger.New(buf, logger.Config{Level: "debug"})
	if err != nil {
		t.Fatalf("logger.New: %v", err)
	}
	srv, err := httpserver.New(cfg, log, opts...)
	if err != nil {
		t.Fatalf("httpserver.New: %v", err)
	}
	return srv, buf
}

// startServer starts srv and stops it when the test ends, whatever the test did to it.
func startServer(t *testing.T, srv *httpserver.Server) string {
	t.Helper()
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	return "http://" + srv.Addr().String()
}

// freshClient has its own transport, so no kept-alive connection from another request is reused.
func freshClient(t *testing.T) *http.Client {
	t.Helper()
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

type answer struct {
	Status int
	Body   string
}

func get(client *http.Client, url string) (answer, error) {
	res, err := client.Get(url)
	if err != nil {
		return answer{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return answer{res.StatusCode, string(body)}, err
}

func TestStart_ServesAndLogsListening(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	if srv.Addr() != nil {
		t.Errorf("Addr before Start = %v, want nil", srv.Addr())
	}

	base := startServer(t, srv)

	if srv.Addr() == nil {
		t.Fatal("Addr after Start is nil")
	}
	res, err := get(freshClient(t), base+"/health")
	if err != nil || res.Status != 200 {
		t.Fatalf("GET /health = %+v, %v, want 200", res, err)
	}
	lines := buf.find("http.server.listening")
	if len(lines) != 1 {
		t.Fatalf("%d listening lines, want 1: %v", len(lines), buf.lines())
	}
	if lines[0]["level"] != "INFO" || lines[0]["address"] != srv.Addr().String() {
		t.Errorf("line = %v, want INFO with the bound address %s", lines[0], srv.Addr())
	}
}

func TestStart_AddressTaken(t *testing.T) {
	first, _ := newServer(t, httpserver.Config{})
	startServer(t, first)
	second, _ := newServer(t, httpserver.Config{Address: first.Addr().String()})

	err := second.Start()

	if !fault.Is(err, httpserver.ErrListen) {
		t.Fatalf("Start = %v, want ErrListen", err)
	}
	if want := "address=" + first.Addr().String(); !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
	if second.Addr() != nil {
		t.Errorf("Addr after a failed Start = %v, want nil", second.Addr())
	}
}

func TestStart_Twice_Panics(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	startServer(t, srv)

	defer func() {
		if recover() == nil {
			t.Error("the second Start did not panic")
		}
	}()
	_ = srv.Start()
}

func TestShutdown_BeforeStart_Nil(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Errorf("Shutdown before Start = %v, want nil", err)
	}
	if lines := buf.lines(); len(lines) != 0 {
		t.Errorf("log = %v, want nothing: nothing was stopped", lines)
	}
}

// slowRoute mounts GET /slow: it reports entering on entered, then waits d.
func slowRoute(srv *httpserver.Server, entered chan<- struct{}, d time.Duration) {
	srv.Group("").Get("/slow", func(c *httpserver.Ctx) error {
		entered <- struct{}{}
		time.Sleep(d)
		return c.JSON(200, "finished")
	})
}

// blockedRoute mounts GET /blocked: it reports entering, then waits for the request's context to end
// (the connection closing) or five seconds.
func blockedRoute(srv *httpserver.Server, entered chan<- struct{}) {
	srv.Group("").Get("/blocked", func(c *httpserver.Ctx) error {
		entered <- struct{}{}
		select {
		case <-c.Context().Done():
		case <-time.After(5 * time.Second):
		}
		return nil
	})
}

func TestShutdown_WaitsForInFlight(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	entered := make(chan struct{}, 1)
	slowRoute(srv, entered, 300*time.Millisecond)
	base := startServer(t, srv)
	inFlight := make(chan answer, 1)
	go func() {
		res, err := get(freshClient(t), base+"/slow")
		if err != nil {
			res = answer{Body: err.Error()}
		}
		inFlight <- res
	}()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := srv.Shutdown(ctx)

	if err != nil {
		t.Fatalf("Shutdown = %v, want nil", err)
	}
	if res := <-inFlight; res.Status != 200 || !strings.Contains(res.Body, `"finished"`) {
		t.Errorf("the request in flight got %+v, want 200 with its body", res)
	}
	if res, err := get(freshClient(t), base+"/health"); err == nil {
		t.Errorf("a new request got %+v, want a connection error", res)
	}
	if lines := buf.find("http.server.stopped"); len(lines) != 1 || lines[0]["level"] != "INFO" {
		t.Errorf("stopped lines = %v, want one at INFO", lines)
	}
}

func TestShutdown_Twice_LogsOnce(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	startServer(t, srv)

	for range 2 {
		if err := srv.Shutdown(context.Background()); err != nil {
			t.Fatalf("Shutdown = %v, want nil", err)
		}
	}

	if lines := buf.find("http.server.stopped"); len(lines) != 1 {
		t.Errorf("%d stopped lines, want 1", len(lines))
	}
}

func TestShutdown_Deadline(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	entered := make(chan struct{}, 1)
	blockedRoute(srv, entered)
	base := startServer(t, srv)
	go func() { _, _ = get(freshClient(t), base+"/blocked") }()
	<-entered

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := srv.Shutdown(ctx)

	if !fault.Is(err, httpserver.ErrShutdownTimeout) {
		t.Fatalf("Shutdown = %v, want ErrShutdownTimeout", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Shutdown took %v, want it to give up near its 100ms deadline", took)
	}
}

func TestShutdown_ConfigTimeoutWins(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{ShutdownTimeout: 100 * time.Millisecond})
	entered := make(chan struct{}, 1)
	blockedRoute(srv, entered)
	base := startServer(t, srv)
	go func() { _, _ = get(freshClient(t), base+"/blocked") }()
	<-entered

	start := time.Now()
	err := srv.Shutdown(context.Background())

	if !fault.Is(err, httpserver.ErrShutdownTimeout) {
		t.Fatalf("Shutdown = %v, want ErrShutdownTimeout", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("Shutdown took %v, want it to give up near ShutdownTimeout (100ms)", took)
	}
	if want := "timeout=100ms"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to contain %q", err, want)
	}
}

// waitAddr polls until the server is bound: Run starts it from its own goroutine.
func waitAddr(t *testing.T, srv *httpserver.Server) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if addr := srv.Addr(); addr != nil {
			return "http://" + addr.String()
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the server never bound")
	return ""
}

func TestRun_StopsOnCancel(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ran := make(chan error, 1)
	go func() { ran <- srv.Run(ctx) }()
	base := waitAddr(t, srv)
	if res, err := get(freshClient(t), base+"/health"); err != nil || res.Status != 200 {
		t.Fatalf("GET /health = %+v, %v, want 200", res, err)
	}

	cancel()

	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not return within 1 s of its context ending")
	}
}

func TestRun_ReturnsWhenShutDownFromOutside(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	ran := make(chan error, 1)
	go func() { ran <- srv.Run(context.Background()) }()
	waitAddr(t, srv)

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v, want nil", err)
	}

	select {
	case err := <-ran:
		if err != nil {
			t.Errorf("Run = %v, want nil", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not return after the server was shut down")
	}
}

func TestRun_AddressTaken(t *testing.T) {
	first, _ := newServer(t, httpserver.Config{})
	startServer(t, first)
	second, _ := newServer(t, httpserver.Config{Address: first.Addr().String()})

	err := second.Run(context.Background())

	if !fault.Is(err, httpserver.ErrListen) {
		t.Errorf("Run = %v, want ErrListen", err)
	}
}

func TestBodyLimit_OverTheWire(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 1024})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var in struct {
			Name string `json:"name"`
		}
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(201, in)
	})
	base := startServer(t, srv)
	body := `{"name":"` + strings.Repeat("a", 4096) + `"}`

	res, err := freshClient(t).Post(base+"/x", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)

	var got struct {
		Error struct {
			Code   int
			Fields map[string]string
		}
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("answer %q: %v", raw, err)
	}
	if res.StatusCode != 400 || got.Error.Code != 90102 || got.Error.Fields["body"] != "Too large" {
		t.Errorf("answer = %d %s, want 400 with code 90102 and body: Too large", res.StatusCode, raw)
	}
}

// decode reads an answer's body as JSON into v.
func decode(res *http.Response, v any) error {
	return json.NewDecoder(res.Body).Decode(v)
}

func TestShutdown_ContextAlreadyEnded_SaysSo(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	entered := make(chan struct{}, 1)
	blockedRoute(srv, entered)
	base := startServer(t, srv)
	go func() { _, _ = get(freshClient(t), base+"/blocked") }()
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := srv.Shutdown(ctx)

	if !fault.Is(err, httpserver.ErrShutdownTimeout) {
		t.Fatalf("Shutdown = %v, want ErrShutdownTimeout", err)
	}
	// The ten seconds of Config.ShutdownTimeout were never waited: the pair must not say they were.
	if strings.Contains(err.Error(), "timeout=") || !strings.Contains(err.Error(), "reason=") {
		t.Errorf("error = %q, want a reason and no timeout", err)
	}
}

func TestWriteDeadline_HandlerEndsFirstAndClientGetsTheAnswer(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{WriteTimeout: 500 * time.Millisecond})
	var endedAt time.Time
	srv.Group("").Get("/slow", func(c *httpserver.Ctx) error {
		<-c.Context().Done()
		endedAt = time.Now()
		return nil
	})
	base := startServer(t, srv)

	start := time.Now()
	res, err := get(freshClient(t), base+"/slow")

	// An EOF here is the bug: the handler's context ended at its deadline and the client was left without the 504.
	if err != nil {
		t.Fatalf("GET /slow: %v, want the 504 answer", err)
	}
	if res.Status != 504 || !strings.Contains(res.Body, `"code":9`) {
		t.Errorf("answer = %+v, want 504 with code 9", res)
	}
	if endedAt.Sub(start) >= 500*time.Millisecond {
		t.Errorf("handler context ended after %v, want before the write deadline", endedAt.Sub(start))
	}
	lines := buf.find("http.request.failed")
	if len(lines) != 1 || lines[0]["status"] != 504.0 || lines[0]["level"] != "ERROR" {
		t.Errorf("failed lines = %v, want one ERROR with status 504", lines)
	}
}

func TestReadTimeout_AlsoBoundsTheHeaders(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{ReadTimeout: 300 * time.Millisecond})
	startServer(t, srv)
	conn, err := net.Dial("tcp", srv.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	// A request line and one header, and then silence: the headers never end.
	if _, err := conn.Write([]byte("GET /health HTTP/1.1\r\nHost: x\r\n")); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_ = conn.SetReadDeadline(start.Add(3 * time.Second))
	_, err = io.ReadAll(conn)

	// ReadAll ends with a nil error only when the server closed the connection.
	if err != nil || time.Since(start) > 2*time.Second {
		t.Errorf("connection closed by the server = %v after %v, want closed near the 300ms read timeout", err == nil, time.Since(start))
	}
}

func TestHeaders_OverTheCapAreRefused(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	base := startServer(t, srv)
	req, err := http.NewRequest("GET", base+"/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Big", strings.Repeat("a", 80<<10))

	res, err := freshClient(t).Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer res.Body.Close()

	// The engine's own answer, in plain text: the request never reached the chain.
	if res.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status = %d, want 431", res.StatusCode)
	}
}

// A body far past the limit is refused by the engine itself, which closes the connection with the
// rest unread, so the client may lose the answer. What holds on every engine is that the server
// answers it with the envelope and logs it once, and that a client that does get an answer got 400.
func TestBodyLimit_FarPastTheLimit_RefusedAndLoggedOnce(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{BodyLimit: 1024})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var in struct{}
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(201, in)
	})
	base := startServer(t, srv)
	body := strings.NewReader(`{"name":"` + strings.Repeat("a", 2<<20) + `"}`)

	res, err := freshClient(t).Post(base+"/x", "application/json", body)
	if err == nil {
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != 400 || !strings.Contains(string(raw), `"code":90102`) {
			t.Errorf("answer = %d %s, want 400 with code 90102", res.StatusCode, raw)
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	for len(buf.find("http.request.failed")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	lines := buf.find("http.request.failed")
	if len(lines) != 1 || lines[0]["status"] != 400.0 || lines[0]["level"] != "WARN" {
		t.Errorf("failed lines = %v, want one WARN with status 400", lines)
	}
}

// Fiber reuses the buffers a request's strings point into: what a handler reads must still be what
// the client sent on the next request of the same connection, even after the handler returned.
func TestKeepAlive_StringsSurviveTheNextRequest(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	type seen struct{ id, q, h string }
	var mu sync.Mutex
	var kept []seen
	srv.Group("").Get("/items/{id}", func(c *httpserver.Ctx) error {
		mu.Lock()
		defer mu.Unlock()
		kept = append(kept, seen{c.Param("id"), c.Query("q"), c.Header("X-Probe")})
		return c.JSON(200, "ok")
	})
	base := startServer(t, srv)
	client := freshClient(t)

	const requests = 50
	for i := range requests {
		// The same length every time, so the engine's buffer is overwritten in place.
		n := fmt.Sprintf("%04d", i)
		req, err := http.NewRequest("GET", base+"/items/id"+n+"?q=query"+n, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Probe", "probe"+n)
		res, err := client.Do(req)
		if err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
	}

	mu.Lock()
	defer mu.Unlock()
	for i, got := range kept {
		n := fmt.Sprintf("%04d", i)
		want := seen{"id" + n, "query" + n, "probe" + n}
		if got != want {
			t.Errorf("request %d read %+v, want %+v", i, got, want)
		}
	}
}

// A handler that outlives the shutdown's deadline is told: its context ends when the connections are
// cut, since a client leaving cannot end it on this engine, and the request is logged as Canceled
// (499, a warning) whatever the handler returned.
func TestShutdown_Forced_EndsTheHandlersContext(t *testing.T) {
	tests := []struct {
		name    string
		giveRet error
	}{
		{"returns nil", nil},
		{"returns a failure of its own", errors.New("driver: operation was canceled")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, buf := newServer(t, httpserver.Config{ShutdownTimeout: 100 * time.Millisecond})
			entered := make(chan struct{}, 1)
			ended := make(chan struct{})
			srv.Group("").Get("/blocked", func(c *httpserver.Ctx) error {
				entered <- struct{}{}
				<-c.Context().Done()
				close(ended)
				return tt.giveRet
			})
			base := startServer(t, srv)
			go func() { _, _ = get(freshClient(t), base+"/blocked") }()
			<-entered

			err := srv.Shutdown(context.Background())

			if !fault.Is(err, httpserver.ErrShutdownTimeout) {
				t.Fatalf("Shutdown = %v, want ErrShutdownTimeout", err)
			}
			select {
			case <-ended:
			case <-time.After(3 * time.Second):
				t.Fatal("the handler's context did not end after the forced close")
			}
			deadline := time.Now().Add(3 * time.Second)
			for len(buf.find("http.request.failed")) == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			lines := buf.find("http.request.failed")
			if len(lines) != 1 || lines[0]["status"] != 499.0 || lines[0]["level"] != "WARN" {
				t.Errorf("failed lines = %v, want one WARN with status 499", lines)
			}
		})
	}
}

// rawExchange writes request to a fresh connection (in a goroutine, so the answer is read while a
// long body is still being written, as a client that reads would) and returns what the server sent
// back until it closed or went quiet.
func rawExchange(t *testing.T, addr string, request func(w io.Writer)) string {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go func() { request(conn) }()
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	raw, _ := io.ReadAll(conn)
	return string(raw)
}

// A chunked body past the limit and the margin makes fasthttp reset the request it was reading, so
// the headers are gone by the time the engine reports it: the answer and the log must still be those
// of the POST that was sent, and an allowed origin must still be able to read the answer.
func TestBodyLimit_ChunkedFarPastTheLimit_KeepsTheRequest(t *testing.T) {
	const origin = "http://localhost:3000"
	srv, buf := newServer(t, httpserver.Config{BodyLimit: 1024, Origins: []string{origin}})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var in struct{}
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(201, in)
	})
	startServer(t, srv)

	got := rawExchange(t, srv.Addr().String(), func(w io.Writer) {
		_, _ = io.WriteString(w, "POST /x HTTP/1.1\r\nHost: x\r\nOrigin: "+origin+"\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n")
		chunk := strings.Repeat("a", 4096)
		for range 100 {
			if _, err := io.WriteString(w, "1000\r\n"+chunk+"\r\n"); err != nil {
				return
			}
		}
	})

	if !strings.HasPrefix(got, "HTTP/1.1 400") || !strings.Contains(got, `"code":90102`) {
		t.Errorf("answer = %.200q, want a 400 with code 90102", got)
	}
	if !strings.Contains(strings.ToLower(got), "access-control-allow-origin: "+origin) {
		t.Errorf("answer = %.400q, want Access-Control-Allow-Origin for the allowed origin", got)
	}
	lines := buf.find("http.request.failed")
	if len(lines) != 1 || lines[0]["method"] != "POST" || lines[0]["route"] != "" || lines[0]["status"] != 400.0 {
		t.Errorf("failed lines = %v, want one for POST with status 400", lines)
	}
}

// The copy of a chunked request's headers lives only as long as its request: refusing chunked
// bodies over and over, on connections that fasthttp serves from the same pooled objects, must not
// leave anything behind (the heap is measured, after a collection).
func TestBodyLimit_ChunkedRefusals_LeaveNothingBehind(t *testing.T) {
	// One processor, so the pooled request objects are reused from one request to the next, which is
	// where a copy that outlived its request would pile up.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 1024})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var in struct{}
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(201, in)
	})
	startServer(t, srv)
	refuse := func(n int) {
		for range n {
			rawExchange(t, srv.Addr().String(), func(w io.Writer) {
				_, _ = io.WriteString(w, "POST /x HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n")
				chunk := "1000\r\n" + strings.Repeat("a", 4096) + "\r\n"
				for range 100 {
					if _, err := io.WriteString(w, chunk); err != nil {
						return
					}
				}
			})
		}
	}
	heapObjects := func() uint64 {
		time.Sleep(200 * time.Millisecond) // the connections' goroutines end after the client's read does
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapObjects
	}
	refuse(100)
	before := heapObjects()

	const refusals = 1000
	refuse(refusals)
	after := heapObjects()

	t.Logf("heap objects: %d before, %d after", before, after)
	// A copy left behind is a few objects for each refusal; the rest is noise.
	if growth := int64(after) - int64(before); growth > refusals/10 {
		t.Errorf("the heap grew by %d objects over %d refused chunked requests, want it flat", growth, refusals)
	}
}

// A copy that outlived its request would answer for the next one on the same connection: here a
// chunked request that completes, then a refusal whose headers are intact (Content-Length), from
// another allowed origin and with another method. The answer and the log are the second one's own.
func TestBodyLimit_ChunkedThenRefusal_OnOneConnection_KeepsEachOwnRequest(t *testing.T) {
	const first, second = "http://localhost:3000", "http://localhost:4000"
	srv, buf := newServer(t, httpserver.Config{BodyLimit: 1024, Origins: []string{first, second}})
	handler := func(c *httpserver.Ctx) error {
		var in struct{}
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, in)
	}
	srv.Group("").Post("/x", handler)
	srv.Group("").Put("/x", handler)
	startServer(t, srv)
	conn, err := net.Dial("tcp", srv.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	br := bufio.NewReader(conn)

	_, _ = io.WriteString(conn, "POST /x HTTP/1.1\r\nHost: x\r\nOrigin: "+first+"\r\nContent-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{}\r\n0\r\n\r\n")
	res, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("first answer: %v", err)
	}
	_, _ = io.Copy(io.Discard, res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || res.Header.Get("Access-Control-Allow-Origin") != first {
		t.Fatalf("first answer = %d %v, want 200 for its own origin", res.StatusCode, res.Header)
	}

	// Headers only: the engine refuses on the declared length, before any of the body.
	_, _ = io.WriteString(conn, "PUT /x HTTP/1.1\r\nHost: x\r\nOrigin: "+second+"\r\nContent-Type: application/json\r\nContent-Length: 1048576\r\n\r\n")
	res, err = http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("second answer: %v", err)
	}
	raw, _ := io.ReadAll(res.Body)
	res.Body.Close()

	if res.StatusCode != 400 || !strings.Contains(string(raw), `"code":90102`) {
		t.Errorf("second answer = %d %s, want a 400 with code 90102", res.StatusCode, raw)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != second {
		t.Errorf("Access-Control-Allow-Origin = %q, want the second request's own origin %q", got, second)
	}
	lines := buf.find("http.request.failed")
	if len(lines) != 1 || lines[0]["method"] != "PUT" {
		t.Errorf("failed lines = %v, want one, for PUT", lines)
	}
}

// fasthttp's header timeout is its ReadTimeout, so the engine runs it at min(5s, ReadTimeout) and
// gives the body the whole ReadTimeout once the headers are in.
func TestReadTimeout_HeaderTrickleIsCutAtFiveSeconds(t *testing.T) {
	t.Parallel()
	srv, _ := newServer(t, httpserver.Config{ReadTimeout: 30 * time.Second})
	startServer(t, srv)
	conn, err := net.Dial("tcp", srv.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("GET /health HTTP/1.1\r\nHost: x\r\n")); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_ = conn.SetReadDeadline(start.Add(20 * time.Second))
	_, _ = io.ReadAll(conn)

	if took := time.Since(start); took < 4*time.Second || took > 8*time.Second {
		t.Errorf("a header that never ended was cut after %v, want about 5s", took)
	}
}

func TestReadTimeout_SlowBodyWithinReadTimeoutIsAccepted(t *testing.T) {
	t.Parallel()
	srv, _ := newServer(t, httpserver.Config{ReadTimeout: 9 * time.Second})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var in struct{ A int }
		if err := c.Decode(&in); err != nil {
			return err
		}
		return c.JSON(200, in.A)
	})
	startServer(t, srv)

	got := rawExchange(t, srv.Addr().String(), func(w io.Writer) {
		_, _ = io.WriteString(w, "POST /x HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 7\r\nConnection: close\r\n\r\n")
		// Longer than the header bound, shorter than ReadTimeout.
		time.Sleep(6500 * time.Millisecond)
		_, _ = io.WriteString(w, `{"A":7}`)
	})

	if !strings.HasPrefix(got, "HTTP/1.1 200") || !strings.Contains(got, `"data":7`) {
		t.Errorf("answer = %.200q, want 200 with data 7", got)
	}
}

func TestAbsoluteFormTarget_IsServed(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	startServer(t, srv)

	got := rawExchange(t, srv.Addr().String(), func(w io.Writer) {
		_, _ = io.WriteString(w, "GET http://example.test/health?x=1 HTTP/1.1\r\nHost: example.test\r\nConnection: close\r\n\r\n")
	})

	if !strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Errorf("answer = %.200q, want 200 for an absolute-form target", got)
	}
}

// What fasthttp refuses before the chain is answered with a fixed text: its own message quotes the
// request, and a client must not be able to read its bytes back from the server.
func TestEngineRefusal_DoesNotEchoTheRequest(t *testing.T) {
	tests := []struct {
		name        string
		giveRequest string
	}{
		{"a header line with no colon", "GET /x HTTP/1.1\r\nHost: x\r\nSecretProbeToken\r\n\r\n"},
		{"a bad request line", "GET /x SecretProbeToken\r\n\r\n"},
		{"a bad header name", "GET /x HTTP/1.1\r\nHost: x\r\nSecret Probe\x01Token: 1\r\n\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, _ := newServer(t, httpserver.Config{})
			startServer(t, srv)

			got := rawExchange(t, srv.Addr().String(), func(w io.Writer) { _, _ = io.WriteString(w, tt.giveRequest) })

			if !strings.HasPrefix(got, "HTTP/1.1 400") {
				t.Fatalf("answer = %.200q, want a 400", got)
			}
			if strings.Contains(got, "Secret") || strings.Contains(got, "Probe") {
				t.Errorf("answer = %q, echoes the request", got)
			}
		})
	}
}

// The write deadline is armed when the handler returns, so an answer that is late still reaches the
// client: a handler that ignores its context and answers after Config.WriteTimeout is not cut off.
func TestWriteDeadline_LateAnswerStillReachesTheClient(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{WriteTimeout: 400 * time.Millisecond})
	srv.Group("").Get("/late", func(c *httpserver.Ctx) error {
		time.Sleep(900 * time.Millisecond)
		return c.JSON(200, "late")
	})
	base := startServer(t, srv)

	res, err := get(freshClient(t), base+"/late")

	if err != nil {
		t.Fatalf("GET /late: %v, want the answer", err)
	}
	if res.Status != 200 || !strings.Contains(res.Body, `"late"`) {
		t.Errorf("answer = %+v, want 200 with the late body", res)
	}
}
