package email_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// The stages a fakeSMTP can be scripted at, in the order a session reaches them (rset and quit are
// the courtesy that ends a session).
const (
	stageGreeting  = "greeting"
	stageEHLO      = "ehlo"
	stageStartTLS  = "starttls"
	stageHandshake = "handshake" // after the 220 to STARTTLS, or on connecting in tls mode, before the server speaks TLS
	stageEHLOTLS   = "ehloTLS"   // the EHLO a client sends after STARTTLS upgraded the connection
	stageAuth      = "auth"
	stageMail      = "mail"
	stageRcpt      = "rcpt"
	stageData      = "data"
	stageDataEnd   = "dataEnd"
	stageRset      = "rset"
	stageQuit      = "quit"
)

// The values the refusal texts echo in the tests that look for leaks: a fault, a pair or a log line
// that holds one of them copied a server's reply. Every forced reply carries all three, together with
// the envelope and credentials the session really saw.
const (
	leakRcpt = "leak-rcpt@example.com"
	leakUser = "leak-user"
	leakPass = "leak-pass"
)

// fakeOptions scripts a fakeSMTP. The zero value is a plain server on loopback that offers nothing
// and accepts everything.
type fakeOptions struct {
	startTLS    bool        // offers STARTTLS (and upgrades when the client asks)
	implicitTLS bool        // the connection is TLS from the first byte
	oldTLSOnly  bool        // the TLS layer speaks TLS 1.0 and 1.1 only, which the client refuses
	cert        certificate // the server's certificate; the one valid for 127.0.0.1 when nil
	flood       string      // a stage at which it answers with bytes and no line end, without limit, until the client hangs up
	starStalls  bool        // never answers the "*" that cancels an AUTH (and ends the session when it comes)
	extensions  []string    // other EHLO extensions it advertises, such as 8BITMIME or SMTPUTF8
	authMechs   []string    // advertised in EHLO whether or not the connection is TLS, so a driver that writes AUTH in clear would be caught

	// reply forces a reply code at a stage, in place of the success one. Its text starts with an
	// enhanced status code (5.1.1 for a 5xx, 4.1.1 for a 4xx) and echoes the envelope address and
	// the AUTH credentials seen so far, so a leak would show.
	reply map[string]int
	// line replaces a stage's reply with exactly this line (no code is added): "hello" for a greeting
	// that is not a reply.
	line map[string]string

	// rcptRefuseIndex is the 1-based position of the only recipient that reply[stageRcpt], stall or
	// dropAt at the rcpt stage applies to. Zero means every recipient.
	rcptRefuseIndex int

	stall  string // a stage at which it never answers (it keeps reading, so the session ends when the client hangs up)
	dropAt string // a stage at which it closes the connection instead of answering

	// plainAt is a stage at which it finishes the TLS handshake (if the connection is TLS and it has
	// not yet) and then writes plainReply to the TCP connection under the TLS layer, in clear: what
	// the client reads as a TLS record is not one. Then it keeps reading until the client hangs up.
	plainAt string
}

// plainReply is what a fakeSMTP with plainAt writes in clear.
const plainReply = "220 plain text, not a TLS record\r\n"

// fakeSMTP is an in-process SMTP server on 127.0.0.1:0. Everything it records is read through the
// methods below, which take the mutex.
type fakeSMTP struct {
	opts fakeOptions
	ln   net.Listener
	conf *tls.Config

	// stalled receives a stage name each time a session starts to stall, so a test can cancel at
	// the right moment instead of sleeping.
	stalled chan string

	mu        sync.Mutex
	raw       []byte
	authLines []string
	commands  []string
	envelopes []*fakeEnvelope
	messages  [][]byte
	accepted  int
	open      map[net.Conn]struct{}
	active    sync.WaitGroup
	closed    bool
}

// fakeEnvelope is what one MAIL and its RCPT commands said.
type fakeEnvelope struct {
	from string
	to   []string
}

// startFakeSMTP needs no *testing.T, so an Example can use it; the caller closes it.
func startFakeSMTP(opts fakeOptions) (*fakeSMTP, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &fakeSMTP{
		opts:    opts,
		ln:      ln,
		stalled: make(chan string, 64),
		open:    map[net.Conn]struct{}{},
	}
	if opts.startTLS || opts.implicitTLS {
		serverCert := opts.cert
		if serverCert == nil {
			serverCert = testCert
		}
		cert, _ := serverCert()
		f.conf = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		if opts.oldTLSOnly {
			f.conf.MinVersion, f.conf.MaxVersion = tls.VersionTLS10, tls.VersionTLS11
		}
	}
	f.active.Add(1)
	go f.acceptLoop()
	return f, nil
}

func newFakeSMTP(t *testing.T, opts fakeOptions) *fakeSMTP {
	t.Helper()
	f, err := startFakeSMTP(opts)
	if err != nil {
		t.Fatalf("fake SMTP: %v", err)
	}
	t.Cleanup(f.close)
	return f
}

// close stops accepting, hangs up every session and waits for them, so no goroutine outlives a test.
func (f *fakeSMTP) close() {
	f.mu.Lock()
	f.closed = true
	for c := range f.open {
		c.Close()
	}
	f.mu.Unlock()
	f.ln.Close()
	f.active.Wait()
}

func (f *fakeSMTP) host() string { return "127.0.0.1" }

func (f *fakeSMTP) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *fakeSMTP) acceptLoop() {
	defer f.active.Done()
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		if f.closed {
			f.mu.Unlock()
			conn.Close()
			return
		}
		f.accepted++
		f.open[conn] = struct{}{}
		f.active.Add(1)
		f.mu.Unlock()
		go f.serve(conn)
	}
}

// What a test reads. Each returns a copy.

func (f *fakeSMTP) rawBytes() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.raw...)
}

func (f *fakeSMTP) authLinesSeen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.authLines...)
}

// commandsSeen lists the commands in order. An AUTH command is recorded as "AUTH <mechanism>"
// only: its credentials are in authLinesSeen.
func (f *fakeSMTP) commandsSeen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

func (f *fakeSMTP) envelopesSeen() []fakeEnvelope {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeEnvelope, len(f.envelopes))
	for i, e := range f.envelopes {
		out[i] = fakeEnvelope{from: e.from, to: append([]string(nil), e.to...)}
	}
	return out
}

// messagesSeen lists one entry per DATA, un-dot-stuffed, with the line endings as they came.
func (f *fakeSMTP) messagesSeen() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([][]byte, len(f.messages))
	for i, m := range f.messages {
		out[i] = append([]byte(nil), m...)
	}
	return out
}

func (f *fakeSMTP) connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted
}

// waitIdle waits until every session has ended: after a failed send the client may hang up before
// the server has recorded its last command.
func (f *fakeSMTP) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		n := len(f.open)
		f.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sessions still open", n)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// cancelOnStall calls cancel when a session has started to stall, which is the moment a test wants
// to cancel at instead of a sleep. It runs in a goroutine that the test waits for before it ends, and
// that reports with t.Error, which unlike t.Fatal is allowed off the test's goroutine; a fake that
// never stalls cancels anyway after a bound, so the send under test returns and the error is seen.
func (f *fakeSMTP) cancelOnStall(t *testing.T, cancel context.CancelFunc) {
	t.Helper()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		select {
		case <-f.stalled:
		case <-time.After(5 * time.Second):
			t.Error("the fake never stalled")
		}
		cancel()
	}()
}

// session is one connection's state.
type session struct {
	f        *fakeSMTP
	raw      net.Conn // the TCP connection, under every layer
	conn     net.Conn // the current layer: the TCP connection, then the TLS one
	br       *bufio.Reader
	env      int // index into f.envelopes, -1 before MAIL
	rcpts    int
	user     string
	password string
	upgraded bool // STARTTLS has run
}

// recordingReader records what the application layer read, before and after TLS.
type recordingReader struct {
	f *fakeSMTP
	r io.Reader
}

func (r recordingReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if n > 0 {
		r.f.mu.Lock()
		r.f.raw = append(r.f.raw, p[:n]...)
		r.f.mu.Unlock()
	}
	return n, err
}

func (s *session) setLayer(c net.Conn) {
	s.conn = c
	s.br = bufio.NewReader(recordingReader{f: s.f, r: c})
}

func (f *fakeSMTP) serve(conn net.Conn) {
	defer func() {
		conn.Close()
		f.mu.Lock()
		delete(f.open, conn)
		f.mu.Unlock()
		f.active.Done()
	}()
	// A session that a failing test forgot never outlives the binary.
	conn.SetDeadline(time.Now().Add(30 * time.Second))

	s := &session{f: f, raw: conn, env: -1}
	if f.opts.implicitTLS {
		if f.opts.dropAt == stageHandshake {
			return
		}
		if f.opts.stall == stageHandshake {
			s.setLayer(conn)
			s.stall(stageHandshake)
			return
		}
		s.setLayer(tls.Server(conn, f.conf))
	} else {
		s.setLayer(conn)
	}
	if s.reply(stageGreeting, 220, "localhost ESMTP fake") == ended {
		return
	}
	for {
		line, err := s.br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		verb, rest, _ := strings.Cut(line, " ")
		verb = strings.ToUpper(verb)
		if verb != "AUTH" {
			f.record(func() { f.commands = append(f.commands, line) })
		}
		if !s.command(verb, rest) {
			return
		}
	}
}

func (f *fakeSMTP) record(fn func()) {
	f.mu.Lock()
	fn()
	f.mu.Unlock()
}

// command handles one command line and reports whether the session goes on.
func (s *session) command(verb, rest string) bool {
	f := s.f
	switch verb {
	case "EHLO":
		return s.ehlo()
	case "HELO":
		return s.reply(stageEHLO, 250, "localhost") != ended
	case "STARTTLS":
		if !f.opts.startTLS {
			return s.write("502 5.5.1 STARTTLS not offered")
		}
		switch s.reply(stageStartTLS, 220, "Ready to start TLS") {
		case ended:
			return false
		case succeeded:
			if f.opts.dropAt == stageHandshake {
				return false
			}
			if f.opts.stall == stageHandshake {
				s.stall(stageHandshake)
				return false
			}
			s.setLayer(tls.Server(s.conn, f.conf))
			s.upgraded = true
		}
		return true
	case "AUTH":
		return s.auth(rest)
	case "MAIL":
		addr := bracketed(rest)
		f.record(func() {
			f.envelopes = append(f.envelopes, &fakeEnvelope{from: addr})
			s.env = len(f.envelopes) - 1
		})
		return s.reply(stageMail, 250, "2.1.0 Sender ok") != ended
	case "RCPT":
		addr := bracketed(rest)
		s.rcpts++
		f.record(func() {
			if s.env >= 0 {
				f.envelopes[s.env].to = append(f.envelopes[s.env].to, addr)
			}
		})
		stage := ""
		if f.opts.rcptRefuseIndex == 0 || f.opts.rcptRefuseIndex == s.rcpts {
			stage = stageRcpt
		}
		return s.reply(stage, 250, "2.1.5 Recipient ok") != ended
	case "*":
		if f.opts.starStalls {
			s.stall("*")
			return false
		}
		return s.write("501 5.0.0 Authentication canceled")
	case "DATA":
		return s.data()
	case "RSET":
		return s.reply(stageRset, 250, "2.0.0 Reset") != ended
	case "QUIT":
		s.reply(stageQuit, 221, "2.0.0 Bye")
		return false
	}
	return s.write("500 5.5.2 Command unrecognized")
}

func (s *session) ehlo() bool {
	f := s.f
	var ext []string
	if f.opts.startTLS && !s.isTLS() {
		ext = append(ext, "STARTTLS")
	}
	ext = append(ext, f.opts.extensions...)
	if len(f.opts.authMechs) > 0 {
		ext = append(ext, "AUTH "+strings.Join(f.opts.authMechs, " "))
	}
	// A forced, raw, stalled or dropped EHLO goes through reply; the success text is multi-line.
	stage := stageEHLO
	if s.upgraded {
		stage = stageEHLOTLS
	}
	out := s.reply(stage, 0, "")
	switch out {
	case ended:
		return false
	case replaced:
		return true
	}
	lines := append([]string{"localhost greets you"}, ext...)
	for i, l := range lines {
		sep := "-"
		if i == len(lines)-1 {
			sep = " "
		}
		if !s.write("250" + sep + l) {
			return false
		}
	}
	return true
}

func (s *session) isTLS() bool {
	_, ok := s.conn.(*tls.Conn)
	return ok
}

// auth speaks PLAIN (with or without the initial response) and LOGIN, and records every line the
// client sends for it.
func (s *session) auth(rest string) bool {
	f := s.f
	mech, initial, _ := strings.Cut(rest, " ")
	mech = strings.ToUpper(mech)
	f.record(func() {
		f.commands = append(f.commands, "AUTH "+mech)
		f.authLines = append(f.authLines, "AUTH "+rest)
	})
	offered := false
	for _, m := range f.opts.authMechs {
		offered = offered || strings.EqualFold(m, mech)
	}
	if !offered {
		return s.write("504 5.5.4 Unrecognized authentication type")
	}

	read := func() (string, bool) {
		line, err := s.br.ReadString('\n')
		if err != nil {
			return "", false
		}
		line = strings.TrimRight(line, "\r\n")
		f.record(func() { f.authLines = append(f.authLines, line) })
		return line, true
	}
	decode := func(b64 string) string {
		b, _ := base64.StdEncoding.DecodeString(b64)
		return string(b)
	}
	challenge := func(prompt string) (string, bool) {
		if !s.write("334 " + base64.StdEncoding.EncodeToString([]byte(prompt))) {
			return "", false
		}
		return read()
	}

	switch mech {
	case "PLAIN":
		if initial == "" {
			var ok bool
			if initial, ok = challenge(""); !ok {
				return false
			}
		}
		parts := strings.Split(decode(initial), "\x00")
		if len(parts) == 3 {
			s.user, s.password = parts[1], parts[2]
		}
	case "LOGIN":
		if initial == "" {
			var ok bool
			if initial, ok = challenge("Username:"); !ok {
				return false
			}
		}
		s.user = decode(initial)
		pass, ok := challenge("Password:")
		if !ok {
			return false
		}
		s.password = decode(pass)
	default:
		return s.write("504 5.5.4 Unrecognized authentication type")
	}
	return s.reply(stageAuth, 235, "2.7.0 Authentication successful") != ended
}

// data reads a message up to the lone dot, un-dot-stuffs it and keeps the line endings it came with.
func (s *session) data() bool {
	f := s.f
	switch s.reply(stageData, 354, "End data with <CR><LF>.<CR><LF>") {
	case ended:
		return false
	case replaced:
		return true
	}
	var msg []byte
	for {
		line, err := s.br.ReadBytes('\n')
		if err != nil {
			return false
		}
		if string(line) == ".\r\n" {
			break
		}
		if len(line) > 0 && line[0] == '.' {
			line = line[1:]
		}
		msg = append(msg, line...)
	}
	// Recorded before the reply, so a send that returns has already been seen.
	f.record(func() { f.messages = append(f.messages, msg) })
	return s.reply(stageDataEnd, 250, "2.0.0 Queued as FAKE1") != ended
}

type outcome int

const (
	succeeded outcome = iota // the default reply was sent
	replaced                 // a forced or raw reply was sent
	ended                    // the session is over: dropped, or stalled until the client left
)

// reply answers at a stage as the options script it. An empty stage, or code 0, only runs the
// scripted stall and drop (the caller then writes its own multi-line success).
func (s *session) reply(stage string, code int, text string) outcome {
	f := s.f
	if stage != "" {
		if f.opts.dropAt == stage {
			return ended
		}
		if f.opts.stall == stage {
			s.stall(stage)
			return ended
		}
		if f.opts.flood == stage {
			s.floodUntilClosed()
			return ended
		}
		if f.opts.plainAt == stage {
			s.writePlain()
			return ended
		}
		if l, ok := f.opts.line[stage]; ok {
			s.write(l)
			return replaced
		}
		if c, ok := f.opts.reply[stage]; ok {
			s.write(fmt.Sprintf("%d %s", c, s.refusalText(c)))
			return replaced
		}
	}
	if code != 0 {
		s.write(fmt.Sprintf("%d %s", code, text))
	}
	return succeeded
}

// stall never answers: it keeps reading and discarding, so the session ends when the client closes
// its side, which is how a leaked goroutine would show up in the client.
func (s *session) stall(stage string) {
	select {
	case s.f.stalled <- stage:
	default:
	}
	io.Copy(io.Discard, s.br)
}

// writePlain writes plainReply under the TLS layer, after the handshake, and then waits for the
// client to hang up, so a reset cannot reach the client before the bytes do.
func (s *session) writePlain() {
	if secured, ok := s.conn.(*tls.Conn); ok {
		// A server's handshake is lazy: without this the first write would be the handshake's, and
		// the client would be told about a handshake that fails, not one that completed.
		if secured.Handshake() != nil {
			return
		}
	}
	s.raw.Write([]byte(plainReply))
	io.Copy(io.Discard, s.raw)
}

// floodUntilClosed writes bytes with no line end until the client hangs up, as a hostile server
// would to make a reader allocate without bound. It stops by itself at 64 MiB, so a client that
// never limits its reads costs a test that much memory and not the machine; then it stalls.
func (s *session) floodUntilClosed() {
	// It starts as a reply would ("250 "), so a reader that took the bytes it had for a whole line
	// would call it a success.
	if _, err := s.conn.Write([]byte("250 ")); err != nil {
		return
	}
	chunk := []byte(strings.Repeat("x", 4096))
	for sent := 0; sent < 64<<20; sent += len(chunk) {
		if _, err := s.conn.Write(chunk); err != nil {
			return
		}
	}
	s.stall("flood")
}

// refusalText starts with an enhanced code and echoes what the session has seen: the envelope and
// the credentials, the very things a driver must never copy into a fault.
func (s *session) refusalText(code int) string {
	enhanced := fmt.Sprintf("%d.1.1", code/100)
	f := s.f
	f.mu.Lock()
	defer f.mu.Unlock()
	var to []string
	from := ""
	if s.env >= 0 {
		from, to = f.envelopes[s.env].from, f.envelopes[s.env].to
	}
	// The leak constants are always there, so a leak assertion on them is not vacuous at a stage
	// (greeting, ehlo, starttls, mail) where the session has seen no envelope or credentials yet.
	return fmt.Sprintf("%s refused by the fake: from=%s rcpt=%s user=%s pass=%s seen rcpt=%s user=%s pass=%s",
		enhanced, from, strings.Join(to, ","), s.user, s.password, leakRcpt, leakUser, leakPass)
}

func (s *session) write(line string) bool {
	_, err := io.WriteString(s.conn, line+"\r\n")
	return err == nil
}

// bracketed returns what is between < and > in "FROM:<a@b>".
func bracketed(s string) string {
	_, after, _ := strings.Cut(s, "<")
	addr, _, _ := strings.Cut(after, ">")
	return addr
}
