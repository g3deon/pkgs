package benchkit

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Client is what the S3 driver needs from a library, in the shape the driver would use it: each
// adapter does what the shipped code would do, so a benchmark measures that path and no other.
type Client interface {
	MakeBucket(ctx context.Context) error
	// PutUnknown is the path the driver ships: a body of unknown length through the library's
	// upload path, in parts.
	PutUnknown(ctx context.Context, key string, body io.Reader, contentType string) error
	// PutKnown is a finding, not a candidate path: the library's native known-length upload.
	PutKnown(ctx context.Context, key string, body []byte) error
	// Get makes the request before it reads (minio-go: Stat first, since its GetObject is lazy) and
	// copies the object to w.
	Get(ctx context.Context, key string, w io.Writer) (int64, error)
	Stat(ctx context.Context, key string) (size int64, contentType string, err error)
	// List counts the keys under prefix, at any depth.
	List(ctx context.Context, prefix string) (int, error)
	IsNotFound(err error) bool
}

// Candidate is one library behind the Client shape.
type Candidate struct {
	Name string
	// New connects with the URL's credentials (secret "" keeps the URL's; any other value replaces
	// it, for the no_secret gate), path-style, region us-east-1, part size 8 MiB, concurrency 2,
	// checksums only when required, 3 attempts with backoff capped at 1 s.
	New func(endpoint *url.URL, secret, bucket string) (Client, error)
	// NewVia is New with the HTTP round tripper the client sends through, for the probes that count
	// or shape requests.
	NewVia func(endpoint *url.URL, secret, bucket string, rt http.RoundTripper) (Client, error)
}

const (
	callTimeout = 3 * time.Minute
	// bigObject is the streaming gate's object: twice the 32 MiB the design allows a Put to hold.
	bigObject = 64 << 20
	// growthLimit is half of bigObject (design: "growth under half the object").
	growthLimit = bigObject / 2
)

var (
	bucketMu sync.Mutex
	buckets  = map[string]bool{}
)

// BucketName is the bucket a process uses for c: one per process and candidate.
func BucketName(c Candidate) string { return fmt.Sprintf("bench-%d-%s", os.Getpid(), c.Name) }

// connect returns a client for c, and the URL it connected to, on the MinIO of the environment, with the process's bucket made.
// It skips tb when there is no server.
func connect(tb testing.TB, c Candidate) (Client, *url.URL) {
	tb.Helper()
	endpoint := NeedMinIO(tb)
	name := BucketName(c)
	cl, err := c.New(endpoint, "", name)
	if err != nil {
		tb.Fatal(err)
	}
	bucketMu.Lock()
	defer bucketMu.Unlock()
	if !buckets[name] {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		defer cancel()
		if err := cl.MakeBucket(ctx); err != nil {
			tb.Fatalf("make bucket: %v", err)
		}
		buckets[name] = true
	}
	return cl, endpoint
}

// EnsureBucket makes the process's bucket for c, or skips tb when there is no server.
func EnsureBucket(tb testing.TB, c Candidate) { tb.Helper(); connect(tb, c) }

// Report prints a gate's line: pass when err is nil, FAIL with its text otherwise.
func Report(t *testing.T, candidate, gate string, err error) {
	t.Helper()
	if err != nil {
		fmt.Fprintf(t.Output(), "gate %s %s: FAIL %v\n", candidate, gate, err)
		return
	}
	fmt.Fprintf(t.Output(), "gate %s %s: pass\n", candidate, gate)
}

// Finding prints a measured value that is recorded and not scored.
func Finding(t *testing.T, candidate, name, value string) {
	t.Helper()
	fmt.Fprintf(t.Output(), "finding %s %s: %s\n", candidate, name, value)
}

// RunGates runs the four gates of the design against the MinIO of the environment and prints one
// line each. It never fails the run: the orchestrator reads the lines.
func RunGates(t *testing.T, c Candidate) {
	cl, endpoint := connect(t, c)
	ctx, cancel := context.WithTimeout(context.Background(), 3*callTimeout)
	defer cancel()

	Report(t, c.Name, "roundtrip", roundtrip(ctx, cl))
	peak, err := streams(ctx, cl)
	Finding(t, c.Name, "streams_peak", fmt.Sprintf("%.1f MiB", float64(peak)/(1<<20)))
	Report(t, c.Name, "streams", err)
	Report(t, c.Name, "not_found", notFound(ctx, cl))
	Report(t, c.Name, "no_secret", noSecret(ctx, c, endpoint))
}

const gateType = "application/x-gate; charset=utf-8"

// roundtrip: 1 KiB, 1 MiB and 32 MiB come back with the same bytes, size and content type.
func roundtrip(ctx context.Context, cl Client) error {
	for _, size := range Sizes {
		key := "gate/roundtrip/" + size.Name
		want := Payload(size.Bytes)
		if err := cl.PutUnknown(ctx, key, OnlyReader(bytes.NewReader(want)), gateType); err != nil {
			return fmt.Errorf("%s: put: %w", size.Name, err)
		}
		n, ct, err := cl.Stat(ctx, key)
		if err != nil {
			return fmt.Errorf("%s: stat: %w", size.Name, err)
		}
		if n != int64(size.Bytes) || ct != gateType {
			return fmt.Errorf("%s: stat gave %d bytes of %q", size.Name, n, ct)
		}
		var got bytes.Buffer
		if _, err := cl.Get(ctx, key, &got); err != nil {
			return fmt.Errorf("%s: get: %w", size.Name, err)
		}
		if !bytes.Equal(got.Bytes(), want) {
			return fmt.Errorf("%s: the bytes read are not the bytes written", size.Name)
		}
	}
	return nil
}

// streams: a 64 MiB body of unknown length leaves the live heap under 32 MiB higher at every
// sample. It returns the peak growth whether or not the gate passes.
func streams(ctx context.Context, cl Client) (uint64, error) {
	var putErr error
	growth := LiveHeapGrowth(func(sample func()) {
		putErr = cl.PutUnknown(ctx, "gate/streams", &GenReader{Left: bigObject, Sample: sample}, "")
	})
	if putErr != nil {
		return growth, putErr
	}
	if n, _, err := cl.Stat(ctx, "gate/streams"); err != nil || n != bigObject {
		return growth, fmt.Errorf("the object has %d bytes (error %v), want %d", n, err, bigObject)
	}
	if growth >= growthLimit {
		return growth, fmt.Errorf("the live heap grew %d MiB, limit %d MiB", growth>>20, growthLimit>>20)
	}
	return growth, nil
}

// StreamPeak runs the streams gate's measure on cl: the peak live-heap growth during a 64 MiB
// unknown-length PutUnknown, and the gate's verdict (nil when under 32 MiB).
func StreamPeak(ctx context.Context, cl Client) (uint64, error) { return streams(ctx, cl) }

// notFound: a missing key is recognised from Get and from Stat.
func notFound(ctx context.Context, cl Client) error {
	const key = "gate/missing"
	if _, err := cl.Get(ctx, key, io.Discard); err == nil || !cl.IsNotFound(err) {
		return fmt.Errorf("get of a missing key gave %v", err)
	}
	if _, _, err := cl.Stat(ctx, key); err == nil || !cl.IsNotFound(err) {
		return fmt.Errorf("stat of a missing key gave %v", err)
	}
	return nil
}

// noSecret: with a wrong secret, the text of the error and its %+v hold no byte of it.
func noSecret(ctx context.Context, c Candidate, endpoint *url.URL) error {
	secret := "NOTTHESECRET-" + rand.Text()
	cl, err := c.New(endpoint, secret, BucketName(c))
	if err != nil {
		return err
	}
	for _, call := range []struct {
		name string
		do   func() error
	}{
		{"stat", func() error { _, _, err := cl.Stat(ctx, "gate/roundtrip/1KiB"); return err }},
		{"get", func() error { _, err := cl.Get(ctx, "gate/roundtrip/1KiB", io.Discard); return err }},
	} {
		err := call.do()
		if err == nil {
			return fmt.Errorf("%s with a wrong secret succeeded", call.name)
		}
		for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err)} {
			if strings.Contains(text, secret) {
				return fmt.Errorf("%s: the error holds the secret", call.name)
			}
		}
	}
	return nil
}

// BenchmarkAll runs the scored benchmarks (PutUnknown, Get, Stat, List100) and the findings
// (PutKnown) for c against the MinIO of the environment. Objects are made before the timer starts.
func BenchmarkAll(b *testing.B, c Candidate) {
	cl, _ := connect(b, c)
	ctx := b.Context()

	for _, size := range Sizes {
		payload := Payload(size.Bytes)
		b.Run("PutUnknown/"+size.Name, func(b *testing.B) {
			b.SetBytes(int64(size.Bytes))
			b.ReportAllocs()
			for b.Loop() {
				if err := cl.PutUnknown(ctx, "bench/put-unknown/"+size.Name, OnlyReader(bytes.NewReader(payload)), ""); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("PutKnown/"+size.Name, func(b *testing.B) {
			b.SetBytes(int64(size.Bytes))
			b.ReportAllocs()
			for b.Loop() {
				if err := cl.PutKnown(ctx, "bench/put-known/"+size.Name, payload); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Get/"+size.Name, func(b *testing.B) {
			key := "bench/get/" + size.Name
			if err := cl.PutKnown(ctx, key, payload); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(size.Bytes))
			b.ReportAllocs()
			for b.Loop() {
				n, err := cl.Get(ctx, key, io.Discard)
				if err != nil || n != int64(size.Bytes) {
					b.Fatalf("read %d bytes, error %v", n, err)
				}
			}
		})
	}

	b.Run("Stat", func(b *testing.B) {
		const key = "bench/stat"
		if err := cl.PutKnown(ctx, key, Payload(1<<10)); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			if _, _, err := cl.Stat(ctx, key); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("List100", func(b *testing.B) {
		small := Payload(16)
		for i := range 100 {
			if err := cl.PutKnown(ctx, fmt.Sprintf("bench/list/%03d", i), small); err != nil {
				b.Fatal(err)
			}
		}
		b.ReportAllocs()
		for b.Loop() {
			n, err := cl.List(ctx, "bench/list/")
			if err != nil || n != 100 {
				b.Fatalf("listed %d keys, error %v", n, err)
			}
		}
	})
}

// GenReader produces Left pseudo-random bytes and then io.EOF, and has nothing but Read (no Len,
// Seek or WriteTo), so a store sees a stream of unknown length. Sample, when set, is called every
// SampleEvery bytes and once at the end.
type GenReader struct {
	Left   int
	Sample func()

	state, since uint64
	started      bool
}

func (g *GenReader) Read(p []byte) (int, error) {
	if !g.started {
		g.started, g.state = true, 0x9E3779B97F4A7C15
	}
	if g.Left == 0 {
		if g.Sample != nil {
			g.Sample()
			g.Sample = nil
		}
		return 0, io.EOF
	}
	n := min(len(p), g.Left)
	for i := range n {
		g.state ^= g.state << 13
		g.state ^= g.state >> 7
		g.state ^= g.state << 17
		p[i] = byte(g.state)
	}
	g.Left -= n
	g.since += uint64(n)
	if g.since >= SampleEvery && g.Sample != nil {
		g.since = 0
		g.Sample()
	}
	return n, nil
}
