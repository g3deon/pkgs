//go:build integration

package redis_test

import (
	"context"
	"io"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

// proxy is a TCP forwarder in front of a server that a test can cut and restore. Cutting closes the
// listener, so a new connection is refused as it is when the server is down, and closes every
// connection that is open.
type proxy struct {
	target string
	addr   string

	mu    sync.Mutex
	ln    net.Listener
	conns map[net.Conn]struct{}
	cut   bool
	wg    sync.WaitGroup
}

// startProxy listens on a free local port. Its Close is registered with the test.
func startProxy(t *testing.T, target string) *proxy {
	t.Helper()
	p := &proxy{target: target, conns: map[net.Conn]struct{}{}}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("proxy listen: %v", err)
	}
	p.addr = ln.Addr().String()
	p.serve(ln)
	t.Cleanup(p.shutdown)
	return p
}

func (p *proxy) serve(ln net.Listener) {
	p.mu.Lock()
	p.ln, p.cut = ln, false
	p.mu.Unlock()
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			c, err := ln.Accept()
			if err != nil {
				return // the listener was closed
			}
			p.wg.Add(1)
			go p.forward(c)
		}
	}()
}

// forward copies both ways until either side ends, then closes both.
func (p *proxy) forward(client net.Conn) {
	defer p.wg.Done()
	upstream, err := net.DialTimeout("tcp", p.target, 2*time.Second)
	if err != nil {
		_ = client.Close()
		return
	}
	// A connection accepted while the proxy was being cut is closed at once, not served.
	p.mu.Lock()
	if p.cut {
		p.mu.Unlock()
		_ = client.Close()
		_ = upstream.Close()
		return
	}
	p.conns[client], p.conns[upstream] = struct{}{}, struct{}{}
	p.mu.Unlock()

	var halves sync.WaitGroup
	halves.Add(2)
	pipe := func(dst, src net.Conn) {
		defer halves.Done()
		_, _ = io.Copy(dst, src)
		_ = dst.Close()
		_ = src.Close()
	}
	go pipe(upstream, client)
	go pipe(client, upstream)
	halves.Wait()

	p.mu.Lock()
	delete(p.conns, client)
	delete(p.conns, upstream)
	p.mu.Unlock()
}

// cutOff refuses new connections and drops the open ones.
func (p *proxy) cutOff() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cut = true
	if p.ln != nil {
		_ = p.ln.Close()
		p.ln = nil
	}
	for c := range p.conns {
		_ = c.Close()
	}
}

// restore listens again on the same port.
func (p *proxy) restore(t *testing.T) {
	t.Helper()
	ln, err := net.Listen("tcp", p.addr)
	if err != nil {
		t.Fatalf("proxy listen again on %s: %v", p.addr, err)
	}
	p.serve(ln)
}

func (p *proxy) shutdown() {
	p.cutOff()
	p.wg.Wait()
}

func TestLostConnection_ThenRecovers(t *testing.T) {
	eachServer(t, func(t *testing.T, srv server) {
		upstream, err := url.Parse(srv.url)
		if err != nil {
			t.Fatalf("parse %q: %v", srv.url, err)
		}
		// The proxy is registered first, so it is shut down after the store has closed.
		p := startProxy(t, upstream.Host)
		via := *upstream
		via.Host = p.addr
		store, key := open(t, via.String()), prefix(t)+"marker"
		if err := store.Set(callCtx(t), key, []byte("v"), time.Minute); err != nil {
			t.Fatalf("Set() through the proxy: %v", err)
		}

		p.cutOff()
		// Writes take another path in the client than a Get (they are never retried), so each is cut too.
		tests := []struct {
			name string
			give func(ctx context.Context) error
		}{
			{"Get", func(ctx context.Context) error { _, _, err := store.Get(ctx, key); return err }},
			{"Set", func(ctx context.Context) error { return store.Set(ctx, key, []byte("v"), time.Minute) }},
			{"Increment", func(ctx context.Context) error { _, err := store.Increment(ctx, key+":n", time.Minute); return err }},
		}
		for _, tt := range tests {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			start := time.Now()
			err := tt.give(ctx)
			cancel()

			if elapsed := time.Since(start); elapsed > 3*time.Second {
				t.Errorf("%s() took %v with the server cut off, want it back by its 2s deadline", tt.name, elapsed)
			}
			if err == nil {
				t.Fatalf("%s() with the server cut off returned no error", tt.name)
			}
			if kind := fault.CodeOf(err).Kind(); kind != fault.Unavailable && kind != fault.DeadlineExceeded {
				t.Errorf("%s() error = %v, want kind Unavailable or DeadlineExceeded", tt.name, err)
			}
			if !fault.Is(err, kvstore.ErrUnavailable) && !fault.Is(err, kvstore.ErrTimeout) {
				t.Errorf("%s() error = %v, want ErrUnavailable or ErrTimeout", tt.name, err)
			}
		}

		p.restore(t)
		deadline := time.Now().Add(5 * time.Second)
		var got []byte
		var found bool
		for {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			got, found, err = store.Get(ctx, key)
			cancel()
			if err == nil || time.Now().After(deadline) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("Get() still failing 5s after the server came back: %v", err)
		}
		if !found || string(got) != "v" {
			t.Errorf("Get() = %q, %v, want %q, true", got, found, "v")
		}
	})
}
