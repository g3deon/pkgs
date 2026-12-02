package email_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// logged is the fault as a JSON slog line holds it: the group of its number, message and pairs.
func logged(t *testing.T, err error) (line string, group map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("send failed", "err", err)
	var out struct {
		Err map[string]any `json:"err"`
	}
	if jsonErr := json.Unmarshal(buf.Bytes(), &out); jsonErr != nil || out.Err == nil {
		t.Fatalf("the log line is not a group: %v\n%s", jsonErr, buf.String())
	}
	return buf.String(), out.Err
}

// assertNoEcho fails when the fault's text or its log line holds what a server's reply echoed, or
// the message's own content: a fault carries numbers and closed words, never a reply.
func assertNoEcho(t *testing.T, err error, line string) {
	t.Helper()
	for _, secret := range []string{
		leakRcpt, leakUser, leakPass, "from@example.com", "ana@example.com", "luis@example.com",
		"Your code", "482913", "refused by the fake", "hello",
	} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the fault's text holds %q: %v", secret, err)
		}
		if strings.Contains(line, secret) {
			t.Errorf("the log line holds %q: %s", secret, line)
		}
	}
}

func TestSendEmail_RefusedEHLO_NoHELO(t *testing.T) {
	t.Parallel()

	// net/smtp answers a refused EHLO with HELO on the same connection; a submission server speaks
	// ESMTP, so the send stops at the refusal and says what it was.
	f := newFakeSMTP(t, fakeOptions{reply: map[string]int{stageEHLO: 421}})
	sender := newTestSender(t, testConfig(f), trusting())

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	_, group := logged(t, err)
	if group["stage"] != "ehlo" || group["status"] != float64(421) || group["enhanced"] != "4.1.1" {
		t.Errorf("pairs = %v, want stage ehlo, status 421, enhanced 4.1.1", group)
	}
	f.waitIdle(t)
	for _, c := range f.commandsSeen() {
		if strings.HasPrefix(c, "HELO") {
			t.Errorf("command %q after a refused EHLO", c)
		}
	}
}

func TestSendEmail_RefusedEHLOOverTLS(t *testing.T) {
	t.Parallel()

	// The EHLO after STARTTLS goes another way through net/smtp than the first one, and the EHLO of
	// implicit TLS is the first one on a *tls.Conn: each refusal still stops the send at stage ehlo.
	tests := []struct {
		name       string
		giveMode   string
		giveOpts   fakeOptions
		want       fault.Code
		wantStatus int
	}{
		{name: "421 after STARTTLS", giveMode: "starttls",
			giveOpts: fakeOptions{startTLS: true, reply: map[string]int{stageEHLOTLS: 421}}, want: notify.ErrUnavailable, wantStatus: 421},
		{name: "550 after STARTTLS", giveMode: "starttls",
			giveOpts: fakeOptions{startTLS: true, reply: map[string]int{stageEHLOTLS: 550}}, want: notify.ErrRejected, wantStatus: 550},
		{name: "421 on implicit TLS", giveMode: "tls",
			giveOpts: fakeOptions{implicitTLS: true, reply: map[string]int{stageEHLO: 421}}, want: notify.ErrUnavailable, wantStatus: 421},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFakeSMTP(t, tt.giveOpts)
			cfg := testConfig(f)
			cfg.Security = tt.giveMode
			sender := newTestSender(t, cfg, trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			_, group := logged(t, err)
			if group["stage"] != "ehlo" || group["status"] != float64(tt.wantStatus) {
				t.Errorf("pairs = %v, want stage ehlo, status %d", group, tt.wantStatus)
			}
			f.waitIdle(t)
			for _, c := range f.commandsSeen() {
				if strings.HasPrefix(c, "HELO") || strings.HasPrefix(c, "MAIL") {
					t.Errorf("command %q after a refused EHLO", c)
				}
			}
		})
	}
}

func TestSendEmail_NoStartTLS_NothingAfterEHLO(t *testing.T) {
	t.Parallel()

	// The fake offers AUTH in clear and no STARTTLS: the password must never be written.
	f := newFakeSMTP(t, fakeOptions{authMechs: []string{"PLAIN", "LOGIN"}})
	sender := newTestSender(t, testConfig(f), trusting())

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrTLS) {
		t.Fatalf("err = %v, want ErrTLS", err)
	}
	if !strings.Contains(err.Error(), "reason=STARTTLS not offered") {
		t.Errorf("err = %v, want the reason STARTTLS not offered", err)
	}
	f.waitIdle(t)
	for _, c := range f.commandsSeen() {
		if strings.HasPrefix(c, "AUTH") || strings.HasPrefix(c, "MAIL") || strings.HasPrefix(c, "RCPT") {
			t.Errorf("command %q after EHLO without STARTTLS", c)
		}
	}
	if lines := f.authLinesSeen(); len(lines) != 0 {
		t.Errorf("AUTH lines = %q, want none", lines)
	}
	raw := f.rawBytes()
	if bytes.Contains(raw, []byte(leakPass)) || bytes.Contains(raw, []byte(b64("\x00"+leakUser+"\x00"+leakPass))) {
		t.Error("the password reached the wire")
	}
}

// handshakeStage is the stage of a failed handshake: starttls after the server's 220 to STARTTLS, and
// tls for the one that opens an implicit-TLS connection.
func handshakeStage(mode string) string {
	if mode == "tls" {
		return "tls"
	}
	return "starttls"
}

// certificateFailure runs a send against a fake whose certificate fails verification and checks what
// the fault says: ErrTLS with a closed reason and the stage starttls, no cause (a certificate error
// quotes the names inside the certificate, which the server chose) and no echo of them.
func certificateFailure(t *testing.T, mode, host string, cert certificate, trust bool, wantReason string) {
	t.Helper()
	f := newFakeSMTP(t, fakeOptions{startTLS: mode == "starttls", implicitTLS: mode == "tls", cert: cert, authMechs: []string{"PLAIN"}})
	cfg := testConfig(f)
	cfg.Security = mode
	if host != "" {
		cfg.Host = host
	}
	var opts []email.Option
	if trust {
		_, pool := cert()
		opts = append(opts, email.WithRootCAs(pool))
	}
	sender := newTestSender(t, cfg, opts...)

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrTLS) {
		t.Fatalf("err = %v, want ErrTLS", err)
	}
	line, group := logged(t, err)
	if wantStage := handshakeStage(mode); group["stage"] != wantStage || group["reason"] != wantReason {
		t.Errorf("stage, reason = %v, %v; want %s, %s", group["stage"], group["reason"], wantStage, wantReason)
	}
	if group["cause"] != nil {
		t.Errorf("a certificate error was wrapped: %v", group["cause"])
	}
	var verify *tls.CertificateVerificationError
	if errors.As(err, &verify) {
		t.Errorf("err wraps the certificate verification error: %v", err)
	}
	assertNoEcho(t, err, line)
	for _, marker := range []string{"leak", "refused"} {
		if strings.Contains(err.Error(), marker) || strings.Contains(line, marker) {
			t.Errorf("the certificate's text reached the fault (%q): %v", marker, err)
		}
	}
	if strings.Contains(err.Error(), "\n") {
		t.Errorf("a line end reached the fault's text: %q", err.Error())
	}
	f.waitIdle(t)
	if lines := f.authLinesSeen(); len(lines) != 0 {
		t.Errorf("the credentials were sent to a server that did not verify: %q", lines)
	}
}

func TestSendEmail_CertificateFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		host       string // "" for the fake's address; a name makes x509 quote the certificate's names
		cert       certificate
		trust      bool // the sender trusts the certificate's own pool, so only the host or the dates fail
		wantReason string
	}{
		{name: "unknown authority", cert: testCert, wantReason: "unknown authority"},
		{name: "unknown authority with names in the certificate", host: "localhost", cert: leakyLocalCert, wantReason: "unknown authority"},
		{name: "name mismatch with an address", cert: leakyCert, trust: true, wantReason: "certificate name mismatch"},
		{name: "name mismatch with leaking names", host: "localhost", cert: leakyCert, trust: true, wantReason: "certificate name mismatch"},
		{name: "expired", cert: expiredCert, trust: true, wantReason: "certificate invalid"},
	}
	for _, tt := range tests {
		for _, mode := range []string{"starttls", "tls"} {
			t.Run(tt.name+"/"+mode, func(t *testing.T) {
				t.Parallel()
				certificateFailure(t, mode, tt.host, tt.cert, tt.trust, tt.wantReason)
			})
		}
	}
}

func TestSendEmail_HandshakeRefusedByTheServer(t *testing.T) {
	t.Parallel()

	// A server that only speaks TLS 1.0 refuses the handshake with an alert, which comes back as a
	// network error: it is still a failed handshake, and not "unavailable" (which a caller retries).
	for _, mode := range []string{"starttls", "tls"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{startTLS: mode == "starttls", implicitTLS: mode == "tls", oldTLSOnly: true})
			cfg := testConfig(f)
			cfg.Security = mode
			sender := newTestSender(t, cfg, trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, notify.ErrTLS) {
				t.Fatalf("err = %v, want ErrTLS", err)
			}
			if _, group := logged(t, err); group["stage"] != handshakeStage(mode) {
				t.Errorf("stage = %v, want %s", group["stage"], handshakeStage(mode))
			}
		})
	}
}

func TestSendEmail_DropAroundTheHandshake(t *testing.T) {
	t.Parallel()

	// What a hang-up is depends on where it falls: before the handshake or after it, the server is
	// unavailable (a caller may retry); during it, the handshake failed.
	tests := []struct {
		name       string
		mode       string
		dropAt     string
		want       fault.Code
		wantStage  string
		wantReason any
	}{
		{name: "instead of answering STARTTLS", mode: "starttls", dropAt: stageStartTLS, want: notify.ErrUnavailable, wantStage: "starttls"},
		{name: "after the 220, before the handshake", mode: "starttls", dropAt: stageHandshake, want: notify.ErrTLS, wantStage: "starttls", wantReason: "handshake failed"},
		{name: "on connecting in tls mode", mode: "tls", dropAt: stageHandshake, want: notify.ErrTLS, wantStage: "tls", wantReason: "handshake failed"},
		{name: "after the handshake, at the EHLO", mode: "starttls", dropAt: stageEHLOTLS, want: notify.ErrUnavailable, wantStage: "ehlo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{
				startTLS: tt.mode == "starttls", implicitTLS: tt.mode == "tls", authMechs: []string{"PLAIN"}, dropAt: tt.dropAt,
			})
			cfg := testConfig(f)
			cfg.Security = tt.mode
			sender := newTestSender(t, cfg, trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			line, group := logged(t, err)
			if group["stage"] != tt.wantStage || group["reason"] != tt.wantReason {
				t.Errorf("stage, reason = %v, %v; want %s, %v", group["stage"], group["reason"], tt.wantStage, tt.wantReason)
			}
			assertNoEcho(t, err, line)
		})
	}
}

// TestSendEmail_TLSErrorAfterTheHandshake pins that "handshake failed" is only for a handshake that
// is under way: once it has completed, a server that writes plain text where a TLS record is due
// (crypto/tls says so with a record-header error) is unavailable, at the stage it happened, and
// after the final dot the outcome is unknown.
func TestSendEmail_TLSErrorAfterTheHandshake(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mode      string
		plainAt   string
		want      fault.Code
		wantStage string
	}{
		{name: "at the greeting in tls mode", mode: "tls", plainAt: stageGreeting, want: notify.ErrUnavailable, wantStage: "greeting"},
		{name: "at the EHLO after STARTTLS", mode: "starttls", plainAt: stageEHLOTLS, want: notify.ErrUnavailable, wantStage: "ehlo"},
		{name: "at AUTH", mode: "starttls", plainAt: stageAuth, want: notify.ErrUnavailable, wantStage: "auth"},
		{name: "at MAIL", mode: "starttls", plainAt: stageMail, want: notify.ErrUnavailable, wantStage: "mail"},
		{name: "at RCPT", mode: "starttls", plainAt: stageRcpt, want: notify.ErrUnavailable, wantStage: "rcpt"},
		{name: "at DATA", mode: "starttls", plainAt: stageData, want: notify.ErrUnavailable, wantStage: "data"},
		{name: "at MAIL in tls mode", mode: "tls", plainAt: stageMail, want: notify.ErrUnavailable, wantStage: "mail"},
		{name: "after the final dot", mode: "starttls", plainAt: stageDataEnd, want: notify.ErrMaybeSent, wantStage: "dataEnd"},
		{name: "after the final dot in tls mode", mode: "tls", plainAt: stageDataEnd, want: notify.ErrMaybeSent, wantStage: "dataEnd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{
				startTLS: tt.mode == "starttls", implicitTLS: tt.mode == "tls", authMechs: []string{"PLAIN"}, plainAt: tt.plainAt,
			})
			cfg := testConfig(f)
			cfg.Security = tt.mode
			sender := newTestSender(t, cfg, trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			for _, not := range []fault.Code{notify.ErrTLS, notify.ErrProtocol} {
				if fault.Is(err, not) {
					t.Errorf("err = %v is also %v: the handshake had completed", err, not)
				}
			}
			line, group := logged(t, err)
			if group["stage"] != tt.wantStage {
				t.Errorf("stage = %v, want %s", group["stage"], tt.wantStage)
			}
			if reason, ok := group["reason"]; ok {
				t.Errorf("reason = %v, want none: no reason word describes this", reason)
			}
			var header tls.RecordHeaderError
			if !errors.As(err, &header) {
				t.Errorf("err = %v does not wrap the record-header error, whose text is fixed", err)
			}
			assertNoEcho(t, err, line)
			if strings.Contains(err.Error(), "plain text") {
				t.Errorf("the server's bytes reached the fault: %v", err)
			}
		})
	}
}

func TestSendEmail_ReplyMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		givenStage   string
		givenCode    int
		want         fault.Code
		wantEnhanced string // "" when the pair must be absent
		wantIndex    any    // nil when the pair must be absent
	}{
		{name: "454 at starttls", givenStage: stageStartTLS, givenCode: 454, want: notify.ErrTLS, wantEnhanced: "4.1.1"},
		{name: "421 at greeting", givenStage: stageGreeting, givenCode: 421, want: notify.ErrUnavailable, wantEnhanced: "4.1.1"},
		{name: "421 at ehlo", givenStage: stageEHLO, givenCode: 421, want: notify.ErrUnavailable, wantEnhanced: "4.1.1"},
		{name: "451 at mail", givenStage: stageMail, givenCode: 451, want: notify.ErrUnavailable, wantEnhanced: "4.1.1"},
		{name: "452 at rcpt", givenStage: stageRcpt, givenCode: 452, want: notify.ErrUnavailable, wantEnhanced: "4.1.1"},
		{name: "451 at dataEnd", givenStage: stageDataEnd, givenCode: 451, want: notify.ErrUnavailable, wantEnhanced: "4.1.1"},
		{name: "535 at auth", givenStage: stageAuth, givenCode: 535, want: notify.ErrUnauthorized, wantEnhanced: "5.1.1"},
		{name: "534 at auth", givenStage: stageAuth, givenCode: 534, want: notify.ErrUnauthorized, wantEnhanced: "5.1.1"},
		{name: "530 at mail", givenStage: stageMail, givenCode: 530, want: notify.ErrUnauthorized, wantEnhanced: "5.1.1"},
		{name: "530 at rcpt", givenStage: stageRcpt, givenCode: 530, want: notify.ErrUnauthorized, wantEnhanced: "5.1.1"},
		{name: "550 at rcpt", givenStage: stageRcpt, givenCode: 550, want: notify.ErrRecipientRefused, wantEnhanced: "5.1.1", wantIndex: float64(0)},
		{name: "554 at mail", givenStage: stageMail, givenCode: 554, want: notify.ErrRejected, wantEnhanced: "5.1.1"},
		{name: "554 at data", givenStage: stageData, givenCode: 554, want: notify.ErrRejected, wantEnhanced: "5.1.1"},
		{name: "552 at dataEnd", givenStage: stageDataEnd, givenCode: 552, want: notify.ErrRejected, wantEnhanced: "5.1.1"},
		{name: "251 at dataEnd", givenStage: stageDataEnd, givenCode: 251, want: notify.ErrMaybeSent, wantEnhanced: "2.1.1"},
		{name: "354 at dataEnd", givenStage: stageDataEnd, givenCode: 354, want: notify.ErrMaybeSent},
		{name: "a success code that is not the expected one", givenStage: stageMail, givenCode: 251, want: notify.ErrProtocol, wantEnhanced: "2.1.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFakeSMTP(t, fakeOptions{
				startTLS: true, authMechs: []string{"PLAIN"}, reply: map[string]int{tt.givenStage: tt.givenCode},
			})
			sender := newTestSender(t, testConfig(f), trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			line, group := logged(t, err)
			if group["stage"] != tt.givenStage {
				t.Errorf("stage = %v, want %v", group["stage"], tt.givenStage)
			}
			if group["status"] != float64(tt.givenCode) {
				t.Errorf("status = %v, want %d", group["status"], tt.givenCode)
			}
			var wantEnhanced any
			if tt.wantEnhanced != "" {
				wantEnhanced = tt.wantEnhanced
			}
			if group["enhanced"] != wantEnhanced {
				t.Errorf("enhanced = %v, want %v", group["enhanced"], wantEnhanced)
			}
			if group["index"] != tt.wantIndex {
				t.Errorf("index = %v, want %v", group["index"], tt.wantIndex)
			}
			if group["cause"] != nil {
				t.Errorf("a reply was wrapped: %v", group["cause"])
			}
			assertNoEcho(t, err, line)
			f.waitIdle(t)
			if tt.givenStage != stageDataEnd && len(f.messagesSeen()) != 0 {
				t.Error("a message was delivered after a refusal")
			}
		})
	}
}

func TestSendEmail_ProtocolFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		give       fakeOptions
		wantStage  string
		wantReason string
	}{
		{
			name:       "a greeting that is not a reply",
			give:       fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, line: map[string]string{stageGreeting: "hello " + leakUser + " " + leakRcpt}},
			wantStage:  stageGreeting,
			wantReason: "unparsable reply",
		},
		{
			name:       "an EHLO answer that is not a reply",
			give:       fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, line: map[string]string{stageEHLO: "what " + leakPass}},
			wantStage:  stageEHLO,
			wantReason: "unparsable reply",
		},
		{
			name:       "AUTH offered with neither PLAIN nor LOGIN",
			give:       fakeOptions{startTLS: true, authMechs: []string{"CRAM-MD5", "XOAUTH2"}},
			wantStage:  stageAuth,
			wantReason: "no supported AUTH mechanism",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFakeSMTP(t, tt.give)
			sender := newTestSender(t, testConfig(f), trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, notify.ErrProtocol) {
				t.Fatalf("err = %v, want ErrProtocol", err)
			}
			line, group := logged(t, err)
			if group["stage"] != tt.wantStage || group["reason"] != tt.wantReason {
				t.Errorf("stage, reason = %v, %v; want %s, %s", group["stage"], group["reason"], tt.wantStage, tt.wantReason)
			}
			if group["cause"] != nil {
				t.Errorf("a server's line was wrapped: %v", group["cause"])
			}
			assertNoEcho(t, err, line)
			f.waitIdle(t)
			for _, c := range f.commandsSeen() {
				if strings.HasPrefix(c, "MAIL") || strings.HasPrefix(c, "DATA") {
					t.Errorf("command %q after a protocol failure", c)
				}
			}
		})
	}
}

func TestSendEmail_DroppedConnection(t *testing.T) {
	t.Parallel()

	// A server that hangs up before the final dot has not taken the message.
	for _, stage := range []string{stageGreeting, stageEHLO, stageMail, stageRcpt, stageData} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, dropAt: stage})
			sender := newTestSender(t, testConfig(f), trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, notify.ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
			if fault.Is(err, notify.ErrMaybeSent) {
				t.Error("a drop before the final dot is not an unknown outcome")
			}
			line, group := logged(t, err)
			if group["stage"] != stage {
				t.Errorf("stage = %v, want %s", group["stage"], stage)
			}
			assertNoEcho(t, err, line)
		})
	}
}

func TestSendEmail_SecondRecipientRefused(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{
		startTLS: true, authMechs: []string{"PLAIN"}, reply: map[string]int{stageRcpt: 550}, rcptRefuseIndex: 2,
	})
	sender := newTestSender(t, testConfig(f), trusting())

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrRecipientRefused) {
		t.Fatalf("err = %v, want ErrRecipientRefused", err)
	}
	line, group := logged(t, err)
	if group["index"] != float64(1) || group["status"] != float64(550) || group["enhanced"] != "5.1.1" {
		t.Errorf("index, status, enhanced = %v, %v, %v; want 1, 550, 5.1.1", group["index"], group["status"], group["enhanced"])
	}
	assertNoEcho(t, err, line)

	f.waitIdle(t)
	var sawCleanup bool
	for _, c := range f.commandsSeen() {
		sawCleanup = sawCleanup || c == "RSET" || c == "QUIT"
		if c == "DATA" {
			t.Error("DATA after a refused recipient")
		}
	}
	if !sawCleanup {
		t.Errorf("commands = %q, want RSET or QUIT after the refusal", f.commandsSeen())
	}
	if n := len(f.messagesSeen()); n != 0 {
		t.Errorf("messages = %d, want none", n)
	}
}

func TestSendEmail_DialRefused(t *testing.T) {
	t.Parallel()

	f, err := startFakeSMTP(fakeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	host, port := f.host(), f.port()
	f.close() // the port is closed now: nothing listens

	sender := newTestSender(t, email.Config{Host: host, Port: port, Security: "none", From: "from@example.com"})
	_, err = sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	line, group := logged(t, err)
	if group["stage"] != "dial" {
		t.Errorf("stage = %v, want dial", group["stage"])
	}
	// What a dial error names is the configured host and port, a setting; never the message.
	assertNoEcho(t, err, line)
}

func TestSendEmail_InjectionNeverDials(t *testing.T) {
	t.Parallel()

	injections := []string{
		"a@b.com>\r\nBcc: x@y.com", "Ana\r\nBcc: x@y.com", "a@b.com, c@d.com", "<a@b.com>",
		"a@[127.0.0.1]", "\"a b\"@c.com", "a@b.com\x00",
	}
	tests := []struct {
		field string
		put   func(msg *notify.Email, v string)
	}{
		{"To[0].Email", func(m *notify.Email, v string) { m.To[0].Email = v }},
		{"Cc[0].Name", func(m *notify.Email, v string) { m.Cc[0].Name = v }},
		{"From.Email", func(m *notify.Email, v string) { m.From = notify.Address{Email: v} }},
		{"ReplyTo.Name", func(m *notify.Email, v string) { m.ReplyTo = notify.Address{Name: v, Email: "r@example.com"} }},
		{"Subject", func(m *notify.Email, v string) { m.Subject = v }},
	}
	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com"})
	for _, tt := range tests {
		for _, bad := range injections {
			// Only the injections that put a line end, a NUL or a second address where the field is
			// text are wrong in a name or a subject; an address field refuses every one.
			isName := tt.field == "Cc[0].Name" || tt.field == "ReplyTo.Name" || tt.field == "Subject"
			if isName && !strings.ContainsAny(bad, "\r\n\x00") {
				continue
			}
			msg := textEmail()
			msg.Cc = []notify.Address{{Email: "copy@example.com"}}
			tt.put(&msg, bad)
			if _, err := sender.SendEmail(context.Background(), msg); !fault.Is(err, notify.ErrInvalidMessage) {
				t.Errorf("%s = %q: err = %v, want ErrInvalidMessage", tt.field, bad, err)
			}
		}
	}
	if n := f.connections(); n != 0 {
		t.Errorf("connections = %d, want none: a refused message is never dialed", n)
	}
}

func TestSendEmail_ReplyTooLong(t *testing.T) {
	t.Parallel()

	// A hostile server that never ends a line must not make the driver allocate without bound: the
	// reads of a send are capped, under the TLS layer too, and the cap is a protocol failure.
	tests := []struct {
		name      string
		mode      string
		flood     string
		want      fault.Code
		wantStage string
	}{
		{name: "greeting", mode: "starttls", flood: stageGreeting, want: notify.ErrProtocol, wantStage: "greeting"},
		{name: "ehlo", mode: "starttls", flood: stageEHLO, want: notify.ErrProtocol, wantStage: "ehlo"},
		{name: "greeting over TLS", mode: "tls", flood: stageGreeting, want: notify.ErrProtocol, wantStage: "greeting"},
		{name: "mail", mode: "starttls", flood: stageMail, want: notify.ErrProtocol, wantStage: "mail"},
		{name: "after the final dot", mode: "starttls", flood: stageDataEnd, want: notify.ErrMaybeSent, wantStage: "dataEnd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{
				startTLS: tt.mode == "starttls", implicitTLS: tt.mode == "tls", authMechs: []string{"PLAIN"}, flood: tt.flood,
			})
			cfg := testConfig(f)
			cfg.Security = tt.mode
			cfg.Timeout = 2 * time.Second
			sender := newTestSender(t, cfg, trusting())

			start := time.Now()
			_, err := sender.SendEmail(context.Background(), textEmail())
			if elapsed := time.Since(start); elapsed > time.Second {
				t.Errorf("the send took %v: the reads were not capped", elapsed)
			}
			if !fault.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			line, group := logged(t, err)
			if group["stage"] != tt.wantStage {
				t.Errorf("stage = %v, want %s", group["stage"], tt.wantStage)
			}
			if tt.want == notify.ErrProtocol && group["reason"] != "reply too long" {
				t.Errorf("reason = %v, want reply too long", group["reason"])
			}
			if group["cause"] != nil {
				t.Errorf("a cause was wrapped: %v", group["cause"])
			}
			assertNoEcho(t, err, line)
		})
	}
}

func TestSendEmail_RefusedCredentials(t *testing.T) {
	t.Parallel()

	// A final reply ends the AUTH exchange: RFC 4954 allows "*" only in answer to a 334, and a server
	// that leaves it unanswered must not hold the failure until the deadline.
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{
				startTLS: true, authMechs: []string{mech}, reply: map[string]int{stageAuth: 535}, starStalls: true,
			})
			cfg := testConfig(f)
			cfg.Timeout = 3 * time.Second
			sender := newTestSender(t, cfg, trusting())

			start := time.Now()
			_, err := sender.SendEmail(context.Background(), textEmail())
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("the send took %v: it waited on a reply that never comes", elapsed)
			}
			if !fault.Is(err, notify.ErrUnauthorized) {
				t.Fatalf("err = %v, want ErrUnauthorized", err)
			}
			line, group := logged(t, err)
			if group["stage"] != "auth" || group["status"] != float64(535) {
				t.Errorf("stage, status = %v, %v; want auth, 535", group["stage"], group["status"])
			}
			assertNoEcho(t, err, line)

			f.waitIdle(t)
			commands := f.commandsSeen()
			for _, c := range commands {
				if c == "*" {
					t.Errorf("commands = %q: a * after a final reply", commands)
				}
				if strings.HasPrefix(c, "MAIL") {
					t.Errorf("commands = %q: MAIL after a refused AUTH", commands)
				}
			}
			if last := commands[len(commands)-1]; last != "QUIT" {
				t.Errorf("commands = %q, want QUIT to end the session", commands)
			}
		})
	}
}

func TestSendEmail_UnansweredChallenge(t *testing.T) {
	t.Parallel()

	// A 334 where the final reply was due is a challenge the driver has no answer for.
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{mech}, reply: map[string]int{stageAuth: 334}})
			sender := newTestSender(t, testConfig(f), trusting())

			_, err := sender.SendEmail(context.Background(), textEmail())
			if !fault.Is(err, notify.ErrProtocol) {
				t.Fatalf("err = %v, want ErrProtocol", err)
			}
			line, group := logged(t, err)
			if group["stage"] != "auth" || group["reason"] != "unexpected AUTH challenge" {
				t.Errorf("stage, reason = %v, %v; want auth, unexpected AUTH challenge", group["stage"], group["reason"])
			}
			assertNoEcho(t, err, line)
			f.waitIdle(t)
			for _, c := range f.commandsSeen() {
				if strings.HasPrefix(c, "MAIL") {
					t.Errorf("command %q after a challenge the driver cannot answer", c)
				}
			}
		})
	}
}
