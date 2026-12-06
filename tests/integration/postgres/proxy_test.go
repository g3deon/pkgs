//go:build integration

package postgres_test

import (
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// proxy forwards TCP connections to a target and can cut them, which is how the tests lose a
// connection the way a network does: the server never says goodbye.
type proxy struct {
	ln net.Listener
	wg sync.WaitGroup

	mu       sync.Mutex
	closed   bool // no new connection is accepted or kept
	conns    map[net.Conn]struct{}
	accepted int // connections ever forwarded, closed or not
}

// newProxy listens on a free local port and forwards to target ("host:port"). The cleanup stops it and
// waits for every goroutine it started.
func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &proxy{ln: ln, conns: make(map[net.Conn]struct{})}
	p.wg.Go(func() { p.accept(target) })
	t.Cleanup(func() {
		p.Close()
		p.DropAll()
		p.wg.Wait()
	})
	return p
}

// Accepted is how many connections the proxy has forwarded, closed or not.
func (p *proxy) Accepted() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.accepted
}

// Addr is the "host:port" a client connects to.
func (p *proxy) Addr() string { return p.ln.Addr().String() }

// Close stops accepting; connections already forwarded go on until DropAll. It is safe to call twice.
func (p *proxy) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.closed = true
		p.ln.Close()
	}
}

// DropAll closes every forwarded connection, on both sides. It is safe to call at any time and twice.
func (p *proxy) DropAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		c.Close()
	}
	clear(p.conns)
}

func (p *proxy) accept(target string) {
	for {
		client, err := p.ln.Accept()
		if err != nil {
			return // the listener was closed
		}
		server, err := net.DialTimeout("tcp", target, 5*time.Second)
		if err != nil {
			client.Close()
			continue
		}
		if !p.track(client, server) {
			continue
		}
		p.wg.Go(func() { pipe(server, client) })
		p.wg.Go(func() { pipe(client, server) })
	}
}

// track keeps both ends for DropAll. After Close it keeps nothing and closes them: a connection
// accepted while the test shuts the proxy down must not outlive it.
func (p *proxy) track(a, b net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		a.Close()
		b.Close()
		return false
	}
	p.accepted++
	p.conns[a] = struct{}{}
	p.conns[b] = struct{}{}
	return true
}

// pipe copies src to dst until either side ends, then closes both so the opposite pipe ends too.
func pipe(dst, src net.Conn) {
	io.Copy(dst, src)
	dst.Close()
	src.Close()
}
