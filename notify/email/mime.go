package email

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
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

// The two media types of a body, and the transfer encoding of every part.
const (
	typeText   = "text/plain; charset=utf-8"
	typeHTML   = "text/html; charset=utf-8"
	encodingQP = "quoted-printable"
)

// buildMessage writes the headers in the design's order and the body: one part for Text or HTML
// alone, multipart/alternative with the text first for both. The only text that reaches a header has
// already passed notify's validation, so it holds no CR, LF or NUL; this file only decides how to
// spell it.
func buildMessage(from notify.Address, msg notify.Email, now time.Time) (message, error) {
	id := newMessageID(from.Email)
	var b bytes.Buffer
	writeHeader(&b, "Date", now.Format(time.RFC1123Z))
	writeHeader(&b, "From", formatAddress(from))
	if msg.ReplyTo != (notify.Address{}) {
		writeHeader(&b, "Reply-To", formatAddress(msg.ReplyTo))
	}
	writeHeader(&b, "To", formatAddresses(msg.To))
	if len(msg.Cc) > 0 {
		writeHeader(&b, "Cc", formatAddresses(msg.Cc))
	}
	writeHeader(&b, "Subject", formatText(msg.Subject))
	writeHeader(&b, "Message-ID", "<"+id+">")
	writeHeader(&b, "MIME-Version", "1.0")

	var err error
	switch {
	case msg.Text != "" && msg.HTML != "":
		err = writeAlternative(&b, msg.Text, msg.HTML)
	case msg.HTML != "":
		err = writeSinglePart(&b, typeHTML, msg.HTML)
	default:
		err = writeSinglePart(&b, typeText, msg.Text)
	}
	if err != nil {
		return message{}, err
	}
	return message{data: b.Bytes(), id: id}, nil
}

// foldWidth is the column a header line is folded at when it can be (RFC 5322's 78), and
// encodedFoldWidth the one of a header that holds an encoded word (RFC 2047 section 2: 76). A line
// that has no space to fold at stays long; the bounds of notify keep it far below the hard limit of
// 998.
const (
	foldWidth        = 78
	encodedFoldWidth = 76
)

// writeHeader writes "name: value" folded at the spaces of the value, which are the commas between
// addresses and the spaces between encoded words and before an angle address: a space of the value
// is a place to fold, except inside a run of them, which the display name or the subject may hold.
// A line is cut at the last place to fold at or before the width, so a line passes the width only
// when it has no place to fold at. A fold is a CRLF before the space (RFC 5322 section 2.2.3), so
// unfolding gives back the value as it was. A fold is made only where a word follows a word, so no
// line holds nothing but a space and no line ends in one, and the first word may fold right after
// the colon, which is how an encoded word of 75 characters fits a line of 76.
func writeHeader(b *bytes.Buffer, name, value string) {
	width := foldWidth
	if strings.Contains(value, "=?") {
		width = encodedFoldWidth
	}
	line := []byte(name + ":")
	foldAt := -1 // where the last place to fold is in line, or -1
	lineHasWord := false
	words := strings.Split(value, " ")
	for i, word := range words {
		// A word that follows an empty one follows a space: the fold would fall inside the run.
		if word != "" && (i == 0 || (lineHasWord && words[i-1] != "")) {
			foldAt = len(line)
		}
		if foldAt >= 0 && len(line)+1+len(word) > width {
			b.Write(line[:foldAt])
			b.WriteString("\r\n")
			line = line[foldAt:]
			// What stays on the line holds a word, and no place to fold: a later one would have been
			// the last.
			foldAt, lineHasWord = -1, true
		}
		line = append(line, ' ')
		line = append(line, word...)
		lineHasWord = lineHasWord || word != ""
	}
	b.Write(line)
	b.WriteString("\r\n")
}

// writeSinglePart ends the headers and writes one quoted-printable body.
func writeSinglePart(b *bytes.Buffer, contentType, text string) error {
	writeHeader(b, "Content-Type", contentType)
	writeHeader(b, "Content-Transfer-Encoding", encodingQP)
	b.WriteString("\r\n")
	return writeQuotedPrintable(b, text)
}

// writeAlternative ends the headers and writes multipart/alternative: the text first and the HTML
// last, because a client shows the last part it can, and the richest goes last (RFC 2046). The
// boundary is random, from multipart.Writer.
func writeAlternative(b *bytes.Buffer, text, html string) error {
	mw := multipart.NewWriter(b)
	writeHeader(b, "Content-Type", "multipart/alternative; boundary="+mw.Boundary())
	b.WriteString("\r\n")
	for _, p := range []struct{ contentType, body string }{{typeText, text}, {typeHTML, html}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {p.contentType},
			"Content-Transfer-Encoding": {encodingQP},
		})
		if err != nil {
			return err
		}
		var qp bytes.Buffer
		if err := writeQuotedPrintable(&qp, p.body); err != nil {
			return err
		}
		if _, err := w.Write(qp.Bytes()); err != nil {
			return err
		}
	}
	return mw.Close()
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

// formatAddresses joins mailboxes with a comma and a space; writeHeader folds the line at those spaces.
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
// not what looksEncoded needs. writeHeader folds the line at the spaces between words.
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
