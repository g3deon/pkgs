package benchkit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const probeModule = "go.g3deon.com/pkgs/tests/bench/httpserver/probe/"

// say prints one result line. t.Output writes without the file:line prefix t.Logf adds, so the
// lines can be picked out of -v output by their first word.
func say(t *testing.T, kind, engine, name string, err error) {
	t.Helper()
	result := "pass"
	if err != nil {
		result = "FAIL " + strings.Join(strings.Fields(err.Error()), " ")
	}
	fmt.Fprintf(t.Output(), "%s %s %s: %s\n", kind, engine, name, result)
}

func quietLog() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// start gives one gate its own server on a free loopback port; stop shuts it down and is safe to
// call after the gate shut it down itself.
func start(c Candidate) (srv Server, addr string, stop func(), err error) {
	srv = c.New(quietLog())
	a, err := srv.Listen("127.0.0.1:0")
	if err != nil {
		return nil, "", nil, err
	}
	stop = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}
	return srv, a.String(), stop, nil
}

// RunGates reports the gates, then the findings, one line each. A check that fails is printed, not
// failed, so an ineligible candidate is a result and the run stays green.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	say(t, "gate", c.Name, "envelope_everywhere", gateEnvelopeEverywhere(c))
	say(t, "gate", c.Name, "strings_stable", gateStringsStable(c))
	say(t, "gate", c.Name, "literal_beats_param", gateLiteralBeatsParam(c))
	say(t, "gate", c.Name, "param_decoded", gateParamDecoded(c))
	say(t, "gate", c.Name, "graceful_shutdown", gateGracefulShutdown(c))
	say(t, "gate", c.Name, "shutdown_deadline", gateShutdownDeadline(c))
	say(t, "gate", c.Name, "in_memory_test", gateInMemoryTest(c))
	value, err := findDisconnectCancels(c)
	reportFinding(t, c.Name, "disconnect_cancels", value, err)
	value, err = findOverLimitDelivery(c)
	reportFinding(t, c.Name, "over_limit_delivery", value, err)
	value, err = findModules(c)
	reportFinding(t, c.Name, "modules", value, err)
}

func reportFinding(t *testing.T, engine, name, value string, err error) {
	t.Helper()
	if err != nil {
		value = "ERROR " + strings.Join(strings.Fields(err.Error()), " ")
	}
	fmt.Fprintf(t.Output(), "finding %s %s: %s\n", engine, name, value)
}

// wire is a client that sees every status itself: no redirects followed, no connection reused
// unless the gate asks for it.
func wire(keepAlive bool, perHost int) *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives:   !keepAlive,
			MaxConnsPerHost:     perHost,
			MaxIdleConnsPerHost: max(perHost, 2),
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type answer struct {
	status int
	header http.Header
	body   []byte
}

func fetch(cl *http.Client, method, url string, body []byte, hdr ...string) (answer, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return answer{}, err
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cl.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return answer{resp.StatusCode, resp.Header, b}, err
}

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checkEnvelope wants the status and code, a 32-hex request ID and the five security headers.
func checkEnvelope(a answer, status, code int) error {
	if a.status != status {
		return fmt.Errorf("status %d, want %d (Location %q)", a.status, status, a.header.Get("Location"))
	}
	var env struct {
		Error *struct{ Code int } `json:"error"`
	}
	if err := json.Unmarshal(a.body, &env); err != nil {
		return fmt.Errorf("body is not the envelope: %q", clip(a.body))
	}
	if env.Error == nil || env.Error.Code != code {
		return fmt.Errorf("body %q, want code %d", clip(a.body), code)
	}
	if id := a.header.Get("X-Request-ID"); !requestID.MatchString(id) {
		return fmt.Errorf("X-Request-ID %q is not 32 hex", id)
	}
	for _, h := range securityHeaders {
		if a.header.Get(h[0]) != h[1] {
			return fmt.Errorf("header %s is %q", h[0], a.header.Get(h[0]))
		}
	}
	return nil
}

func clip(b []byte) string {
	if len(b) > 80 {
		b = b[:80]
	}
	return string(b)
}

// oversizeBody is valid JSON for the first BodyLimit bytes, so an engine that reads the body meets
// the limit before it meets a syntax error.
func oversizeBody(n int) []byte {
	prefix, suffix := `{"customer":"`, `"}`
	b := bytes.Repeat([]byte("a"), n)
	copy(b, prefix)
	copy(b[len(b)-len(suffix):], suffix)
	return b
}

func gateEnvelopeEverywhere(c Candidate) error {
	_, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	base := "http://" + addr
	cl := wire(false, 0)
	cases := []struct {
		name, method, path string
		status, code       int
	}{
		{"unknown path", "GET", "/nope", 404, 90101},
		{"wrong method", "DELETE", "/orders/1", 404, 90101},
		{"empty segment", "GET", "/orders//1", 404, 90101},
		{"dot-dot segment", "GET", "/orders/../orders/1", 404, 90101},
		{"panic", "GET", "/panic", 500, 12},
	}
	for _, tt := range cases {
		a, err := fetch(cl, tt.method, base+tt.path, nil)
		if err == nil {
			err = checkEnvelope(a, tt.status, tt.code)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", tt.name, err)
		}
	}
	// An engine may answer a body over the limit while the client is still writing it, so the
	// outcome is repeated: a refusal that sometimes never reaches the client is a failure.
	big := oversizeBody(BodyLimit + 1)
	const attempts = 10
	var failed int
	var first error
	for range attempts {
		a, err := fetch(cl, "POST", base+"/orders", big)
		if err == nil {
			err = checkEnvelope(a, 400, 90102)
		}
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("over-limit body: %d of %d attempts failed, first: %w", failed, attempts, first)
	}
	return nil
}

func gateStringsStable(c Candidate) error {
	_, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	resetKept()
	// 200 requests at once over 20 connections, so every connection is reused and an engine that
	// hands out its read buffer overwrites what an earlier handler kept.
	cl := wire(true, 20)
	defer cl.CloseIdleConnections()
	const n = 200
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			s := fmt.Sprint(i)
			a, err := fetch(cl, "GET", "http://"+addr+"/keep/v"+s+"?q=q"+s, nil, "X-K", "k"+s)
			if err == nil && a.status != 200 {
				err = fmt.Errorf("status %d", a.status)
			}
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if len(probe.kept) != n {
		return fmt.Errorf("%d handlers ran, want %d", len(probe.kept), n)
	}
	var bad int
	var example [3]string
	for _, k := range probe.kept {
		suffix, ok := strings.CutPrefix(k[0], "v")
		if !ok || k[1] != "q"+suffix || k[2] != "k"+suffix {
			if bad == 0 {
				example = k
			}
			bad++
		}
	}
	if bad > 0 {
		return fmt.Errorf("%d of %d kept triples changed, e.g. %q", bad, n, example)
	}
	return nil
}

func gateLiteralBeatsParam(c Candidate) error {
	_, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	a, err := fetch(wire(false, 0), "GET", "http://"+addr+"/orders/count", nil)
	if err != nil {
		return err
	}
	var env struct{ Data struct{ Count int } }
	if a.status != 200 || json.Unmarshal(a.body, &env) != nil || env.Data.Count != 7 {
		return fmt.Errorf("status %d body %q, want the count route", a.status, clip(a.body))
	}
	return nil
}

func gateParamDecoded(c Candidate) error {
	_, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	a, err := fetch(wire(false, 0), "GET", "http://"+addr+"/echo/a%20b", nil)
	if err != nil {
		return err
	}
	var env struct{ Data string }
	if a.status != 200 || json.Unmarshal(a.body, &env) != nil || env.Data != "a b" {
		return fmt.Errorf("status %d body %q, want data %q", a.status, clip(a.body), "a b")
	}
	return nil
}

// rawGet sends a request by hand, so the gate holds the connection and decides when to drop it.
func rawGet(addr, target string) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	_, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: bench\r\n\r\n", target)
	if err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

func gateGracefulShutdown(c Candidate) error {
	srv, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	type result struct {
		a   answer
		err error
	}
	got := make(chan result, 1)
	go func() {
		a, err := fetch(wire(false, 0), "GET", "http://"+addr+"/slow?ms=1000", nil)
		got <- result{a, err}
	}()
	time.Sleep(100 * time.Millisecond)
	down := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		down <- srv.Shutdown(ctx)
	}()
	time.Sleep(100 * time.Millisecond)
	var refused error
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		refused = fmt.Errorf("a new connection was accepted after Shutdown began")
	}
	r := <-got
	if r.err != nil || r.a.status != 200 {
		return fmt.Errorf("request in flight: status %d, error %v", r.a.status, r.err)
	}
	if err := <-down; err != nil {
		return fmt.Errorf("Shutdown returned %w", err)
	}
	return refused
}

func gateShutdownDeadline(c Candidate) error {
	srv, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	conn, err := rawGet(addr, "/slow")
	if err != nil {
		return err
	}
	defer conn.Close()
	time.Sleep(100 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	began := time.Now()
	err = srv.Shutdown(ctx)
	if took := time.Since(began); err == nil || took > time.Second {
		return fmt.Errorf("Shutdown returned %v after %v, want an error within 1s", err, took)
	}
	return nil
}

func gateInMemoryTest(c Candidate) error {
	srv, addr, stop, err := start(c)
	if err != nil {
		return err
	}
	defer stop()
	req, err := http.NewRequest("GET", "http://bench.local/orders/42", nil)
	if err != nil {
		return err
	}
	resp, err := srv.Test(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	mem, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	a, err := fetch(wire(false, 0), "GET", "http://"+addr+"/orders/42", nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != a.status || !bytes.Equal(mem, a.body) {
		return fmt.Errorf("in memory %d %q, over the wire %d %q", resp.StatusCode, clip(mem), a.status, clip(a.body))
	}
	return nil
}

func findDisconnectCancels(c Candidate) (string, error) {
	_, addr, stop, err := start(c)
	if err != nil {
		return "", err
	}
	defer stop()
	for len(probe.slowEnded) > 0 {
		<-probe.slowEnded
	}
	conn, err := rawGet(addr, "/slow?ms=3000")
	if err != nil {
		return "", err
	}
	time.Sleep(100 * time.Millisecond)
	conn.Close()
	select {
	case <-probe.slowEnded:
		return "yes", nil
	case <-time.After(time.Second):
		return "no", nil
	}
}

// findModules counts the modules a program that imports only this engine's server compiles,
// the bench's own module included.
func findModules(c Candidate) (string, error) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}}{{end}}", probeModule+c.Name).Output()
	if err != nil {
		return "", err
	}
	var mods []string
	for m := range strings.FieldsSeq(string(out)) {
		mods = append(mods, m)
	}
	slices.Sort(mods)
	mods = slices.Compact(mods)
	return fmt.Sprintf("%d", len(mods)), nil
}

// findOverLimitDelivery sends a body one byte over the limit and one twice the limit, twenty times
// each way: with a client that reads the answer while it is still writing (what the engine sent),
// and with Go's net/http client (what a Go program receives when the engine closes with the body
// unread, a reset that can discard the answer).
func findOverLimitDelivery(c Candidate) (string, error) {
	_, addr, stop, err := start(c)
	if err != nil {
		return "", err
	}
	defer stop()
	const attempts = 20
	var out []string
	for _, size := range []struct {
		name string
		n    int
	}{{"limit+1B", BodyLimit + 1}, {"2x limit", 2 * BodyLimit}} {
		big := oversizeBody(size.n)
		var sent, received int
		for range attempts {
			conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
			if err != nil {
				return "", err
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			go func() {
				fmt.Fprintf(conn, "POST /orders HTTP/1.1\r\nHost: bench\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", len(big))
				_, _ = conn.Write(big)
			}()
			resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				if checkEnvelope(answer{resp.StatusCode, resp.Header, b}, 400, 90102) == nil {
					sent++
				}
			}
			conn.Close()
		}
		cl := wire(false, 0)
		for range attempts {
			a, err := fetch(cl, "POST", "http://"+addr+"/orders", big)
			if err == nil && checkEnvelope(a, 400, 90102) == nil {
				received++
			}
		}
		out = append(out, fmt.Sprintf("%s: answer sent %d/%d, received by Go's http.Client %d/%d", size.name, sent, attempts, received, attempts))
	}
	return strings.Join(out, "; "), nil
}
