//go:build integration

package rabbitmq_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// proxy forwards TCP connections to a target and can cut them, which is how the tests lose a
// connection the way a network does: the server never says goodbye.
type proxy struct {
	ln    net.Listener
	wg    sync.WaitGroup
	stall bool // the broker's bytes stop after connection.open-ok: the handshake completes, nothing else
	// silent drops the broker's bytes from now on (Stall): the connection stays up and nothing arrives.
	silent atomic.Bool
	trip   atomic.Pointer[tripwire]
	// hangUp closes each connection as it is accepted, without a byte: a broker that is up and refuses
	// everyone. accepts counts every connection that reached the proxy, whatever became of it.
	hangUp  atomic.Bool
	accepts atomic.Int64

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

// Stall makes the broker go silent on every connection: its bytes are dropped, so a call on a connection
// that was open waits for an answer that never comes. The connection's framing is broken for good, so a
// test that stalls drops the connections afterwards.
func (p *proxy) Stall() { p.silent.Store(true) }

// tripwire is a cut armed for the first client bytes that hold marker.
type tripwire struct {
	marker  []byte
	forward bool
}

// DropOn arms a one-shot cut: the first bytes a client sends that hold marker end every connection. With
// forward the bytes reach the broker first, so what they asked is done and only its answer is lost; without,
// the broker never hears them. It is how a test loses the connection in the middle of one call.
func (p *proxy) DropOn(marker string, forward bool) {
	p.trip.Store(&tripwire{marker: []byte(marker), forward: forward})
}

// HangUp makes the proxy close every connection the moment it is accepted, so a client's TCP connect works and
// its handshake fails. Accepts counts them.
func (p *proxy) HangUp() { p.hangUp.Store(true) }

// Accepts is how many connections reached the proxy so far.
func (p *proxy) Accepts() int64 { return p.accepts.Load() }

// Unstall ends Stall for what is forwarded from now on.
func (p *proxy) Unstall() { p.silent.Store(false) }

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
		p.accepts.Add(1)
		if p.hangUp.Load() {
			client.Close()
			continue
		}
		server, err := net.DialTimeout("tcp", target, 5*time.Second)
		if err != nil {
			client.Close()
			continue
		}
		if !p.track(client, server) {
			continue
		}
		p.wg.Go(func() { p.pipeClient(server, client) })
		if p.stall {
			p.wg.Go(func() { pipeUntilOpenOK(client, server) })
		} else {
			p.wg.Go(func() { p.pipeBroker(client, server) })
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

// pipeClient is pipe for the client's bytes, which an armed DropOn watches.
func (p *proxy) pipeClient(dst, src net.Conn) {
	defer dst.Close()
	defer src.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if w := p.trip.Load(); w != nil && bytes.Contains(buf[:n], w.marker) && p.trip.CompareAndSwap(w, nil) {
				if w.forward {
					_, _ = dst.Write(buf[:n])
				}
				p.DropAll()
				return
			}
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// pipeBroker is pipe for the broker's bytes, which Stall drops.
func (p *proxy) pipeBroker(dst, src net.Conn) {
	defer dst.Close()
	defer src.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !p.silent.Load() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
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
