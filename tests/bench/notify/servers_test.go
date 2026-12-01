package notify_test

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"
)

// The two servers the sender benchmarks talk to. Both listen on the loopback interface and answer
// success to everything, so nothing leaves the machine and what is measured is the driver's own work
// (encoding, protocol, TLS), not a provider's. They are minimal on purpose: the unit modules have
// the faithful fakes, and a benchmark module cannot import them.

// serverLife bounds a connection of the SMTP fake, so a benchmark that fails half-way never leaves a
// goroutine behind for good.
const serverLife = time.Minute

// graphSuccess is the body Meta answers an accepted template with.
const graphSuccess = `{"messaging_product":"whatsapp","contacts":[{"input":"+5215512345678","wa_id":"5215512345678"}],` +
	`"messages":[{"id":"wamid.HBgMNTIxNTUxMjM0NTY3OBUCABEYEjk=","message_status":"accepted"}]}`

// serverCert is the one certificate of the SMTP fake, made on first use and trusted through roots.
type serverCert struct {
	cert  tls.Certificate
	roots *x509.CertPool
	err   error
}

var benchCert = sync.OnceValue(func() serverCert {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return serverCert{err: err}
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "notify bench"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return serverCert{err: err}
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return serverCert{err: err}
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	return serverCert{cert: tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, roots: roots}
})

// smtpFake is where a Sender is pointed: the loopback address, the port, and the roots that trust
// the certificate when the fake offers STARTTLS (nil otherwise).
type smtpFake struct {
	host  string
	port  int
	roots *x509.CertPool
}

// startSMTP starts an SMTP server that accepts every sender, recipient and message and discards the
// data. With offerTLS it advertises STARTTLS and upgrades on request; without it, it is plain, for
// Security "none". It stops when the benchmark ends.
//
// It is the server that closes each connection, right after answering QUIT: the TIME_WAIT that
// follows stays on its side, so a benchmark that opens a connection per send does not use up the
// client's ephemeral ports at -count 5.
func startSMTP(b *testing.B, offerTLS bool) smtpFake {
	b.Helper()
	var config *tls.Config
	fake := smtpFake{host: "127.0.0.1"}
	if offerTLS {
		c := benchCert()
		if c.err != nil {
			b.Fatal(c.err)
		}
		config = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{c.cert}}
		fake.roots = c.roots
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatal(err)
	}
	fake.port = ln.Addr().(*net.TCPAddr).Port

	var conns sync.WaitGroup
	conns.Add(1)
	go func() {
		defer conns.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return // the listener is closed
			}
			conns.Add(1)
			go func() {
				defer conns.Done()
				serveSMTP(conn, config)
			}()
		}
	}()
	b.Cleanup(func() {
		ln.Close()
		conns.Wait()
	})
	return fake
}

// serveSMTP runs one connection. A write or read error ends it: the client under test reports it.
func serveSMTP(raw net.Conn, config *tls.Config) {
	defer raw.Close()
	raw.SetDeadline(time.Now().Add(serverLife))
	conn := raw
	text := textproto.NewReader(bufio.NewReader(conn))
	say := func(reply string) bool {
		_, err := io.WriteString(conn, reply)
		return err == nil
	}
	secured := false

	if !say("220 bench ESMTP\r\n") {
		return
	}
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb, _, _ := strings.Cut(strings.ToUpper(line), " ")
		switch verb {
		case "EHLO", "HELO":
			reply := "250 bench\r\n"
			if config != nil && !secured {
				reply = "250-bench\r\n250 STARTTLS\r\n"
			}
			if !say(reply) {
				return
			}
		case "STARTTLS":
			if config == nil || secured {
				say("503 not now\r\n")
				return
			}
			if !say("220 ready\r\n") {
				return
			}
			// The handshake runs on the first read. What the client sent before the upgrade is
			// nothing: net/smtp waits for the 220.
			conn, secured = tls.Server(raw, config), true
			text = textproto.NewReader(bufio.NewReader(conn))
		case "MAIL", "RCPT", "RSET", "NOOP":
			if !say("250 OK\r\n") {
				return
			}
		case "DATA":
			if !say("354 go ahead\r\n") {
				return
			}
			if _, err := io.Copy(io.Discard, text.DotReader()); err != nil {
				return
			}
			if !say("250 OK queued\r\n") {
				return
			}
		case "QUIT":
			say("221 bye\r\n")
			return
		default:
			if !say("502 not implemented\r\n") {
				return
			}
		}
	}
}

// graphFake is where a whatsapp.Sender is pointed: the base URL of a TLS server and the roots that
// trust its certificate.
type graphFake struct {
	baseURL string
	roots   *x509.CertPool
}

// startGraph starts a TLS server that reads each request in full and answers Meta's success body.
// It speaks HTTP/2 as graph.facebook.com does, so the Sender's transport behaves as it would in
// production: one connection, many requests. It stops when the benchmark ends.
func startGraph(b *testing.B) graphFake {
	b.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, graphSuccess)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	b.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return graphFake{baseURL: srv.URL, roots: roots}
}
