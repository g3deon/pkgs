package benchkit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

var errNoLength = errors.New("answer has no Content-Length")

// client writes raw HTTP/1.1 and reads the status line, the headers and exactly Content-Length
// bytes, without allocating in steady state, so the allocations measured are the server's.
type client struct {
	conn net.Conn
	br   *bufio.Reader
	req  []byte
}

func dial(addr string, req []byte) (*client, error) {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return nil, err
	}
	return &client{conn: conn, br: bufio.NewReaderSize(conn, 8192), req: req}, nil
}

func (cl *client) close() { _ = cl.conn.Close() }

var contentLength = []byte("content-length:")

// do sends the request once and returns the status and the body's length.
func (cl *client) do() (status, length int, err error) {
	if _, err = cl.conn.Write(cl.req); err != nil {
		return 0, 0, err
	}
	line, err := cl.br.ReadSlice('\n')
	if err != nil {
		return 0, 0, err
	}
	if len(line) < 12 {
		return 0, 0, fmt.Errorf("short status line %q", line)
	}
	status = int(line[9]-'0')*100 + int(line[10]-'0')*10 + int(line[11]-'0')
	length = -1
	for {
		line, err = cl.br.ReadSlice('\n')
		if err != nil {
			return 0, 0, err
		}
		if len(line) <= 2 {
			break
		}
		if len(line) > len(contentLength) && bytes.EqualFold(line[:len(contentLength)], contentLength) {
			length = 0
			for _, ch := range line[len(contentLength):] {
				if ch >= '0' && ch <= '9' {
					length = length*10 + int(ch-'0')
				}
			}
		}
	}
	if length < 0 {
		return status, 0, errNoLength
	}
	_, err = cl.br.Discard(length)
	return status, length, err
}

type benchCase struct {
	name   string
	req    []byte
	status int
}

func benchCases() []benchCase {
	body, _ := json.Marshal(newOrder{
		Customer: "Ada Lovelace",
		Currency: "USD",
		Notes:    "Leave the parcel with the neighbour at number 12 if nobody answers the door before noon.",
		Lines: []line{
			{SKU: "SKU-1001", Label: "Analytical engine, brass, small", Qty: 1, Price: 125000},
			{SKU: "SKU-2040", Label: "Punch cards, box of 500", Qty: 4, Price: 1800},
			{SKU: "SKU-3317", Label: "Ink ribbon, black", Qty: 2, Price: 950},
		},
	})
	post := fmt.Sprintf("POST /orders HTTP/1.1\r\nHost: bench\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
	return []benchCase{
		{"GetJSON", []byte("GET /orders/42 HTTP/1.1\r\nHost: bench\r\n\r\n"), 200},
		{"PostJSON", []byte(post), 201},
		{"ErrorPath", []byte("GET /orders/0 HTTP/1.1\r\nHost: bench\r\n\r\n"), 404},
	}
}

// RunBenchmarks measures GetJSON, PostJSON and ErrorPath, each serial and parallel, over loopback
// keep-alive connections, one per goroutine. A wrong status or a body length that differs from the
// first answer's fails the benchmark, so a wrong answer cannot win.
func RunBenchmarks(b *testing.B, c Candidate) {
	srv := c.New(quietLog())
	a, err := srv.Listen("127.0.0.1:0")
	if err != nil {
		b.Fatalf("listen %s: %v", c.Name, err)
	}
	addr := a.String()
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	for _, bc := range benchCases() {
		b.Run(bc.name, func(b *testing.B) {
			want := prime(b, addr, bc)
			b.Run("Serial", func(b *testing.B) { serial(b, addr, bc, want) })
			b.Run("Parallel", func(b *testing.B) { parallel(b, addr, bc, want) })
		})
	}
}

// prime sends the request once and returns the body length every later answer must have.
func prime(b *testing.B, addr string, bc benchCase) int {
	b.Helper()
	cl, err := dial(addr, bc.req)
	if err != nil {
		b.Fatalf("%s: dial: %v", bc.name, err)
	}
	defer cl.close()
	status, length, err := cl.do()
	if err != nil || status != bc.status {
		b.Fatalf("%s: first answer status %d (want %d), error %v", bc.name, status, bc.status, err)
	}
	return length
}

func serial(b *testing.B, addr string, bc benchCase, want int) {
	cl, err := dial(addr, bc.req)
	if err != nil {
		b.Fatalf("dial: %v", err)
	}
	defer cl.close()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		status, length, err := cl.do()
		if err != nil || status != bc.status || length != want {
			b.Fatalf("%s: status %d (want %d), length %d (want %d), error %v", bc.name, status, bc.status, length, want, err)
		}
	}
}

func parallel(b *testing.B, addr string, bc benchCase, want int) {
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		cl, err := dial(addr, bc.req)
		if err != nil {
			b.Errorf("dial: %v", err)
			return
		}
		defer cl.close()
		for pb.Next() {
			status, length, err := cl.do()
			if err != nil || status != bc.status || length != want {
				b.Errorf("%s: status %d (want %d), length %d (want %d), error %v", bc.name, status, bc.status, length, want, err)
				return
			}
		}
	})
}
