package email

import (
	"net/smtp"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// Through the public API a connection is already TLS by the time AUTH can run: starttls stops
// without STARTTLS, and New refuses none with credentials. The checks below are defence in depth,
// so a future mode cannot leak a password, and they do not trust the host: net/smtp's PlainAuth
// lets credentials through in clear to "localhost", which is where the tests' fake lives.
//
// No test reaches the guards on purpose: the tests are outside this module and see only the public
// API, where the outer layers (New's refusals and the STARTTLS requirement) stop a cleartext AUTH
// first, and those layers are what the tests check. The guards stay for the day one of them changes.

// plainAuth is RFC 4616 PLAIN with an empty authorization identity.
type plainAuth struct {
	username, password string
}

func (a plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, authNeedsTLS()
	}
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

// Next is only called when the server sends a challenge, which PLAIN with an initial response never
// gets.
func (a plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, unexpectedChallenge()
	}
	return nil, nil
}

// loginAuth is the LOGIN mechanism, which some providers offer without PLAIN. It answers the first
// challenge with the username and the second with the password, whatever their text says: servers
// differ in how they spell the prompts.
type loginAuth struct {
	username, password string
	step               int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, authNeedsTLS()
	}
	a.step = 0
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.username), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, unexpectedChallenge()
}

func authNeedsTLS() error {
	return fault.New(notify.ErrTLS, "stage", stageAuth, "reason", reasonAuthNeedsTLS)
}

func unexpectedChallenge() error {
	return fault.New(notify.ErrProtocol, "stage", stageAuth, "reason", "unexpected AUTH challenge")
}
