package email_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// sendNone sends msg through a sender on plain loopback, as these tests need no TLS, and returns the
// one message the fake received.
func sendNone(t *testing.T, msg notify.Email) []byte {
	t.Helper()
	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{
		Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", FromName: "From Name",
	})
	if _, err := sender.SendEmail(context.Background(), msg); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	msgs := f.messagesSeen()
	if len(msgs) != 1 {
		t.Fatalf("the fake received %d messages, want exactly one", len(msgs))
	}
	return msgs[0]
}

// splitMessage returns the header block and the body of a message as it came on the wire.
func splitMessage(t *testing.T, raw []byte) (head, body string) {
	t.Helper()
	head, body, ok := strings.Cut(string(raw), "\r\n\r\n")
	if !ok {
		t.Fatalf("no blank line between the headers and the body:\n%q", raw)
	}
	return head, body
}

// headerNames lists the names of the top-level headers in the order they were written.
func headerNames(head string) []string {
	var names []string
	for _, line := range strings.Split(head, "\r\n") {
		if line == "" || line[0] == ' ' || line[0] == '\t' {
			continue
		}
		name, _, _ := strings.Cut(line, ":")
		names = append(names, name)
	}
	return names
}

// crlfText turns every CRLF, bare CR and bare LF into CRLF.
func crlfText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	return strings.ReplaceAll(text, "\n", "\r\n")
}

// wantBody is what a body decodes to: every line end CRLF, and a last one added by the transport
// when the text did not end with it.
func wantBody(text string) string {
	text = crlfText(text)
	if !strings.HasSuffix(text, "\r\n") {
		text += "\r\n"
	}
	return text
}

func decodeQP(t *testing.T, r io.Reader) string {
	t.Helper()
	b, err := io.ReadAll(quotedprintable.NewReader(r))
	if err != nil {
		t.Fatalf("decode the quoted-printable body: %v", err)
	}
	return string(b)
}

func mediaType(t *testing.T, value string) (string, map[string]string) {
	t.Helper()
	typ, params, err := mime.ParseMediaType(value)
	if err != nil {
		t.Fatalf("Content-Type %q: %v", value, err)
	}
	return typ, params
}

const sampleText = "Hola, Código de acceso ✓\nsegunda línea\rtercera línea\r\ncuarta línea con ñ y — y ½"

func TestMIME_TextOnly(t *testing.T) {
	t.Parallel()

	msg := textEmail()
	msg.Text = sampleText
	parsed := parse(t, sendNone(t, msg))

	typ, params := mediaType(t, parsed.Header.Get("Content-Type"))
	if typ != "text/plain" || params["charset"] != "utf-8" {
		t.Errorf("Content-Type = %q %v, want text/plain in utf-8", typ, params)
	}
	if got := parsed.Header.Get("Content-Transfer-Encoding"); got != "quoted-printable" {
		t.Errorf("Content-Transfer-Encoding = %q", got)
	}
	if got, want := decodeQP(t, parsed.Body), wantBody(sampleText); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestMIME_HTMLOnly(t *testing.T) {
	t.Parallel()

	const html = "<p>Hola, <b>Código</b> ✓</p>\n<p>segunda línea</p>"
	msg := textEmail()
	msg.Text = ""
	msg.HTML = html
	parsed := parse(t, sendNone(t, msg))

	typ, params := mediaType(t, parsed.Header.Get("Content-Type"))
	if typ != "text/html" || params["charset"] != "utf-8" {
		t.Errorf("Content-Type = %q %v, want text/html in utf-8", typ, params)
	}
	if got := parsed.Header.Get("Content-Transfer-Encoding"); got != "quoted-printable" {
		t.Errorf("Content-Transfer-Encoding = %q", got)
	}
	if got, want := decodeQP(t, parsed.Body), wantBody(html); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

// part is one part of a multipart message, as it is on the wire.
type part struct {
	contentType string
	encoding    string
	body        string // decoded
}

func alternativeParts(t *testing.T, raw []byte) (boundary string, parsed *mail.Message, parts []part) {
	t.Helper()
	parsed = parse(t, raw)
	typ, params := mediaType(t, parsed.Header.Get("Content-Type"))
	if typ != "multipart/alternative" {
		t.Fatalf("Content-Type = %q, want multipart/alternative", typ)
	}
	boundary = params["boundary"]
	if boundary == "" {
		t.Fatal("the multipart has no boundary")
	}
	// The raw reader keeps the Content-Transfer-Encoding header, which NextPart would hide.
	reader := multipart.NewReader(parsed.Body, boundary)
	for {
		p, err := reader.NextRawPart()
		if err == io.EOF {
			return boundary, parsed, parts
		}
		if err != nil {
			t.Fatalf("NextRawPart: %v", err)
		}
		parts = append(parts, part{
			contentType: p.Header.Get("Content-Type"),
			encoding:    p.Header.Get("Content-Transfer-Encoding"),
			body:        decodeQP(t, p),
		})
	}
}

func TestMIME_Alternative(t *testing.T) {
	t.Parallel()

	const html = "<p>Hola, <b>Código</b> ✓</p>\r\n<p>segunda línea</p>"
	msg := textEmail()
	msg.Text = sampleText
	msg.HTML = html
	boundary, parsed, parts := alternativeParts(t, sendNone(t, msg))

	if got := parsed.Header.Get("Content-Transfer-Encoding"); got != "" {
		t.Errorf("a multipart has a Content-Transfer-Encoding of %q", got)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %d, want 2", len(parts))
	}
	for i, want := range []struct{ typ, body string }{{"text/plain", sampleText}, {"text/html", html}} {
		typ, params := mediaType(t, parts[i].contentType)
		if typ != want.typ || params["charset"] != "utf-8" {
			t.Errorf("part %d Content-Type = %q %v, want %s in utf-8", i, typ, params, want.typ)
		}
		if parts[i].encoding != "quoted-printable" {
			t.Errorf("part %d Content-Transfer-Encoding = %q", i, parts[i].encoding)
		}
		// A part's text ends where its delimiter's line end begins, so nothing is added to it.
		wantText := crlfText(want.body)
		if parts[i].body != wantText {
			t.Errorf("part %d body = %q, want %q", i, parts[i].body, wantText)
		}
	}

	// The boundary is random: a second message has another.
	_, params := mediaType(t, parse(t, sendNone(t, msg)).Header.Get("Content-Type"))
	if params["boundary"] == boundary {
		t.Errorf("two messages share the boundary %q", boundary)
	}
}

func TestMIME_Headers(t *testing.T) {
	t.Parallel()

	msg := textEmail()
	msg.ReplyTo = notify.Address{Name: "Help Desk", Email: "help@example.com"}
	before := time.Now().Add(-time.Minute)
	raw := sendNone(t, msg)
	head, _ := splitMessage(t, raw)

	wantOrder := []string{
		"Date", "From", "Reply-To", "To", "Cc", "Subject", "Message-ID", "MIME-Version",
		"Content-Type", "Content-Transfer-Encoding",
	}
	if got := headerNames(head); strings.Join(got, ",") != strings.Join(wantOrder, ",") {
		t.Errorf("headers = %v, want %v", got, wantOrder)
	}
	// By name, not by text: a random Message-ID such as <a1bcc2...> holds the letters "bcc".
	for _, name := range headerNames(head) {
		if strings.EqualFold(name, "Bcc") {
			t.Errorf("a Bcc header is there:\n%s", head)
		}
	}

	parsed := parse(t, raw)
	date, err := mail.ParseDate(parsed.Header.Get("Date"))
	if err != nil {
		t.Fatalf("Date %q: %v", parsed.Header.Get("Date"), err)
	}
	if date.Before(before) || date.After(time.Now().Add(time.Minute)) {
		t.Errorf("Date = %v, want about now", date)
	}
	if got := parsed.Header.Get("MIME-Version"); got != "1.0" {
		t.Errorf("MIME-Version = %q", got)
	}
	if got := parsed.Header.Get("Subject"); got != "Your code" {
		t.Errorf("Subject = %q", got)
	}
	if ok, _ := regexp.MatchString(`^<[0-9a-f]{32}@example\.com>$`, parsed.Header.Get("Message-ID")); !ok {
		t.Errorf("Message-ID = %q, want <32 hex characters@example.com>", parsed.Header.Get("Message-ID"))
	}
	for header, want := range map[string][]notify.Address{
		"From":     {{Name: "From Name", Email: "from@example.com"}},
		"Reply-To": {{Name: "Help Desk", Email: "help@example.com"}},
		"To":       {{Name: "Ana", Email: "ana@example.com"}, {Email: "luis@example.com"}},
		"Cc":       {{Email: "copy@example.com"}},
	} {
		list, err := parsed.Header.AddressList(header)
		if err != nil {
			t.Fatalf("%s: %v", header, err)
		}
		if len(list) != len(want) {
			t.Errorf("%s = %v, want %v", header, list, want)
			continue
		}
		for i, a := range list {
			if a.Name != want[i].Name || a.Address != want[i].Email {
				t.Errorf("%s[%d] = %v, want %v", header, i, a, want[i])
			}
		}
	}
}

func TestMIME_HeadersWithoutOptionals(t *testing.T) {
	t.Parallel()

	msg := textEmail()
	msg.Cc = nil
	head, _ := splitMessage(t, sendNone(t, msg))

	want := "Date,From,To,Subject,Message-ID,MIME-Version,Content-Type,Content-Transfer-Encoding"
	if got := strings.Join(headerNames(head), ","); got != want {
		t.Errorf("headers = %s, want %s", got, want)
	}
}

func TestMIME_EncodedWords(t *testing.T) {
	t.Parallel()

	const name, subject = "Ana Pérez", "Código de acceso ✓"
	msg := textEmail()
	msg.To = []notify.Address{{Name: name, Email: "ana@example.com"}}
	msg.Cc = nil
	msg.Subject = subject
	raw := sendNone(t, msg)
	head, _ := splitMessage(t, raw)
	parsed := parse(t, raw)

	for _, line := range strings.Split(head, "\r\n") {
		for i := 0; i < len(line); i++ {
			if line[i] >= 0x80 {
				t.Fatalf("a non-ASCII byte in a header: %q", line)
			}
		}
	}
	if got := parsed.Header.Get("Subject"); !strings.Contains(got, "=?utf-8?") {
		t.Errorf("Subject = %q, want encoded words", got)
	}
	decoded, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || decoded != subject {
		t.Errorf("Subject decodes to %q (%v), want %q", decoded, err, subject)
	}
	to, err := parsed.Header.AddressList("To")
	if err != nil || len(to) != 1 || to[0].Name != name || to[0].Address != "ana@example.com" {
		t.Errorf("To = %v (%v), want %q <ana@example.com>", to, err, name)
	}
}

func TestMIME_QuotedName(t *testing.T) {
	t.Parallel()

	for _, name := range []string{`Pérez, "Ana"`, `O"Brien\x`, `Smith, J.`, `J. Smith`} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			msg := textEmail()
			msg.To = []notify.Address{{Name: name, Email: "ana@example.com"}, {Email: "luis@example.com"}}
			msg.Cc = nil
			parsed := parse(t, sendNone(t, msg))

			to, err := parsed.Header.AddressList("To")
			if err != nil {
				t.Fatalf("To %q does not parse: %v", parsed.Header.Get("To"), err)
			}
			if len(to) != 2 || to[0].Name != name || to[0].Address != "ana@example.com" || to[1].Address != "luis@example.com" {
				t.Errorf("To = %v, want %q <ana@example.com> and luis@example.com", to, name)
			}
		})
	}
}

// foldingMessage has a long non-ASCII subject and the most recipients, with long names.
func foldingMessage() notify.Email {
	var subject strings.Builder
	for subject.Len() < 500 {
		subject.WriteString("Código de acceso ✓ ")
	}
	msg := notify.Email{Subject: strings.TrimSpace(subject.String()), Text: "hola"}
	for i := range 40 {
		msg.To = append(msg.To, notify.Address{
			Name:  fmt.Sprintf("Destinatario número %02d de la lista de distribución", i),
			Email: fmt.Sprintf("destinatario%02d@example.com", i),
		})
	}
	for i := range 10 {
		msg.Cc = append(msg.Cc, notify.Address{
			Name:  fmt.Sprintf("Copy Recipient With A Quite Long ASCII Display Name Number %02d", i),
			Email: fmt.Sprintf("copy%02d@example.com", i),
		})
	}
	return msg
}

func TestMIME_Folding(t *testing.T) {
	t.Parallel()

	msg := foldingMessage()
	if len(msg.Subject) < 500 {
		t.Fatalf("the test's subject has %d bytes", len(msg.Subject))
	}
	raw := sendNone(t, msg)
	head, _ := splitMessage(t, raw)

	for _, line := range strings.Split(head, "\r\n") {
		if len(line) > 998 {
			t.Errorf("a header line of %d bytes", len(line))
		}
		// A line may pass 78 columns only where it has nowhere to fold: no space but the fold's own
		// or the one after the header's name.
		content := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(line, " ") {
			_, content, _ = strings.Cut(line, ": ")
		}
		if len(line) > 78 && strings.Contains(content, " ") {
			t.Errorf("a header line of %d columns that could fold: %q", len(line), line)
		}
	}

	parsed := parse(t, raw)
	subject, err := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	if err != nil || subject != msg.Subject {
		t.Errorf("Subject decodes to %q (%v), want %q", subject, err, msg.Subject)
	}
	for header, want := range map[string][]notify.Address{"To": msg.To, "Cc": msg.Cc} {
		got, err := parsed.Header.AddressList(header)
		if err != nil {
			t.Fatalf("%s: %v", header, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s has %d addresses, want %d", header, len(got), len(want))
		}
		for i := range got {
			if got[i].Name != want[i].Name || got[i].Address != want[i].Email {
				t.Errorf("%s[%d] = %v, want %v", header, i, got[i], want[i])
			}
		}
	}
}

func TestMIME_FoldingEncodedWordsLimit(t *testing.T) {
	t.Parallel()

	// RFC 2047 section 2: a header line that holds an encoded word is at most 76 characters, which
	// is less than the 78 of any other line. The subject's first word does not fit after "Subject:",
	// so the fold comes right after the colon.
	raw := sendNone(t, foldingMessage())
	head, _ := splitMessage(t, raw)
	var encodedLines int
	for _, line := range strings.Split(head, "\r\n") {
		if strings.Contains(line, "=?") {
			encodedLines++
			if len(line) > 76 {
				t.Errorf("a line with an encoded word of %d characters: %q", len(line), line)
			}
		}
	}
	if encodedLines == 0 {
		t.Fatal("no encoded word in the headers")
	}
	if !strings.Contains(head, "Subject:\r\n =?utf-8?q?") {
		t.Errorf("the subject's first word was not folded to its own line:\n%s", head)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(parse(t, raw).Header.Get("Subject"))
	if err != nil || subject != foldingMessage().Subject {
		t.Errorf("Subject decodes to %q (%v)", subject, err)
	}
}

func TestMIME_FoldingNeverInsideARunOfSpaces(t *testing.T) {
	t.Parallel()

	// Spaces in a name or a subject may come in runs ("Smith,  J."). A fold inside a run would leave
	// a line ending in a space or starting with two, which a relay may strip, so the fold goes after
	// the run. The length of the first word is swept so some message folds exactly there.
	for n := 40; n < 90; n++ {
		word := strings.Repeat("a", n)
		name := "Q " + word + "  b c"
		msg := textEmail()
		msg.To = []notify.Address{{Name: name, Email: "ana@example.com"}}
		msg.Cc = nil
		msg.Subject = word + "  b c d e f g h i j k l m n o p q r s t u v w x y z"
		raw := sendNone(t, msg)
		head, _ := splitMessage(t, raw)

		for _, line := range strings.Split(head, "\r\n") {
			if strings.HasSuffix(line, " ") || strings.HasPrefix(line, "  ") {
				t.Fatalf("n=%d: a fold inside a run of spaces: %q\n%s", n, line, head)
			}
		}
		parsed := parse(t, raw)
		to, err := parsed.Header.AddressList("To")
		if err != nil || len(to) != 1 || to[0].Name != name {
			t.Fatalf("n=%d: To = %v (%v), want the name %q", n, to, err, name)
		}
		if got := parsed.Header.Get("Subject"); got != msg.Subject {
			t.Fatalf("n=%d: Subject = %q, want %q", n, got, msg.Subject)
		}
	}
}

func TestMIME_FoldingAtTheLastSingleSpace(t *testing.T) {
	t.Parallel()

	// Single spaces alternate with runs of three, so some words follow a run and cannot start a
	// line. A line is cut at the last single space at or before the width, and not at the first one
	// after a word that follows a run: that left lines of 79 and 80 columns with a place to cut earlier.
	var b strings.Builder
	for i := range 30 {
		if i > 0 && i%2 == 0 {
			b.WriteString("   ")
		} else if i > 0 {
			b.WriteString(" ")
		}
		fmt.Fprintf(&b, "word%02d", i)
	}
	msg := textEmail()
	msg.Subject = b.String()
	raw := sendNone(t, msg)
	head, _ := splitMessage(t, raw)

	lines := headerLines(head, "Subject")
	if len(lines) < 2 {
		t.Fatalf("the subject was not folded: %q", lines)
	}
	for i, line := range lines {
		if len(line) > 78 || strings.HasSuffix(line, " ") {
			t.Errorf("line %d has %d columns or ends in a space: %q", i, len(line), line)
		}
	}
	if got := parse(t, raw).Header.Get("Subject"); got != msg.Subject {
		t.Errorf("Subject = %q, want %q", got, msg.Subject)
	}
}

// headerLines returns the lines of one header, the first with its name, as they are on the wire.
func headerLines(head, name string) []string {
	var out []string
	in := false
	for _, line := range strings.Split(head, "\r\n") {
		switch {
		case strings.HasPrefix(line, name+":"):
			in = true
			out = append(out, line)
		case in && strings.HasPrefix(line, " "):
			out = append(out, line)
		default:
			in = false
		}
	}
	return out
}

func TestMIME_FoldingAlternativeContentType(t *testing.T) {
	t.Parallel()

	// The multipart's Content-Type carries a 60-character boundary: it folds at its space too.
	msg := textEmail()
	msg.HTML = "<p>hola</p>"
	head, _ := splitMessage(t, sendNone(t, msg))
	for _, line := range strings.Split(head, "\r\n") {
		if len(line) > 78 {
			t.Errorf("a header line of %d columns: %q", len(line), line)
		}
	}
}

func TestMIME_DotLine(t *testing.T) {
	t.Parallel()

	const text = "a\n.\nb\r\n.\r\n"
	msg := textEmail()
	msg.Text = text
	raw := sendNone(t, msg) // fails unless the fake saw exactly one message
	if got, want := decodeQP(t, parse(t, raw).Body), wantBody(text); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestMIME_SevenBit(t *testing.T) {
	t.Parallel()

	// 64 KiB of mixed non-ASCII, with one very long line and a few short ones.
	var b strings.Builder
	for b.Len() < 64<<10 {
		b.WriteString("Ñandú — ½ añejo ✓ <a href=\"https://example.com/?a=b&c=d\">enlace</a> ")
		if b.Len()%7 == 0 {
			b.WriteString("\n")
		}
	}
	body := b.String()

	tests := []struct {
		name       string
		text, html string
	}{
		{"text", body, ""},
		{"html", "", body},
		{"alternative", body, body},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			msg := textEmail()
			msg.Text, msg.HTML = tt.text, tt.html
			raw := sendNone(t, msg)

			for i, c := range raw {
				if c >= 0x80 {
					t.Fatalf("byte %d is 8-bit (%#x)", i, c)
				}
			}
			crlf, lf, cr := bytes.Count(raw, []byte("\r\n")), bytes.Count(raw, []byte("\n")), bytes.Count(raw, []byte("\r"))
			if crlf != lf || crlf != cr {
				t.Errorf("CRLF=%d LF=%d CR=%d: a bare CR or LF is on the wire", crlf, lf, cr)
			}
			head, rest := splitMessage(t, raw)
			for _, line := range strings.Split(head, "\r\n") {
				if len(line) > 998 {
					t.Fatalf("a header line of %d bytes", len(line))
				}
			}
			for _, line := range strings.Split(rest, "\r\n") {
				if len(line) > 76 {
					t.Fatalf("a body line of %d characters: %.80q", len(line), line)
				}
			}
		})
	}
}
