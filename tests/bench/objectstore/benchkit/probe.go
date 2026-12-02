package benchkit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// CountingTransport counts the requests that pass through it, by method and by the S3 sub-resource
// they name (?uploads, ?partNumber, ?uploadId), so a probe can tell a single PUT from a multipart
// upload.
type CountingTransport struct {
	mu    sync.Mutex
	calls map[string]int
}

func (c *CountingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	kind := r.Method
	switch q := r.URL.Query(); {
	case q.Has("uploads"):
		kind += " ?uploads"
	case q.Has("partNumber"):
		kind += " ?partNumber"
	case q.Has("uploadId"):
		kind += " ?uploadId"
	}
	c.mu.Lock()
	if c.calls == nil {
		c.calls = map[string]int{}
	}
	c.calls[kind]++
	c.mu.Unlock()
	return http.DefaultTransport.RoundTrip(r)
}

// Take returns what was counted since the last Take, as "METHOD ?kind=count, ...", and resets.
func (c *CountingTransport) Take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	parts := make([]string, 0, len(c.calls))
	for k, n := range c.calls {
		parts = append(parts, fmt.Sprintf("%s=%d", k, n))
	}
	c.calls = nil
	slices.Sort(parts)
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}

// probe prints one line of a probe's result.
func probe(t *testing.T, c Candidate, name, format string, args ...any) {
	t.Helper()
	fmt.Fprintf(t.Output(), "probe %s %s: %s\n", c.Name, name, fmt.Sprintf(format, args...))
}

// ProbeEmptyAndTiny (a): an unknown-length upload of 0 bytes and of 1 byte works and reads back.
func ProbeEmptyAndTiny(t *testing.T, c Candidate) {
	cl, _ := connect(t, c)
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	for _, n := range []int{0, 1} {
		key := fmt.Sprintf("probe/tiny/%d", n)
		err := cl.PutUnknown(ctx, key, OnlyReader(bytes.NewReader(Payload(n))), "")
		if err != nil {
			probe(t, c, fmt.Sprintf("a_put_%d_bytes", n), "FAIL %v", err)
			continue
		}
		var got bytes.Buffer
		_, err = cl.Get(ctx, key, &got)
		size, _, serr := cl.Stat(ctx, key)
		ok := err == nil && serr == nil && size == int64(n) && bytes.Equal(got.Bytes(), Payload(n))
		probe(t, c, fmt.Sprintf("a_put_%d_bytes", n), "works=%v size=%d", ok, size)
	}
}

// ProbeRequests (d): the requests one unknown-length Put makes, for bodies around the part size.
func ProbeRequests(t *testing.T, c Candidate) {
	rt := &CountingTransport{}
	endpoint := NeedMinIO(t)
	cl, err := c.NewVia(endpoint, "", BucketName(c), rt)
	if err != nil {
		t.Fatal(err)
	}
	connect(t, c) // the bucket
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	rt.Take()
	for _, size := range []struct {
		name  string
		bytes int
	}{
		{"0B", 0}, {"1B", 1}, {"1KiB", 1 << 10}, {"7MiB", 7 << 20}, {"8MiB", 8 << 20},
		{"8MiB+1", 8<<20 + 1}, {"17MiB", 17 << 20},
	} {
		err := cl.PutUnknown(ctx, "probe/requests/"+size.name, OnlyReader(bytes.NewReader(Payload(size.bytes))), "")
		probe(t, c, "d_requests_PutUnknown_"+size.name, "%s (error: %v)", rt.Take(), err)
	}
}

// ProbeRetries (e): against a server that always answers 503, how many requests a Stat and a small
// PutUnknown make and how long the call takes; and the time to fail against a closed port. The
// design's policy is 3 attempts with backoff capped at 1 s.
func ProbeRetries(t *testing.T, c Candidate) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.Method != http.MethodHead {
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>SlowDown</Code><Message>slow</Message></Error>`)
		}
	}))
	defer srv.Close()

	endpoint := withUser(t, srv.URL)
	cl, err := c.New(endpoint, "", "retry-probe")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []struct {
		name string
		do   func(context.Context) error
	}{
		{"Stat", func(ctx context.Context) error { _, _, err := cl.Stat(ctx, "k"); return err }},
		{"PutUnknown_1KiB", func(ctx context.Context) error {
			return cl.PutUnknown(ctx, "k", OnlyReader(bytes.NewReader(Payload(1<<10))), "")
		}},
	} {
		hits.Store(0)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		start := time.Now()
		err := call.do(ctx)
		elapsed := time.Since(start)
		cancel()
		probe(t, c, "e_503_"+call.name, "requests=%d elapsed=%s failed=%v", hits.Load(), elapsed.Round(time.Millisecond), err != nil)
	}

	// A refused connection: bind a port, free it, and call it.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := withUser(t, "http://"+ln.Addr().String())
	_ = ln.Close()
	cl, err = c.New(closed, "", "retry-probe")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	start := time.Now()
	_, _, err = cl.Stat(ctx, "k")
	probe(t, c, "e_refused_Stat", "elapsed=%s failed=%v", time.Since(start).Round(time.Millisecond), err != nil)
}

func withUser(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("probe", "probe-secret")
	return u
}

// ProbeVariant prints, for a variant of a candidate's settings (an alternative the driver could
// ship), the requests of PutUnknown at a few sizes and the 64 MiB streaming peak, three times.
// rt must be the counting transport cl sends through.
func ProbeVariant(t *testing.T, c Candidate, variant string, cl Client, rt *CountingTransport) {
	EnsureBucket(t, c)
	ctx, cancel := context.WithTimeout(context.Background(), 3*callTimeout)
	defer cancel()
	rt.Take()
	for _, size := range []struct {
		name  string
		bytes int
	}{{"0B", 0}, {"1KiB", 1 << 10}, {"8MiB", 8 << 20}, {"8MiB+1", 8<<20 + 1}, {"17MiB", 17 << 20}} {
		err := cl.PutUnknown(ctx, "probe/variant/"+size.name, OnlyReader(bytes.NewReader(Payload(size.bytes))), "")
		probe(t, c, "variant_"+variant+"_requests_"+size.name, "%s (error: %v)", rt.Take(), err)
	}
	for i := range 3 {
		peak, err := streams(ctx, cl)
		probe(t, c, fmt.Sprintf("variant_%s_streams_peak_run%d", variant, i+1), "%.1f MiB gate-ok=%v", float64(peak)/(1<<20), err == nil)
	}
}
