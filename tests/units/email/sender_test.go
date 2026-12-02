package email_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// testConfig points a sender at the fake, over STARTTLS with credentials, as a provider is used.
func testConfig(f *fakeSMTP) email.Config {
	return email.Config{
		Host:     f.host(),
		Port:     f.port(),
		Security: "starttls",
		Username: leakUser,
		Password: leakPass,
		From:     "from@example.com",
		FromName: "From Name",
	}
}

func newTestSender(t *testing.T, cfg email.Config, opts ...email.Option) *email.Sender {
	t.Helper()
	sender, err := email.New(cfg, opts...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return sender
}

// trusting makes the sender trust the fake's certificate, the only way TLS is relaxed.
func trusting() email.Option {
	_, pool := testCert()
	return email.WithRootCAs(pool)
}

func textEmail() notify.Email {
	return notify.Email{
		To:      []notify.Address{{Name: "Ana", Email: "ana@example.com"}, {Email: "luis@example.com"}},
		Cc:      []notify.Address{{Email: "copy@example.com"}},
		Subject: "Your code",
		Text:    "Your code is 482913.",
	}
}

func parse(t *testing.T, raw []byte) *mail.Message {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("the fake received a message that does not parse: %v\n%s", err, raw)
	}
	return msg
}

func bodyOf(t *testing.T, msg *mail.Message) string {
	t.Helper()
	b, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatalf("decode the body: %v", err)
	}
	// The transport ends the message with a CRLF before the final dot, so a body without a last line
	// end arrives with one.
	return strings.TrimSuffix(string(b), "\r\n")
}

func plainResponse(user, pass string) string {
	return "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00"+user+"\x00"+pass))
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestSendEmail_StartTLS_RoundTrip(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN", "LOGIN"}})
	sender := newTestSender(t, testConfig(f), trusting())

	receipt, err := sender.SendEmail(context.Background(), textEmail())
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}

	envs := f.envelopesSeen()
	if len(envs) != 1 {
		t.Fatalf("envelopes = %v, want one", envs)
	}
	if envs[0].from != "from@example.com" {
		t.Errorf("MAIL FROM = %q", envs[0].from)
	}
	wantTo := []string{"ana@example.com", "luis@example.com", "copy@example.com"}
	if !reflect.DeepEqual(envs[0].to, wantTo) {
		t.Errorf("RCPT TO = %v, want %v", envs[0].to, wantTo)
	}

	// TLS before AUTH: the second EHLO is the one after the upgrade.
	wantCommands := []string{
		"EHLO localhost", "STARTTLS", "EHLO localhost", "AUTH PLAIN",
		"MAIL FROM:<from@example.com>",
		"RCPT TO:<ana@example.com>", "RCPT TO:<luis@example.com>", "RCPT TO:<copy@example.com>",
		"DATA", "QUIT",
	}
	if got := f.commandsSeen(); !reflect.DeepEqual(got, wantCommands) {
		t.Errorf("commands = %q, want %q", got, wantCommands)
	}
	if got, want := f.authLinesSeen(), []string{plainResponse(leakUser, leakPass)}; !reflect.DeepEqual(got, want) {
		t.Errorf("AUTH lines = %q, want %q", got, want)
	}

	msgs := f.messagesSeen()
	if len(msgs) != 1 {
		t.Fatalf("messages = %d, want 1", len(msgs))
	}
	parsed := parse(t, msgs[0])
	id := parsed.Header.Get("Message-ID")
	if receipt.ID == "" || id != "<"+receipt.ID+">" {
		t.Errorf("Receipt.ID = %q, Message-ID = %q", receipt.ID, id)
	}
	if got := bodyOf(t, parsed); got != "Your code is 482913." {
		t.Errorf("body = %q", got)
	}
}

func TestSendEmail_ImplicitTLS_RoundTrip(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{implicitTLS: true, authMechs: []string{"PLAIN"}})
	cfg := testConfig(f)
	cfg.Security = "tls"
	sender := newTestSender(t, cfg, trusting())

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if got := f.commandsSeen(); got[0] != "EHLO localhost" || got[1] != "AUTH PLAIN" {
		t.Errorf("commands = %q, want EHLO then AUTH without STARTTLS", got)
	}
	if got := f.authLinesSeen(); len(got) != 1 {
		t.Errorf("AUTH lines = %q, want one", got)
	}
	if n := len(f.messagesSeen()); n != 1 {
		t.Errorf("messages = %d, want 1", n)
	}
}

func TestSendEmail_LoginWhenNoPlain(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"LOGIN"}})
	sender := newTestSender(t, testConfig(f), trusting())

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	want := []string{"AUTH LOGIN", b64(leakUser), b64(leakPass)}
	if got := f.authLinesSeen(); !reflect.DeepEqual(got, want) {
		t.Errorf("AUTH lines = %q, want %q", got, want)
	}
}

func TestSendEmail_PlainPreferredToLogin(t *testing.T) {
	t.Parallel()

	// The order the server lists them in does not matter.
	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"CRAM-MD5", "LOGIN", "PLAIN"}})
	sender := newTestSender(t, testConfig(f), trusting())

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if got, want := f.authLinesSeen(), []string{plainResponse(leakUser, leakPass)}; !reflect.DeepEqual(got, want) {
		t.Errorf("AUTH lines = %q, want %q", got, want)
	}
}

func TestSendEmail_NonePlainOnLoopback(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com",
	})

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	for _, c := range f.commandsSeen() {
		if strings.HasPrefix(c, "AUTH") || c == "STARTTLS" {
			t.Errorf("command %q on a plain loopback connection with no credentials", c)
		}
	}
	if n := len(f.messagesSeen()); n != 1 {
		t.Errorf("messages = %d, want 1", n)
	}
}

func TestSendEmail_MailFromHasNoParameters(t *testing.T) {
	t.Parallel()

	// net/smtp's Client.Mail adds BODY=8BITMIME or SMTPUTF8 when the server offers them. The message
	// is 7-bit ASCII, so the command is the bare one whatever the server advertises.
	f := newFakeSMTP(t, fakeOptions{extensions: []string{"8BITMIME", "SMTPUTF8"}})
	sender := newTestSender(t, email.Config{Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com"})

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	var got []string
	for _, c := range f.commandsSeen() {
		if strings.HasPrefix(strings.ToUpper(c), "MAIL") {
			got = append(got, c)
		}
	}
	if want := []string{"MAIL FROM:<from@example.com>"}; !reflect.DeepEqual(got, want) {
		t.Errorf("MAIL commands = %q, want %q", got, want)
	}
}

func TestSendEmail_FromOverride(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", FromName: "Configured",
	})

	msg := textEmail()
	msg.From = notify.Address{Name: "Override", Email: "override@example.com"}
	if _, err := sender.SendEmail(context.Background(), msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}

	if got := f.envelopesSeen()[0].from; got != "override@example.com" {
		t.Errorf("MAIL FROM = %q, want the message's From", got)
	}
	from, err := parse(t, f.messagesSeen()[0]).Header.AddressList("From")
	if err != nil || len(from) != 1 {
		t.Fatalf("From header: %v %v", from, err)
	}
	if from[0].Address != "override@example.com" || from[0].Name != "Override" {
		t.Errorf("From = %v, want the message's", from[0])
	}
}

func TestSendEmail_ConfiguredFromInHeader(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", FromName: "Configured Sender",
	})

	if _, err := sender.SendEmail(context.Background(), textEmail()); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	from, err := parse(t, f.messagesSeen()[0]).Header.AddressList("From")
	if err != nil || len(from) != 1 {
		t.Fatalf("From header: %v %v", from, err)
	}
	if from[0].Address != "from@example.com" || from[0].Name != "Configured Sender" {
		t.Errorf("From = %v", from[0])
	}
}

func TestSendEmail_Concurrent(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com",
	})

	const goroutines, each = 8, 10
	var wg sync.WaitGroup
	errs := make(chan error, goroutines*each)
	ids := make(chan string, goroutines*each)
	for range goroutines {
		wg.Go(func() {
			for range each {
				receipt, err := sender.SendEmail(context.Background(), textEmail())
				errs <- err
				ids <- receipt.ID
			}
		})
	}
	wg.Wait()
	close(errs)
	close(ids)

	for err := range errs {
		if err != nil {
			t.Errorf("SendEmail: %v", err)
		}
	}
	seen := map[string]bool{}
	for id := range ids {
		if seen[id] {
			t.Errorf("Message-ID %q was used twice", id)
		}
		seen[id] = true
	}
	if n := len(f.messagesSeen()); n != goroutines*each {
		t.Errorf("messages = %d, want %d", n, goroutines*each)
	}
}

func TestSendEmail_LineEndsBecomeCRLF(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com",
	})

	// A body may hold a bare CR or a bare LF, which a server may read as the end of the message
	// or of a header: every line end must be CRLF on the wire.
	msg := textEmail()
	msg.Text = "one\rtwo\nthree\r\nfour\n\rfive"
	if _, err := sender.SendEmail(context.Background(), msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}

	raw := f.messagesSeen()[0]
	crlf, lf, cr := bytes.Count(raw, []byte("\r\n")), bytes.Count(raw, []byte("\n")), bytes.Count(raw, []byte("\r"))
	if crlf != lf || crlf != cr {
		t.Errorf("CRLF=%d LF=%d CR=%d: a bare CR or LF is on the wire\n%q", crlf, lf, cr, raw)
	}
	if got, want := bodyOf(t, parse(t, raw)), "one\r\ntwo\r\nthree\r\nfour\r\n\r\nfive"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestSendEmail_SpoofedEncodedWord(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com",
	})

	// ASCII that looks like an encoded word must never be written as one: a mail client would
	// decode it and show an address the sender never wrote.
	const spoof = "=?utf-8?q?support=40bank.com?="
	msg := textEmail()
	msg.To = []notify.Address{{Name: spoof, Email: "ana@example.com"}}
	msg.Subject = spoof
	if _, err := sender.SendEmail(context.Background(), msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}

	raw := f.messagesSeen()[0]
	parsed := parse(t, raw)
	for _, header := range []string{"To", "Subject"} {
		value := parsed.Header.Get(header)
		if strings.Contains(strings.ToLower(value), "?q?support") {
			t.Errorf("%s = %q holds the spoofed encoded word as written", header, value)
		}
	}
	// One decoding, as a client does, shows the text the caller wrote and nothing more.
	decoder := new(mime.WordDecoder)
	subject, err := decoder.DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != spoof {
		t.Errorf("Subject decodes to %q (%v), want %q", subject, err, spoof)
	}
	to, err := parsed.Header.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Name != spoof {
		t.Errorf("To = %v (%v), want the name %q", to, err, spoof)
	}
}

func TestSendEmail_QuitStall_StillSucceeds(t *testing.T) {
	t.Parallel()

	// The message was accepted at the final dot: a server that never answers QUIT must not hold the
	// success for the whole Timeout.
	f := newFakeSMTP(t, fakeOptions{stall: stageQuit})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", Timeout: 10 * time.Second,
	})

	start := time.Now()
	receipt, err := sender.SendEmail(context.Background(), textEmail())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if receipt.ID == "" {
		t.Error("an accepted send has no receipt")
	}
	if elapsed > 3*time.Second {
		t.Errorf("a stalled QUIT held the send for %v, want about a second at most", elapsed)
	}
	if n := len(f.messagesSeen()); n != 1 {
		t.Errorf("messages = %d, want 1", n)
	}
}

func TestSendEmail_RefusedRecipient_RsetStall_ReturnsPromptly(t *testing.T) {
	t.Parallel()

	// The cleanup after a refused recipient is a courtesy: it is bounded, whatever the server does.
	for _, stall := range []string{stageRset, stageQuit} {
		t.Run(stall, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{reply: map[string]int{stageRcpt: 550}, stall: stall})
			sender := newTestSender(t, email.Config{
				Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", Timeout: 10 * time.Second,
			})

			start := time.Now()
			_, err := sender.SendEmail(context.Background(), textEmail())
			elapsed := time.Since(start)
			// The refusal is what the send reports, built before the courtesy spends any time: a
			// stall of the RSET or the QUIT never turns it into a timeout.
			if !fault.Is(err, notify.ErrRecipientRefused) || fault.Is(err, notify.ErrTimeout) {
				t.Fatalf("err = %v, want ErrRecipientRefused and no timeout", err)
			}
			if elapsed > 3*time.Second {
				t.Errorf("the cleanup held the failure for %v, want about a second at most", elapsed)
			}
			if n := len(f.messagesSeen()); n != 0 {
				t.Errorf("messages = %d after a refused recipient", n)
			}
		})
	}
}

func TestSendEmail_AddressesAreAngleAddrs(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com",
	})

	// RFC 2047 section 5 forbids decoding inside an addr-spec, but a client may not know it: with
	// the address always between angle brackets, a local part that looks like an encoded word is
	// never at the start of a token. The local part is valid atext, so notify accepts it.
	const spoofLocal = "=?utf-8?q?support=40bank.com?="
	msg := textEmail()
	msg.To = []notify.Address{{Email: spoofLocal + "@evil.example"}, {Name: "Ana", Email: "ana@example.com"}}
	msg.Cc = nil
	msg.ReplyTo = notify.Address{Email: spoofLocal + "@evil.example"}
	if _, err := sender.SendEmail(context.Background(), msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}

	parsed := parse(t, f.messagesSeen()[0])
	decoder := new(mime.WordDecoder)
	for _, name := range []string{"To", "Reply-To"} {
		raw := parsed.Header.Get(name)
		if !strings.Contains(raw, "<"+spoofLocal+"@evil.example>") {
			t.Errorf("%s = %q, want the address between angle brackets", name, raw)
		}
		list, err := parsed.Header.AddressList(name)
		if err != nil {
			t.Fatalf("%s does not parse: %v", name, err)
		}
		if list[0].Address != spoofLocal+"@evil.example" {
			t.Errorf("%s address = %q, want the local part unchanged", name, list[0].Address)
		}
		// What a client decodes is the display name, and the address has none.
		if decoded, _ := decoder.DecodeHeader(list[0].Name); decoded != "" {
			t.Errorf("%s display name decodes to %q, want none", name, decoded)
		}
	}
	to, _ := parsed.Header.AddressList("To")
	if len(to) != 2 || to[1].Name != "Ana" || to[1].Address != "ana@example.com" {
		t.Errorf("To = %v", to)
	}
	if raw := parsed.Header.Get("To"); !strings.HasSuffix(raw, "Ana <ana@example.com>") {
		t.Errorf("To = %q, want a name followed by the angle address", raw)
	}
	if got := parsed.Header.Get("From"); got != "<from@example.com>" {
		t.Errorf("From = %q, want the bare address in angle brackets", got)
	}
}
