// Blind tests: written from the package's public header (go doc), docs/ERRORS.md and
// docs/CONVENTIONS.md only, never from the code. Each test asserts what the header promises;
// a failure means the code and its documented contract disagree.
package email_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// blindMarker is in every value a fault, a printed Config or a printed Sender must never hold:
// addresses, names, subjects, bodies, credentials, server replies and certificate names.
const blindMarker = "blind-leak"

// ---------------------------------------------------------------------------------------------
// Certificates, made once at test start.

type blindPKISet struct {
	pool      *x509.CertPool
	good      tls.Certificate // localhost, 127.0.0.1 and ::1, signed by the trusted CA
	wrongName tls.Certificate // trusted CA, but only for another name
	unknownCA tls.Certificate // right names, signed by a CA the pool does not hold
	expired   tls.Certificate // right names and CA, but expired
}

var (
	blindPKIOnce sync.Once
	blindPKIVal  *blindPKISet
	blindPKIErr  error
)

func blindPKI(t *testing.T) *blindPKISet {
	t.Helper()
	blindPKIOnce.Do(func() { blindPKIVal, blindPKIErr = blindMakePKI() })
	if blindPKIErr != nil {
		t.Fatalf("making the test certificates: %v", blindPKIErr)
	}
	return blindPKIVal
}

func blindMakeCA(cn string, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

type blindLeafSpec struct {
	serial    int64
	cn        string
	dns       []string
	ips       []net.IP
	notBefore time.Time
	notAfter  time.Time
}

func blindMakeLeaf(ca *x509.Certificate, caKey *ecdsa.PrivateKey, spec blindLeafSpec) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(spec.serial),
		Subject:      pkix.Name{CommonName: spec.cn, Organization: []string{"blind-leak-organization"}},
		DNSNames:     spec.dns,
		IPAddresses:  spec.ips,
		NotBefore:    spec.notBefore,
		NotAfter:     spec.notAfter,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func blindMakePKI() (*blindPKISet, error) {
	now := time.Now()
	ca, caKey, err := blindMakeCA("blind-leak-trusted-ca", now)
	if err != nil {
		return nil, err
	}
	// Same name as the trusted CA, another key: x509's error then quotes the name.
	other, otherKey, err := blindMakeCA("blind-leak-trusted-ca", now)
	if err != nil {
		return nil, err
	}
	loopback := []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback}
	local := []string{"localhost"}
	from, until := now.Add(-time.Hour), now.Add(24*time.Hour)

	set := &blindPKISet{pool: x509.NewCertPool()}
	set.pool.AddCert(ca)
	if set.good, err = blindMakeLeaf(ca, caKey, blindLeafSpec{2, "blind-leak-good", local, loopback, from, until}); err != nil {
		return nil, err
	}
	if set.wrongName, err = blindMakeLeaf(ca, caKey, blindLeafSpec{3, "blind-leak-wrong-cn",
		[]string{"blind-leak-wrong-name.example"}, nil, from, until}); err != nil {
		return nil, err
	}
	if set.unknownCA, err = blindMakeLeaf(other, otherKey, blindLeafSpec{4, "blind-leak-unknown", local, loopback, from, until}); err != nil {
		return nil, err
	}
	if set.expired, err = blindMakeLeaf(ca, caKey, blindLeafSpec{5, "blind-leak-expired", local, loopback,
		now.Add(-48 * time.Hour), now.Add(-24 * time.Hour)}); err != nil {
		return nil, err
	}
	return set, nil
}

// ---------------------------------------------------------------------------------------------
// An in-process SMTP submission server. It records every line it reads (and whether the
// connection was TLS then), every AUTH and every message; a hook can replace its answer to any
// command, and to the pseudo-commands ACCEPT (before anything, TLS included), GREETING and
// DATAEND (after the final dot).

type blindLine struct {
	tls  bool
	text string
}

type blindAuth struct{ mech, user, pass string }

type blindMsg struct {
	from  string
	rcpts []string
	data  []byte
}

type blindHook func(s *blindSession, verb, line string) bool

type blindServerOpts struct {
	implicitTLS   bool
	cert          *tls.Certificate
	minTLS        uint16
	maxTLS        uint16
	offerSTARTTLS bool
	clearExts     []string
	tlsExts       []string
	smallRecvBuf  bool
	hook          blindHook
}

type blindServer struct {
	ln   net.Listener
	port int
	opts blindServerOpts
	done chan struct{}
	wg   sync.WaitGroup

	mu       sync.Mutex
	closed   bool
	conns    []net.Conn
	accepted int
	active   int
	lines    []blindLine
	auths    []blindAuth
	msgs     []blindMsg
	mark     int
}

func blindNewServer(t *testing.T, mutate func(*blindServerOpts)) *blindServer {
	t.Helper()
	pki := blindPKI(t)
	opts := blindServerOpts{
		cert:          &pki.good,
		offerSTARTTLS: true,
		clearExts:     []string{"8BITMIME", "SMTPUTF8", "SIZE 35882577"},
		tlsExts:       []string{"AUTH PLAIN LOGIN", "8BITMIME", "SMTPUTF8", "SIZE 35882577"},
	}
	if mutate != nil {
		mutate(&opts)
	}
	var lc net.ListenConfig
	if opts.smallRecvBuf {
		lc.Control = blindSmallRecvBuf
	}
	ln, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := &blindServer{ln: ln, port: ln.Addr().(*net.TCPAddr).Port, opts: opts, done: make(chan struct{})}
	srv.wg.Add(1)
	go srv.acceptLoop()
	t.Cleanup(srv.close)
	return srv
}

// blindSmallRecvBuf shrinks the listening socket's receive buffer, which accepted connections
// inherit, so a server that stops reading makes the client's writes block soon.
func blindSmallRecvBuf(_, _ string, c syscall.RawConn) error {
	var serr error
	if err := c.Control(func(fd uintptr) {
		serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
	}); err != nil {
		return err
	}
	return serr
}

func (srv *blindServer) close() {
	srv.mu.Lock()
	if srv.closed {
		srv.mu.Unlock()
		return
	}
	srv.closed = true
	close(srv.done)
	conns := srv.conns
	srv.mu.Unlock()
	_ = srv.ln.Close()
	for _, c := range conns {
		_ = c.Close()
	}
	srv.wg.Wait()
}

func (srv *blindServer) acceptLoop() {
	defer srv.wg.Done()
	for {
		c, err := srv.ln.Accept()
		if err != nil {
			return
		}
		srv.mu.Lock()
		if srv.closed {
			srv.mu.Unlock()
			_ = c.Close()
			return
		}
		srv.conns = append(srv.conns, c)
		srv.accepted++
		srv.active++
		srv.wg.Add(1)
		srv.mu.Unlock()
		go func() {
			defer srv.wg.Done()
			s := &blindSession{srv: srv, raw: c, conn: c, r: bufio.NewReader(c)}
			s.run()
		}()
	}
}

func (srv *blindServer) transcript() []blindLine {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return append([]blindLine(nil), srv.lines...)
}

func (srv *blindServer) texts() []string {
	var out []string
	for _, l := range srv.transcript() {
		out = append(out, l.text)
	}
	return out
}

// afterMark is what the client sent after the hook called setMark.
func (srv *blindServer) afterMark() []string {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	var out []string
	for _, l := range srv.lines[srv.mark:] {
		out = append(out, l.text)
	}
	return out
}

func (srv *blindServer) authsSeen() []blindAuth {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return append([]blindAuth(nil), srv.auths...)
}

func (srv *blindServer) messages() []blindMsg {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return append([]blindMsg(nil), srv.msgs...)
}

func (srv *blindServer) acceptedCount() int {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return srv.accepted
}

// settle waits until every session has ended (the client closed its side), so the transcript
// holds everything the client wrote.
func (srv *blindServer) settle(t *testing.T) {
	t.Helper()
	if !blindWaitFor(3*time.Second, func() bool {
		srv.mu.Lock()
		defer srv.mu.Unlock()
		return srv.active == 0
	}) {
		t.Logf("the client still holds a connection open after 3s; transcript: %q", srv.texts())
	}
}

// assertNoConnection proves the client never connected: accepting is first in, first out, so
// once our own probe connection is accepted, any earlier client connection would be counted.
func (srv *blindServer) assertNoConnection(t *testing.T) {
	t.Helper()
	before := srv.acceptedCount()
	c, err := net.Dial("tcp", srv.ln.Addr().String())
	if err != nil {
		t.Fatalf("probe dial: %v", err)
	}
	defer c.Close()
	if !blindWaitFor(3*time.Second, func() bool { return srv.acceptedCount() > before }) {
		t.Fatalf("probe connection never accepted")
	}
	if got := srv.acceptedCount(); got != 1 {
		t.Errorf("the server accepted %d connections, want only the probe's: the send dialed", got)
	}
}

type blindSession struct {
	srv      *blindServer
	raw      net.Conn
	conn     net.Conn
	r        *bufio.Reader
	isTLS    bool
	silent   bool
	closed   bool
	rcptIdx  int
	rcptSeen int
	from     string
	rcpts    []string
}

func (s *blindSession) run() {
	defer func() {
		_ = s.raw.Close()
		s.srv.mu.Lock()
		s.srv.active--
		s.srv.mu.Unlock()
	}()
	if s.callHook("ACCEPT", "") {
		return
	}
	if s.srv.opts.implicitTLS && !s.handshake() {
		return
	}
	if !s.callHook("GREETING", "") {
		s.reply("220 blind.test ESMTP ready")
	}
	for !s.closed {
		line, err := s.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.record(line)
		if s.silent {
			continue
		}
		verb := strings.ToUpper(line)
		if i := strings.IndexAny(verb, " :"); i >= 0 {
			verb = verb[:i]
		}
		if verb == "RCPT" {
			s.rcptIdx = s.rcptSeen
			s.rcptSeen++
		}
		if s.callHook(verb, line) {
			continue
		}
		s.handle(verb, line)
	}
}

func (s *blindSession) callHook(verb, line string) bool {
	if s.srv.opts.hook == nil {
		return false
	}
	return s.srv.opts.hook(s, verb, line)
}

func (s *blindSession) handshake() bool {
	cfg := &tls.Config{
		Certificates: []tls.Certificate{*s.srv.opts.cert},
		MinVersion:   s.srv.opts.minTLS,
		MaxVersion:   s.srv.opts.maxTLS,
	}
	tc := tls.Server(s.raw, cfg)
	_ = tc.SetDeadline(time.Now().Add(5 * time.Second))
	if err := tc.Handshake(); err != nil {
		s.closed = true
		return false
	}
	_ = tc.SetDeadline(time.Time{})
	s.conn = tc
	s.r = bufio.NewReader(tc)
	s.isTLS = true
	return true
}

func (s *blindSession) record(line string) {
	s.srv.mu.Lock()
	s.srv.lines = append(s.srv.lines, blindLine{tls: s.isTLS, text: line})
	s.srv.mu.Unlock()
}

func (s *blindSession) setMark() {
	s.srv.mu.Lock()
	s.srv.mark = len(s.srv.lines)
	s.srv.mu.Unlock()
}

func (s *blindSession) reply(line string) { _, _ = io.WriteString(s.conn, line+"\r\n") }

// writeRaw writes under the TLS layer, as a server that is not speaking TLS would.
func (s *blindSession) writeRaw(text string) { _, _ = io.WriteString(s.raw, text) }

func (s *blindSession) hangup() {
	s.closed = true
	_ = s.raw.Close()
}

// mute keeps reading and recording lines and never answers again.
func (s *blindSession) mute() { s.silent = true }

// block stops reading and writing until the test ends.
func (s *blindSession) block() {
	<-s.srv.done
	s.closed = true
}

// discard reads raw bytes until the client hangs up or the test ends.
func (s *blindSession) discard() { _, _ = io.Copy(io.Discard, s.raw) }

func (s *blindSession) readLine() (string, bool) {
	line, err := s.r.ReadString('\n')
	if err != nil {
		s.closed = true
		return "", false
	}
	line = strings.TrimRight(line, "\r\n")
	s.record(line)
	return line, true
}

// flood writes a reply that never ends its line, 8 MiB of it at most, then blocks.
func (s *blindSession) flood(prefix string) {
	_, _ = io.WriteString(s.conn, prefix)
	chunk := bytes.Repeat([]byte("a"), 64<<10)
	for range 128 {
		if _, err := s.conn.Write(chunk); err != nil {
			break
		}
	}
	s.block()
}

func (s *blindSession) handle(verb, line string) {
	switch verb {
	case "EHLO":
		s.ehlo()
	case "HELO":
		s.reply("250 blind.test")
	case "STARTTLS":
		if s.isTLS {
			s.reply("503 5.5.1 TLS already active")
			return
		}
		s.reply("220 2.0.0 Ready to start TLS")
		s.handshake()
	case "AUTH":
		mech, user, pass, ok := s.authExchange(line)
		if !ok {
			return
		}
		if mech != "PLAIN" && mech != "LOGIN" {
			s.reply("504 5.5.4 Unrecognized authentication type")
			return
		}
		s.srv.mu.Lock()
		s.srv.auths = append(s.srv.auths, blindAuth{mech, user, pass})
		s.srv.mu.Unlock()
		s.reply("235 2.7.0 Authentication successful")
	case "MAIL":
		s.from = blindAngle(line)
		s.rcpts = nil
		s.reply("250 2.1.0 Ok")
	case "RCPT":
		s.rcpts = append(s.rcpts, blindAngle(line))
		s.reply("250 2.1.5 Ok")
	case "DATA":
		s.reply("354 End data with <CR><LF>.<CR><LF>")
		data, ok := s.readData()
		if !ok {
			s.closed = true
			return
		}
		s.srv.mu.Lock()
		s.srv.msgs = append(s.srv.msgs, blindMsg{from: s.from, rcpts: append([]string(nil), s.rcpts...), data: data})
		s.srv.mu.Unlock()
		if !s.callHook("DATAEND", "") {
			s.reply("250 2.0.0 Ok: queued as BLIND")
		}
	case "RSET":
		s.rcpts = nil
		s.reply("250 2.0.0 Ok")
	case "NOOP":
		s.reply("250 2.0.0 Ok")
	case "QUIT":
		s.reply("221 2.0.0 Bye")
		s.hangup()
	default:
		s.reply("502 5.5.2 Command not recognized")
	}
}

func (s *blindSession) ehlo() {
	var exts []string
	if s.isTLS {
		exts = append(exts, s.srv.opts.tlsExts...)
	} else {
		if s.srv.opts.offerSTARTTLS {
			exts = append(exts, "STARTTLS")
		}
		exts = append(exts, s.srv.opts.clearExts...)
	}
	lines := append([]string{"blind.test greets you"}, exts...)
	for i, l := range lines {
		sep := "-"
		if i == len(lines)-1 {
			sep = " "
		}
		s.reply("250" + sep + l)
	}
}

// authExchange runs the challenges of PLAIN or LOGIN and returns what the client sent, without
// the final reply, so a hook can refuse.
func (s *blindSession) authExchange(line string) (mech, user, pass string, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		s.reply("501 5.5.4 Syntax error")
		return "", "", "", false
	}
	mech = strings.ToUpper(fields[1])
	switch mech {
	case "PLAIN":
		resp := ""
		if len(fields) >= 3 {
			resp = fields[2]
		} else {
			s.reply("334 ")
			if resp, ok = s.readLine(); !ok {
				return mech, "", "", false
			}
		}
		raw, _ := base64.StdEncoding.DecodeString(resp)
		if parts := strings.Split(string(raw), "\x00"); len(parts) == 3 {
			user, pass = parts[1], parts[2]
		}
	case "LOGIN":
		var u string
		if len(fields) >= 3 {
			u = fields[2]
		} else {
			s.reply("334 VXNlcm5hbWU6")
			if u, ok = s.readLine(); !ok {
				return mech, "", "", false
			}
		}
		s.reply("334 UGFzc3dvcmQ6")
		p, ok := s.readLine()
		if !ok {
			return mech, "", "", false
		}
		ub, _ := base64.StdEncoding.DecodeString(u)
		pb, _ := base64.StdEncoding.DecodeString(p)
		user, pass = string(ub), string(pb)
	}
	return mech, user, pass, true
}

// readData reads until the lone dot, undoing dot-stuffing and keeping every line end as it came.
func (s *blindSession) readData() ([]byte, bool) {
	var buf bytes.Buffer
	for {
		line, err := s.r.ReadString('\n')
		if err != nil {
			return nil, false
		}
		if line == ".\r\n" {
			return buf.Bytes(), true
		}
		line = strings.TrimPrefix(line, ".")
		buf.WriteString(line)
	}
}

func blindAngle(line string) string {
	i := strings.IndexByte(line, '<')
	j := strings.IndexByte(line, '>')
	if i < 0 || j < i {
		return ""
	}
	return line[i+1 : j]
}

// Hooks used by many tests.

func blindReplyAt(verb, reply string, hangup bool) blindHook {
	return func(s *blindSession, v, _ string) bool {
		if v != verb {
			return false
		}
		s.reply(reply)
		if hangup {
			s.hangup()
		}
		return true
	}
}

func blindMuteAt(verb string) blindHook {
	return func(s *blindSession, v, _ string) bool {
		if v != verb {
			return false
		}
		s.mute()
		return true
	}
}

func blindHangupAt(verb string) blindHook {
	return func(s *blindSession, v, _ string) bool {
		if v != verb {
			return false
		}
		s.hangup()
		return true
	}
}

func blindFloodAt(verb, prefix string) blindHook {
	return func(s *blindSession, v, _ string) bool {
		if v != verb {
			return false
		}
		s.flood(prefix)
		return true
	}
}

// blindAuthReplyAt runs the AUTH exchange and answers with reply instead of 235.
func blindAuthReplyAt(reply string, mute bool) blindHook {
	return func(s *blindSession, v, line string) bool {
		if v != "AUTH" {
			return false
		}
		if _, _, _, ok := s.authExchange(line); !ok {
			return true
		}
		s.setMark()
		s.reply(reply)
		if mute {
			s.mute()
		}
		return true
	}
}

// ---------------------------------------------------------------------------------------------
// Helpers.

func blindWaitFor(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return cond()
}

func blindConfig(srv *blindServer, security string) email.Config {
	return email.Config{
		Host:     "127.0.0.1",
		Port:     srv.port,
		Security: security,
		From:     "blind-leak-from@example.com",
		FromName: "Blind Leak Sender",
		Timeout:  3 * time.Second,
	}
}

func blindNewSender(t *testing.T, cfg email.Config) *email.Sender {
	t.Helper()
	s, err := email.New(cfg, email.WithRootCAs(blindPKI(t).pool))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s
}

func blindMessage() notify.Email {
	return notify.Email{
		To:      []notify.Address{{Name: "Blind Leak Name", Email: "blind-leak-to@example.com"}},
		Subject: "blind-leak-subject",
		Text:    "blind-leak-body\r\n",
	}
}

func blindSend(ctx context.Context, s *email.Sender, msg notify.Email) (notify.Receipt, time.Duration, error) {
	start := time.Now()
	r, err := s.SendEmail(ctx, msg)
	return r, time.Since(start), err
}

// blindFaultJSON is the fault as slog's JSON handler writes it.
func blindFaultJSON(t *testing.T, err error) (map[string]any, string) {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("send", "err", err)
	line := buf.String()
	dec := json.NewDecoder(strings.NewReader(line))
	dec.UseNumber()
	var rec map[string]any
	if e := dec.Decode(&rec); e != nil {
		t.Fatalf("decoding the slog line %q: %v", line, e)
	}
	m, ok := rec["err"].(map[string]any)
	if !ok {
		t.Fatalf("the slog line holds no fault object: %s", line)
	}
	return m, line
}

func blindPairsOf(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if k == "code" || k == "message" || k == "cause" {
			continue
		}
		out[k] = fmt.Sprint(v)
	}
	return out
}

func blindPairs(t *testing.T, err error) map[string]string {
	t.Helper()
	m, _ := blindFaultJSON(t, err)
	return blindPairsOf(m)
}

// blindNoLeak asserts that neither the fault's text nor its JSON log line holds a marker.
func blindNoLeak(t *testing.T, err error) {
	t.Helper()
	_, line := blindFaultJSON(t, err)
	for name, text := range map[string]string{"Error()": err.Error(), "%+v": fmt.Sprintf("%+v", err), "slog JSON": line} {
		if strings.Contains(text, blindMarker) {
			t.Errorf("%s holds a value it must never hold: %s", name, text)
		}
	}
}

// blindCauseAllowed checks the header's rule: a cause is wrapped only when it is the context's
// error, a network error, a hang-up, or a TLS alert, record-header or ECH-rejection error; a
// certificate error is never wrapped.
func blindCauseAllowed(t *testing.T, err error) {
	t.Helper()
	var hostErr x509.HostnameError
	var authErr x509.UnknownAuthorityError
	var invalidErr x509.CertificateInvalidError
	var verifyErr *tls.CertificateVerificationError
	if errors.As(err, &hostErr) || errors.As(err, &authErr) || errors.As(err, &invalidErr) || errors.As(err, &verifyErr) {
		t.Errorf("the fault wraps a certificate error: %v", err)
	}
	cause := errors.Unwrap(err)
	if cause == nil {
		return
	}
	var netErr net.Error
	var alert tls.AlertError
	var header tls.RecordHeaderError
	var ech *tls.ECHRejectionError
	switch {
	case errors.Is(cause, context.Canceled), errors.Is(cause, context.DeadlineExceeded),
		errors.Is(cause, io.EOF), errors.Is(cause, io.ErrUnexpectedEOF):
	case errors.As(cause, &netErr), errors.As(cause, &alert), errors.As(cause, &header), errors.As(cause, &ech):
	default:
		t.Errorf("the fault wraps %T (%v), which is not a cause the header allows", cause, cause)
	}
}

// blindCheck asserts the outermost code, the pairs given (exactly), the pairs that must be
// absent, the cause rule and that nothing personal or secret is in the fault.
func blindCheck(t *testing.T, err error, code fault.Code, pairs map[string]string, absent ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("err = nil, want %v", code)
	}
	if got := fault.CodeOf(err); got != code {
		t.Fatalf("code = %v, want %v (err: %v)", got, code, err)
	}
	got := blindPairs(t, err)
	for k, v := range pairs {
		if g, ok := got[k]; !ok || g != v {
			t.Errorf("pair %s = %q (present %v), want %q; err: %v", k, g, ok, v, err)
		}
	}
	for _, k := range absent {
		if g, ok := got[k]; ok {
			t.Errorf("pair %s = %q, want no such pair; err: %v", k, g, err)
		}
	}
	blindCauseAllowed(t, err)
	blindNoLeak(t, err)
}

func blindOneOf(got string, want []string) bool {
	for _, w := range want {
		if got == w {
			return true
		}
	}
	return false
}

func blindIndexOf(lines []string, pred func(string) bool) int {
	for i, l := range lines {
		if pred(l) {
			return i
		}
	}
	return -1
}

func blindHasPrefixFold(prefix string) func(string) bool {
	return func(l string) bool { return len(l) >= len(prefix) && strings.EqualFold(l[:len(prefix)], prefix) }
}

// ---------------------------------------------------------------------------------------------
// Settings.

func TestBlindNewAppliesDefaults(t *testing.T) {
	t.Parallel()
	s, err := email.New(email.Config{Host: "smtp.example.com", From: "no-reply@example.com"})
	if err != nil {
		t.Fatalf("New with zero Port, Security, HeloName and Timeout: %v", err)
	}
	text := fmt.Sprintf("%v", s)
	for _, want := range []string{"587", "starttls", "localhost"} {
		if !strings.Contains(text, want) {
			t.Errorf("the Sender prints %q, want the default %q in it", text, want)
		}
	}
	if !strings.Contains(text, "30s") && !strings.Contains(text, "30000000000") {
		t.Errorf("the Sender prints %q, want the default timeout of 30s in it", text)
	}
}

func TestBlindNewRefusesBadSettings(t *testing.T) {
	t.Parallel()
	base := func() email.Config {
		return email.Config{
			Host: "smtp.example.com", Port: 587, Security: "starttls",
			Username: "user", Password: "pass",
			From: "no-reply@example.com", FromName: "Example", HeloName: "mail.example.com", Timeout: 10 * time.Second,
		}
	}
	cases := []struct {
		name     string
		mutate   func(*email.Config)
		settings []string // the setting pair, one of
		reasons  []string // the reason pair, one of
		inner    string   // for From and FromName: the wrapped ErrInvalidMessage's field ends with it
	}{
		{"host empty", func(c *email.Config) { c.Host = "" }, []string{"Host"}, []string{"required"}, ""},
		{"host with a space", func(c *email.Config) { c.Host = "blind-leak host.example" },
			[]string{"Host"}, []string{"invalid character", "not a host name"}, ""},
		{"host with a line end", func(c *email.Config) { c.Host = "blind-leak.example\r\nRCPT TO:<x@y>" },
			[]string{"Host"}, []string{"invalid character", "not a host name"}, ""},
		{"port above 65535", func(c *email.Config) { c.Port = 65536 }, []string{"Port"}, []string{"out of range"}, ""},
		{"port negative", func(c *email.Config) { c.Port = -1 }, []string{"Port"}, []string{"out of range", "negative"}, ""},
		{"security unknown", func(c *email.Config) { c.Security = "blind-leak-ssl" }, []string{"Security"}, []string{"unknown mode"}, ""},
		{"timeout negative", func(c *email.Config) { c.Timeout = -time.Second }, []string{"Timeout"}, []string{"negative"}, ""},
		{"helo name with a space", func(c *email.Config) { c.HeloName = "blind-leak helo" },
			[]string{"HeloName"}, []string{"invalid character", "not a host name"}, ""},
		{"helo name with a line end", func(c *email.Config) { c.HeloName = "blind-leak\r\nMAIL" },
			[]string{"HeloName"}, []string{"invalid character", "not a host name"}, ""},
		{"from not an address", func(c *email.Config) { c.From = "blind-leak-not-an-address" },
			[]string{"From"}, []string{"not an address"}, "Email"},
		{"from name with a control character", func(c *email.Config) { c.FromName = "blind-leak\x00name" },
			[]string{"FromName"}, []string{"invalid name"}, "Name"},
		{"none to a remote host", func(c *email.Config) {
			c.Security, c.Host, c.Username, c.Password = "none", "blind-leak-smtp.example.com", "", ""
		}, []string{"Security", "Host"}, []string{"needs TLS"}, ""},
		{"none to a private address", func(c *email.Config) {
			c.Security, c.Host, c.Username, c.Password = "none", "10.0.0.1", "", ""
		}, []string{"Security", "Host"}, []string{"needs TLS"}, ""},
		{"none to a name that starts like localhost", func(c *email.Config) {
			c.Security, c.Host, c.Username, c.Password = "none", "localhost.example.com", "", ""
		}, []string{"Security", "Host"}, []string{"needs TLS"}, ""},
		{"none with a username", func(c *email.Config) {
			c.Security, c.Host, c.Username, c.Password = "none", "127.0.0.1", "blind-leak-user", ""
		}, []string{"Security", "Username"}, []string{"auth needs TLS"}, ""},
		{"none with a password", func(c *email.Config) {
			c.Security, c.Host, c.Username, c.Password = "none", "localhost", "", "blind-leak-pass"
		}, []string{"Security", "Password"}, []string{"auth needs TLS"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := base()
			tc.mutate(&cfg)
			s, err := email.New(cfg)
			if err == nil {
				t.Fatalf("New accepted the setting (Sender %v)", s)
			}
			if got := fault.CodeOf(err); got != notify.ErrInvalidConfig {
				t.Fatalf("code = %v, want %v (err: %v)", got, notify.ErrInvalidConfig, err)
			}
			m, _ := blindFaultJSON(t, err)
			pairs := blindPairsOf(m)
			if !blindOneOf(pairs["setting"], tc.settings) {
				t.Errorf("setting = %q, want one of %q; err: %v", pairs["setting"], tc.settings, err)
			}
			if !blindOneOf(pairs["reason"], tc.reasons) {
				t.Errorf("reason = %q, want one of %q; err: %v", pairs["reason"], tc.reasons, err)
			}
			if tc.inner != "" {
				if !fault.Is(err, notify.ErrInvalidMessage) {
					t.Errorf("the fault does not wrap notify.ErrInvalidMessage: %v", err)
				}
				cause, _ := m["cause"].(map[string]any)
				if field := fmt.Sprint(cause["field"]); !strings.HasSuffix(field, tc.inner) {
					t.Errorf("the wrapped fault's field = %q, want the address's %s; err: %v", field, tc.inner, err)
				}
			}
			blindNoLeak(t, err)
		})
	}
}

func TestBlindNewSecurityNoneOnLoopback(t *testing.T) {
	t.Parallel()
	for _, host := range []string{"localhost", "127.0.0.1", "127.9.9.9", "::1"} {
		t.Run(host, func(t *testing.T) {
			t.Parallel()
			if _, err := email.New(email.Config{Host: host, Security: "none", From: "no-reply@example.com"}); err != nil {
				t.Errorf("New refused security none for the loopback host %s: %v", host, err)
			}
		})
	}
}

func TestBlindConfigFormatRedacts(t *testing.T) {
	t.Parallel()
	set := email.Config{
		Host: "smtp.example.com", Username: "blind-leak-user", Password: "blind-leak-pass",
		From: "no-reply@example.com",
	}
	type holder struct {
		C email.Config
		P *email.Config
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%t", "%e", "%10v", "%-8s"}
	forms := map[string]any{
		"value":            set,
		"pointer":          &set,
		"exported field":   holder{C: set, P: &set},
		"pointer to owner": &holder{C: set, P: &set},
	}
	for name, v := range forms {
		for _, verb := range verbs {
			text := fmt.Sprintf(verb, v)
			if strings.Contains(text, blindMarker) {
				t.Errorf("%s printed with %s shows a credential: %s", name, verb, text)
			}
			if !strings.Contains(text, "[redacted]") {
				t.Errorf("%s printed with %s does not show [redacted]: %s", name, verb, text)
			}
		}
	}

	// "Format prints the same text for every verb", for the value and the pointer.
	want := fmt.Sprintf("%v", set)
	for _, verb := range verbs {
		if got := fmt.Sprintf(verb, set); got != want {
			t.Errorf("Config printed with %s = %q, want the same text as %%v: %q", verb, got, want)
		}
		if got := fmt.Sprintf(verb, &set); got != want {
			t.Errorf("*Config printed with %s = %q, want the same text as the value: %q", verb, got, want)
		}
	}

	// [redacted] when set, nothing when not.
	counts := []struct {
		name       string
		user, pass string
		want       int
	}{
		{"neither", "", "", 0},
		{"username only", "blind-leak-user", "", 1},
		{"password only", "", "blind-leak-pass", 1},
		{"both", "blind-leak-user", "blind-leak-pass", 2},
	}
	for _, c := range counts {
		cfg := email.Config{Host: "smtp.example.com", Username: c.user, Password: c.pass}
		if got := strings.Count(fmt.Sprintf("%v", cfg), "[redacted]"); got != c.want {
			t.Errorf("%s set: [redacted] appears %d times in %q, want %d", c.name, got, fmt.Sprintf("%v", cfg), c.want)
		}
	}
}

func TestBlindConfigSlogAndJSONRedact(t *testing.T) {
	t.Parallel()
	set := email.Config{
		Host: "smtp.example.com", Username: "blind-leak-user", Password: "blind-leak-pass",
		From: "no-reply@example.com",
	}
	unset := email.Config{Host: "smtp.example.com", From: "no-reply@example.com"}
	type holder struct {
		C email.Config
		P *email.Config
	}
	outputs := func(cfg email.Config) map[string]string {
		out := map[string]string{}
		var jb, tb bytes.Buffer
		slog.New(slog.NewJSONHandler(&jb, nil)).Info("x", "config", cfg, "pointer", &cfg, "holder", holder{C: cfg, P: &cfg})
		slog.New(slog.NewTextHandler(&tb, nil)).Info("x", "config", cfg, "pointer", &cfg)
		out["slog JSON"] = jb.String()
		out["slog text"] = tb.String()
		for name, v := range map[string]any{"json value": cfg, "json pointer": &cfg, "json holder": holder{C: cfg, P: &cfg}} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			out[name] = string(b)
		}
		return out
	}
	for name, text := range outputs(set) {
		if strings.Contains(text, blindMarker) {
			t.Errorf("%s shows a credential: %s", name, text)
		}
		if !strings.Contains(text, "[redacted]") {
			t.Errorf("%s does not show [redacted] for set credentials: %s", name, text)
		}
	}
	for name, text := range outputs(unset) {
		if strings.Contains(text, "[redacted]") {
			t.Errorf("%s shows [redacted] for credentials that are not set: %s", name, text)
		}
	}
}

func TestBlindSenderFormatRedacts(t *testing.T) {
	t.Parallel()
	with := email.Config{
		Host: "smtp.example.com", Port: 465, Security: "tls",
		Username: "blind-leak-user", Password: "blind-leak-pass",
		From: "no-reply@example.com", FromName: "Example",
	}
	without := with
	without.Username, without.Password = "", ""
	sWith, err := email.New(with)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	sWithout, err := email.New(without)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	type exported struct{ S *email.Sender }
	type exportedValue struct{ S email.Sender }
	type unexported struct{ s *email.Sender }
	type unexportedValue struct{ s email.Sender }
	forms := func(s *email.Sender) map[string]any {
		return map[string]any{
			"pointer":                s,
			"value":                  *s,
			"exported field":         exported{s},
			"exported value field":   exportedValue{*s},
			"unexported field":       unexported{s},
			"unexported value field": unexportedValue{*s},
		}
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d", "%p"}
	for name, v := range forms(sWith) {
		for _, verb := range verbs {
			if text := fmt.Sprintf(verb, v); strings.Contains(text, blindMarker) {
				t.Errorf("a Sender (%s) printed with %s shows a credential: %s", name, verb, text)
			}
		}
	}
	var jb, tb bytes.Buffer
	slog.New(slog.NewJSONHandler(&jb, nil)).Info("x", "sender", sWith, "value", *sWith)
	slog.New(slog.NewTextHandler(&tb, nil)).Info("x", "sender", sWith, "value", *sWith)
	b, _ := json.Marshal(sWith)
	for name, text := range map[string]string{"slog JSON": jb.String(), "slog text": tb.String(), "json": string(b)} {
		if strings.Contains(text, blindMarker) {
			t.Errorf("a Sender through %s shows a credential: %s", name, text)
		}
	}

	// Printed directly or in an exported field, the text does not tell whether it has credentials.
	fWith, fWithout := forms(sWith), forms(sWithout)
	for _, name := range []string{"pointer", "value", "exported field", "exported value field"} {
		for _, verb := range verbs[:len(verbs)-1] {
			a, b := fmt.Sprintf(verb, fWith[name]), fmt.Sprintf(verb, fWithout[name])
			if a != b {
				t.Errorf("a Sender (%s, %s) prints %q with credentials and %q without: the text tells them apart", name, verb, a, b)
			}
		}
	}
	text := fmt.Sprintf("%v", sWithout)
	if n := strings.Count(text, "[redacted]"); n < 2 {
		t.Errorf("a Sender without credentials prints %q: want the username and the password as [redacted]", text)
	}
	lower := strings.ToLower(text)
	for _, key := range []string{"host", "port", "security", "username", "password", "from", "heloname", "timeout"} {
		if !strings.Contains(lower, key) {
			t.Errorf("a Sender prints %q, want the keyed field %s", text, key)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// TLS and AUTH.

func TestBlindSecurityNoneSendsNoTLS(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, nil) // its clear EHLO offers STARTTLS
	s := blindNewSender(t, blindConfig(srv, "none"))
	r, _, err := blindSend(context.Background(), s, blindMessage())
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if r.ID == "" {
		t.Errorf("empty receipt")
	}
	srv.settle(t)
	for _, l := range srv.texts() {
		if blindHasPrefixFold("STARTTLS")(l) || blindHasPrefixFold("AUTH")(l) {
			t.Errorf("security none sent %q", l)
		}
	}
}

func TestBlindSTARTTLSSendsAndAuthenticates(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) {
		o.clearExts = append(o.clearExts, "AUTH PLAIN LOGIN") // a server offering AUTH in clear tempts nothing
	})
	cfg := blindConfig(srv, "starttls")
	cfg.Username, cfg.Password = "user-ok", "pass-ok"
	s := blindNewSender(t, cfg)
	r, _, err := blindSend(context.Background(), s, blindMessage())
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	srv.settle(t)
	var clear []string
	for _, l := range srv.transcript() {
		if !l.tls {
			clear = append(clear, l.text)
		}
	}
	if len(clear) != 2 || !blindHasPrefixFold("EHLO ")(clear[0]) || !strings.EqualFold(clear[1], "STARTTLS") {
		t.Errorf("in clear the client sent %q, want only EHLO then STARTTLS", clear)
	}
	auths := srv.authsSeen()
	if len(auths) != 1 || auths[0].mech != "PLAIN" || auths[0].user != "user-ok" || auths[0].pass != "pass-ok" {
		t.Errorf("AUTH seen %+v, want one PLAIN with the configured credentials", auths)
	}
	msgs := srv.messages()
	if len(msgs) != 1 {
		t.Fatalf("the server received %d messages, want 1", len(msgs))
	}
	if strings.ContainsAny(r.ID, "<>") || r.ID == "" {
		t.Errorf("receipt ID %q: want the Message-ID without angle brackets", r.ID)
	}
}

func TestBlindImplicitTLSSendsAndAuthenticates(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) {
		o.implicitTLS = true
		o.tlsExts = []string{"STARTTLS", "AUTH LOGIN", "8BITMIME"}
	})
	cfg := blindConfig(srv, "tls")
	cfg.Username, cfg.Password = "user-ok", "pass-ok"
	s := blindNewSender(t, cfg)
	if _, _, err := blindSend(context.Background(), s, blindMessage()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	srv.settle(t)
	for _, l := range srv.transcript() {
		if !l.tls {
			t.Errorf("tls mode sent %q in clear", l.text)
		}
		if strings.EqualFold(l.text, "STARTTLS") {
			t.Errorf("tls mode sent STARTTLS")
		}
	}
	auths := srv.authsSeen()
	if len(auths) != 1 || auths[0].mech != "LOGIN" || auths[0].user != "user-ok" || auths[0].pass != "pass-ok" {
		t.Errorf("AUTH seen %+v, want one LOGIN with the configured credentials", auths)
	}
}

func TestBlindAuthMechanism(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		exts  []string
		want  string // PLAIN, LOGIN or "" for ErrProtocol "no supported AUTH mechanism"
		users bool
	}{
		{"PLAIN and LOGIN", []string{"AUTH PLAIN LOGIN"}, "PLAIN", true},
		{"LOGIN listed first", []string{"AUTH LOGIN PLAIN"}, "PLAIN", true},
		{"LOGIN only", []string{"AUTH LOGIN"}, "LOGIN", true},
		{"CRAM-MD5 and LOGIN", []string{"AUTH CRAM-MD5 LOGIN"}, "LOGIN", true},
		{"CRAM-MD5 only", []string{"AUTH CRAM-MD5"}, "", true},
		{"no AUTH at all", []string{"8BITMIME"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = true; o.tlsExts = tc.exts })
			cfg := blindConfig(srv, "tls")
			cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
			s := blindNewSender(t, cfg)
			_, _, err := blindSend(context.Background(), s, blindMessage())
			srv.settle(t)
			lines := srv.texts()
			for _, l := range lines {
				if blindHasPrefixFold("AUTH CRAM-MD5")(l) {
					t.Errorf("the client used CRAM-MD5: %q", l)
				}
			}
			if tc.want == "" {
				blindCheck(t, err, notify.ErrProtocol, map[string]string{"reason": "no supported AUTH mechanism"}, "status", "index")
				for _, l := range lines {
					if blindHasPrefixFold("AUTH")(l) || blindHasPrefixFold("MAIL")(l) {
						t.Errorf("after finding no mechanism the client sent %q", l)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("SendEmail: %v", err)
			}
			auths := srv.authsSeen()
			if len(auths) != 1 || auths[0].mech != tc.want {
				t.Errorf("AUTH seen %+v, want %s", auths, tc.want)
			}
		})
	}
}

func TestBlindNoAuthWithoutUsername(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = true })
	s := blindNewSender(t, blindConfig(srv, "tls"))
	if _, _, err := blindSend(context.Background(), s, blindMessage()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	srv.settle(t)
	for _, l := range srv.texts() {
		if blindHasPrefixFold("AUTH")(l) {
			t.Errorf("no username is set, yet the client sent %q", l)
		}
	}
}

func TestBlindSTARTTLSNotOffered(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) {
		o.offerSTARTTLS = false
		o.clearExts = []string{"AUTH PLAIN LOGIN", "8BITMIME"}
	})
	cfg := blindConfig(srv, "starttls")
	cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
	s := blindNewSender(t, cfg)
	_, _, err := blindSend(context.Background(), s, blindMessage())
	blindCheck(t, err, notify.ErrTLS, map[string]string{"reason": "STARTTLS not offered"}, "status")
	srv.settle(t)
	lines := srv.texts()
	ehlo := blindIndexOf(lines, blindHasPrefixFold("EHLO"))
	if ehlo < 0 {
		t.Fatalf("the client never sent EHLO: %q", lines)
	}
	after := lines[ehlo+1:]
	t.Run("no AUTH, STARTTLS or envelope", func(t *testing.T) {
		for _, l := range after {
			for _, p := range []string{"AUTH", "STARTTLS", "MAIL", "RCPT", "DATA", "HELO"} {
				if blindHasPrefixFold(p)(l) {
					t.Errorf("after an EHLO without STARTTLS the client sent %q", l)
				}
			}
		}
	})
	t.Run("nothing else is written", func(t *testing.T) {
		if len(after) != 0 {
			t.Errorf("after an EHLO without STARTTLS the client sent %q, want nothing", after)
		}
	})
}

func TestBlindSTARTTLSRefused(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) {
		o.hook = blindReplyAt("STARTTLS", "454 4.7.0 blind-leak-reply TLS not available", false)
	})
	cfg := blindConfig(srv, "starttls")
	cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
	s := blindNewSender(t, cfg)
	_, _, err := blindSend(context.Background(), s, blindMessage())
	blindCheck(t, err, notify.ErrTLS, map[string]string{
		"stage": "starttls", "reason": "STARTTLS refused", "status": "454", "enhanced": "4.7.0",
	}, "index")
	srv.settle(t)
	for _, l := range srv.texts() {
		if blindHasPrefixFold("AUTH")(l) || blindHasPrefixFold("MAIL")(l) {
			t.Errorf("after STARTTLS was refused the client sent %q", l)
		}
	}
}

func TestBlindTLSVersionFloor(t *testing.T) {
	t.Parallel()
	for _, mode := range []struct{ security, stage string }{{"starttls", "starttls"}, {"tls", "tls"}} {
		t.Run(mode.security, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) {
				o.implicitTLS = mode.security == "tls"
				o.minTLS, o.maxTLS = tls.VersionTLS10, tls.VersionTLS11
			})
			s := blindNewSender(t, blindConfig(srv, mode.security))
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrTLS, map[string]string{"stage": mode.stage, "reason": "handshake failed"}, "status")
		})
	}
}

func TestBlindCertificateFailures(t *testing.T) {
	t.Parallel()
	pki := blindPKI(t)
	certs := []struct {
		name   string
		cert   *tls.Certificate
		reason string
	}{
		{"name mismatch", &pki.wrongName, "certificate name mismatch"},
		{"unknown authority", &pki.unknownCA, "unknown authority"},
		{"expired", &pki.expired, "certificate invalid"},
	}
	for _, mode := range []struct{ security, stage string }{{"starttls", "starttls"}, {"tls", "tls"}} {
		for _, c := range certs {
			t.Run(mode.security+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				srv := blindNewServer(t, func(o *blindServerOpts) {
					o.implicitTLS = mode.security == "tls"
					o.cert = c.cert
				})
				cfg := blindConfig(srv, mode.security)
				cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
				s := blindNewSender(t, cfg)
				_, _, err := blindSend(context.Background(), s, blindMessage())
				blindCheck(t, err, notify.ErrTLS, map[string]string{"stage": mode.stage, "reason": c.reason}, "status")
				if cause := errors.Unwrap(err); cause != nil {
					t.Errorf("a certificate failure has a cause %T (%v), want none", cause, cause)
				}
				srv.settle(t)
				for _, l := range srv.texts() {
					if blindHasPrefixFold("AUTH")(l) || blindHasPrefixFold("MAIL")(l) {
						t.Errorf("after a certificate failure the client sent %q", l)
					}
				}
			})
		}
	}
}

func TestBlindHandshakeFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		security string
		stage    string
		hook     blindHook
	}{
		{"tls: plain text instead of a handshake", "tls", "tls", func(s *blindSession, v, _ string) bool {
			if v != "ACCEPT" {
				return false
			}
			s.writeRaw("220 blind-leak-reply plain ESMTP\r\n")
			s.discard()
			return true
		}},
		{"tls: hang-up during the handshake", "tls", "tls", func(s *blindSession, v, _ string) bool {
			if v != "ACCEPT" {
				return false
			}
			_ = s.raw.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _ = s.raw.Read(make([]byte, 4096))
			return true // run closes the connection
		}},
		{"starttls: plain text after 220", "starttls", "starttls", func(s *blindSession, v, _ string) bool {
			if v != "STARTTLS" {
				return false
			}
			s.reply("220 2.0.0 Ready to start TLS")
			// Wait for the ClientHello, so the plain text meets the handshake and not a buffer.
			_ = s.raw.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _ = s.raw.Read(make([]byte, 4096))
			_ = s.raw.SetReadDeadline(time.Time{})
			s.writeRaw("500 blind-leak-reply this is not TLS\r\n")
			s.discard()
			s.closed = true
			return true
		}},
		{"starttls: hang-up during the handshake", "starttls", "starttls", func(s *blindSession, v, _ string) bool {
			if v != "STARTTLS" {
				return false
			}
			s.reply("220 2.0.0 Ready to start TLS")
			_ = s.raw.SetReadDeadline(time.Now().Add(2 * time.Second))
			_, _ = s.raw.Read(make([]byte, 4096))
			s.hangup()
			return true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) {
				o.implicitTLS = tc.security == "tls"
				o.hook = tc.hook
			})
			s := blindNewSender(t, blindConfig(srv, tc.security))
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrTLS, map[string]string{"stage": tc.stage, "reason": "handshake failed"}, "status")
		})
	}
}

func TestBlindTLSErrorAfterHandshake(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		security string
		stage    string
		hook     blindHook
	}{
		{"tls: plain text where the greeting is due", "tls", "greeting", func(s *blindSession, v, _ string) bool {
			if v != "GREETING" {
				return false
			}
			s.writeRaw("220 blind-leak-reply plain text\r\n")
			s.mute()
			return true
		}},
		{"starttls: plain text where the EHLO reply is due", "starttls", "ehlo", func(s *blindSession, v, _ string) bool {
			if v != "EHLO" || !s.isTLS {
				return false
			}
			s.writeRaw("250 blind-leak-reply plain text\r\n")
			s.mute()
			return true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) {
				o.implicitTLS = tc.security == "tls"
				o.hook = tc.hook
			})
			s := blindNewSender(t, blindConfig(srv, tc.security))
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrUnavailable, map[string]string{"stage": tc.stage}, "reason", "status")
			var header tls.RecordHeaderError
			var alert tls.AlertError
			if !errors.As(err, &header) && !errors.As(err, &alert) {
				t.Errorf("the fault does not wrap the record-header error (or an alert): cause %v", errors.Unwrap(err))
			}
		})
	}
}

func TestBlindHangUps(t *testing.T) {
	t.Parallel()

	t.Run("refused dial", func(t *testing.T) {
		t.Parallel()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()
		s := blindNewSender(t, email.Config{Host: "127.0.0.1", Port: port, Security: "none",
			From: "blind-leak-from@example.com", Timeout: 3 * time.Second})
		_, _, err = blindSend(context.Background(), s, blindMessage())
		blindCheck(t, err, notify.ErrUnavailable, map[string]string{"stage": "dial"}, "reason", "status")
		var netErr net.Error
		if !errors.As(err, &netErr) {
			t.Errorf("a refused dial does not wrap the network error: %v", err)
		}
	})

	cases := []struct {
		name     string
		security string
		implicit bool
		stage    string
		hook     blindHook
	}{
		{"hang-up before the greeting", "none", false, "greeting", blindHangupAt("ACCEPT")},
		{"hang-up at MAIL", "none", false, "mail", blindHangupAt("MAIL")},
		{"drop instead of answering STARTTLS", "starttls", false, "starttls", blindHangupAt("STARTTLS")},
		{"tls: hang-up at the EHLO over TLS", "tls", true, "ehlo", blindHangupAt("EHLO")},
		{"starttls: hang-up at the EHLO over TLS", "starttls", false, "ehlo", func(s *blindSession, v, _ string) bool {
			if v != "EHLO" || !s.isTLS {
				return false
			}
			s.hangup()
			return true
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = tc.implicit; o.hook = tc.hook })
			s := blindNewSender(t, blindConfig(srv, tc.security))
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrUnavailable, map[string]string{"stage": tc.stage}, "reason", "status")
			var netErr net.Error
			if errors.Unwrap(err) == nil {
				t.Errorf("a hang-up is not wrapped: %v", err)
			} else if !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &netErr) {
				t.Errorf("a hang-up wraps %v, want io.EOF, io.ErrUnexpectedEOF or a network error", errors.Unwrap(err))
			}
		})
	}
}

func TestBlindAuthRefused(t *testing.T) {
	t.Parallel()
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) {
				o.implicitTLS = true
				o.tlsExts = []string{"AUTH " + mech}
				// The server refuses, then never answers again (not even QUIT).
				o.hook = blindAuthReplyAt("535 5.7.8 blind-leak-reply bad credentials for blind-leak-user", true)
			})
			cfg := blindConfig(srv, "tls")
			cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
			cfg.Timeout = 4 * time.Second
			s := blindNewSender(t, cfg)
			_, elapsed, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrUnauthorized, map[string]string{
				"stage": "auth", "status": "535", "enhanced": "5.7.8",
			}, "reason", "index")
			if elapsed >= 3*time.Second {
				t.Errorf("a server that never answers QUIT held the failure for %v (Timeout 4s)", elapsed)
			}
			srv.settle(t)
			after := srv.afterMark()
			for _, l := range after {
				if l == "*" {
					t.Errorf("after the refusal the client sent \"*\": %q", after)
				}
				if blindHasPrefixFold("MAIL")(l) || blindHasPrefixFold("AUTH")(l) {
					t.Errorf("after the refusal the client sent %q", l)
				}
			}
			if blindIndexOf(after, func(l string) bool { return strings.EqualFold(l, "QUIT") }) < 0 {
				t.Errorf("after the refusal the client sent %q, want QUIT", after)
			}
		})
	}
}

func TestBlindUnexpectedAuthChallenge(t *testing.T) {
	t.Parallel()
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) {
				o.implicitTLS = true
				o.tlsExts = []string{"AUTH " + mech}
				o.hook = blindAuthReplyAt("334 YmxpbmQ=", false)
			})
			cfg := blindConfig(srv, "tls")
			cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
			s := blindNewSender(t, cfg)
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, notify.ErrProtocol, map[string]string{"stage": "auth", "reason": "unexpected AUTH challenge"}, "index")
		})
	}
}

func TestBlindReplyCodes(t *testing.T) {
	t.Parallel()
	type tcase struct {
		name   string
		tls    bool // AUTH-stage cases run on implicit TLS with a username
		hook   blindHook
		code   fault.Code
		pairs  map[string]string
		absent []string
	}
	none := []string{"reason", "index"}
	cases := []tcase{
		{"421 at greeting", false, blindReplyAt("GREETING", "421 4.3.2 blind-leak-reply closing", true),
			notify.ErrUnavailable, map[string]string{"stage": "greeting", "status": "421", "enhanced": "4.3.2"}, none},
		{"554 at greeting", false, blindReplyAt("GREETING", "554 5.3.2 blind-leak-reply no service", false),
			notify.ErrRejected, map[string]string{"stage": "greeting", "status": "554", "enhanced": "5.3.2"}, none},
		{"421 at ehlo", false, blindReplyAt("EHLO", "421 4.7.0 blind-leak-reply closing", true),
			notify.ErrUnavailable, map[string]string{"stage": "ehlo", "status": "421", "enhanced": "4.7.0"}, none},
		{"421 at ehlo, connection left open", false, blindReplyAt("EHLO", "421 4.7.0 blind-leak-reply busy", false),
			notify.ErrUnavailable, map[string]string{"stage": "ehlo", "status": "421", "enhanced": "4.7.0"}, none},
		{"451 at mail", false, blindReplyAt("MAIL", "451 4.3.0 blind-leak-reply try later", false),
			notify.ErrUnavailable, map[string]string{"stage": "mail", "status": "451", "enhanced": "4.3.0"}, none},
		{"550 at mail", false, blindReplyAt("MAIL", "550 5.7.1 <blind-leak-from@example.com> blind-leak-reply", false),
			notify.ErrRejected, map[string]string{"stage": "mail", "status": "550", "enhanced": "5.7.1"}, none},
		{"530 at mail", false, blindReplyAt("MAIL", "530 5.7.0 blind-leak-reply authentication required", false),
			notify.ErrUnauthorized, map[string]string{"stage": "mail", "status": "530", "enhanced": "5.7.0"}, none},
		{"534 at mail", false, blindReplyAt("MAIL", "534 5.7.9 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "mail", "status": "534", "enhanced": "5.7.9"}, none},
		{"538 at mail", false, blindReplyAt("MAIL", "538 5.7.11 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "mail", "status": "538", "enhanced": "5.7.11"}, none},
		{"535 at rcpt", false, blindReplyAt("RCPT", "535 5.7.8 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "rcpt", "status": "535", "enhanced": "5.7.8"}, none},
		{"452 at rcpt", false, blindReplyAt("RCPT", "452 4.5.3 blind-leak-reply too many recipients", false),
			notify.ErrUnavailable, map[string]string{"stage": "rcpt", "status": "452", "enhanced": "4.5.3"}, none},
		{"554 at data", false, blindReplyAt("DATA", "554 5.5.1 blind-leak-reply no valid recipients", false),
			notify.ErrRejected, map[string]string{"stage": "data", "status": "554", "enhanced": "5.5.1"}, none},
		{"451 at data", false, blindReplyAt("DATA", "451 4.3.0 blind-leak-reply", false),
			notify.ErrUnavailable, map[string]string{"stage": "data", "status": "451", "enhanced": "4.3.0"}, none},
		{"530 at data", false, blindReplyAt("DATA", "530 5.7.0 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "data", "status": "530", "enhanced": "5.7.0"}, none},
		{"5xx without an enhanced code", false, blindReplyAt("MAIL", "550 blind-leak-reply refused", false),
			notify.ErrRejected, map[string]string{"stage": "mail", "status": "550"}, []string{"enhanced", "reason", "index"}},
		{"354 at mail", false, blindReplyAt("MAIL", "354 blind-leak-reply go ahead", false),
			notify.ErrProtocol, map[string]string{"stage": "mail", "status": "354", "reason": "unexpected reply code"}, []string{"index"}},
		{"250 at data", false, blindReplyAt("DATA", "250 2.0.0 blind-leak-reply ok", false),
			notify.ErrProtocol, map[string]string{"stage": "data", "status": "250", "enhanced": "2.0.0", "reason": "unexpected reply code"}, []string{"index"}},
		{"unparsable reply at mail", false, blindReplyAt("MAIL", "blind-leak-reply this is not SMTP", false),
			notify.ErrProtocol, map[string]string{"stage": "mail", "reason": "unparsable reply"}, []string{"index"}},
		{"535 at auth", true, blindAuthReplyAt("535 5.7.8 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "auth", "status": "535", "enhanced": "5.7.8"}, none},
		{"534 at auth", true, blindAuthReplyAt("534 5.7.9 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "auth", "status": "534", "enhanced": "5.7.9"}, none},
		{"538 at auth", true, blindAuthReplyAt("538 5.7.11 blind-leak-reply", false),
			notify.ErrUnauthorized, map[string]string{"stage": "auth", "status": "538", "enhanced": "5.7.11"}, none},
		{"454 at auth is not a TLS failure", true, blindAuthReplyAt("454 4.7.0 blind-leak-reply temporary", false),
			notify.ErrUnavailable, map[string]string{"stage": "auth", "status": "454", "enhanced": "4.7.0"}, none},
		{"504 at auth", true, blindAuthReplyAt("504 5.5.4 blind-leak-reply", false),
			notify.ErrRejected, map[string]string{"stage": "auth", "status": "504", "enhanced": "5.5.4"}, none},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = tc.tls; o.hook = tc.hook })
			cfg := blindConfig(srv, "none")
			if tc.tls {
				cfg = blindConfig(srv, "tls")
				cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
			}
			s := blindNewSender(t, cfg)
			_, _, err := blindSend(context.Background(), s, blindMessage())
			blindCheck(t, err, tc.code, tc.pairs, tc.absent...)
		})
	}
}

func TestBlindRecipientRefused(t *testing.T) {
	t.Parallel()
	refuseFrom := func(first int, reply string, answerRSET bool) blindHook {
		return func(s *blindSession, v, _ string) bool {
			switch {
			case v == "RCPT" && s.rcptIdx >= first:
				s.setMark()
				s.reply(reply)
				return true
			case v == "RSET" && !answerRSET:
				s.mute()
				return true
			}
			return false
		}
	}
	addr := func(n string) notify.Address {
		return notify.Address{Name: "blind-leak " + n, Email: "blind-leak-" + n + "@example.com"}
	}
	cases := []struct {
		name       string
		to, cc     []notify.Address
		first      int
		reply      string
		answerRSET bool
		pairs      map[string]string
		absent     []string
	}{
		{"second To", []notify.Address{addr("a"), addr("b")}, []notify.Address{addr("c")}, 1,
			"550 5.1.1 <blind-leak-b@example.com> blind-leak-reply no such user", true,
			map[string]string{"stage": "rcpt", "index": "1", "status": "550", "enhanced": "5.1.1"}, []string{"reason"}},
		{"index runs over To then Cc", []notify.Address{addr("a")}, []notify.Address{addr("b"), addr("c")}, 2,
			"553 5.1.3 blind-leak-reply bad address", true,
			map[string]string{"stage": "rcpt", "index": "2", "status": "553", "enhanced": "5.1.3"}, []string{"reason"}},
		{"no enhanced code", []notify.Address{addr("a")}, nil, 0,
			"550 blind-leak-reply unknown", true,
			map[string]string{"stage": "rcpt", "index": "0", "status": "550"}, []string{"reason", "enhanced"}},
		{"RSET never answered", []notify.Address{addr("a"), addr("b")}, nil, 0,
			"550 5.1.1 blind-leak-reply", false,
			map[string]string{"stage": "rcpt", "index": "0", "status": "550", "enhanced": "5.1.1"}, []string{"reason"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.hook = refuseFrom(tc.first, tc.reply, tc.answerRSET) })
			cfg := blindConfig(srv, "none")
			cfg.Timeout = 4 * time.Second
			s := blindNewSender(t, cfg)
			msg := blindMessage()
			msg.To, msg.Cc = tc.to, tc.cc
			_, elapsed, err := blindSend(context.Background(), s, msg)
			blindCheck(t, err, notify.ErrRecipientRefused, tc.pairs, tc.absent...)
			if elapsed >= 3*time.Second {
				t.Errorf("the refusal took %v to return (Timeout 4s): RSET and QUIT must be brief", elapsed)
			}
			srv.settle(t)
			after := srv.afterMark()
			if len(after) == 0 || !strings.EqualFold(after[0], "RSET") {
				t.Errorf("after the refused recipient the client sent %q, want RSET first", after)
			}
			if tc.answerRSET && blindIndexOf(after, func(l string) bool { return strings.EqualFold(l, "QUIT") }) < 0 {
				t.Errorf("after the refused recipient the client sent %q, want QUIT", after)
			}
			for _, l := range after {
				if blindHasPrefixFold("DATA")(l) || blindHasPrefixFold("RCPT")(l) {
					t.Errorf("after the refused recipient the client sent %q", l)
				}
			}
		})
	}
}

func TestBlindFinalDotOutcomes(t *testing.T) {
	t.Parallel()
	type tcase struct {
		name    string
		hook    blindHook
		timeout time.Duration
		ctx     func() (context.Context, context.CancelFunc)
		code    fault.Code
		pairs   map[string]string
		absent  []string
	}
	bg := func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	maybe := []string{"reason", "index"}
	cases := []tcase{
		{"452 is a definite failure", blindReplyAt("DATAEND", "452 4.3.1 blind-leak-reply full", false), 0, bg,
			notify.ErrUnavailable, map[string]string{"stage": "dataEnd", "status": "452", "enhanced": "4.3.1"}, maybe},
		{"554 is a definite failure", blindReplyAt("DATAEND", "554 5.6.0 blind-leak-reply spam", false), 0, bg,
			notify.ErrRejected, map[string]string{"stage": "dataEnd", "status": "554", "enhanced": "5.6.0"}, maybe},
		{"535 there is unauthorized", blindReplyAt("DATAEND", "535 5.7.8 blind-leak-reply", false), 0, bg,
			notify.ErrUnauthorized, map[string]string{"stage": "dataEnd", "status": "535", "enhanced": "5.7.8"}, maybe},
		{"251 says nothing", blindReplyAt("DATAEND", "251 2.1.5 blind-leak-reply", false), 0, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd", "status": "251", "enhanced": "2.1.5"}, maybe},
		{"354 says nothing", blindReplyAt("DATAEND", "354 blind-leak-reply", false), 0, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd", "status": "354"}, maybe},
		{"an unreadable answer", blindReplyAt("DATAEND", "blind-leak-reply not SMTP", false), 0, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, []string{"reason", "index", "status"}},
		{"an answer longer than the cap", blindFloodAt("DATAEND", "250 "), 0, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, maybe},
		{"a hang-up", blindHangupAt("DATAEND"), 0, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, maybe},
		{"a stall until Timeout", blindMuteAt("DATAEND"), 400 * time.Millisecond, bg,
			notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, maybe},
		{"a stall until the context's deadline", blindMuteAt("DATAEND"), 0, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 400*time.Millisecond)
		}, notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, maybe},
		{"a cancellation", blindMuteAt("DATAEND"), 0, func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(400*time.Millisecond, cancel)
			return ctx, cancel
		}, notify.ErrMaybeSent, map[string]string{"stage": "dataEnd"}, maybe},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.hook = tc.hook })
			cfg := blindConfig(srv, "none")
			if tc.timeout > 0 {
				cfg.Timeout = tc.timeout
			}
			s := blindNewSender(t, cfg)
			ctx, cancel := tc.ctx()
			defer cancel()
			_, _, err := blindSend(ctx, s, blindMessage())
			blindCheck(t, err, tc.code, tc.pairs, tc.absent...)
			for _, never := range []fault.Code{notify.ErrTimeout, notify.ErrCanceled} {
				if tc.code == notify.ErrMaybeSent && fault.Is(err, never) {
					t.Errorf("after the final dot the fault is also %v: %v", never, err)
				}
			}
		})
	}
}

func TestBlindDeadlines(t *testing.T) {
	t.Parallel()
	type tcase struct {
		name     string
		security string
		implicit bool
		user     bool
		hook     blindHook
		timeout  time.Duration
		ctx      func() (context.Context, context.CancelFunc)
		code     fault.Code
		stage    string
	}
	bg := func() (context.Context, context.CancelFunc) { return context.WithCancel(context.Background()) }
	ctxDeadline := func() (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.Background(), 300*time.Millisecond)
	}
	cancelLater := func() (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(300*time.Millisecond, cancel)
		return ctx, cancel
	}
	short := 300 * time.Millisecond
	cases := []tcase{
		{"Timeout at the greeting", "none", false, false, blindMuteAt("GREETING"), short, bg, notify.ErrTimeout, "greeting"},
		{"context deadline at the greeting", "none", false, false, blindMuteAt("GREETING"), 0, ctxDeadline, notify.ErrTimeout, "greeting"},
		{"cancel at the greeting", "none", false, false, blindMuteAt("GREETING"), 0, cancelLater, notify.ErrCanceled, "greeting"},
		{"Timeout at ehlo", "none", false, false, blindMuteAt("EHLO"), short, bg, notify.ErrTimeout, "ehlo"},
		{"cancel at mail", "none", false, false, blindMuteAt("MAIL"), 0, cancelLater, notify.ErrCanceled, "mail"},
		{"Timeout at rcpt", "none", false, false, blindMuteAt("RCPT"), short, bg, notify.ErrTimeout, "rcpt"},
		{"Timeout at data", "none", false, false, blindMuteAt("DATA"), short, bg, notify.ErrTimeout, "data"},
		{"Timeout at starttls", "starttls", false, false, blindMuteAt("STARTTLS"), short, bg, notify.ErrTimeout, "starttls"},
		{"Timeout during the tls handshake", "tls", false, false, func(s *blindSession, v, _ string) bool {
			if v != "ACCEPT" {
				return false
			}
			s.block()
			return true
		}, short, bg, notify.ErrTimeout, "tls"},
		{"Timeout at auth", "tls", true, true, blindMuteAt("AUTH"), short, bg, notify.ErrTimeout, "auth"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = tc.implicit; o.hook = tc.hook })
			cfg := blindConfig(srv, tc.security)
			cfg.Timeout = 10 * time.Second
			if tc.timeout > 0 {
				cfg.Timeout = tc.timeout
			}
			if tc.user {
				cfg.Username, cfg.Password = "blind-leak-user", "blind-leak-pass"
			}
			s := blindNewSender(t, cfg)
			ctx, cancel := tc.ctx()
			defer cancel()
			_, elapsed, err := blindSend(ctx, s, blindMessage())
			blindCheck(t, err, tc.code, map[string]string{"stage": tc.stage}, "reason", "status", "index")
			want := context.DeadlineExceeded
			if tc.code == notify.ErrCanceled {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Errorf("the fault does not wrap %v: %v", want, err)
			}
			if elapsed < 250*time.Millisecond || elapsed > 3*time.Second {
				t.Errorf("the send returned after %v, want about 300ms", elapsed)
			}
		})
	}
}

func TestBlindBodyStallIsTimeoutAtData(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, func(o *blindServerOpts) {
		o.smallRecvBuf = true
		o.hook = func(s *blindSession, v, _ string) bool {
			if v != "DATA" {
				return false
			}
			s.reply("354 End data with <CR><LF>.<CR><LF>")
			s.block() // never reads the body
			return true
		}
	})
	cfg := blindConfig(srv, "none")
	cfg.Timeout = 2 * time.Second
	s := blindNewSender(t, cfg)
	msg := blindMessage()
	// 1 MiB each of a two-byte letter: about 6 MiB once quoted-printable, far over the buffers.
	msg.Text = strings.Repeat("é", 1<<19)
	msg.HTML = strings.Repeat("é", 1<<19)
	if err := msg.Validate(); err != nil {
		t.Fatalf("the test's message is invalid: %v", err)
	}
	_, _, err := blindSend(context.Background(), s, msg)
	blindCheck(t, err, notify.ErrTimeout, map[string]string{"stage": "data"}, "reason")
	if fault.Is(err, notify.ErrMaybeSent) {
		t.Errorf("the body never reached the dot, yet the fault is ErrMaybeSent: %v", err)
	}
}

func TestBlindReplyTooLong(t *testing.T) {
	t.Parallel()
	t.Run("plain greeting", func(t *testing.T) {
		t.Parallel()
		srv := blindNewServer(t, func(o *blindServerOpts) { o.hook = blindFloodAt("GREETING", "220 ") })
		s := blindNewSender(t, blindConfig(srv, "none"))
		_, elapsed, err := blindSend(context.Background(), s, blindMessage())
		blindCheck(t, err, notify.ErrProtocol, map[string]string{"stage": "greeting", "reason": "reply too long"}, "index")
		if elapsed >= 2*time.Second {
			t.Errorf("a reply that never ends took %v to refuse (Timeout 3s)", elapsed)
		}
	})
	t.Run("plain, at mail", func(t *testing.T) {
		t.Parallel()
		srv := blindNewServer(t, func(o *blindServerOpts) { o.hook = blindFloodAt("MAIL", "250 ") })
		s := blindNewSender(t, blindConfig(srv, "none"))
		_, _, err := blindSend(context.Background(), s, blindMessage())
		blindCheck(t, err, notify.ErrProtocol, map[string]string{"stage": "mail", "reason": "reply too long"}, "index")
	})
	t.Run("over TLS", func(t *testing.T) {
		t.Parallel()
		srv := blindNewServer(t, func(o *blindServerOpts) { o.implicitTLS = true; o.hook = blindFloodAt("GREETING", "220 ") })
		s := blindNewSender(t, blindConfig(srv, "tls"))
		_, elapsed, err := blindSend(context.Background(), s, blindMessage())
		if err == nil {
			t.Fatalf("a greeting that never ends was accepted")
		}
		if n := fault.CodeOf(err).Number(); n/100 != 912 {
			t.Errorf("the failure is %v, want a notify fault", err)
		}
		if fault.Is(err, notify.ErrTimeout) || elapsed >= 2*time.Second {
			t.Errorf("a reply that never ends held the send for %v (%v): the cap is under the TLS layer", elapsed, err)
		}
		blindNoLeak(t, err)
	})
}

// ---------------------------------------------------------------------------------------------
// Sending.

func TestBlindContextAndValidationBeforeIO(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, nil)
	s := blindNewSender(t, blindConfig(srv, "none"))
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	noTo := blindMessage()
	noTo.To = nil

	t.Run("canceled context", func(t *testing.T) {
		_, _, err := blindSend(canceled, s, blindMessage())
		blindCheck(t, err, notify.ErrCanceled, nil, "stage")
		if !errors.Is(err, context.Canceled) {
			t.Errorf("does not wrap context.Canceled: %v", err)
		}
	})
	t.Run("expired context", func(t *testing.T) {
		_, _, err := blindSend(expired, s, blindMessage())
		blindCheck(t, err, notify.ErrTimeout, nil, "stage")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("does not wrap context.DeadlineExceeded: %v", err)
		}
	})
	t.Run("canceled context wins over an invalid message", func(t *testing.T) {
		_, _, err := blindSend(canceled, s, noTo)
		blindCheck(t, err, notify.ErrCanceled, nil, "stage", "field")
	})

	invalid := map[string]func(*notify.Email){
		"no recipient":        func(m *notify.Email) { m.To = nil },
		"bad address":         func(m *notify.Email) { m.To[0].Email = "blind-leak not an address" },
		"header injection":    func(m *notify.Email) { m.Subject = "blind-leak\r\nBcc: blind-leak-bcc@example.com" },
		"no body":             func(m *notify.Email) { m.Text, m.HTML = "", "" },
		"bad From":            func(m *notify.Email) { m.From = notify.Address{Email: "blind-leak@"} },
		"control in the name": func(m *notify.Email) { m.Cc = []notify.Address{{Name: "blind-leak\x07", Email: "cc@example.com"}} },
	}
	for name, mutate := range invalid {
		t.Run("invalid: "+name, func(t *testing.T) {
			msg := blindMessage()
			mutate(&msg)
			want := msg.Validate()
			if want == nil {
				t.Fatalf("the test's message is valid")
			}
			_, _, err := blindSend(context.Background(), s, msg)
			blindCheck(t, err, notify.ErrInvalidMessage, blindPairs(t, want), "stage")
		})
	}
	srv.assertNoConnection(t)
}

func TestBlindHeloName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ helo, want string }{{"", "localhost"}, {"mx.blind.example", "mx.blind.example"}} {
		t.Run(tc.want, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, nil)
			cfg := blindConfig(srv, "none")
			cfg.HeloName = tc.helo
			s := blindNewSender(t, cfg)
			if _, _, err := blindSend(context.Background(), s, blindMessage()); err != nil {
				t.Fatalf("SendEmail: %v", err)
			}
			srv.settle(t)
			lines := srv.texts()
			if len(lines) == 0 || !strings.EqualFold(lines[0], "EHLO "+tc.want) {
				t.Errorf("the client began with %q, want EHLO %s", lines, tc.want)
			}
		})
	}
}

var blindRcptRE = regexp.MustCompile(`(?i)^RCPT TO:<([^>]*)>`)

func TestBlindEnvelope(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, nil) // offers 8BITMIME and SMTPUTF8
	cfg := blindConfig(srv, "none")
	cfg.From, cfg.FromName = "config-from@example.com", "Config Sender"
	s := blindNewSender(t, cfg)

	msg := blindMessage()
	msg.To = []notify.Address{{Email: "to-a@example.com"}, {Name: "B", Email: "to-b@example.com"}}
	msg.Cc = []notify.Address{{Email: "cc-c@example.com"}, {Name: "D", Email: "cc-d@example.com"}}
	if _, _, err := blindSend(context.Background(), s, msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	withFrom := blindMessage()
	withFrom.From = notify.Address{Name: "Msg Sender", Email: "msg-from@example.com"}
	if _, _, err := blindSend(context.Background(), s, withFrom); err != nil {
		t.Fatalf("SendEmail with From: %v", err)
	}
	srv.settle(t)

	var mails, rcpts []string
	for _, l := range srv.texts() {
		if blindHasPrefixFold("MAIL")(l) {
			mails = append(mails, l)
		}
		if m := blindRcptRE.FindStringSubmatch(l); m != nil {
			rcpts = append(rcpts, m[1])
		}
	}
	wantMails := []string{"MAIL FROM:<config-from@example.com>", "MAIL FROM:<msg-from@example.com>"}
	if fmt.Sprint(mails) != fmt.Sprint(wantMails) {
		t.Errorf("MAIL lines %q, want exactly %q (bare, no BODY= or SMTPUTF8)", mails, wantMails)
	}
	wantRcpts := []string{"to-a@example.com", "to-b@example.com", "cc-c@example.com", "cc-d@example.com", "blind-leak-to@example.com"}
	if fmt.Sprint(rcpts) != fmt.Sprint(wantRcpts) {
		t.Errorf("RCPT TO addresses %q, want To then Cc: %q", rcpts, wantRcpts)
	}

	msgs := srv.messages()
	if len(msgs) != 2 {
		t.Fatalf("the server received %d messages, want 2", len(msgs))
	}
	for i, want := range []mail.Address{{Name: "Config Sender", Address: "config-from@example.com"}, {Name: "Msg Sender", Address: "msg-from@example.com"}} {
		header, _ := blindSplit(t, msgs[i].data)
		v, ok := blindHeaderValue(header, "From")
		if !ok {
			t.Errorf("message %d has no From header", i)
			continue
		}
		got, err := mail.ParseAddress(v)
		if err != nil || got.Address != want.Address || got.Name != want.Name {
			t.Errorf("message %d From header %q parses to %v (%v), want %v", i, v, got, err, want)
		}
	}
}

func TestBlindReceiptIsMessageID(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, nil)
	s := blindNewSender(t, blindConfig(srv, "none"))
	var ids []string
	for range 2 {
		r, _, err := blindSend(context.Background(), s, blindMessage())
		if err != nil {
			t.Fatalf("SendEmail: %v", err)
		}
		ids = append(ids, r.ID)
	}
	if ids[0] == ids[1] {
		t.Errorf("two sends returned the same Message-ID %q", ids[0])
	}
	msgs := srv.messages()
	if len(msgs) != 2 {
		t.Fatalf("the server received %d messages, want 2", len(msgs))
	}
	for i, m := range msgs {
		header, _ := blindSplit(t, m.data)
		v, ok := blindHeaderValue(header, "Message-ID")
		if !ok {
			t.Errorf("message %d has no Message-ID header", i)
			continue
		}
		if strings.TrimSpace(v) != "<"+ids[i]+">" {
			t.Errorf("message %d Message-ID %q, receipt %q: want the receipt to be it without angle brackets", i, v, ids[i])
		}
	}
}

// blindSplit cuts a message at the blank line that ends its header.
func blindSplit(t *testing.T, data []byte) (header, body []byte) {
	t.Helper()
	i := bytes.Index(data, []byte("\r\n\r\n"))
	if i < 0 {
		t.Fatalf("the message has no CRLF blank line after its header: %q", data)
	}
	return data[:i+2], data[i+4:]
}

func blindHeaderLines(header []byte, name string) []string {
	lines := strings.Split(strings.TrimSuffix(string(header), "\r\n"), "\r\n")
	for i := 0; i < len(lines); i++ {
		k, _, ok := strings.Cut(lines[i], ":")
		if !ok || !strings.EqualFold(k, name) {
			continue
		}
		out := []string{lines[i]}
		for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
			i++
			out = append(out, lines[i])
		}
		return out
	}
	return nil
}

// blindHeaderValue unfolds a field as RFC 5322 says: the CRLFs go, the white space stays.
func blindHeaderValue(header []byte, name string) (string, bool) {
	lines := blindHeaderLines(header, name)
	if lines == nil {
		return "", false
	}
	_, v, _ := strings.Cut(strings.Join(lines, ""), ":")
	return strings.TrimPrefix(v, " "), true
}

func blindCheckRaw(t *testing.T, data []byte) {
	t.Helper()
	for i, b := range data {
		if b >= 0x80 {
			t.Errorf("byte %d is 0x%02x: the message is not 7-bit", i, b)
			return
		}
		if b == '\n' && (i == 0 || data[i-1] != '\r') {
			t.Errorf("a bare LF at byte %d: every line end must be CRLF", i)
			return
		}
		if b == '\r' && (i+1 >= len(data) || data[i+1] != '\n') {
			t.Errorf("a bare CR at byte %d: every line end must be CRLF", i)
			return
		}
	}
}

func blindDecodePart(t *testing.T, contentType, cte string, body io.Reader, wantType string) string {
	t.Helper()
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil || mt != wantType {
		t.Errorf("Content-Type %q, want %s", contentType, wantType)
	}
	if !strings.EqualFold(params["charset"], "utf-8") {
		t.Errorf("Content-Type %q, want charset utf-8", contentType)
	}
	if !strings.EqualFold(strings.TrimSpace(cte), "quoted-printable") {
		t.Errorf("Content-Transfer-Encoding %q, want quoted-printable", cte)
	}
	b, err := io.ReadAll(quotedprintable.NewReader(body))
	if err != nil {
		t.Errorf("decoding the quoted-printable part: %v", err)
	}
	return string(b)
}

func TestBlindBodies(t *testing.T) {
	t.Parallel()
	text := "Hola Ana,\r\n\r\nTu código es 482913.\r\n" + strings.Repeat("ñ", 150) + "\r\n" + strings.Repeat("x", 200) +
		"\r\n.\r\n..two dots\r\n.dot\r\ntrailing spaces   \r\ntrailing tab\t\r\n= =?utf-8?q?x?= =3D\r\nfin\r\n"
	html := "<p>Hola <b>Ana</b> — " + strings.Repeat("é", 120) + "</p>\r\n.\r\n<p>fin</p>\r\n"
	cases := []struct {
		name, text, html, wantText, wantHTML string
	}{
		{"text alone", text, "", text, ""},
		{"html alone", "", html, "", html},
		{"both", text, html, text, html},
		{"bare LF becomes CRLF", "one\ntwo\n\nthree\n", "", "one\r\ntwo\r\n\r\nthree\r\n", ""},
		{"bare CR is not written", "a\rb\r\n", "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := blindNewServer(t, nil)
			s := blindNewSender(t, blindConfig(srv, "none"))
			msg := blindMessage()
			msg.Text, msg.HTML = tc.text, tc.html
			if _, _, err := blindSend(context.Background(), s, msg); err != nil {
				t.Fatalf("SendEmail: %v", err)
			}
			msgs := srv.messages()
			if len(msgs) != 1 {
				t.Fatalf("the server received %d messages, want 1", len(msgs))
			}
			data := msgs[0].data
			blindCheckRaw(t, data)
			_, body := blindSplit(t, data)
			for i, l := range strings.Split(string(body), "\r\n") {
				if len(l) > 76 {
					t.Errorf("body line %d has %d characters, want 76 at most: %q", i, len(l), l)
				}
			}
			if tc.wantText == "" && tc.wantHTML == "" {
				return
			}
			parsed, err := mail.ReadMessage(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("parsing the message: %v", err)
			}
			ct, cte := parsed.Header.Get("Content-Type"), parsed.Header.Get("Content-Transfer-Encoding")
			switch {
			case tc.text != "" && tc.html != "":
				mt, params, err := mime.ParseMediaType(ct)
				if err != nil || mt != "multipart/alternative" {
					t.Fatalf("Content-Type %q, want multipart/alternative", ct)
				}
				mr := multipart.NewReader(parsed.Body, params["boundary"])
				for i, want := range []struct{ typ, content string }{{"text/plain", tc.wantText}, {"text/html", tc.wantHTML}} {
					p, err := mr.NextRawPart()
					if err != nil {
						t.Fatalf("part %d: %v", i, err)
					}
					got := blindDecodePart(t, p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding"), p, want.typ)
					if got != want.content {
						t.Errorf("part %d (%s) decodes to %q, want %q", i, want.typ, got, want.content)
					}
				}
				if _, err := mr.NextRawPart(); err != io.EOF {
					t.Errorf("multipart/alternative has more than two parts (%v)", err)
				}
			case tc.text != "":
				if got := blindDecodePart(t, ct, cte, parsed.Body, "text/plain"); got != tc.wantText {
					t.Errorf("the text decodes to %q, want %q", got, tc.wantText)
				}
			default:
				if got := blindDecodePart(t, ct, cte, parsed.Body, "text/html"); got != tc.wantHTML {
					t.Errorf("the HTML decodes to %q, want %q", got, tc.wantHTML)
				}
			}
		})
	}
}

var (
	blindEncodedWordRE = regexp.MustCompile(`=\?([^?\s]+)\?([^?\s]+)\?([^?\s]*)\?=`)
	blindQTextRE       = regexp.MustCompile(`^(?:[A-Za-z0-9_]|=[0-9A-Fa-f]{2})*$`)
)

// blindSendOne sends msg to a fresh server and returns the message's header block.
func blindSendOne(t *testing.T, msg notify.Email) []byte {
	t.Helper()
	srv := blindNewServer(t, nil)
	s := blindNewSender(t, blindConfig(srv, "none"))
	if _, _, err := blindSend(context.Background(), s, msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	msgs := srv.messages()
	if len(msgs) != 1 {
		t.Fatalf("the server received %d messages, want 1", len(msgs))
	}
	blindCheckRaw(t, msgs[0].data)
	header, _ := blindSplit(t, msgs[0].data)
	return header
}

func blindCheckEncodedWords(t *testing.T, value string) {
	t.Helper()
	for _, m := range blindEncodedWordRE.FindAllStringSubmatch(value, -1) {
		if !strings.EqualFold(m[1], "utf-8") {
			t.Errorf("encoded word %q: charset %q, want utf-8", m[0], m[1])
		}
		if !strings.EqualFold(m[2], "q") {
			t.Errorf("encoded word %q: encoding %q, want Q", m[0], m[2])
		}
		if !blindQTextRE.MatchString(m[3]) {
			t.Errorf("encoded word %q: only letters and digits may stay as they are", m[0])
		}
	}
}

// blindAlternateSpaces joins words with one space and three in turn, so the subject has single
// spaces to fold at and runs of spaces it must not fold inside.
func blindAlternateSpaces(words []string) string {
	var b strings.Builder
	for i, w := range words {
		if i > 0 {
			if i%2 == 0 {
				b.WriteString("   ")
			} else {
				b.WriteString(" ")
			}
		}
		b.WriteString(w)
	}
	return b.String()
}

func TestBlindHeaderEncoding(t *testing.T) {
	t.Parallel()
	dec := new(mime.WordDecoder)

	t.Run("an ASCII subject holding =? is encoded", func(t *testing.T) {
		t.Parallel()
		msg := blindMessage()
		msg.Subject = "Hello =?utf-8?q?admin=40evil.example?= there"
		header := blindSendOne(t, msg)
		if bytes.Contains(header, []byte("=?utf-8?q?admin=40evil.example?=")) {
			t.Errorf("the subject's =? was written as it is:\n%s", header)
		}
		v, _ := blindHeaderValue(header, "Subject")
		blindCheckEncodedWords(t, v)
		if got, err := dec.DecodeHeader(v); err != nil || got != msg.Subject {
			t.Errorf("Subject decodes to %q (%v), want %q", got, err, msg.Subject)
		}
	})

	t.Run("an ASCII display name holding =? is encoded", func(t *testing.T) {
		t.Parallel()
		msg := blindMessage()
		msg.From = notify.Address{Name: "=?utf-8?q?ceo=40bank.example?=", Email: "sender@example.com"}
		msg.To = []notify.Address{{Name: "x =?utf-8?q?y?= z", Email: "to@example.com"}}
		header := blindSendOne(t, msg)
		for _, lit := range []string{"=?utf-8?q?ceo=40bank.example?=", "=?utf-8?q?y?="} {
			if bytes.Contains(header, []byte(lit)) {
				t.Errorf("the display name's %q was written as it is:\n%s", lit, header)
			}
		}
		for field, want := range map[string]notify.Address{"From": msg.From, "To": msg.To[0]} {
			v, _ := blindHeaderValue(header, field)
			blindCheckEncodedWords(t, v)
			got, err := mail.ParseAddress(v)
			if err != nil || got.Name != want.Name || got.Address != want.Email {
				t.Errorf("%s %q parses to %v (%v), want %q <%s>", field, v, got, err, want.Name, want.Email)
			}
		}
	})

	t.Run("every address is between angle brackets", func(t *testing.T) {
		t.Parallel()
		msg := blindMessage()
		msg.From = notify.Address{Email: "from@example.com"}
		msg.To = []notify.Address{
			{Email: "=?utf-8?q?bob?=@example.com"},
			{Name: "Ana Pérez", Email: "ana@example.com"},
			{Name: "Ana \"Q\" O'Neil, Jr.", Email: "q@example.com"},
		}
		msg.Cc = []notify.Address{{Email: "cc@example.com"}}
		msg.ReplyTo = notify.Address{Name: "Soporte", Email: "help@example.com"}
		header := blindSendOne(t, msg)
		addrs := map[string]string{
			"from@example.com": "From", "=?utf-8?q?bob?=@example.com": "To", "ana@example.com": "To",
			"q@example.com": "To", "cc@example.com": "Cc", "help@example.com": "Reply-To",
		}
		for addr, field := range addrs {
			v, ok := blindHeaderValue(header, field)
			if !ok {
				t.Errorf("no %s header:\n%s", field, header)
				continue
			}
			bare, bracketed := strings.Count(v, addr), strings.Count(v, "<"+addr+">")
			if bracketed == 0 || bare != bracketed {
				t.Errorf("%s %q: the address %s must stand only between angle brackets", field, v, addr)
			}
		}
		toV, _ := blindHeaderValue(header, "To")
		list, err := mail.ParseAddressList(toV)
		if err != nil || len(list) != 3 {
			t.Fatalf("To %q parses to %v (%v)", toV, list, err)
		}
		for i, a := range list {
			if a.Name != msg.To[i].Name || a.Address != msg.To[i].Email {
				t.Errorf("To[%d] parses to %q <%s>, want %q <%s>", i, a.Name, a.Address, msg.To[i].Name, msg.To[i].Email)
			}
		}
	})

	t.Run("a name and a subject that are not ASCII are Q-encoded words", func(t *testing.T) {
		t.Parallel()
		msg := blindMessage()
		msg.To = []notify.Address{{Name: "Ana Pérez-Núñez (Ñandú) ü", Email: "ana@example.com"}}
		msg.Subject = "Tu código: ¡ñandú! ü/€ — 482913"
		header := blindSendOne(t, msg)
		sv, _ := blindHeaderValue(header, "Subject")
		if !blindEncodedWordRE.MatchString(sv) {
			t.Errorf("Subject %q holds no encoded word", sv)
		}
		blindCheckEncodedWords(t, sv)
		if got, err := dec.DecodeHeader(sv); err != nil || got != msg.Subject {
			t.Errorf("Subject decodes to %q (%v), want %q", got, err, msg.Subject)
		}
		tv, _ := blindHeaderValue(header, "To")
		blindCheckEncodedWords(t, tv)
		got, err := mail.ParseAddress(tv)
		if err != nil || got.Name != msg.To[0].Name || got.Address != msg.To[0].Email {
			t.Errorf("To %q parses to %v (%v), want %q", tv, got, err, msg.To[0].Name)
		}
	})

	t.Run("folding", func(t *testing.T) {
		t.Parallel()
		var words []string
		for i := range 30 {
			words = append(words, fmt.Sprintf("word%02d", i))
		}
		cases := []struct {
			name    string
			subject string
			max     int
		}{
			{"ASCII folds at 78", strings.Join(words, " "), 78},
			{"encoded words fold at 76", strings.TrimSpace(strings.Repeat("Código válido ñandú ", 10)), 76},
			{"runs of spaces", blindAlternateSpaces(words), 78},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				msg := blindMessage()
				msg.Subject = tc.subject
				header := blindSendOne(t, msg)
				lines := blindHeaderLines(header, "Subject")
				if len(lines) < 2 {
					t.Errorf("a %d-byte subject was not folded: %q", len(tc.subject), lines)
				}
				for _, l := range lines {
					if len(l) > tc.max {
						t.Errorf("Subject line of %d characters, want %d at most: %q", len(l), tc.max, l)
					}
					if strings.HasSuffix(l, " ") || strings.HasSuffix(l, "\t") {
						t.Errorf("Subject line %q ends in white space: folded inside a run of spaces", l)
					}
				}
				v, _ := blindHeaderValue(header, "Subject")
				if got, err := dec.DecodeHeader(v); err != nil || got != tc.subject {
					t.Errorf("Subject decodes to %q (%v), want %q", got, err, tc.subject)
				}
			})
		}
	})
}

func TestBlindConcurrentSends(t *testing.T) {
	t.Parallel()
	srv := blindNewServer(t, nil)
	s := blindNewSender(t, blindConfig(srv, "none"))
	const n = 8
	var wg sync.WaitGroup
	ids := make([]string, n)
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			msg := blindMessage()
			msg.To = []notify.Address{{Email: fmt.Sprintf("r%d@example.com", i)}}
			msg.Subject = fmt.Sprintf("subject %d", i)
			r, err := s.SendEmail(context.Background(), msg)
			ids[i], errs[i] = r.ID, err
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for i := range n {
		if errs[i] != nil {
			t.Errorf("send %d: %v", i, errs[i])
		}
		if seen[ids[i]] {
			t.Errorf("Message-ID %q returned twice", ids[i])
		}
		seen[ids[i]] = true
	}
	msgs := srv.messages()
	if len(msgs) != n {
		t.Fatalf("the server received %d messages, want %d", len(msgs), n)
	}
	for _, m := range msgs {
		header, _ := blindSplit(t, m.data)
		subject, _ := blindHeaderValue(header, "Subject")
		if len(m.rcpts) != 1 || fmt.Sprintf("subject %s", strings.TrimSuffix(strings.TrimPrefix(m.rcpts[0], "r"), "@example.com")) != subject {
			t.Errorf("a message to %q carries the subject %q: concurrent sends mixed", m.rcpts, subject)
		}
	}
}
