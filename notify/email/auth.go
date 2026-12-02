package email

import (
	"encoding/base64"
	"net/smtp"
	"net/textproto"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// The driver runs AUTH itself, on the client's textproto connection, instead of through net/smtp's
// Auth for two reasons. net/smtp's PlainAuth lets credentials through in clear to "localhost", which
// is where the tests' fake lives, so the TLS check is the driver's own. And after a refusal net/smtp
// sends "*" to cancel, which RFC 4954 allows only in answer to a 334: after a final reply it is a
// stray command whose answer a server may never give, and the send would wait for it until the
// deadline.
//
// Through the public API a connection is already TLS by the time AUTH can run: starttls stops
// without STARTTLS, and New refuses none with credentials. The check below is defence in depth, so a
// future mode cannot leak a password.
//
// No test reaches the guard on purpose: the tests are outside this module and see only the public
// API, where the outer layers (New's refusals and the STARTTLS requirement) stop a cleartext AUTH
// first, and those layers are what the tests check. The guard stays for the day one of them changes.

// The mechanisms, and the reply codes the driver tells apart by number.
const (
	mechPlain = "PLAIN"
	mechLogin = "LOGIN"

	codeAuthenticated = 235
	codeChallenge     = 334
	codeMailOK        = 250
)

// authenticate runs one AUTH exchange. usable is true when the server answered and the connection can
// still take a QUIT: a refusal, or a challenge the driver has no answer for. It is false for a
// transport failure and for a refusal to start (cleartext), where nothing was written.
//
// PLAIN (RFC 4616) goes with its initial response and an empty authorization identity, so the server
// has no challenge to send. LOGIN answers the first challenge with the username and the second with
// the password, whatever their text says: servers differ in how they spell the prompts. No "*" is
// ever sent: an exchange ends at the server's final reply, or with the QUIT the caller sends.
func (s *Sender) authenticate(c *smtp.Client, mech string) (usable bool, err error) {
	if _, ok := c.TLSConnectionState(); !ok {
		return false, fault.New(notify.ErrTLS, "stage", stageAuth, "reason", reasonAuthNeedsTLS)
	}
	username, password := s.credentials()
	var (
		code int
		text string
	)
	switch mech {
	case mechPlain:
		initial := base64.StdEncoding.EncodeToString([]byte("\x00" + username + "\x00" + password))
		code, text, err = command(c, "AUTH PLAIN %s", initial)
	case mechLogin:
		code, text, err = command(c, "AUTH LOGIN")
		for _, answer := range []string{username, password} {
			if err != nil || code != codeChallenge {
				break
			}
			code, text, err = command(c, "%s", base64.StdEncoding.EncodeToString([]byte(answer)))
		}
	}
	switch {
	case err != nil:
		return false, err
	case code == codeAuthenticated:
		return true, nil
	case code == codeChallenge:
		return true, fault.New(notify.ErrProtocol, "stage", stageAuth, "reason", reasonUnexpectedChallenge)
	}
	return true, &textproto.Error{Code: code, Msg: text}
}

// command sends one line and reads the whole reply, whatever its code: the caller reads the code.
// An error is the transport's, or a reply that does not parse.
func command(c *smtp.Client, format string, args ...any) (int, string, error) {
	id, err := c.Text.Cmd(format, args...)
	if err != nil {
		return 0, "", err
	}
	c.Text.StartResponse(id)
	defer c.Text.EndResponse(id)
	return c.Text.ReadResponse(0)
}

// mailFrom sends "MAIL FROM:<from>" with no parameter. net/smtp's Client.Mail adds BODY=8BITMIME and
// SMTPUTF8 whenever the server offers them, but the message is 7-bit ASCII (see mime.go), so neither
// is wanted, and SMTPUTF8 in particular asks the server to accept non-ASCII addresses the driver
// never sends. A reply that is not 250 comes back as the *textproto.Error that net/smtp's own
// commands return, so errors.go reads it the same way. from has passed notify.Address.Validate (a
// dot-atom local part and a host name), which holds no CR, LF or angle bracket, so the line is one
// command; net/smtp's own check of its commands is not repeated.
func mailFrom(c *smtp.Client, from string) error {
	code, text, err := command(c, "MAIL FROM:<%s>", from)
	switch {
	case err != nil:
		return err
	case code != codeMailOK:
		return &textproto.Error{Code: code, Msg: text}
	}
	return nil
}
