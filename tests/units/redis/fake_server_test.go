package redis_test

import (
	"bufio"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var storeCommands = []string{"GET", "SET", "EVALSHA", "EVAL", "DEL"}

// fakeServer speaks just enough RESP for the store to open and for a test to script one reply: it
// answers PING with PONG, GET with reply, and every other command with an unknown-command error
// (the client then falls back to RESP2 and goes on). After silence, it reads the five commands a
// Store sends (GET, SET, EVALSHA, EVAL and DEL) and answers none of them, as a server that has
// stopped answering does; a connection the client opens afterwards still completes its handshake,
// which is why the others are answered. It records the connections it accepted and the commands it
// was sent, so a test can tell what the store did before its first call.
type fakeServer struct {
	addr  string
	reply string // the raw RESP answer to GET

	mu       sync.Mutex
	silent   bool
	accepted int
	commands []string
}

// startFakeServer listens on a free local port; the listener and its connections close with the
// test.
func startFakeServer(t *testing.T, reply string) *fakeServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("fake server listen: %v", err)
	}
	s := &fakeServer{addr: ln.Addr().String(), reply: reply}
	var conns sync.WaitGroup
	t.Cleanup(func() {
		_ = ln.Close()
		conns.Wait()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.accepted++
			s.mu.Unlock()
			conns.Add(1)
			go func() {
				defer conns.Done()
				defer c.Close()
				s.serve(c)
			}()
		}
	}()
	return s
}

func (s *fakeServer) serve(c net.Conn) {
	r := bufio.NewReader(c)
	for {
		args, err := readCommand(r)
		if err != nil {
			return
		}
		name := strings.ToUpper(args[0])
		s.mu.Lock()
		s.commands = append(s.commands, name)
		mute := s.silent && slices.Contains(storeCommands, name)
		s.mu.Unlock()
		if mute {
			continue
		}
		var out string
		switch name {
		case "PING":
			out = "+PONG\r\n"
		case "GET", "SET", "DEL", "EVALSHA", "EVAL":
			out = s.reply
		default:
			out = "-ERR unknown command '" + args[0] + "'\r\n"
		}
		if _, err := io.WriteString(c, out); err != nil {
			return
		}
	}
}

// silence makes the server read the Store's commands and never answer them.
func (s *fakeServer) silence() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent = true
}

func (s *fakeServer) url() string { return "redis://" + s.addr + "/0" }

func (s *fakeServer) connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accepted
}

func (s *fakeServer) received() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// readCommand reads one RESP array of bulk strings, which is all a client sends.
func readCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(line[1:]))
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, n)
	for range n {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, err := strconv.Atoi(strings.TrimSpace(hdr[1:]))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:size]))
	}
	return args, nil
}
