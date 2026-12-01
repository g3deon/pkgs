package postgres_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/fault"
)

// A password no driver message would contain by chance, with characters a URL must escape.
const blindPassword = "Bl1nd-s3cr3t:p@ss/w0rd"

type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *blindLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// blindIsolate clears the PG* variables pgx falls back on, so a developer's environment does not
// decide what Open connects to.
func blindIsolate(t *testing.T) {
	for _, v := range []string{"PGHOST", "PGPORT", "PGUSER", "PGPASSWORD", "PGDATABASE", "PGSERVICE",
		"PGSERVICEFILE", "PGPASSFILE", "PGSSLMODE", "PGCONNECT_TIMEOUT", "PGAPPNAME", "PGOPTIONS"} {
		t.Setenv(v, "")
	}
}

// blindOpen calls Open with a debug logger and checks what every failure must hold: ErrOpen, no
// DB, and the password in no error text or log line.
func blindOpen(t *testing.T, ctx context.Context, cfg postgres.Config) error {
	t.Helper()
	logs := &blindLogs{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	db, err := postgres.Open(ctx, cfg, logger)
	if db != nil {
		_ = db.Close()
		t.Fatal("Open returned a DB without a server")
	}
	if !fault.Is(err, database.ErrOpen) {
		t.Fatalf("err = %v, want ErrOpen", err)
	}
	blindNoSecret(t, err, logs.String())
	return err
}

// blindNoSecret checks the password, raw or URL-escaped, is in no error of the chain and no log:
// logs are shipped to systems with far wider access than the database.
func blindNoSecret(t *testing.T, err error, logs string) {
	t.Helper()
	forms := []string{blindPassword, url.QueryEscape(blindPassword), url.PathEscape(blindPassword), "s3cr3t"}
	var texts []string
	for e := err; e != nil; e = errors.Unwrap(e) {
		texts = append(texts, e.Error(), fmt.Sprintf("%+v", e), fmt.Sprintf("%#v", e))
	}
	texts = append(texts, logs)
	for _, text := range texts {
		for _, form := range forms {
			if strings.Contains(text, form) {
				t.Errorf("the password (%q) leaked into %q", form, text)
			}
		}
	}
}

func blindURL(addr string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword("blind", blindPassword),
		Host:     addr,
		Path:     "/blind",
		RawQuery: "sslmode=disable&connect_timeout=2",
	}
	return u.String()
}

// blindClosedAddr is an address nothing listens on.
func blindClosedAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// blindServer accepts connections and hands each to serve; it records whether each was closed by
// the client, so a test can see what Open left open.
type blindServer struct {
	l      net.Listener
	mu     sync.Mutex
	conns  []net.Conn
	closed chan struct{} // one value per connection the client closed
}

func blindListen(t *testing.T, serve func(c net.Conn)) *blindServer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &blindServer{l: l, closed: make(chan struct{}, 64)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, c)
			s.mu.Unlock()
			go func() {
				serve(c)
				// After serve, wait for the client to close its end.
				_, _ = io.Copy(io.Discard, c)
				s.closed <- struct{}{}
			}()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		s.mu.Lock()
		for _, c := range s.conns {
			c.Close()
		}
		s.mu.Unlock()
	})
	return s
}

func (s *blindServer) accepted() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.conns)
}

// blindReadStartup reads the client's startup message, answering 'N' to an SSL or GSS request.
func blindReadStartup(c net.Conn) error {
	for {
		var head [8]byte
		if _, err := io.ReadFull(c, head[:]); err != nil {
			return err
		}
		n := binary.BigEndian.Uint32(head[:4])
		code := binary.BigEndian.Uint32(head[4:])
		if _, err := io.CopyN(io.Discard, c, int64(n)-8); err != nil {
			return err
		}
		if code == 80877103 || code == 80877104 { // SSLRequest, GSSENCRequest
			if _, err := c.Write([]byte{'N'}); err != nil {
				return err
			}
			continue
		}
		return nil
	}
}

func blindMessage(kind byte, body []byte) []byte {
	out := []byte{kind, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(out[1:], uint32(len(body)+4))
	return append(out, body...)
}

func TestBlindPostgresRefusesInvalidURLs(t *testing.T) {
	blindIsolate(t)
	tests := []struct {
		name    string
		giveURL string
	}{
		{"unknown scheme", "mysql://blind:" + url.QueryEscape(blindPassword) + "@127.0.0.1:5432/blind"},
		{"broken host", "postgres://blind:" + url.QueryEscape(blindPassword) + "@[::1:5432/blind"},
		{"port not a number", "postgres://blind:" + url.QueryEscape(blindPassword) + "@127.0.0.1:port/blind"},
		{"bad percent escape", "postgres://blind:" + blindPassword + "%zz@127.0.0.1:5432/blind"},
		{"key=value with a bad port", "host=127.0.0.1 port=notaport user=blind password='" + blindPassword + "' dbname=blind"},
		{"key=value unterminated quote", "host=127.0.0.1 user=blind password='" + blindPassword + " dbname=blind"},
		{"unknown sslmode", "postgres://blind:" + url.QueryEscape(blindPassword) + "@127.0.0.1:5432/blind?sslmode=sometimes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// A parse error quoting the URL back is the usual way a password reaches a log.
			blindOpen(t, ctx, postgres.Config{URL: tt.giveURL})
		})
	}
}

func TestBlindPostgresUnreachableServer(t *testing.T) {
	blindIsolate(t)
	addr := blindClosedAddr(t)
	tests := []struct {
		name     string
		giveURL  string
		givePool int
	}{
		{"URL", blindURL(addr), 0},
		{"URL with a pool", blindURL(addr), 3},
		{"key=value", fmt.Sprintf("host=127.0.0.1 port=%s user=blind password='%s' dbname=blind sslmode=disable connect_timeout=2",
			strings.Split(addr, ":")[1], blindPassword), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			start := time.Now()
			// Open checks the server answers: a DB that only fails on the first request would let a
			// service report ready with no database.
			blindOpen(t, ctx, postgres.Config{URL: tt.giveURL, Pool: tt.givePool})
			if elapsed := time.Since(start); elapsed > 8*time.Second {
				t.Errorf("Open took %v to report a refused connection", elapsed)
			}
		})
	}
}

func TestBlindPostgresContextEnded(t *testing.T) {
	blindIsolate(t)
	// A server that accepts and never answers: only the context ends Open.
	s := blindListen(t, func(c net.Conn) {})
	addr := s.l.Addr().String()
	u := strings.Replace(blindURL(addr), "connect_timeout=2", "connect_timeout=30", 1)

	tests := []struct {
		name    string
		giveCtx func() (context.Context, context.CancelFunc)
	}{
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 300*time.Millisecond)
		}},
		{"canceled", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(300*time.Millisecond, cancel)
			return ctx, cancel
		}},
		{"canceled before the call", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := tt.giveCtx()
			defer cancel()
			start := time.Now()
			// A startup that ignores its context hangs a deploy on a firewalled database.
			blindOpen(t, ctx, postgres.Config{URL: u})
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("Open returned %v after its context ended", elapsed)
			}
		})
	}
}

func TestBlindPostgresNothingStaysOpen(t *testing.T) {
	blindIsolate(t)
	s := blindListen(t, func(c net.Conn) {})
	u := strings.Replace(blindURL(s.l.Addr().String()), "connect_timeout=2", "connect_timeout=30", 1)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	blindOpen(t, ctx, postgres.Config{URL: u, Pool: 4})

	// Every connection Open made must be closed by the time it returns (or just after): a failed
	// Open that leaks a socket per retry exhausts the server's connection slots.
	n := s.accepted()
	if n == 0 {
		t.Fatal("Open never reached the server")
	}
	for i := 0; i < n; i++ {
		select {
		case <-s.closed:
		case <-time.After(3 * time.Second):
			t.Fatalf("%d of %d connections still open after Open failed", n-i, n)
		}
	}
}

func TestBlindPostgresAuthenticationFailure(t *testing.T) {
	blindIsolate(t)
	tests := []struct {
		name      string
		giveServe func(c net.Conn)
	}{
		{"server asks for the password then hangs up", func(c net.Conn) {
			if blindReadStartup(c) != nil {
				return
			}
			// AuthenticationCleartextPassword: the client sends the password in clear.
			_, _ = c.Write(blindMessage('R', []byte{0, 0, 0, 3}))
			var head [5]byte
			if _, err := io.ReadFull(c, head[:]); err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(head[1:]))-4)
			c.Close()
		}},
		{"server refuses the password", func(c net.Conn) {
			if blindReadStartup(c) != nil {
				return
			}
			_, _ = c.Write(blindMessage('R', []byte{0, 0, 0, 3}))
			var head [5]byte
			if _, err := io.ReadFull(c, head[:]); err != nil {
				return
			}
			_, _ = io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(head[1:]))-4)
			var body []byte
			for _, f := range [][2]string{{"S", "FATAL"}, {"V", "FATAL"}, {"C", "28P01"},
				{"M", `password authentication failed for user "blind"`}} {
				body = append(body, f[0][0])
				body = append(body, f[1]...)
				body = append(body, 0)
			}
			body = append(body, 0)
			_, _ = c.Write(blindMessage('E', body))
			c.Close()
		}},
		{"server answers garbage", func(c net.Conn) {
			if blindReadStartup(c) != nil {
				return
			}
			_, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
			c.Close()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := blindListen(t, tt.giveServe)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// The driver has the password in hand here; its failure must still not repeat it.
			blindOpen(t, ctx, postgres.Config{URL: blindURL(s.l.Addr().String())})
			if s.accepted() == 0 {
				t.Fatal("Open never reached the server")
			}
		})
	}
}
