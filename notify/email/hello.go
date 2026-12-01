package email

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net"
	"net/textproto"
)

// errUnexpectedHelo is what a heloGuard returns when it stops a HELO that follows no failed EHLO
// reply: it should not happen, and fail names it as an unexpected failure.
var errUnexpectedHelo = errors.New("email: unexpected HELO")

// heloGuard keeps net/smtp from falling back to HELO. Client.Hello sends EHLO and, when the server
// answers anything but 250, sends HELO on the same connection, so a server that said 421 and left the
// connection open was asked again and the mail went through. A submission server speaks ESMTP (STARTTLS
// and AUTH need EHLO), so a refused EHLO is the end of the send. The guard sits under the client's
// textproto connection for the hello alone: it records the reply to the last command, and a write of
// HELO fails with what that reply was, as net/smtp would have returned it, so the fault names the
// status and the stage "ehlo". The EHLO after STARTTLS never falls back, so it needs no guard.
type heloGuard struct {
	net.Conn
	reply    []byte // what the server sent since the last command
	readErr  error
	writeErr error
}

func (g *heloGuard) Read(p []byte) (int, error) {
	n, err := g.Conn.Read(p)
	g.reply = append(g.reply, p[:n]...)
	if err != nil {
		g.readErr = err
	}
	return n, err
}

func (g *heloGuard) Write(p []byte) (int, error) {
	if bytes.HasPrefix(p, []byte("HELO ")) {
		return 0, g.ehloFailure()
	}
	g.reply = g.reply[:0]
	n, err := g.Conn.Write(p)
	if err != nil {
		g.writeErr = err
	}
	return n, err
}

// ehloFailure is the error Client.Hello would have reported for the EHLO: the reply's own error, or
// the transport's when there was no whole reply.
func (g *heloGuard) ehloFailure() error {
	_, _, err := textproto.NewReader(bufio.NewReader(bytes.NewReader(g.reply))).ReadResponse(250)
	switch {
	case err == nil:
		return errUnexpectedHelo
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		if g.readErr != nil {
			return g.readErr
		}
		if g.writeErr != nil {
			return g.writeErr
		}
	}
	return err
}
