package email

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// The stages of a send, the pair "stage" of a fault: where in the conversation it stopped.
const (
	stageDial     = "dial"
	stageTLS      = "tls" // the handshake of an implicit-TLS connection
	stageGreeting = "greeting"
	stageEHLO     = "ehlo"
	stageStartTLS = "starttls"
	stageAuth     = "auth"
	stageMail     = "mail"
	stageRcpt     = "rcpt"
	stageData     = "data"
	stageDataEnd  = "dataEnd"
)

// The reasons of ErrTLS and ErrProtocol that this file gives.
const (
	reasonSTARTTLSNotOffered  = "STARTTLS not offered"
	reasonNoAuthMechanism     = "no supported AUTH mechanism"
	reasonUnexpectedChallenge = "unexpected AUTH challenge"
	reasonReplyTooLong        = "reply too long"
)

// maxReadPerSend caps what a send reads from the server: replies are a few lines, and the
// certificate chain of a handshake a few KiB, so a MiB leaves room for any real server and stops a
// hostile one that never ends a line from making the driver allocate without bound.
const maxReadPerSend = 1 << 20

// errReplyTooLong is what a capped connection's Read returns. It is the driver's own error, with no
// text from the server.
var errReplyTooLong = errors.New("email: server reply too long")

// cappedConn fails its reads after maxReadPerSend bytes. It wraps the TCP connection and sits under
// the TLS layer, which wraps it in turn: wrapping the *tls.Conn instead would hide it from net/smtp,
// which checks for one to know the connection is TLS. A send reads from one goroutine at a time.
//
// It remembers that it refused a read, because the refusal alone is not enough: a reader that has a
// partial line when its next read fails (bufio, under net/textproto) returns the line and drops the
// error, so a reply cut off at the cap would be taken for a complete one. Every reply read of a send
// is checked against tripped before the reply is trusted, see Sender.deliver.
type cappedConn struct {
	net.Conn
	read    int
	tripped bool
}

func (c *cappedConn) Read(p []byte) (int, error) {
	if c.read >= maxReadPerSend {
		c.tripped = true
		return 0, errReplyTooLong
	}
	if room := maxReadPerSend - c.read; len(p) > room {
		p = p[:room]
	}
	n, err := c.Conn.Read(p)
	c.read += n
	return n, err
}

// cleanupTime bounds the RSET and QUIT sent after a refused recipient: a courtesy that must not
// hold a failed send for long.
const cleanupTime = time.Second

type options struct {
	roots *x509.CertPool
}

// Option changes how a Sender is built.
type Option func(*options)

// WithRootCAs trusts pool instead of the system's roots: the test seam for a fake server's
// certificate, never a setting. There is no way to skip verification.
func WithRootCAs(pool *x509.CertPool) Option {
	return func(o *options) { o.roots = pool }
}

// settings is what a Sender keeps of its Config in plain fields: everything but the credentials.
type settings struct {
	Host     string
	Port     int
	Security string
	From     string
	FromName string
	HeloName string
	Timeout  time.Duration
}

// Sender sends email over SMTP submission. It is safe for concurrent use: it holds only settings,
// and each send opens its own connection.
type Sender struct {
	cfg   settings // after the defaults
	roots *x509.CertPool

	// credentials returns the username and the password. They live in a closure, not in string
	// fields, as the WhatsApp Sender's token does: fmt walks an unexported field, and %p and a Sender
	// held in one never reach Format, so a string would print. A func prints as an address. It is
	// never nil, so a Sender with no credentials prints the same as one with them.
	credentials func() (username, password string)
}

// A Sender is the port notify declares for email.
var _ notify.EmailSender = (*Sender)(nil)

// New fills the zero fields of cfg with the defaults, validates it and dials nothing.
func New(cfg Config, opts ...Option) (*Sender, error) {
	cfg = cfg.withDefaults()
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	username, password := cfg.Username, cfg.Password
	return &Sender{
		cfg: settings{
			Host: cfg.Host, Port: cfg.Port, Security: cfg.Security, From: cfg.From, FromName: cfg.FromName,
			HeloName: cfg.HeloName, Timeout: cfg.Timeout,
		},
		roots:       o.roots,
		credentials: func() (string, string) { return username, password },
	}, nil
}

// Format prints the settings after the defaults as keyed fields, the shape of the WhatsApp Sender's,
// for every verb of a Sender printed directly or held in an exported field. The username and the
// password are always shown as [redacted], set or not, so a log line does not tell whether the
// program has credentials. It has a value receiver, so the value and the pointer are both covered.
// Where fmt never calls it (%p, a Sender in an unexported field) nothing is printed that is secret:
// the credentials are in a closure, see Sender.credentials.
func (s Sender) Format(f fmt.State, _ rune) {
	fmt.Fprintf(f, "email.Sender{host: %s, port: %d, security: %s, username: %s, password: %s, from: %s, heloName: %s, timeout: %s}",
		s.cfg.Host, s.cfg.Port, s.cfg.Security, redacted, redacted, s.cfg.From, s.cfg.HeloName, s.cfg.Timeout)
}

// SendEmail sends msg and returns its Message-ID as the receipt. The order is the same as the
// Recorder's: a context that has ended, then validation, and only then any I/O.
func (s *Sender) SendEmail(ctx context.Context, msg notify.Email) (notify.Receipt, error) {
	if err := ctx.Err(); err != nil {
		return notify.Receipt{}, contextFault(err, "")
	}
	if err := msg.Validate(); err != nil {
		return notify.Receipt{}, err
	}
	from := msg.From
	if from == (notify.Address{}) {
		from = notify.Address{Name: s.cfg.FromName, Email: s.cfg.From}
	}
	built, err := buildMessage(from, msg, time.Now())
	if err != nil {
		return notify.Receipt{}, err
	}

	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	if err := s.deliver(ctx, from.Email, recipients(msg), built.data); err != nil {
		return notify.Receipt{}, err
	}
	return notify.Receipt{ID: built.id}, nil
}

// recipients lists the addresses of To then Cc, the order of the RCPT commands and of the "index"
// pair of a refusal.
func recipients(msg notify.Email) []string {
	list := make([]string, 0, len(msg.To)+len(msg.Cc))
	for _, a := range msg.To {
		list = append(list, a.Email)
	}
	for _, a := range msg.Cc {
		list = append(list, a.Email)
	}
	return list
}

// progress is where a send is, for the fault of a failure.
type progress struct {
	stage     string
	index     int  // of the recipient, at stageRcpt
	handshake bool // a TLS handshake is under way, so a failure that has no type is the handshake's
}

// deliver runs one SMTP transaction on a connection of its own. net/smtp has no context, so the
// connection's deadline is the send's deadline, and a canceled context sets a deadline in the past,
// which wakes any read or write in progress.
func (s *Sender) deliver(ctx context.Context, from string, to []string, data []byte) error {
	p := progress{stage: stageDial}
	dialed, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port)))
	if err != nil {
		return fail(ctx, p, err)
	}
	capped := &cappedConn{Conn: dialed}
	raw := net.Conn(capped)
	// The raw connection is the one closed, under a TLS layer too: tls.Conn.Close first writes a
	// close_notify with a deadline of its own (5 s), which would hold a send whose peer stopped
	// reading past the context.
	defer raw.Close()
	conn := raw

	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	// The stop function is always called, so no goroutine outlives the send.
	stop := context.AfterFunc(ctx, func() { raw.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	if s.cfg.Security == securityTLS {
		// The handshake is a step of its own, apart from the dial, so a failure is told by what it
		// was: a refused connection is "unavailable" and a failed handshake is "TLS".
		p.stage, p.handshake = stageTLS, true
		secured := tls.Client(raw, s.tlsConfig())
		if err := secured.HandshakeContext(ctx); err != nil {
			return fail(ctx, p, err)
		}
		conn, p.handshake = secured, false
	}

	// seen is every reply read's last word: a reply that hit the cap is no reply, whatever the reader
	// made of the bytes it had, and it is told at the stage it happened (after the final dot, the
	// outcome stays unknown). It replaces any error, since the cap is what stopped the exchange.
	seen := func(err error) error {
		if capped.tripped {
			return errReplyTooLong
		}
		return err
	}

	p.stage = stageGreeting
	c, err := smtp.NewClient(conn, s.cfg.Host)
	if err = seen(err); err != nil {
		return fail(ctx, p, err)
	}

	p.stage = stageEHLO
	if err := seen(hello(c, conn, s.cfg.HeloName)); err != nil {
		return fail(ctx, p, err)
	}

	if s.cfg.Security == securityStartTLS {
		// Never opportunistic: without the extension nothing else is sent, not even QUIT.
		if offered, _ := c.Extension("STARTTLS"); !offered {
			return fault.New(notify.ErrTLS, "stage", stageStartTLS, "reason", reasonSTARTTLSNotOffered)
		}
		p.stage = stageStartTLS
		if err := seen(c.StartTLS(s.tlsConfig())); err != nil {
			return fail(ctx, startTLSProgress(c, p), err)
		}
	}

	if username, _ := s.credentials(); username != "" {
		p.stage = stageAuth
		mech, err := s.mechanism(c)
		if err != nil {
			return err
		}
		usable, err := s.authenticate(c, mech)
		if err = seen(err); err != nil {
			// As after a refused recipient: the fault first, then a QUIT that is only a courtesy.
			refusal := fail(ctx, p, err)
			if usable && !capped.tripped {
				s.quit(ctx, c, raw, deadline)
			}
			return refusal
		}
	}

	p.stage = stageMail
	if err := seen(mailFrom(c, from)); err != nil {
		return fail(ctx, p, err)
	}
	p.stage = stageRcpt
	for i, addr := range to {
		p.index = i
		if err := seen(c.Rcpt(addr)); err != nil {
			// The fault is built from the refusal and the context as they are now, before the
			// cleanup spends any time: a courtesy must not change what the send reports.
			refusal := fail(ctx, p, err)
			if isReply(err) {
				s.abandon(ctx, c, raw, deadline)
			}
			return refusal
		}
	}

	p.stage = stageData
	w, err := c.Data()
	if err = seen(err); err != nil {
		return fail(ctx, p, err)
	}
	if _, err := w.Write(data); err != nil {
		return fail(ctx, p, err)
	}
	// The body is flushed before the terminator, so a write that stalls on a server that stopped
	// reading is still stage "data" (a timeout, nothing handed over). Only the terminator's stall is
	// "dataEnd", the one outcome that is unknown.
	if err := c.Text.W.Flush(); err != nil {
		return fail(ctx, p, err)
	}
	// From the final dot on, the outcome is unknown until the server answers.
	p.stage = stageDataEnd
	if err := seen(w.Close()); err != nil {
		return fail(ctx, p, err)
	}
	// The message was accepted: a failure of QUIT changes nothing, and a server that is slow to
	// answer it must not hold the success either.
	s.quit(ctx, c, raw, deadline)
	return nil
}

// hello sends EHLO and stops on any answer but 250: net/smtp would send HELO, see heloGuard. The
// guard is on the client's textproto connection for this exchange only.
func hello(c *smtp.Client, conn net.Conn, name string) error {
	text := c.Text
	c.Text = textproto.NewConn(&heloGuard{Conn: conn})
	err := c.Hello(name)
	c.Text = text
	return err
}

// startTLSProgress says where a failed STARTTLS stopped. net/smtp upgrades the connection once the
// server has answered 220 and handshakes on the EHLO that follows, so the connection's type tells:
// before the upgrade the server never answered the command (a hang-up is "unavailable"); after it
// the handshake is under way; and a completed handshake means the EHLO over TLS is what failed.
func startTLSProgress(c *smtp.Client, p progress) progress {
	state, upgraded := c.TLSConnectionState()
	switch {
	case !upgraded:
	case state.HandshakeComplete:
		p.stage = stageEHLO
	default:
		p.handshake = true
	}
	return p
}

// mechanism picks PLAIN when the server offers it and LOGIN otherwise; CRAM-MD5 is never used.
func (s *Sender) mechanism(c *smtp.Client) (string, error) {
	_, offered := c.Extension("AUTH")
	var plain, login bool
	for _, mech := range strings.Fields(offered) {
		plain = plain || strings.EqualFold(mech, mechPlain)
		login = login || strings.EqualFold(mech, mechLogin)
	}
	switch {
	case plain:
		return mechPlain, nil
	case login:
		return mechLogin, nil
	}
	return "", fault.New(notify.ErrProtocol, "stage", stageAuth, "reason", reasonNoAuthMechanism)
}

// isReply is true for a server's refusal, which leaves the connection usable: any other error
// (a closed connection, a deadline) means there is nobody to say RSET to.
func isReply(err error) bool {
	var reply *textproto.Error
	return errors.As(err, &reply)
}

// shorten gives what is left of the send a courtesy's time: the cleanupTime, or the send's own
// deadline when that comes first. It reports false when the context has ended, in which case the
// courtesy is skipped. The check is after SetDeadline: the AfterFunc of a canceled context sets a
// deadline in the past, and a SetDeadline that ran after it would undo the cancellation, so a
// context that ended before this call is seen here and one that ends after it sets its deadline last.
func (s *Sender) shorten(ctx context.Context, raw net.Conn, deadline time.Time) bool {
	limit := time.Now().Add(cleanupTime)
	if limit.After(deadline) {
		limit = deadline
	}
	raw.SetDeadline(limit)
	return ctx.Err() == nil
}

// quit sends QUIT, best effort and briefly: after a success, a failure of QUIT changes nothing.
func (s *Sender) quit(ctx context.Context, c *smtp.Client, raw net.Conn, deadline time.Time) {
	if s.shorten(ctx, raw, deadline) {
		c.Quit()
	}
}

// abandon sends RSET and QUIT after a refused recipient, best effort and briefly.
func (s *Sender) abandon(ctx context.Context, c *smtp.Client, raw net.Conn, deadline time.Time) {
	if !s.shorten(ctx, raw, deadline) {
		return
	}
	if c.Reset() == nil {
		c.Quit()
	}
}

func (s *Sender) tlsConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, ServerName: s.cfg.Host, RootCAs: s.roots}
}
