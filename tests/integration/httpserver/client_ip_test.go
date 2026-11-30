//go:build integration

package httpserver_test

import (
	"net/http"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

// ipServer answers every GET /ip with what ClientIP says.
func ipServer(t *testing.T, trusted []string) (*httpserver.Server, string) {
	t.Helper()
	srv, _ := newServer(t, httpserver.Config{TrustedProxies: trusted})
	srv.Group("").Get("/ip", func(c *httpserver.Ctx) error { return c.JSON(200, c.ClientIP()) })
	return srv, startServer(t, srv)
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name        string
		giveTrusted []string
		giveXFF     []string // one entry per header line
		want        string
	}{
		{"no proxies, no header", nil, nil, "127.0.0.1"},
		{"peer not trusted: the header is ignored", nil, []string{"203.0.113.9"}, "127.0.0.1"},
		{"trusted peer, one entry", []string{"127.0.0.1"}, []string{"203.0.113.9"}, "203.0.113.9"},
		{"trusted by prefix: rightmost untrusted", []string{"127.0.0.0/8"}, []string{"198.51.100.1, 203.0.113.9"}, "203.0.113.9"},
		{"a proxy in the chain is skipped", []string{"127.0.0.1", "203.0.113.9"}, []string{"198.51.100.1, 203.0.113.9"}, "198.51.100.1"},
		{"the rightmost untrusted wins over a forged left", []string{"127.0.0.1"}, []string{"198.51.100.1, 127.0.0.1"}, "198.51.100.1"},
		{"every entry trusted: leftmost", []string{"127.0.0.0/8", "10.0.0.0/8"}, []string{"10.0.0.1, 10.0.0.2"}, "10.0.0.1"},
		{"an entry that is not an IP: the peer", []string{"127.0.0.1"}, []string{"not-an-ip"}, "127.0.0.1"},
		{"a bad entry on the right: the peer", []string{"127.0.0.1"}, []string{"203.0.113.9, junk"}, "127.0.0.1"},
		{"an empty entry on the right: the peer", []string{"127.0.0.1"}, []string{"203.0.113.9,"}, "127.0.0.1"},
		{"a bad entry on the left is never reached", []string{"127.0.0.1"}, []string{"junk, 203.0.113.9"}, "203.0.113.9"},
		{"a bad entry behind a trusted one: the peer", []string{"127.0.0.1"}, []string{"junk, 127.0.0.1"}, "127.0.0.1"},
		{"an entry with a port", []string{"127.0.0.1"}, []string{"203.0.113.9:4321"}, "203.0.113.9"},
		{"an IPv6 entry with a port", []string{"127.0.0.1"}, []string{"[2001:db8::1]:443"}, "2001:db8::1"},
		{"trusted peer, no header: the peer", []string{"127.0.0.1"}, nil, "127.0.0.1"},
		{"two header lines read as one list", []string{"127.0.0.1"}, []string{"198.51.100.1", "203.0.113.9"}, "203.0.113.9"},
		{"a forged first line cannot hide behind the proxy's own", []string{"127.0.0.1", "203.0.113.9"}, []string{"192.0.2.66", "203.0.113.9"}, "192.0.2.66"},
		{"an IPv4-mapped entry reads as IPv4", []string{"127.0.0.1"}, []string{"::ffff:203.0.113.9"}, "203.0.113.9"},
		{"an IPv4-mapped entry is matched by an IPv4 prefix", []string{"127.0.0.1", "10.0.0.0/8"}, []string{"198.51.100.1, ::ffff:10.0.0.2"}, "198.51.100.1"},
		{"a mapped prefix trusts the IPv4 entry", []string{"127.0.0.1", "::ffff:10.0.0.0/104"}, []string{"198.51.100.1, 10.0.0.2"}, "198.51.100.1"},
		{"an IPv6 entry", []string{"127.0.0.1"}, []string{"2001:db8::1"}, "2001:db8::1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, base := ipServer(t, tt.giveTrusted)
			req, err := http.NewRequest("GET", base+"/ip", nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, line := range tt.giveXFF {
				req.Header.Add("X-Forwarded-For", line)
			}

			res, err := freshClient(t).Do(req)
			if err != nil {
				t.Fatalf("GET /ip: %v", err)
			}
			defer res.Body.Close()
			var got struct{ Data string }
			if err := decode(res, &got); err != nil {
				t.Fatalf("answer: %v", err)
			}

			if got.Data != tt.want {
				t.Errorf("ClientIP = %q, want %q", got.Data, tt.want)
			}
		})
	}
}

// A request that never crossed a socket has no peer: ClientIP must say so, not panic.
func TestClientIP_NoPeer(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{TrustedProxies: []string{"127.0.0.1"}})
	srv.Group("").Get("/ip", func(c *httpserver.Ctx) error { return c.JSON(200, c.ClientIP()) })
	req, err := http.NewRequest("GET", "/ip", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-For", "203.0.113.9")

	res, err := srv.Test(req)
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	defer res.Body.Close()
	var got struct{ Data string }
	if err := decode(res, &got); err != nil {
		t.Fatalf("answer: %v", err)
	}

	if got.Data != "" {
		t.Errorf("ClientIP = %q, want an empty string", got.Data)
	}
}
