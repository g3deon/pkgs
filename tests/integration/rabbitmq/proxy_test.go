//go:build integration

package rabbitmq_test

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

// proxy forwards TCP connections to a target and can cut them, which is how the tests lose a
// connection the way a network does: the server never says goodbye.
type proxy struct {
	ln    net.Listener
	wg    sync.WaitGroup
	stall bool // the broker's bytes stop after connection.open-ok: the handshake completes, nothing else

	mu     sync.Mutex
	closed bool // no new connection is accepted or kept
	conns  map[net.Conn]struct{}
}

// newProxy listens on a free local port and forwards to target ("host:port"). The cleanup stops it and
// waits for every goroutine it started.
func newProxy(t *testing.T, target string) *proxy { return startProxy(t, target, false) }

// newStallingProxy is a proxy to a broker that completes the AMQP handshake and then says nothing: it
// forwards the broker's frames up to connection.open-ok and drops every one after it.
func newStallingProxy(t *testing.T, target string) *proxy { return startProxy(t, target, true) }

func startProxy(t *testing.T, target string, stall bool) *proxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &proxy{ln: ln, stall: stall, conns: make(map[net.Conn]struct{})}
	p.wg.Go(func() { p.accept(target) })
	t.Cleanup(func() {
		p.Close()
		p.DropAll()
		p.wg.Wait()
	})
	return p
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
		if p.stall {
			p.wg.Go(func() { pipeUntilOpenOK(client, server) })
		} else {
			p.wg.Go(func() { pipe(client, server) })
		}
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

// pipeUntilOpenOK copies the broker's frames to the client up to and including connection.open-ok
// (class 10, method 41, on channel 0), then reads and drops everything, so the broker never blocks and
// the client never hears from it again.
func pipeUntilOpenOK(dst, src net.Conn) {
	defer dst.Close()
	defer src.Close()
	r := bufio.NewReader(src)
	stalled := false
	for {
		header := make([]byte, 7) // type, channel, size
		if _, err := io.ReadFull(r, header); err != nil {
			return
		}
		frame := make([]byte, 7+binary.BigEndian.Uint32(header[3:])+1) // payload and the frame-end octet
		copy(frame, header)
		if _, err := io.ReadFull(r, frame[7:]); err != nil {
			return
		}
		if stalled {
			continue
		}
		if _, err := dst.Write(frame); err != nil {
			return
		}
		isMethod := header[0] == 1 && binary.BigEndian.Uint16(header[1:3]) == 0
		if isMethod && binary.BigEndian.Uint16(frame[7:9]) == 10 && binary.BigEndian.Uint16(frame[9:11]) == 41 {
			stalled = true
		}
	}
}
