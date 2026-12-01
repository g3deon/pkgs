package email

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"mime/quotedprintable"
	"strings"
	"time"
	"unicode/utf8"

	"go.g3deon.com/pkgs/notify"
)

// message is one email as it goes on the wire, with the Message-ID it carries.
type message struct {
	data []byte
	id   string // the Message-ID without its angle brackets
}

// buildMessage writes the headers in the design's order and the body. The only text that reaches a
// header has already passed notify's validation, so it holds no CR, LF or NUL; this file only
// decides how to spell it.
func buildMessage(from notify.Address, msg notify.Email, now time.Time) (message, error) {
	if msg.HTML != "" {
		// Task 4 adds the HTML and alternative parts. Until then a message that needs one is
		// refused before anything is dialed, and not sent without it.
		return message{}, errHTMLNotBuilt()
	}
	id := newMessageID(from.Email)
	var b bytes.Buffer
	header := func(name, value string) {
		b.WriteString(name + ": " + value + "\r\n")
	}
	header("Date", now.Format(time.RFC1123Z))
	header("From", formatAddress(from))
	if msg.ReplyTo != (notify.Address{}) {
		header("Reply-To", formatAddress(msg.ReplyTo))
	}
	header("To", formatAddresses(msg.To))
	if len(msg.Cc) > 0 {
		header("Cc", formatAddresses(msg.Cc))
	}
	header("Subject", formatText(msg.Subject))
	header("Message-ID", "<"+id+">")
	header("MIME-Version", "1.0")
	header("Content-Type", "text/plain; charset=utf-8")
	header("Content-Transfer-Encoding", "quoted-printable")
	b.WriteString("\r\n")

	if err := writeQuotedPrintable(&b, msg.Text); err != nil {
		return message{}, err
	}
	return message{data: b.Bytes(), id: id}, nil
}

// newMessageID is 32 hex characters from crypto/rand at the sender's domain. The domain is the
// From's, so a provider that checks the ID against the sender sees one name. crypto/rand.Read does
// not fail since Go 1.24: it ends the program instead of returning weak bytes.
func newMessageID(fromEmail string) string {
	var random [16]byte
	rand.Read(random[:])
	_, domain, _ := strings.Cut(fromEmail, "@")
	return hex.EncodeToString(random[:]) + "@" + domain
}

// writeQuotedPrintable writes text as one quoted-printable part. Every line end becomes CRLF first:
// a body may hold a bare CR or a bare LF, and a server that reads either as the end of a line could
// read what follows as a header or as the end of the message. quotedprintable turns a bare CR or LF
// into CRLF as well; it is done here too because the guarantee is this driver's, not a detail of
// the library, and a test pins it.
func writeQuotedPrintable(b *bytes.Buffer, text string) error {
	w := quotedprintable.NewWriter(b)
	if _, err := w.Write([]byte(crlf(text))); err != nil {
		return err
	}
	return w.Close()
}

// crlf turns every CRLF, bare CR and bare LF into CRLF.
func crlf(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return strings.ReplaceAll(s, "\n", "\r\n")
}

// formatAddresses joins mailboxes with a comma and a space. Task 4 folds the line at the commas.
func formatAddresses(list []notify.Address) string {
	parts := make([]string, len(list))
	for i, a := range list {
		parts[i] = formatAddress(a)
	}
	return strings.Join(parts, ", ")
}

// formatAddress writes one mailbox, always in angle-addr form: "<a@b>" alone and "Name <a@b>" with a
// name. RFC 2047 section 5 forbids decoding inside an addr-spec, and the angle brackets make that
// plain to a client: a local part such as "=?utf-8?q?support=40bank.com?=" is then inside an
// address, not a word of its own that a lenient client might decode into an address the sender never
// wrote. The display name is written as it is when that is safe (ASCII atext words), as a quoted
// string when it is other ASCII, and as RFC 2047 encoded words when it is not ASCII or when it only
// looks like an encoded word.
func formatAddress(a notify.Address) string {
	if a.Name == "" {
		return "<" + a.Email + ">"
	}
	return formatName(a.Name) + " <" + a.Email + ">"
}

func formatName(name string) string {
	switch {
	case !isASCII(name) || looksEncoded(name):
		return encodeWords(name)
	case isAtextWords(name):
		return name
	}
	return quote(name)
}

// formatText writes an unstructured header's text, the subject: as it is when it is ASCII, encoded
// otherwise, and encoded when it only looks like an encoded word.
func formatText(s string) string {
	if isASCII(s) && !looksEncoded(s) {
		return s
	}
	return encodeWords(s)
}

// looksEncoded reports whether s holds "=?", which starts an encoded word. ASCII like that, written
// as it is, would be decoded by a mail client into text the sender never wrote, such as
// "=?utf-8?q?support=40bank.com?=" shown as an address of the bank. Quoting does not help: many
// clients decode inside a quoted string too, so such text is always encoded, where its "=" and "?"
// become =3D and =3F and decode back to themselves once.
func looksEncoded(s string) bool { return strings.Contains(s, "=?") }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isAtextWords reports whether s is words of RFC 5322 atext characters separated by single spaces,
// the display names that need no quotes. A dot is not atext, so "J. Smith" is quoted.
func isAtextWords(s string) bool {
	if s == "" || s[0] == ' ' || s[len(s)-1] == ' ' {
		return false
	}
	prevSpace := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' {
			if prevSpace {
				return false
			}
			prevSpace = true
			continue
		}
		prevSpace = false
		if !isAlnum(c) && strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) < 0 {
			return false
		}
	}
	return true
}

// quote writes s as a quoted string, escaping the backslash and the quote.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' || s[i] == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	b.WriteByte('"')
	return b.String()
}

// maxWordPayload is what is left of an encoded word's 75 characters (RFC 2047) after "=?utf-8?q?"
// and "?=".
const maxWordPayload = 75 - len("=?utf-8?q?") - len("?=")

// encodeWords writes s as RFC 2047 Q encoded words joined by a space, never splitting a character
// across two words. Only letters and digits stay as they are and a space is "_": that is what
// RFC 2047 allows inside a phrase, where mime.QEncoding leaves commas and angle brackets and would
// end the name early for a parser. mime.QEncoding also returns an ASCII string unchanged, which is
// not what looksEncoded needs. Task 4 folds the line at the spaces between words.
func encodeWords(s string) string {
	var words []string
	var word strings.Builder
	flush := func() {
		if word.Len() > 0 {
			words = append(words, "=?utf-8?q?"+word.String()+"?=")
			word.Reset()
		}
	}
	for _, r := range s {
		var piece string
		switch {
		case r < utf8.RuneSelf && isAlnum(byte(r)):
			piece = string(r)
		case r == ' ':
			piece = "_"
		default:
			var enc strings.Builder
			for _, c := range []byte(string(r)) {
				enc.WriteByte('=')
				enc.WriteByte("0123456789ABCDEF"[c>>4])
				enc.WriteByte("0123456789ABCDEF"[c&15])
			}
			piece = enc.String()
		}
		if word.Len()+len(piece) > maxWordPayload {
			flush()
		}
		word.WriteString(piece)
	}
	flush()
	return strings.Join(words, " ")
}
