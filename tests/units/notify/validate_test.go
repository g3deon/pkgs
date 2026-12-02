package notify_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

// wantInvalid fails unless err is ErrInvalidMessage naming exactly this field and reason; the whole
// text is compared, so nothing else (a value, a cause) can ride along.
func wantInvalid(t *testing.T, err error, wantField, wantReason string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want field=%s reason=%s", wantField, wantReason)
	}
	if !fault.Is(err, notify.ErrInvalidMessage) {
		t.Fatalf("error = %v, want ErrInvalidMessage", err)
	}
	want := fmt.Sprintf("91201 The message is invalid field=%s reason=%s", wantField, wantReason)
	if got := err.Error(); got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
}

func repeat(s string, n int) string { return strings.Repeat(s, n) }

// domainOf is a domain of exactly n bytes made of labels of at most 63 bytes (n >= 2).
func domainOf(n int) string {
	var labels []string
	for n > 0 {
		l := min(63, n)
		if n-l == 1 { // a one-byte rest would be a lone dot
			l--
		}
		labels = append(labels, repeat("x", l))
		n -= l + 1
	}
	return strings.Join(labels, ".")
}

func TestAddress_Validate(t *testing.T) {
	t.Parallel()
	local64 := repeat("a", 64)
	tests := []struct {
		name       string
		give       notify.Address
		wantField  string // empty: accepted
		wantReason string
	}{
		{name: "simple", give: notify.Address{Email: "a@b.co"}},
		{name: "dots tag and subdomain", give: notify.Address{Email: "first.last+tag@sub.example.com"}},
		{name: "every atext symbol", give: notify.Address{Email: "!#$%&'*+-/=?^_`{|}~@b.co"}},
		{name: "64 byte local part", give: notify.Address{Email: local64 + "@b.co"}},
		{name: "254 byte address", give: notify.Address{Email: local64 + "@" + domainOf(254-65)}},
		{name: "one label domain", give: notify.Address{Email: "user@localhost"}},
		{name: "digits and hyphens in labels", give: notify.Address{Email: "a@1-2.b-c.co"}},
		{name: "63 byte label", give: notify.Address{Email: "a@" + repeat("x", 63) + ".co"}},
		{name: "name with quote comma and non-ASCII", give: notify.Address{Name: `Ana "la" Pérez, Jr.`, Email: "a@b.co"}},
		{name: "256 byte name", give: notify.Address{Name: repeat("n", 256), Email: "a@b.co"}},

		{name: "empty", give: notify.Address{}, wantField: "Email", wantReason: "required"},
		{name: "no at", give: notify.Address{Email: "a"}, wantField: "Email", wantReason: "not an address"},
		{name: "no domain", give: notify.Address{Email: "a@"}, wantField: "Email", wantReason: "not an address"},
		{name: "no local part", give: notify.Address{Email: "@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "double at", give: notify.Address{Email: "a@@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "two ats", give: notify.Address{Email: "a@b@c.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "leading dot", give: notify.Address{Email: ".a@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "trailing dot in local part", give: notify.Address{Email: "a.@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "double dot", give: notify.Address{Email: "a..b@c.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "quoted local part", give: notify.Address{Email: `"a b"@c.com`}, wantField: "Email", wantReason: "not an address"},
		{name: "domain literal", give: notify.Address{Email: "a@[127.0.0.1]"}, wantField: "Email", wantReason: "not an address"},
		{name: "angle brackets", give: notify.Address{Email: "<a@b.com>"}, wantField: "Email", wantReason: "not an address"},
		{name: "display name inside", give: notify.Address{Email: "Ana <a@b.com>"}, wantField: "Email", wantReason: "not an address"},
		{name: "two addresses", give: notify.Address{Email: "a@b.com, c@d.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "label starts with hyphen", give: notify.Address{Email: "a@-b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "label ends with hyphen", give: notify.Address{Email: "a@b-.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "empty label", give: notify.Address{Email: "a@b..com"}, wantField: "Email", wantReason: "not an address"},
		{name: "trailing dot in domain", give: notify.Address{Email: "a@b.com."}, wantField: "Email", wantReason: "not an address"},
		{name: "leading dot in domain", give: notify.Address{Email: "a@.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "underscore in domain", give: notify.Address{Email: "a@b_c.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "64 byte label plus one", give: notify.Address{Email: "a@" + repeat("x", 64) + ".co"}, wantField: "Email", wantReason: "not an address"},
		{name: "comment", give: notify.Address{Email: "a(comment)@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "space before at", give: notify.Address{Email: "a @b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "tab", give: notify.Address{Email: "a\t@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "header injection after address", give: notify.Address{Email: "a@b.com>\r\nBcc: x@y.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "LF in local part", give: notify.Address{Email: "a\n@b.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "NUL in domain", give: notify.Address{Email: "a@b\x00.com"}, wantField: "Email", wantReason: "not an address"},
		{name: "65 byte local part", give: notify.Address{Email: local64 + "a@b.co"}, wantField: "Email", wantReason: "too long"},
		{name: "255 byte address", give: notify.Address{Email: local64 + "@" + domainOf(255-65)}, wantField: "Email", wantReason: "too long"},
		{name: "non-ASCII local part", give: notify.Address{Email: "ñ@b.com"}, wantField: "Email", wantReason: "not ASCII"},
		{name: "non-ASCII domain", give: notify.Address{Email: "a@bñ.com"}, wantField: "Email", wantReason: "not ASCII"},

		{name: "name with CR", give: notify.Address{Name: "Ana\rX", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "name with LF", give: notify.Address{Name: "Ana\r\nBcc: x@y.com", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "name with NUL", give: notify.Address{Name: "Ana\x00", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "name with DEL", give: notify.Address{Name: "Ana\x7f", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "name with tab", give: notify.Address{Name: "Ana\tX", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "name with C1 control", give: notify.Address{Name: "Ana\u0085", Email: "a@b.co"}, wantField: "Name", wantReason: "control character"},
		{name: "257 byte name", give: notify.Address{Name: repeat("n", 257), Email: "a@b.co"}, wantField: "Name", wantReason: "too long"},
		{name: "name with invalid UTF-8", give: notify.Address{Name: "Ana\xff", Email: "a@b.co"}, wantField: "Name", wantReason: "invalid UTF-8"},
		{name: "bad address and bad name: address first", give: notify.Address{Name: "Ana\r", Email: "a"}, wantField: "Email", wantReason: "not an address"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.give.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			wantInvalid(t, err, tt.wantField, tt.wantReason)
		})
	}
}

func addrs(n int) []notify.Address {
	out := make([]notify.Address, n)
	for i := range out {
		out[i] = notify.Address{Email: fmt.Sprintf("u%d@b.co", i)}
	}
	return out
}

// validEmail is the smallest accepted message; each case changes one thing.
func validEmail() notify.Email {
	return notify.Email{To: addrs(1), Subject: "Hello", Text: "Hi"}
}

func TestEmail_Validate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		change     func(*notify.Email)
		wantField  string // empty: accepted
		wantReason string
	}{
		{name: "minimal", change: func(*notify.Email) {}},
		{name: "text only", change: func(e *notify.Email) { e.Text, e.HTML = "Hi", "" }},
		{name: "html only", change: func(e *notify.Email) { e.Text, e.HTML = "", "<p>Hi</p>" }},
		{name: "both bodies", change: func(e *notify.Email) { e.HTML = "<p>Hi</p>" }},
		{name: "zero From and ReplyTo", change: func(e *notify.Email) { e.From, e.ReplyTo = notify.Address{}, notify.Address{} }},
		{name: "From, ReplyTo and Cc", change: func(e *notify.Email) {
			e.From = notify.Address{Name: "G3deon", Email: "no-reply@g3deon.com"}
			e.ReplyTo = notify.Address{Email: "help@g3deon.com"}
			e.Cc = addrs(2)
		}},
		{name: "50 recipients over To and Cc", change: func(e *notify.Email) { e.To, e.Cc = addrs(30), addrs(20) }},
		{name: "50 in To", change: func(e *notify.Email) { e.To = addrs(50) }},
		{name: "512 byte subject", change: func(e *notify.Email) { e.Subject = repeat("s", 512) }},
		{name: "non-ASCII subject", change: func(e *notify.Email) { e.Subject = "Código de acceso ñ" }},
		{name: "1 MiB text", change: func(e *notify.Email) { e.Text = repeat("t", 1<<20) }},
		{name: "1 MiB html", change: func(e *notify.Email) { e.Text, e.HTML = "", repeat("h", 1<<20) }},
		{name: "tab, CRLF and a lone dot line in a body", change: func(e *notify.Email) { e.Text = "a\tb\r\nc\n.\nd" }},

		{name: "no To", change: func(e *notify.Email) { e.To = nil }, wantField: "To", wantReason: "required"},
		{name: "empty To slice", change: func(e *notify.Email) { e.To = []notify.Address{} }, wantField: "To", wantReason: "required"},
		{name: "51 in To", change: func(e *notify.Email) { e.To = addrs(51) }, wantField: "To", wantReason: "too many"},
		{name: "51 over To and Cc", change: func(e *notify.Email) { e.To, e.Cc = addrs(30), addrs(21) }, wantField: "Cc", wantReason: "too many"},
		{name: "bad To address", change: func(e *notify.Email) { e.To = []notify.Address{{Email: "a@b.co"}, {Email: "x"}} }, wantField: "To[1].Email", wantReason: "not an address"},
		{name: "bad To name", change: func(e *notify.Email) { e.To[0].Name = "A\nB" }, wantField: "To[0].Name", wantReason: "control character"},
		{name: "bad Cc address", change: func(e *notify.Email) {
			e.Cc = append(addrs(2), notify.Address{Email: "a b@c.co"})
		}, wantField: "Cc[2].Email", wantReason: "not an address"},
		{name: "bad From", change: func(e *notify.Email) { e.From = notify.Address{Name: "G3deon", Email: "nope"} }, wantField: "From.Email", wantReason: "not an address"},
		{name: "From with only a name", change: func(e *notify.Email) { e.From = notify.Address{Name: "G3deon"} }, wantField: "From.Email", wantReason: "required"},
		{name: "bad From name", change: func(e *notify.Email) { e.From = notify.Address{Name: "G\r\n", Email: "a@b.co"} }, wantField: "From.Name", wantReason: "control character"},
		// The recipient counts come before every address, From included.
		{name: "no To before a bad From", change: func(e *notify.Email) {
			e.To, e.From = nil, notify.Address{Email: "nope"}
		}, wantField: "To", wantReason: "required"},
		{name: "51 in To before a bad From", change: func(e *notify.Email) {
			e.To, e.From = addrs(51), notify.Address{Email: "nope"}
		}, wantField: "To", wantReason: "too many"},
		{name: "51 over To and Cc before a bad From", change: func(e *notify.Email) {
			e.To, e.Cc, e.From = addrs(30), addrs(21), notify.Address{Email: "nope"}
		}, wantField: "Cc", wantReason: "too many"},
		{name: "bad ReplyTo", change: func(e *notify.Email) { e.ReplyTo = notify.Address{Email: "a@b.co, c@d.co"} }, wantField: "ReplyTo.Email", wantReason: "not an address"},

		{name: "no subject", change: func(e *notify.Email) { e.Subject = "" }, wantField: "Subject", wantReason: "required"},
		{name: "513 byte subject", change: func(e *notify.Email) { e.Subject = repeat("s", 513) }, wantField: "Subject", wantReason: "too long"},
		{name: "subject with CRLF", change: func(e *notify.Email) { e.Subject = "Hi\r\nBcc: x" }, wantField: "Subject", wantReason: "control character"},
		{name: "subject with tab", change: func(e *notify.Email) { e.Subject = "Hi\tthere" }, wantField: "Subject", wantReason: "control character"},
		{name: "subject with invalid UTF-8", change: func(e *notify.Email) { e.Subject = "\xff" }, wantField: "Subject", wantReason: "invalid UTF-8"},

		{name: "no body", change: func(e *notify.Email) { e.Text, e.HTML = "", "" }, wantField: "Text", wantReason: "required"},
		{name: "text over 1 MiB", change: func(e *notify.Email) { e.Text = repeat("t", 1<<20+1) }, wantField: "Text", wantReason: "too long"},
		{name: "html over 1 MiB", change: func(e *notify.Email) { e.HTML = repeat("h", 1<<20+1) }, wantField: "HTML", wantReason: "too long"},
		{name: "NUL in text", change: func(e *notify.Email) { e.Text = "a\x00b" }, wantField: "Text", wantReason: "control character"},
		{name: "NUL in html", change: func(e *notify.Email) { e.HTML = "a\x00b" }, wantField: "HTML", wantReason: "control character"},
		{name: "escape in text", change: func(e *notify.Email) { e.Text = "a\x1bb" }, wantField: "Text", wantReason: "control character"},
		{name: "invalid UTF-8 in html", change: func(e *notify.Email) { e.HTML = "a\xffb" }, wantField: "HTML", wantReason: "invalid UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			msg := validEmail()
			tt.change(&msg)
			err := msg.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			wantInvalid(t, err, tt.wantField, tt.wantReason)
		})
	}
}

func params(n int) []notify.Parameter {
	out := make([]notify.Parameter, n)
	for i := range out {
		out[i] = notify.Parameter{Text: fmt.Sprintf("p%d", i)}
	}
	return out
}

func buttons(n int) []notify.URLButton {
	out := make([]notify.URLButton, n)
	for i := range out {
		out[i] = notify.URLButton{Index: i, Text: fmt.Sprintf("b%d", i)}
	}
	return out
}

func validTemplate() notify.Template {
	return notify.Template{To: "+5215512345678", Name: "sign_in_code", Language: "es_MX"}
}

func TestTemplate_Validate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		change     func(*notify.Template)
		wantField  string // empty: accepted
		wantReason string
	}{
		{name: "minimal", change: func(*notify.Template) {}},
		{name: "seven digits", change: func(m *notify.Template) { m.To = "+1234567" }},
		{name: "fifteen digits", change: func(m *notify.Template) { m.To = "+123456789012345" }},
		{name: "positional parameters and a button", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Text: "482913"}}
			m.Buttons = []notify.URLButton{{Index: 0, Text: "482913"}}
		}},
		{name: "named parameters", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "code", Text: "1"}, {Name: "minutes", Text: "10"}}
		}},
		{name: "100 parameters", change: func(m *notify.Template) { m.Body = params(100) }},
		{name: "4096 byte parameter", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Text: repeat("p", 4096)}} }},
		{name: "parameter with newline and non-ASCII", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Text: "línea 1\nlínea 2"}} }},
		{name: "10 buttons", change: func(m *notify.Template) { m.Buttons = buttons(10) }},
		{name: "2048 byte button text", change: func(m *notify.Template) { m.Buttons = []notify.URLButton{{Index: 9, Text: repeat("b", 2048)}} }},
		{name: "512 byte name", change: func(m *notify.Template) { m.Name = repeat("n", 512) }},
		{name: "32 byte language", change: func(m *notify.Template) { m.Language = repeat("l", 32) }},
		{name: "64 byte parameter name", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Name: repeat("n", 64), Text: "1"}} }},

		{name: "empty To", change: func(m *notify.Template) { m.To = "" }, wantField: "To", wantReason: "required"},
		{name: "six digits", change: func(m *notify.Template) { m.To = "+123456" }, wantField: "To", wantReason: "not E.164"},
		{name: "sixteen digits", change: func(m *notify.Template) { m.To = "+1234567890123456" }, wantField: "To", wantReason: "not E.164"},
		{name: "no plus", change: func(m *notify.Template) { m.To = "5215512345678" }, wantField: "To", wantReason: "not E.164"},
		{name: "leading zero", change: func(m *notify.Template) { m.To = "+0123456789" }, wantField: "To", wantReason: "not E.164"},
		{name: "spaces", change: func(m *notify.Template) { m.To = "+52 155 1234 5678" }, wantField: "To", wantReason: "not E.164"},
		{name: "hyphen", change: func(m *notify.Template) { m.To = "+52-1551234567" }, wantField: "To", wantReason: "not E.164"},
		{name: "trailing newline", change: func(m *notify.Template) { m.To = "+5215512345678\n" }, wantField: "To", wantReason: "not E.164"},
		{name: "non-ASCII digit", change: func(m *notify.Template) { m.To = "+٥215512345678" }, wantField: "To", wantReason: "not E.164"},
		{name: "plus only", change: func(m *notify.Template) { m.To = "+" }, wantField: "To", wantReason: "not E.164"},

		{name: "empty Name", change: func(m *notify.Template) { m.Name = "" }, wantField: "Name", wantReason: "required"},
		{name: "Name with space", change: func(m *notify.Template) { m.Name = "sign in" }, wantField: "Name", wantReason: "space"},
		{name: "Name with tab", change: func(m *notify.Template) { m.Name = "sign\tin" }, wantField: "Name", wantReason: "space"},
		{name: "Name with newline", change: func(m *notify.Template) { m.Name = "sign\nin" }, wantField: "Name", wantReason: "control character"},
		{name: "Name with NUL", change: func(m *notify.Template) { m.Name = "sign\x00in" }, wantField: "Name", wantReason: "control character"},
		{name: "513 byte Name", change: func(m *notify.Template) { m.Name = repeat("n", 513) }, wantField: "Name", wantReason: "too long"},
		{name: "empty Language", change: func(m *notify.Template) { m.Language = "" }, wantField: "Language", wantReason: "required"},
		{name: "Language with space", change: func(m *notify.Template) { m.Language = "es MX" }, wantField: "Language", wantReason: "space"},
		{name: "Language with tab", change: func(m *notify.Template) { m.Language = "es\tMX" }, wantField: "Language", wantReason: "space"},
		{name: "Language with newline", change: func(m *notify.Template) { m.Language = "es\nMX" }, wantField: "Language", wantReason: "control character"},
		{name: "33 byte Language", change: func(m *notify.Template) { m.Language = repeat("l", 33) }, wantField: "Language", wantReason: "too long"},

		{name: "101 parameters", change: func(m *notify.Template) { m.Body = params(101) }, wantField: "Body", wantReason: "too many"},
		{name: "empty parameter text", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Text: "a"}, {Text: ""}} }, wantField: "Body[1].Text", wantReason: "required"},
		{name: "4097 byte parameter", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Text: repeat("p", 4097)}} }, wantField: "Body[0].Text", wantReason: "too long"},
		{name: "parameter with invalid UTF-8", change: func(m *notify.Template) { m.Body = []notify.Parameter{{Text: "a\xff"}} }, wantField: "Body[0].Text", wantReason: "invalid UTF-8"},
		{name: "named then positional", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "a", Text: "1"}, {Text: "2"}}
		}, wantField: "Body[1].Name", wantReason: "mixed named and positional"},
		{name: "positional then named", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Text: "1"}, {Name: "b", Text: "2"}}
		}, wantField: "Body[1].Name", wantReason: "mixed named and positional"},
		{name: "duplicate name", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "a", Text: "1"}, {Name: "b", Text: "2"}, {Name: "a", Text: "3"}}
		}, wantField: "Body[2].Name", wantReason: "duplicate"},
		{name: "parameter name with space", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "a b", Text: "1"}}
		}, wantField: "Body[0].Name", wantReason: "space"},
		{name: "parameter name with newline", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "a\nb", Text: "1"}}
		}, wantField: "Body[0].Name", wantReason: "control character"},
		{name: "65 byte parameter name", change: func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: repeat("n", 65), Text: "1"}}
		}, wantField: "Body[0].Name", wantReason: "too long"},

		{name: "11 buttons", change: func(m *notify.Template) { m.Buttons = buttons(11) }, wantField: "Buttons", wantReason: "too many"},
		{name: "button index -1", change: func(m *notify.Template) { m.Buttons = []notify.URLButton{{Index: -1, Text: "a"}} }, wantField: "Buttons[0].Index", wantReason: "out of range"},
		{name: "button index 10", change: func(m *notify.Template) { m.Buttons = []notify.URLButton{{Index: 10, Text: "a"}} }, wantField: "Buttons[0].Index", wantReason: "out of range"},
		{name: "duplicate button index", change: func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 1, Text: "a"}, {Index: 1, Text: "b"}}
		}, wantField: "Buttons[1].Index", wantReason: "duplicate"},
		{name: "empty button text", change: func(m *notify.Template) { m.Buttons = []notify.URLButton{{Index: 0}} }, wantField: "Buttons[0].Text", wantReason: "required"},
		{name: "2049 byte button text", change: func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 0, Text: repeat("b", 2049)}}
		}, wantField: "Buttons[0].Text", wantReason: "too long"},
		{name: "button text with newline", change: func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 0, Text: "a\nb"}}
		}, wantField: "Buttons[0].Text", wantReason: "control character"},
		{name: "button text with invalid UTF-8", change: func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 0, Text: "a\xff"}}
		}, wantField: "Buttons[0].Text", wantReason: "invalid UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			msg := validTemplate()
			tt.change(&msg)
			err := msg.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			wantInvalid(t, err, tt.wantField, tt.wantReason)
		})
	}
}

// A refusal says where and why, never what: the value is a person's address, number or text.
func TestValidate_NeverHoldsTheValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveMarker string // appears in the offending value, and nowhere else
		giveErr    func() error
	}{
		{"address without a domain", "leak-me@", func() error { return notify.Address{Email: "leak-me@"}.Validate() }},
		{"two addresses", "leak-me@example.com", func() error { return notify.Address{Email: "leak-me@example.com, c@d.com"}.Validate() }},
		{"angle brackets", "leak-me@example.com", func() error { return notify.Address{Email: "<leak-me@example.com>"}.Validate() }},
		{"display name in address", "leak-me@example.com", func() error { return notify.Address{Email: "Leak <leak-me@example.com>"}.Validate() }},
		{"injected header", "leak-me@example.com", func() error {
			return notify.Address{Email: "a@b.com>\r\nBcc: leak-me@example.com"}.Validate()
		}},
		{"non-ASCII address", "leak-meñ", func() error { return notify.Address{Email: "leak-meñ@example.com"}.Validate() }},
		{"long address", "leak-me", func() error { return notify.Address{Email: "leak-me" + repeat("a", 70) + "@example.com"}.Validate() }},
		{"name with CRLF", "LeakName", func() error { return notify.Address{Name: "LeakName\r\nBcc: x", Email: "a@b.co"}.Validate() }},
		{"name too long", "LeakName", func() error { return notify.Address{Name: "LeakName" + repeat("n", 300), Email: "a@b.co"}.Validate() }},
		{"To address", "leak-me@example.com", func() error {
			return notify.Email{To: []notify.Address{{Email: "leak-me@example.com;"}}, Subject: "s", Text: "t"}.Validate()
		}},
		{"Cc name", "LeakName", func() error {
			return notify.Email{To: addrs(1), Cc: []notify.Address{{Name: "LeakName\n", Email: "a@b.co"}}, Subject: "s", Text: "t"}.Validate()
		}},
		{"subject with CRLF", "LeakSubject", func() error {
			return notify.Email{To: addrs(1), Subject: "LeakSubject\r\nBcc: x", Text: "t"}.Validate()
		}},
		{"subject too long", "LeakSubject", func() error {
			return notify.Email{To: addrs(1), Subject: "LeakSubject" + repeat("s", 600), Text: "t"}.Validate()
		}},
		{"subject with invalid UTF-8", "LeakSubject", func() error {
			return notify.Email{To: addrs(1), Subject: "LeakSubject\xff", Text: "t"}.Validate()
		}},
		{"body with NUL", "LeakBody", func() error {
			return notify.Email{To: addrs(1), Subject: "s", Text: "LeakBody\x00"}.Validate()
		}},
		{"html too long", "LeakBody", func() error {
			return notify.Email{To: addrs(1), Subject: "s", HTML: "LeakBody" + repeat("h", 1<<20)}.Validate()
		}},
		{"phone without plus", "5215599999999", func() error {
			return notify.Template{To: "5215599999999", Name: "n", Language: "es"}.Validate()
		}},
		{"phone with spaces", "5215599999999", func() error {
			return notify.Template{To: "+52 15599999999", Name: "n", Language: "es"}.Validate()
		}},
		{"phone too long", "5215599999999", func() error {
			return notify.Template{To: "+5215599999999123", Name: "n", Language: "es"}.Validate()
		}},
		{"template name with space", "leak name", func() error {
			return notify.Template{To: "+5215512345678", Name: "leak name", Language: "es"}.Validate()
		}},
		{"language with newline", "leaklang", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "leaklang\n"}.Validate()
		}},
		{"parameter too long", "leak-param", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es", Body: []notify.Parameter{{Text: "leak-param" + repeat("p", 4100)}}}.Validate()
		}},
		{"parameter with invalid UTF-8", "leak-param", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es", Body: []notify.Parameter{{Text: "leak-param\xff"}}}.Validate()
		}},
		{"duplicate parameter name", "leak_name", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es",
				Body: []notify.Parameter{{Name: "leak_name", Text: "1"}, {Name: "leak_name", Text: "2"}}}.Validate()
		}},
		{"mixed parameters", "leak_name", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es",
				Body: []notify.Parameter{{Text: "1"}, {Name: "leak_name", Text: "2"}}}.Validate()
		}},
		{"button text with newline", "leak-button", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es", Buttons: []notify.URLButton{{Index: 0, Text: "leak-button\n"}}}.Validate()
		}},
		{"button text too long", "leak-button", func() error {
			return notify.Template{To: "+5215512345678", Name: "n", Language: "es", Buttons: []notify.URLButton{{Index: 0, Text: "leak-button" + repeat("b", 2100)}}}.Validate()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.giveErr()
			if !fault.Is(err, notify.ErrInvalidMessage) {
				t.Fatalf("error = %v, want ErrInvalidMessage", err)
			}
			if strings.Contains(err.Error(), tt.giveMarker) {
				t.Errorf("Error() = %q holds the value %q", err.Error(), tt.giveMarker)
			}

			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("send failed", slog.Any("error", err))
			if line := buf.String(); strings.Contains(line, tt.giveMarker) {
				t.Errorf("log line = %s holds the value %q", line, tt.giveMarker)
			}
		})
	}
}
