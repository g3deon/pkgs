package telemetry_test

import (
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	collogspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	colmetricpb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	coltracepb "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

// collector stands in for an OTLP/HTTP collector: it answers every export, keeps what it was sent
// and can be told to fail or to hang.
type collector struct {
	URL string

	mu        sync.Mutex
	status    int
	hanging   bool
	echoAuth  bool
	released  chan struct{}
	release1  sync.Once
	requested []string
	headers   map[string]http.Header
	traces    []*coltracepb.ExportTraceServiceRequest
	metrics   []*colmetricpb.ExportMetricsServiceRequest
	logs      []*collogspb.ExportLogsServiceRequest
}

// newCollector registers the server's Close first and the release of a hang second: cleanups run in
// reverse, so a request stuck in a hang is freed before Close waits for it.
func newCollector(t *testing.T) *collector {
	t.Helper()
	c := &collector{status: http.StatusOK, released: make(chan struct{}), headers: map[string]http.Header{}}
	srv := httptest.NewServer(http.HandlerFunc(c.serve))
	c.URL = srv.URL
	t.Cleanup(srv.Close)
	t.Cleanup(c.release)
	return c
}

func (c *collector) setStatus(code int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = code
}

// echoAuthorization makes every answer carry the request's Authorization header in its body, as a
// proxy or a gateway that reflects what it refused does.
func (c *collector) echoAuthorization() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.echoAuth = true
}

// hang makes every later request wait until release or the end of the test.
func (c *collector) hang() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hanging = true
}

func (c *collector) release() { c.release1.Do(func() { close(c.released) }) }

func (c *collector) serve(w http.ResponseWriter, r *http.Request) {
	body := c.readBody(r)

	c.mu.Lock()
	c.requested = append(c.requested, r.URL.Path)
	c.headers[r.URL.Path] = r.Header.Clone()
	switch {
	case strings.HasSuffix(r.URL.Path, "/v1/traces"):
		req := &coltracepb.ExportTraceServiceRequest{}
		if proto.Unmarshal(body, req) == nil {
			c.traces = append(c.traces, req)
		}
	case strings.HasSuffix(r.URL.Path, "/v1/metrics"):
		req := &colmetricpb.ExportMetricsServiceRequest{}
		if proto.Unmarshal(body, req) == nil {
			c.metrics = append(c.metrics, req)
		}
	case strings.HasSuffix(r.URL.Path, "/v1/logs"):
		req := &collogspb.ExportLogsServiceRequest{}
		if proto.Unmarshal(body, req) == nil {
			c.logs = append(c.logs, req)
		}
	}
	hanging, status, echoAuth := c.hanging, c.status, c.echoAuth
	c.mu.Unlock()

	if hanging {
		select {
		case <-c.released:
		case <-r.Context().Done():
		}
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	w.WriteHeader(status)
	if echoAuth {
		// The trailing "(body: ...)" is a proxy forwarding its upstream's answer: the exporter's own
		// marker then appears inside the body too, and must not move the cut past the token.
		_, _ = io.WriteString(w, "rejected Authorization: "+r.Header.Get("Authorization")+" (body: upstream)")
	}
}

// readBody returns the request's bytes, gunzipped when the exporter compressed them; a body that
// does not decode is left empty, and the tests that read it fail on what they expected.
func (c *collector) readBody(r *http.Request) []byte {
	defer r.Body.Close()
	var reader io.Reader = r.Body
	if r.Header.Get("Content-Encoding") == "gzip" {
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil
		}
		defer gz.Close()
		reader = gz
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil
	}
	return body
}

// paths lists each distinct request path, in the order first seen.
func (c *collector) paths() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, p := range c.requested {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// header is the named header of the latest request to path, empty when there was none.
func (c *collector) header(path, name string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.headers[path].Get(name)
}

func (c *collector) spanNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, req := range c.traces {
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, span := range ss.GetSpans() {
					out = append(out, span.GetName())
				}
			}
		}
	}
	return out
}

func (c *collector) metricNames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, req := range c.metrics {
		for _, rm := range req.GetResourceMetrics() {
			for _, sm := range rm.GetScopeMetrics() {
				for _, m := range sm.GetMetrics() {
					out = append(out, m.GetName())
				}
			}
		}
	}
	return out
}

func (c *collector) logBodies() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, req := range c.logs {
		for _, rl := range req.GetResourceLogs() {
			for _, sl := range rl.GetScopeLogs() {
				for _, record := range sl.GetLogRecords() {
					out = append(out, record.GetBody().GetStringValue())
				}
			}
		}
	}
	return out
}

// resourceAttr is the string value of a resource attribute on the latest export to path.
func (c *collector) resourceAttr(path, key string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var res *resourcepb.Resource
	switch {
	case strings.HasSuffix(path, "/v1/traces"):
		if n := len(c.traces); n > 0 && len(c.traces[n-1].GetResourceSpans()) > 0 {
			res = c.traces[n-1].GetResourceSpans()[0].GetResource()
		}
	case strings.HasSuffix(path, "/v1/metrics"):
		if n := len(c.metrics); n > 0 && len(c.metrics[n-1].GetResourceMetrics()) > 0 {
			res = c.metrics[n-1].GetResourceMetrics()[0].GetResource()
		}
	case strings.HasSuffix(path, "/v1/logs"):
		if n := len(c.logs); n > 0 && len(c.logs[n-1].GetResourceLogs()) > 0 {
			res = c.logs[n-1].GetResourceLogs()[0].GetResource()
		}
	}
	for _, kv := range res.GetAttributes() {
		if kv.GetKey() == key {
			return kv.GetValue().GetStringValue()
		}
	}
	return ""
}

// closedEndpoint is a URL nothing listens on: a port that was free a moment ago.
func closedEndpoint(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return "http://" + addr
}
