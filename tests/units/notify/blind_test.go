package notify_test

// Blind tests: written from the package's public header (go doc), docs/ERRORS.md and
// docs/CONVENTIONS.md only, never from the code. Each test asserts what the header promises;
// a failure means the code and its documented contract disagree.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/notifytest"
)

// blindErrProvider is a failure a test hands to FailWith, of the module blind tests own.
var blindErrProvider = fault.Define(39901, fault.Unavailable, "Blind provider failure")

// blindReasons is the closed set doc.go names: "The reasons are required, too long, too many,
// control character, not an address, not ASCII, invalid UTF-8, not E.164, space, mixed named and
// positional, duplicate and out of range."
var blindReasons = map[string]bool{
	"required":                   true,
	"too long":                   true,
	"too many":                   true,
	"control character":          true,
	"not an address":             true,
	"not ASCII":                  true,
	"invalid UTF-8":              true,
	"not E.164":                  true,
	"space":                      true,
	"mixed named and positional": true,
	"duplicate":                  true,
	"out of range":               true,
}

// blindLogged is what a JSON slog line holds for an error: the fault's object.
func blindLogged(t *testing.T, err error) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("blind", "err", err)
	var line struct {
		Err map[string]any `json:"err"`
	}
	if jerr := json.Unmarshal(buf.Bytes(), &line); jerr != nil {
		t.Fatalf("the slog line is not JSON: %v\n%s", jerr, buf.String())
	}
	if line.Err == nil {
		t.Fatalf("the slog line has no err object: %s", buf.String())
	}
	return line.Err
}

// blindWant is one expected ErrInvalidMessage. field is exact unless prefix is set; reason is
// exact when the header ties it to the input, oneOf lists the acceptable words when it does not
// say which of a few applies, and both empty means any word of the closed set.
type blindWant struct {
	field  string
	prefix bool
	reason string
	oneOf  []string
}

// blindCheck asserts err is one ErrInvalidMessage carrying exactly the two pairs field and
// reason ("The fault carries two pairs and never the value").
func blindCheck(t *testing.T, err error, w blindWant) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil, want ErrInvalidMessage at %q", w.field)
	}
	if got := fault.CodeOf(err); got != notify.ErrInvalidMessage {
		t.Fatalf("code = %v, want %v (err %v)", got, notify.ErrInvalidMessage, err)
	}
	obj := blindLogged(t, err)
	var keys []string
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"code", "field", "message", "reason"}) {
		t.Errorf("logged keys = %v, want exactly the two pairs field and reason (err %v)", keys, err)
	}
	field, _ := obj["field"].(string)
	reason, _ := obj["reason"].(string)
	switch {
	case w.prefix && !strings.HasPrefix(field, w.field):
		t.Errorf("field = %q, want a path under %q (reason %q)", field, w.field, reason)
	case !w.prefix && field != w.field:
		t.Errorf("field = %q, want %q (reason %q)", field, w.field, reason)
	}
	if !blindReasons[reason] {
		t.Errorf("reason = %q, not a word of the closed set", reason)
	}
	if w.reason != "" && reason != w.reason {
		t.Errorf("reason = %q, want %q (field %q)", reason, w.reason, field)
	}
	if len(w.oneOf) > 0 && !slices.Contains(w.oneOf, reason) {
		t.Errorf("reason = %q, want one of %q (field %q)", reason, w.oneOf, field)
	}
}

// blindObserve is for an input the header names a reason for but does not promise to refuse:
// an acceptance is logged, a refusal must still be well formed.
func blindObserve(t *testing.T, err error, fieldPrefix string) {
	t.Helper()
	if err == nil {
		t.Logf("observation: accepted (the header does not promise a refusal here)")
		return
	}
	blindCheck(t, err, blindWant{field: fieldPrefix, prefix: true})
	t.Logf("observation: refused: %v", err)
}

func blindPairsOf(t *testing.T, err error) (field, reason string) {
	t.Helper()
	obj := blindLogged(t, err)
	field, _ = obj["field"].(string)
	reason, _ = obj["reason"].(string)
	return field, reason
}

// blindEmail is a valid email with every field set, two To and three Cc, so the header's
// examples To[1] and Cc[2] exist.
func blindEmail() notify.Email {
	return notify.Email{
		From: notify.Address{Name: "Ana Pérez", Email: "ana@example.com"},
		To: []notify.Address{
			{Name: "Luis", Email: "luis@example.com"},
			{Email: "eva@example.com"},
		},
		Cc: []notify.Address{
			{Email: "c0@example.com"},
			{Email: "c1@example.com"},
			{Name: "Carla", Email: "c2@example.com"},
		},
		ReplyTo: notify.Address{Name: "Soporte", Email: "reply@example.com"},
		Subject: "Welcome",
		Text:    "Hello",
		HTML:    "<p>Hello</p>",
	}
}

func blindTemplate() notify.Template {
	return notify.Template{
		To:       "+5215512345678",
		Name:     "welcome",
		Language: "es_MX",
		Body:     []notify.Parameter{{Text: "Ana"}, {Text: "42"}},
		Buttons:  []notify.URLButton{{Index: 0, Text: "abc123"}},
	}
}

func blindAddresses(prefix string, n int) []notify.Address {
	out := make([]notify.Address, n)
	for i := range out {
		out[i] = notify.Address{Email: fmt.Sprintf("%s%d@example.com", prefix, i)}
	}
	return out
}

const (
	blindBadEmail   = "not-an-address"
	blindBadName    = "Ana\r\nBcc: eve@example.com"
	blindBadSubject = "Hi\r\nBcc: eve@example.com"
	blindBadUTF8    = "Hola \xff\xfe"
)

// TestBlindFaultCodes checks the twelve codes of module 912 as the VARIABLES block defines them,
// and which are expected ("ErrInvalidMessage and ErrCanceled have expected kinds ...
// ErrInvalidConfig has one too ... Every provider outcome has an unexpected kind").
func TestBlindFaultCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		code     fault.Code
		number   int
		kind     fault.Code
		message  string
		expected bool
	}{
		{"ErrInvalidMessage", notify.ErrInvalidMessage, 91201, fault.InvalidArgument, "The message is invalid", true},
		{"ErrInvalidConfig", notify.ErrInvalidConfig, 91202, fault.InvalidArgument, "Invalid notify setting", true},
		{"ErrCanceled", notify.ErrCanceled, 91203, fault.Canceled, "Sending was canceled", true},
		{"ErrTimeout", notify.ErrTimeout, 91204, fault.DeadlineExceeded, "Sending timed out", false},
		{"ErrUnavailable", notify.ErrUnavailable, 91205, fault.Unavailable, "The message service is unavailable", false},
		{"ErrRateLimited", notify.ErrRateLimited, 91206, fault.Unavailable, "The message service is limiting the rate", false},
		{"ErrUnauthorized", notify.ErrUnauthorized, 91207, fault.Internal, "The message service refused the credentials", false},
		{"ErrRecipientRefused", notify.ErrRecipientRefused, 91208, fault.Internal, "The message service refused a recipient", false},
		{"ErrRejected", notify.ErrRejected, 91209, fault.Internal, "The message service refused the message", false},
		{"ErrTLS", notify.ErrTLS, 91210, fault.Internal, "Cannot secure the connection to the message service", false},
		{"ErrProtocol", notify.ErrProtocol, 91211, fault.Internal, "The message service answered unexpectedly", false},
		{"ErrMaybeSent", notify.ErrMaybeSent, 91212, fault.Unavailable, "The message may have been sent", false},
	}
	seen := map[fault.Code]string{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.code.Number(); got != tt.number {
				t.Errorf("Number = %d, want %d", got, tt.number)
			}
			if got := tt.code.Number() / 100; got != 912 {
				t.Errorf("module = %d, want 912", got)
			}
			if got := tt.code.Kind(); got != tt.kind {
				t.Errorf("Kind = %v, want %v", got, tt.kind)
			}
			if got := tt.code.Message(); got != tt.message {
				t.Errorf("Message = %q, want %q", got, tt.message)
			}
			if got := tt.code.Expected(); got != tt.expected {
				t.Errorf("Expected = %v, want %v", got, tt.expected)
			}
		})
		if prev, ok := seen[tt.code]; ok {
			t.Errorf("%s and %s are the same code", prev, tt.name)
		}
		seen[tt.code] = tt.name
	}
}

// TestBlindAddressValidateAccepts: "Address is a mailbox: an optional display name and an ASCII
// address local@domain"; the Name "Ana Pérez" is "encoded per RFC 2047 when needed".
func TestBlindAddressValidateAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		addr notify.Address
	}{
		{"email alone", notify.Address{Email: "ana@example.com"}},
		{"the header's name", notify.Address{Name: "Ana Pérez", Email: "ana@example.com"}},
		{"name with a comma", notify.Address{Name: "Pérez, Ana", Email: "ana@example.com"}},
		{"name with an apostrophe", notify.Address{Name: "Seán O'Brien", Email: "sean@example.ie"}},
		{"dots, plus and subdomain", notify.Address{Email: "ana.perez+news@mail.example.co"}},
		{"digits and hyphen", notify.Address{Email: "a-1@ex-ample.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.addr.Validate(); err != nil {
				t.Errorf("Validate(%+v) = %v, want nil", tt.addr, err)
			}
		})
	}
}

// TestBlindAddressValidateRefuses: "Validate checks the address ... Email first, then Name.
// A failure names the field as Email or Name."
func TestBlindAddressValidateRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		addr notify.Address
		want blindWant
	}{
		{"zero address", notify.Address{}, blindWant{field: "Email", reason: "required"}},
		{"name without email", notify.Address{Name: "Ana"}, blindWant{field: "Email", reason: "required"}},
		{"no at sign", notify.Address{Email: "ana.example.com"}, blindWant{field: "Email", reason: "not an address"}},
		{"no domain", notify.Address{Email: "ana@"}, blindWant{field: "Email", oneOf: []string{"not an address"}}},
		{"no local part", notify.Address{Email: "@example.com"}, blindWant{field: "Email", oneOf: []string{"not an address"}}},
		{"two at signs", notify.Address{Email: "ana@b@example.com"}, blindWant{field: "Email", oneOf: []string{"not an address"}}},
		{"display form in Email", notify.Address{Email: "Ana <ana@example.com>"}, blindWant{field: "Email", oneOf: []string{"not an address", "space"}}},
		{"non-ASCII domain", notify.Address{Email: "ana@exámple.com"}, blindWant{field: "Email", oneOf: []string{"not ASCII", "not an address"}}},
		{"non-ASCII local", notify.Address{Email: "año@example.com"}, blindWant{field: "Email", oneOf: []string{"not ASCII", "not an address"}}},
		{"invalid UTF-8", notify.Address{Email: "an\xffa@example.com"}, blindWant{field: "Email", oneOf: []string{"invalid UTF-8", "not ASCII", "not an address"}}},
		{"CRLF header injection", notify.Address{Email: "ana@example.com\r\nBcc:eve@example.com"}, blindWant{field: "Email", oneOf: []string{"control character", "not an address"}}},
		{"NUL", notify.Address{Email: "ana\x00@example.com"}, blindWant{field: "Email", oneOf: []string{"control character", "not an address"}}},
		{"space", notify.Address{Email: "ana perez@example.com"}, blindWant{field: "Email", oneOf: []string{"space", "not an address"}}},
		{"name CRLF", notify.Address{Name: blindBadName, Email: "ana@example.com"}, blindWant{field: "Name", reason: "control character"}},
		{"name NUL", notify.Address{Name: "Ana\x00", Email: "ana@example.com"}, blindWant{field: "Name", reason: "control character"}},
		{"name invalid UTF-8", notify.Address{Name: blindBadUTF8, Email: "ana@example.com"}, blindWant{field: "Name", reason: "invalid UTF-8"}},
		{"email before name", notify.Address{Name: blindBadName, Email: blindBadEmail}, blindWant{field: "Email", reason: "not an address"}},
		{"email before name, required", notify.Address{Name: blindBadUTF8}, blindWant{field: "Email", reason: "required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			blindCheck(t, tt.addr.Validate(), tt.want)
		})
	}
}

// TestBlindAddressValidateObservations covers inputs the header names reasons for ("too long")
// without stating a limit.
func TestBlindAddressValidateObservations(t *testing.T) {
	t.Parallel()
	t.Run("email of 400 bytes", func(t *testing.T) {
		blindObserve(t, notify.Address{Email: strings.Repeat("a", 400) + "@example.com"}.Validate(), "Email")
	})
	t.Run("name of 100 KiB", func(t *testing.T) {
		blindObserve(t, notify.Address{Name: strings.Repeat("n", 100<<10), Email: "ana@example.com"}.Validate(), "Name")
	})
	t.Run("name with a tab", func(t *testing.T) {
		blindObserve(t, notify.Address{Name: "Ana\tPérez", Email: "ana@example.com"}.Validate(), "Name")
	})
}

// TestBlindEmailValidateAccepts: "From is optional: zero means the driver's configured sender",
// "ReplyTo Address // zero: none", "Text, HTML or both".
func TestBlindEmailValidateAccepts(t *testing.T) {
	t.Parallel()
	minimal := func() notify.Email {
		return notify.Email{To: []notify.Address{{Email: "ana@example.com"}}, Subject: "Welcome", Text: "Hello"}
	}
	tests := []struct {
		name string
		msg  func() notify.Email
	}{
		{"every field", blindEmail},
		{"the header's example", func() notify.Email {
			return notify.Email{To: []notify.Address{{Name: "Ana", Email: "ana@example.com"}}, Subject: "Welcome", Text: "Hello Ana"}
		}},
		{"zero From and ReplyTo", minimal},
		{"HTML only", func() notify.Email { m := minimal(); m.Text = ""; m.HTML = "<p>Hello</p>"; return m }},
		{"Text and HTML", func() notify.Email { m := minimal(); m.HTML = "<p>Hello</p>"; return m }},
		{"multi-line text", func() notify.Email { m := minimal(); m.Text = "Line one\nLine two\r\nLine three\n"; return m }},
		{"non-ASCII text", func() notify.Email { m := minimal(); m.Text = "Hola, ¿cómo estás? Ñandú 😀"; return m }},
		{"non-ASCII HTML", func() notify.Email { m := minimal(); m.Text = ""; m.HTML = "<p>Contraseña olvidada</p>\n"; return m }},
		{"Cc without From", func() notify.Email { m := minimal(); m.Cc = []notify.Address{{Email: "cc@example.com"}}; return m }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.msg().Validate(); err != nil {
				t.Errorf("Validate = %v, want nil", err)
			}
		})
	}
}

// TestBlindEmailValidateRefuses checks each failure alone, at the path the header spells:
// "To[1].Email, Subject ... Email.Validate prefixes the address's own path (From.Email, Cc[2].Name)
// ... A message with neither Text nor HTML is named at Text."
func TestBlindEmailValidateRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*notify.Email)
		want   blindWant
	}{
		{"nil To", func(m *notify.Email) { m.To = nil }, blindWant{field: "To", reason: "required"}},
		{"empty To", func(m *notify.Email) { m.To = []notify.Address{} }, blindWant{field: "To", reason: "required"}},
		{"neither Text nor HTML", func(m *notify.Email) { m.Text, m.HTML = "", "" }, blindWant{field: "Text", reason: "required"}},
		{"From name only", func(m *notify.Email) { m.From = notify.Address{Name: "Ana"} }, blindWant{field: "From.Email", reason: "required"}},
		{"From bad email", func(m *notify.Email) { m.From.Email = blindBadEmail }, blindWant{field: "From.Email", reason: "not an address"}},
		{"From bad name", func(m *notify.Email) { m.From.Name = blindBadName }, blindWant{field: "From.Name", reason: "control character"}},
		{"To[0] zero", func(m *notify.Email) { m.To[0] = notify.Address{} }, blindWant{field: "To[0].Email", reason: "required"}},
		{"To[1] bad email", func(m *notify.Email) { m.To[1].Email = blindBadEmail }, blindWant{field: "To[1].Email", reason: "not an address"}},
		{"Cc[2] bad name", func(m *notify.Email) { m.Cc[2].Name = blindBadName }, blindWant{field: "Cc[2].Name", reason: "control character"}},
		{"Cc[0] zero", func(m *notify.Email) { m.Cc[0] = notify.Address{} }, blindWant{field: "Cc[0].Email", reason: "required"}},
		{"ReplyTo name only", func(m *notify.Email) { m.ReplyTo = notify.Address{Name: "Soporte"} }, blindWant{field: "ReplyTo.Email", reason: "required"}},
		{"ReplyTo bad email", func(m *notify.Email) { m.ReplyTo.Email = blindBadEmail }, blindWant{field: "ReplyTo.Email", reason: "not an address"}},
		{"Subject CRLF", func(m *notify.Email) { m.Subject = blindBadSubject }, blindWant{field: "Subject", reason: "control character"}},
		{"Subject invalid UTF-8", func(m *notify.Email) { m.Subject = blindBadUTF8 }, blindWant{field: "Subject", oneOf: []string{"invalid UTF-8", "not ASCII"}}},
		{"Text invalid UTF-8", func(m *notify.Email) { m.Text = blindBadUTF8 }, blindWant{field: "Text", reason: "invalid UTF-8"}},
		{"HTML invalid UTF-8", func(m *notify.Email) { m.HTML = blindBadUTF8 }, blindWant{field: "HTML", reason: "invalid UTF-8"}},
		{"HTML invalid UTF-8 without Text", func(m *notify.Email) { m.Text = ""; m.HTML = blindBadUTF8 }, blindWant{field: "HTML", reason: "invalid UTF-8"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindEmail()
			tt.change(&m)
			blindCheck(t, m.Validate(), tt.want)
		})
	}
}

// TestBlindEmailValidateObservations: reasons the header names without a stated limit or field.
func TestBlindEmailValidateObservations(t *testing.T) {
	t.Parallel()
	t.Run("Spanish subject", func(t *testing.T) {
		m := blindEmail()
		m.Subject = "Restablece tu contraseña, Ana Pérez"
		if err := m.Validate(); err != nil {
			t.Logf("observation: a non-ASCII Subject is refused: %v", err)
		}
	})
	t.Run("subject of 100 KiB", func(t *testing.T) {
		m := blindEmail()
		m.Subject = strings.Repeat("s", 100<<10)
		blindObserve(t, m.Validate(), "Subject")
	})
	t.Run("text with NUL", func(t *testing.T) {
		m := blindEmail()
		m.Text = "a\x00b"
		blindObserve(t, m.Validate(), "Text")
	})
	t.Run("same address twice in To", func(t *testing.T) {
		m := blindEmail()
		m.To[1] = m.To[0]
		blindObserve(t, m.Validate(), "To")
	})
	t.Run("same address in To and Cc", func(t *testing.T) {
		m := blindEmail()
		m.Cc[0] = m.To[0]
		err := m.Validate()
		if err != nil {
			blindCheck(t, err, blindWant{field: "Cc", prefix: true})
		}
		t.Logf("observation: %v", err)
	})
}

// TestBlindEmailValidateOrder: "naming the first field that fails ... in the order of the struct's
// fields, except that the recipient counts come before any address and an address's Email comes
// before its Name." Every case holds two failures; the earlier must be named.
func TestBlindEmailValidateOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*notify.Email)
		want   blindWant
	}{
		{"From before To", func(m *notify.Email) { m.From.Email = blindBadEmail; m.To[0].Email = blindBadEmail },
			blindWant{field: "From.Email", reason: "not an address"}},
		{"To before Cc", func(m *notify.Email) { m.To[1].Name = blindBadName; m.Cc[0].Email = blindBadEmail },
			blindWant{field: "To[1].Name", reason: "control character"}},
		{"To[0] before To[1]", func(m *notify.Email) { m.To[0].Name = blindBadName; m.To[1].Email = blindBadEmail },
			blindWant{field: "To[0].Name", reason: "control character"}},
		{"Cc[1] before Cc[2]", func(m *notify.Email) { m.Cc[1].Name = blindBadName; m.Cc[2].Email = blindBadEmail },
			blindWant{field: "Cc[1].Name", reason: "control character"}},
		{"Cc before ReplyTo", func(m *notify.Email) { m.Cc[2].Email = blindBadEmail; m.ReplyTo.Email = blindBadEmail },
			blindWant{field: "Cc[2].Email", reason: "not an address"}},
		{"ReplyTo before Subject", func(m *notify.Email) { m.ReplyTo.Name = blindBadName; m.Subject = blindBadSubject },
			blindWant{field: "ReplyTo.Name", reason: "control character"}},
		{"Subject before Text", func(m *notify.Email) { m.Subject = blindBadSubject; m.Text = blindBadUTF8 },
			blindWant{field: "Subject", reason: "control character"}},
		{"Subject before a missing body", func(m *notify.Email) { m.Subject = blindBadSubject; m.Text, m.HTML = "", "" },
			blindWant{field: "Subject", reason: "control character"}},
		{"Text before HTML", func(m *notify.Email) { m.Text = blindBadUTF8; m.HTML = blindBadUTF8 },
			blindWant{field: "Text", reason: "invalid UTF-8"}},
		{"Email before Name in From", func(m *notify.Email) { m.From = notify.Address{Name: blindBadName, Email: blindBadEmail} },
			blindWant{field: "From.Email", reason: "not an address"}},
		{"Email before Name in Cc[2]", func(m *notify.Email) { m.Cc[2] = notify.Address{Name: blindBadName, Email: blindBadEmail} },
			blindWant{field: "Cc[2].Email", reason: "not an address"}},
		{"Email before Name in ReplyTo, required", func(m *notify.Email) { m.ReplyTo = notify.Address{Name: blindBadName} },
			blindWant{field: "ReplyTo.Email", reason: "required"}},
		// "at least one" To is a recipient count, so it comes before the From address.
		{"To count before From", func(m *notify.Email) { m.From.Email = blindBadEmail; m.To = nil },
			blindWant{field: "To", reason: "required"}},
		{"To count before Cc addresses", func(m *notify.Email) { m.To = nil; m.Cc[0].Email = blindBadEmail },
			blindWant{field: "To", reason: "required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindEmail()
			tt.change(&m)
			blindCheck(t, m.Validate(), tt.want)
		})
	}
}

// TestBlindEmailValidateNamesAddressPath: "Address.Validate names Email or Name alone;
// Email.Validate prefixes the address's own path (From.Email, Cc[2].Name)", and an Email "checks
// each of its own" addresses as Address.Validate does: same reason, prefixed path.
func TestBlindEmailValidateNamesAddressPath(t *testing.T) {
	t.Parallel()
	bad := []struct {
		name string
		addr notify.Address
	}{
		{"name only", notify.Address{Name: "Ana"}},
		{"no at sign", notify.Address{Email: blindBadEmail}},
		{"non-ASCII", notify.Address{Email: "año@example.com"}},
		{"CRLF in email", notify.Address{Email: "ana@example.com\r\nBcc:eve@example.com"}},
		{"space in email", notify.Address{Email: "ana perez@example.com"}},
		{"invalid UTF-8 email", notify.Address{Email: "an\xffa@example.com"}},
		{"CRLF in name", notify.Address{Name: blindBadName, Email: "ana@example.com"}},
		{"invalid UTF-8 name", notify.Address{Name: blindBadUTF8, Email: "ana@example.com"}},
		{"both bad", notify.Address{Name: blindBadName, Email: blindBadEmail}},
	}
	places := []struct {
		name   string
		prefix string
		put    func(*notify.Email, notify.Address)
	}{
		{"From", "From.", func(m *notify.Email, a notify.Address) { m.From = a }},
		{"To[1]", "To[1].", func(m *notify.Email, a notify.Address) { m.To[1] = a }},
		{"Cc[2]", "Cc[2].", func(m *notify.Email, a notify.Address) { m.Cc[2] = a }},
		{"ReplyTo", "ReplyTo.", func(m *notify.Email, a notify.Address) { m.ReplyTo = a }},
	}
	for _, b := range bad {
		t.Run(b.name, func(t *testing.T) {
			aerr := b.addr.Validate()
			if aerr == nil {
				t.Fatalf("Address.Validate(%q) = nil, want a refusal", b.addr)
			}
			field, reason := blindPairsOf(t, aerr)
			if field != "Email" && field != "Name" {
				t.Fatalf("Address.Validate names %q, want Email or Name alone", field)
			}
			for _, p := range places {
				t.Run(p.name, func(t *testing.T) {
					m := blindEmail()
					p.put(&m, b.addr)
					blindCheck(t, m.Validate(), blindWant{field: p.prefix + field, reason: reason})
				})
			}
		})
	}
}

// blindRecipientLimit finds the largest valid To count L: the header promises a limit ("Too many
// recipients is named at To") without stating it.
func blindRecipientLimit(t *testing.T) int {
	t.Helper()
	const ceiling = 1 << 14
	try := func(n int) error {
		return notify.Email{To: blindAddresses("to", n), Subject: "S", Text: "T"}.Validate()
	}
	if err := try(1); err != nil {
		t.Fatalf("one recipient refused: %v", err)
	}
	hi := 2
	for ; hi <= ceiling; hi *= 2 {
		if err := try(hi); err != nil {
			blindCheck(t, err, blindWant{field: "To", reason: "too many"})
			break
		}
	}
	if hi > ceiling {
		t.Fatalf("%d recipients are accepted; the header promises a recipient limit (too many)", ceiling)
	}
	lo := hi / 2
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		if try(mid) == nil {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// TestBlindEmailRecipientLimit: "Too many recipients is named at To, or at Cc when To alone is
// within the limit", and "the recipient counts come before any address". The limit is one
// limit on To and Cc together: Cc is named only once To alone fits.
func TestBlindEmailRecipientLimit(t *testing.T) {
	t.Parallel()
	limit := blindRecipientLimit(t)
	t.Logf("recipient limit found: %d", limit)
	if limit < 2 {
		t.Fatalf("limit %d leaves no room for a Cc", limit)
	}
	build := func(to, cc int) notify.Email {
		return notify.Email{To: blindAddresses("to", to), Cc: blindAddresses("cc", cc), Subject: "S", Text: "T"}
	}
	tests := []struct {
		name   string
		msg    func() notify.Email
		want   *blindWant
		reason string
	}{
		{"To at the limit", func() notify.Email { return build(limit, 0) }, nil, ""},
		{"To and Cc at the limit", func() notify.Email { return build(1, limit-1) }, nil, ""},
		{"To over the limit", func() notify.Email { return build(limit+1, 0) },
			&blindWant{field: "To", reason: "too many"}, ""},
		{"To and Cc over the limit", func() notify.Email { return build(limit, 1) },
			&blindWant{field: "Cc", reason: "too many"}, ""},
		{"one To, Cc fills past the limit", func() notify.Email { return build(1, limit) },
			&blindWant{field: "Cc", reason: "too many"}, ""},
		{"both over the limit alone", func() notify.Email { return build(limit+1, limit+1) },
			&blindWant{field: "To", reason: "too many"}, ""},
		{"To count before From and To addresses", func() notify.Email {
			m := build(limit+1, 0)
			m.From.Email = blindBadEmail
			m.To[0].Email = blindBadEmail
			return m
		}, &blindWant{field: "To", reason: "too many"}, ""},
		{"Cc count before From, To and Cc addresses", func() notify.Email {
			m := build(limit, 1)
			m.From.Email = blindBadEmail
			m.To[0] = notify.Address{Name: blindBadName}
			m.Cc[0].Email = blindBadEmail
			return m
		}, &blindWant{field: "Cc", reason: "too many"}, ""},
		{"To count before To addresses", func() notify.Email {
			m := build(limit+1, 0)
			m.To[0].Email = blindBadEmail
			m.To[1] = notify.Address{Name: blindBadName}
			return m
		}, &blindWant{field: "To", reason: "too many"}, ""},
		{"Cc count before To and Cc addresses", func() notify.Email {
			m := build(limit, 1)
			m.To[0] = notify.Address{Name: blindBadName}
			m.Cc[0].Email = blindBadEmail
			return m
		}, &blindWant{field: "Cc", reason: "too many"}, ""},
		{"Cc count before a later Subject", func() notify.Email {
			m := build(limit, 1)
			m.Subject = blindBadSubject
			return m
		}, &blindWant{field: "Cc", reason: "too many"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.msg().Validate()
			if tt.want == nil {
				if err != nil {
					t.Fatalf("Validate = %v, want nil", err)
				}
				return
			}
			blindCheck(t, err, *tt.want)
		})
	}
}

// TestBlindTemplateValidateAccepts: the header's own values ("+5215512345678", "es_MX", "en_US"),
// an authentication template ("its code goes here, at index 0, and also in Body"), and named
// parameters Meta may allow ("Meta's own rules are not repeated here (placeholder counts, the
// characters of a parameter's name)").
func TestBlindTemplateValidateAccepts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		msg  notify.Template
	}{
		{"every field", blindTemplate()},
		{"no parameters", notify.Template{To: "+5215512345678", Name: "hello_world", Language: "en_US"}},
		{"named parameters", notify.Template{To: "+5215512345678", Name: "order", Language: "es_MX",
			Body: []notify.Parameter{{Name: "first_name", Text: "Ana"}, {Name: "order_id", Text: "A-1"}}}},
		{"authentication template", notify.Template{To: "+14155550123", Name: "auth_code", Language: "en_US",
			Body: []notify.Parameter{{Text: "123456"}}, Buttons: []notify.URLButton{{Index: 0, Text: "123456"}}}},
		{"two URL buttons", notify.Template{To: "+34600000000", Name: "links", Language: "es",
			Buttons: []notify.URLButton{{Index: 0, Text: "a"}, {Index: 1, Text: "b"}}}},
		{"non-ASCII parameter", notify.Template{To: "+5215512345678", Name: "welcome", Language: "es_MX",
			Body: []notify.Parameter{{Text: "José Pérez Ñúñez"}}}},
		{"parameter name Meta may refuse", notify.Template{To: "+5215512345678", Name: "welcome", Language: "es_MX",
			Body: []notify.Parameter{{Name: "Customer-Name", Text: "Ana"}}}},
		{"placeholder count unchecked", notify.Template{To: "+5215512345678", Name: "welcome", Language: "es_MX",
			Body: []notify.Parameter{{Text: "1"}, {Text: "2"}, {Text: "3"}, {Text: "4"}, {Text: "5"}, {Text: "6"}, {Text: "7"}}}},
		{"longest E.164", notify.Template{To: "+123456789012345", Name: "welcome", Language: "es_MX"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.msg.Validate(); err != nil {
				t.Errorf("Validate = %v, want nil", err)
			}
		})
	}
}

// TestBlindTemplateValidateRefuses: "To string // recipient in E.164", the required name and
// language, "All the parameters of a template are positional, or all are named", "URLButton fills
// the dynamic suffix of the URL button at Index (0-based)", and the example path Buttons[0].Text.
func TestBlindTemplateValidateRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*notify.Template)
		want   blindWant
	}{
		{"no To", func(m *notify.Template) { m.To = "" }, blindWant{field: "To", reason: "required"}},
		{"To without plus", func(m *notify.Template) { m.To = "5215512345678" }, blindWant{field: "To", reason: "not E.164"}},
		{"To plus alone", func(m *notify.Template) { m.To = "+" }, blindWant{field: "To", reason: "not E.164"}},
		{"To with letters", func(m *notify.Template) { m.To = "+52155abc5678" }, blindWant{field: "To", reason: "not E.164"}},
		{"To with hyphens", func(m *notify.Template) { m.To = "+52-155-1234-5678" }, blindWant{field: "To", reason: "not E.164"}},
		{"To leading zero", func(m *notify.Template) { m.To = "+0155123456" }, blindWant{field: "To", reason: "not E.164"}},
		{"To with a space", func(m *notify.Template) { m.To = "+52 15512345678" }, blindWant{field: "To", oneOf: []string{"space", "not E.164"}}},
		{"To of 16 digits", func(m *notify.Template) { m.To = "+1234567890123456" }, blindWant{field: "To", oneOf: []string{"not E.164", "too long"}}},
		{"To with Arabic-Indic digits", func(m *notify.Template) { m.To = "+٥٢١٥٥١٢٣٤٥" }, blindWant{field: "To", oneOf: []string{"not E.164", "not ASCII"}}},
		{"To with a newline", func(m *notify.Template) { m.To = "+5215512345678\n" }, blindWant{field: "To", oneOf: []string{"control character", "not E.164"}}},
		{"no Name", func(m *notify.Template) { m.Name = "" }, blindWant{field: "Name", reason: "required"}},
		{"no Language", func(m *notify.Template) { m.Language = "" }, blindWant{field: "Language", reason: "required"}},
		{"positional then named", func(m *notify.Template) { m.Body = []notify.Parameter{{Text: "a"}, {Name: "b", Text: "b"}} },
			blindWant{field: "Body", prefix: true, reason: "mixed named and positional"}},
		{"named then positional", func(m *notify.Template) { m.Body = []notify.Parameter{{Name: "a", Text: "a"}, {Text: "b"}} },
			blindWant{field: "Body", prefix: true, reason: "mixed named and positional"}},
		{"empty parameter text", func(m *notify.Template) { m.Body[1].Text = "" },
			blindWant{field: "Body[1]", prefix: true}},
		{"invalid UTF-8 parameter", func(m *notify.Template) { m.Body[0].Text = blindBadUTF8 },
			blindWant{field: "Body[0].Text", reason: "invalid UTF-8"}},
		{"negative button index", func(m *notify.Template) { m.Buttons[0].Index = -1 },
			blindWant{field: "Buttons[0]", prefix: true, reason: "out of range"}},
		{"empty button text", func(m *notify.Template) { m.Buttons[0].Text = "" },
			blindWant{field: "Buttons[0].Text"}},
		{"second button empty text", func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 0, Text: "a"}, {Index: 1, Text: ""}}
		}, blindWant{field: "Buttons[1].Text"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindTemplate()
			tt.change(&m)
			blindCheck(t, m.Validate(), tt.want)
		})
	}
}

// TestBlindTemplateValidateObservations: reasons the header names (duplicate, too many, too long,
// space, out of range) without saying which template field they apply to.
func TestBlindTemplateValidateObservations(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*notify.Template)
		prefix string
	}{
		{"duplicate parameter name", func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "a", Text: "1"}, {Name: "a", Text: "2"}}
		}, "Body"},
		{"duplicate button index", func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: 0, Text: "a"}, {Index: 0, Text: "b"}}
		}, "Buttons"},
		{"button index 1000", func(m *notify.Template) { m.Buttons[0].Index = 1000 }, "Buttons[0]"},
		{"1000 parameters", func(m *notify.Template) {
			m.Body = make([]notify.Parameter, 1000)
			for i := range m.Body {
				m.Body[i].Text = "x"
			}
		}, "Body"},
		{"parameter of 100 KiB", func(m *notify.Template) { m.Body[0].Text = strings.Repeat("p", 100<<10) }, "Body[0]"},
		{"parameter with a newline", func(m *notify.Template) { m.Body[0].Text = "a\nb" }, "Body[0]"},
		{"name with a space", func(m *notify.Template) { m.Name = "my template" }, "Name"},
		{"name with a newline", func(m *notify.Template) { m.Name = "welcome\n" }, "Name"},
		{"language with a space", func(m *notify.Template) { m.Language = "es MX" }, "Language"},
		{"parameter name with a space", func(m *notify.Template) {
			m.Body = []notify.Parameter{{Name: "first name", Text: "Ana"}}
		}, "Body[0]"},
		{"button text with a space", func(m *notify.Template) { m.Buttons[0].Text = "a b" }, "Buttons[0]"},
		{"two-digit number", func(m *notify.Template) { m.To = "+12" }, "To"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindTemplate()
			tt.change(&m)
			blindObserve(t, m.Validate(), tt.prefix)
		})
	}
}

// TestBlindTemplateValidateOrder: "naming the first field that fails, in the order of the
// struct's fields" (To, Name, Language, Body, Buttons; a list's elements in index order).
func TestBlindTemplateValidateOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		change func(*notify.Template)
		want   blindWant
	}{
		{"To before Name", func(m *notify.Template) { m.To = "5215512345678"; m.Name = "" },
			blindWant{field: "To", reason: "not E.164"}},
		{"Name before Language", func(m *notify.Template) { m.Name = ""; m.Language = "" },
			blindWant{field: "Name", reason: "required"}},
		{"Language before Body", func(m *notify.Template) {
			m.Language = ""
			m.Body = []notify.Parameter{{Text: "a"}, {Name: "b", Text: "b"}}
		}, blindWant{field: "Language", reason: "required"}},
		{"Body before Buttons", func(m *notify.Template) {
			m.Body[0].Text = blindBadUTF8
			m.Buttons[0].Index = -1
		}, blindWant{field: "Body[0].Text", reason: "invalid UTF-8"}},
		{"Body[0] before Body[1]", func(m *notify.Template) { m.Body[0].Text = blindBadUTF8; m.Body[1].Text = "" },
			blindWant{field: "Body[0].Text", reason: "invalid UTF-8"}},
		{"Buttons[0] before Buttons[1]", func(m *notify.Template) {
			m.Buttons = []notify.URLButton{{Index: -1, Text: "a"}, {Index: 1, Text: ""}}
		}, blindWant{field: "Buttons[0]", prefix: true, reason: "out of range"}},
		{"everything wrong", func(m *notify.Template) {
			*m = notify.Template{Body: []notify.Parameter{{Text: "a"}, {Name: "b"}}, Buttons: []notify.URLButton{{Index: -1}}}
		}, blindWant{field: "To", reason: "required"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindTemplate()
			tt.change(&m)
			blindCheck(t, m.Validate(), tt.want)
		})
	}
}

// Markers placed in every value; none may appear in what an error prints or logs.
const (
	blindMark  = "zqxmark"
	blindDigit = "8675309"
)

// blindNoLeak asserts err never holds a marker: "The fault carries two pairs and never the value,
// which is a person's address, number or text", and "A fault never holds an address, a phone
// number, a name, a subject, a body, a parameter".
func blindNoLeak(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("got nil, want a refusal")
	}
	var outputs []string
	for _, verb := range []string{"%s", "%v", "%+v", "%q", "%#v", "%x"} {
		outputs = append(outputs, verb+": "+fmt.Sprintf(verb, err))
	}
	outputs = append(outputs, "Error(): "+err.Error())
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("blind", "err", err)
	slog.New(slog.NewTextHandler(&buf, nil)).Error("blind", "err", err)
	outputs = append(outputs, "slog: "+buf.String())
	outputs = append(outputs, fmt.Sprintf("Fields: %v Metadata: %v", fault.FieldsOf(err), fault.MetadataOf(err)))
	for e := errors.Unwrap(err); e != nil; e = errors.Unwrap(e) {
		outputs = append(outputs, "cause: "+e.Error())
	}
	for _, out := range outputs {
		low := strings.ToLower(out)
		if strings.Contains(low, blindMark) || strings.Contains(out, blindDigit) {
			t.Errorf("a value leaked: %s", out)
		}
	}
}

func blindMarkedEmail() notify.Email {
	return notify.Email{
		From: notify.Address{Name: "Zqxmark From", Email: "zqxmark-from@example.com"},
		To: []notify.Address{
			{Name: "Zqxmark To", Email: "zqxmark-to@example.com"},
			{Name: "Zqxmark To1", Email: "zqxmark-to1@example.com"},
		},
		Cc:      []notify.Address{{Name: "Zqxmark Cc", Email: "zqxmark-cc@example.com"}},
		ReplyTo: notify.Address{Name: "Zqxmark Reply", Email: "zqxmark-reply@example.com"},
		Subject: "Zqxmark subject " + blindDigit,
		Text:    "Zqxmark text " + blindDigit,
		HTML:    "<p>Zqxmark html " + blindDigit + "</p>",
	}
}

func blindMarkedTemplate() notify.Template {
	return notify.Template{
		To:       "+52155" + blindDigit,
		Name:     "zqxmark_template",
		Language: "es_MX",
		Body:     []notify.Parameter{{Text: "Zqxmark param " + blindDigit}, {Text: "zqxmark2"}},
		Buttons:  []notify.URLButton{{Index: 0, Text: "zqxmark-code-" + blindDigit}},
	}
}

func TestBlindValidateNeverHoldsTheValue(t *testing.T) {
	t.Parallel()
	if err := blindMarkedEmail().Validate(); err != nil {
		t.Fatalf("the marked email must be valid: %v", err)
	}
	if err := blindMarkedTemplate().Validate(); err != nil {
		t.Fatalf("the marked template must be valid: %v", err)
	}
	emails := []struct {
		name   string
		change func(*notify.Email)
	}{
		{"bad To email", func(m *notify.Email) { m.To[1].Email = "zqxmark-" + blindDigit + ".not.an.address" }},
		{"non-ASCII To email", func(m *notify.Email) { m.To[0].Email = "zqxmarkñ" + blindDigit + "@example.com" }},
		{"CRLF in From email", func(m *notify.Email) { m.From.Email = "zqxmark@example.com\r\nBcc: " + blindDigit }},
		{"space in Cc email", func(m *notify.Email) { m.Cc[0].Email = "zqxmark " + blindDigit + "@example.com" }},
		{"invalid UTF-8 email", func(m *notify.Email) { m.ReplyTo.Email = "zqxmark\xff" + blindDigit + "@example.com" }},
		{"CRLF in name", func(m *notify.Email) { m.Cc[0].Name = "Zqxmark\r\nBcc: " + blindDigit }},
		{"invalid UTF-8 name", func(m *notify.Email) { m.To[0].Name = "Zqxmark\xff" + blindDigit }},
		{"long name", func(m *notify.Email) { m.To[0].Name = strings.Repeat("Zqxmark"+blindDigit, 20000) }},
		{"CRLF in subject", func(m *notify.Email) { m.Subject = "Zqxmark\r\nBcc: " + blindDigit }},
		{"invalid UTF-8 text", func(m *notify.Email) { m.Text = "Zqxmark\xff" + blindDigit }},
		{"invalid UTF-8 HTML", func(m *notify.Email) { m.HTML = "Zqxmark\xff" + blindDigit }},
		{"no body", func(m *notify.Email) { m.Text, m.HTML = "", "" }},
		{"too many recipients", func(m *notify.Email) {
			m.To = blindAddresses("zqxmark"+blindDigit+"-", 1<<14)
		}},
	}
	for _, tt := range emails {
		t.Run("email "+tt.name, func(t *testing.T) {
			m := blindMarkedEmail()
			tt.change(&m)
			blindNoLeak(t, m.Validate())
		})
	}
	templates := []struct {
		name   string
		change func(*notify.Template)
	}{
		{"To not E.164", func(m *notify.Template) { m.To = "52155" + blindDigit + "zqxmark" }},
		{"To too long", func(m *notify.Template) { m.To = "+52155" + blindDigit + blindDigit }},
		{"To with a space", func(m *notify.Template) { m.To = "+52 155" + blindDigit }},
		{"mixed parameters", func(m *notify.Template) {
			m.Body = []notify.Parameter{{Text: "zqxmark" + blindDigit}, {Name: "zqxmark_name", Text: "zqxmark"}}
		}},
		{"invalid UTF-8 parameter", func(m *notify.Template) { m.Body[0].Text = "zqxmark\xff" + blindDigit }},
		{"empty parameter", func(m *notify.Template) { m.Body[1].Text = "" }},
		{"bad button", func(m *notify.Template) { m.Buttons[0].Index = -1 }},
		{"empty button", func(m *notify.Template) { m.Buttons = append(m.Buttons, notify.URLButton{Index: 1}) }},
		{"no language", func(m *notify.Template) { m.Language = "" }},
	}
	for _, tt := range templates {
		t.Run("template "+tt.name, func(t *testing.T) {
			m := blindMarkedTemplate()
			tt.change(&m)
			blindNoLeak(t, m.Validate())
		})
	}
	t.Run("address", func(t *testing.T) {
		blindNoLeak(t, notify.Address{Name: "Zqxmark\r\n", Email: "zqxmark-" + blindDigit + "@example.com"}.Validate())
		blindNoLeak(t, notify.Address{Name: "Zqxmark", Email: "zqxmark" + blindDigit}.Validate())
	})
}

// TestBlindValidateIsStable: Validate is a pure check; the same message gives the same answer.
func TestBlindValidateIsStable(t *testing.T) {
	t.Parallel()
	m := blindEmail()
	m.Cc[2].Name = blindBadName
	first := m.Validate()
	for range 5 {
		if got := m.Validate(); got == nil || got.Error() != first.Error() {
			t.Fatalf("Validate = %v, then %v", first, got)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// notifytest.Recorder

func TestBlindRecorderIsBothPorts(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	var es notify.EmailSender = &r
	var ts notify.TemplateSender = &r
	if es == nil || ts == nil {
		t.Fatal("unreachable")
	}
}

// TestBlindRecorderZeroValueRecords: "The zero Recorder is ready"; "returns the receipt
// "recorded-<n>", where n counts every recorded message of either kind, starting at 1";
// "Emails returns the emails sent so far, in order".
func TestBlindRecorderZeroValueRecords(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	if got := r.Emails(); len(got) != 0 {
		t.Fatalf("Emails of a new Recorder = %v", got)
	}
	if got := r.Templates(); len(got) != 0 {
		t.Fatalf("Templates of a new Recorder = %v", got)
	}
	ctx := context.Background()
	e1 := blindEmail()
	e1.Subject = "first"
	e2 := blindEmail()
	e2.Subject = "second"
	t1 := blindTemplate()
	t1.Name = "first_template"
	t2 := blindTemplate()
	t2.Name = "second_template"

	steps := []struct {
		send func() (notify.Receipt, error)
		want string
	}{
		{func() (notify.Receipt, error) { return r.SendEmail(ctx, e1) }, "recorded-1"},
		{func() (notify.Receipt, error) { return r.SendTemplate(ctx, t1) }, "recorded-2"},
		{func() (notify.Receipt, error) { return r.SendEmail(ctx, e2) }, "recorded-3"},
		{func() (notify.Receipt, error) { return r.SendTemplate(ctx, t2) }, "recorded-4"},
	}
	for i, s := range steps {
		rec, err := s.send()
		if err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
		if rec.ID != s.want {
			t.Errorf("send %d: receipt %q, want %q", i, rec.ID, s.want)
		}
	}
	if got := r.Emails(); !reflect.DeepEqual(got, []notify.Email{e1, e2}) {
		t.Errorf("Emails = %+v, want the two emails in order", got)
	}
	if got := r.Templates(); !reflect.DeepEqual(got, []notify.Template{t1, t2}) {
		t.Errorf("Templates = %+v, want the two templates in order", got)
	}
}

// TestBlindRecorderRefusesWhatValidateRefuses: "then Validate ... A message a real driver would
// refuse is refused here, and is never recorded", and the counter counts recorded messages only.
func TestBlindRecorderRefusesWhatValidateRefuses(t *testing.T) {
	t.Parallel()
	badEmails := []func(*notify.Email){
		func(m *notify.Email) { m.To = nil },
		func(m *notify.Email) { m.Text, m.HTML = "", "" },
		func(m *notify.Email) { m.Cc[2].Name = blindBadName },
		func(m *notify.Email) { m.From.Email = blindBadEmail },
		func(m *notify.Email) { m.Subject = blindBadSubject },
		func(m *notify.Email) { m.To = blindAddresses("to", 1<<14) },
	}
	badTemplates := []func(*notify.Template){
		func(m *notify.Template) { m.To = "5215512345678" },
		func(m *notify.Template) { m.Name = "" },
		func(m *notify.Template) { m.Body = []notify.Parameter{{Text: "a"}, {Name: "b", Text: "b"}} },
		func(m *notify.Template) { m.Buttons[0].Index = -1 },
	}
	var r notifytest.Recorder
	ctx := context.Background()
	for i, change := range badEmails {
		m := blindEmail()
		change(&m)
		want := m.Validate()
		_, err := r.SendEmail(ctx, m)
		if err == nil || want == nil || err.Error() != want.Error() || fault.CodeOf(err) != notify.ErrInvalidMessage {
			t.Errorf("email %d: SendEmail = %v, want Validate's %v", i, err, want)
		}
	}
	for i, change := range badTemplates {
		m := blindTemplate()
		change(&m)
		want := m.Validate()
		_, err := r.SendTemplate(ctx, m)
		if err == nil || want == nil || err.Error() != want.Error() || fault.CodeOf(err) != notify.ErrInvalidMessage {
			t.Errorf("template %d: SendTemplate = %v, want Validate's %v", i, err, want)
		}
	}
	if n := len(r.Emails()) + len(r.Templates()); n != 0 {
		t.Fatalf("%d refused messages were recorded", n)
	}
	rec, err := r.SendTemplate(ctx, blindTemplate())
	if err != nil || rec.ID != "recorded-1" {
		t.Fatalf("first valid send = %q, %v; want recorded-1 (refusals are not counted)", rec.ID, err)
	}
}

// TestBlindRecorderOrderOfSteps: "an ended context, then Validate, then the failure set by
// FailWith, and only then the record". An ended context gives what a driver gives before the call:
// ErrCanceled or ErrTimeout wrapping the context's error, with no stage (docs: "none when the
// context had ended before the call").
func TestBlindRecorderOrderOfSteps(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	sentinel := errors.New("blind provider down")

	contexts := []struct {
		name string
		ctx  context.Context
		code fault.Code // zero: the context is live
		werr error
	}{
		{"live", context.Background(), fault.Code{}, nil},
		{"canceled", canceled, notify.ErrCanceled, context.Canceled},
		{"expired", expired, notify.ErrTimeout, context.DeadlineExceeded},
	}
	for _, c := range contexts {
		for _, valid := range []bool{true, false} {
			for _, failing := range []bool{true, false} {
				for _, kind := range []string{"email", "template"} {
					name := fmt.Sprintf("%s/valid=%v/failWith=%v/%s", c.name, valid, failing, kind)
					t.Run(name, func(t *testing.T) {
						var r notifytest.Recorder
						if failing {
							r.FailWith(sentinel)
						}
						var err error
						var rec notify.Receipt
						if kind == "email" {
							m := blindEmail()
							if !valid {
								m.To = nil
							}
							rec, err = r.SendEmail(c.ctx, m)
						} else {
							m := blindTemplate()
							if !valid {
								m.To = ""
							}
							rec, err = r.SendTemplate(c.ctx, m)
						}
						recorded := len(r.Emails()) + len(r.Templates())
						switch {
						case c.werr != nil:
							if fault.CodeOf(err) != c.code || !errors.Is(err, c.werr) {
								t.Fatalf("err = %v, want %v wrapping %v (the ended context comes first)", err, c.code, c.werr)
							}
							if _, ok := blindLogged(t, err)["stage"]; ok {
								t.Errorf("err %v has a stage; the context ended before the call", err)
							}
						case !valid:
							if fault.CodeOf(err) != notify.ErrInvalidMessage {
								t.Fatalf("err = %v, want ErrInvalidMessage (Validate comes before FailWith)", err)
							}
						case failing:
							if err != sentinel {
								t.Fatalf("err = %v, want FailWith's error unchanged", err)
							}
						default:
							if err != nil || rec.ID != "recorded-1" {
								t.Fatalf("send = %q, %v; want recorded-1", rec.ID, err)
							}
						}
						wantRecorded := 0
						if c.werr == nil && valid && !failing {
							wantRecorded = 1
						}
						if recorded != wantRecorded {
							t.Errorf("recorded %d messages, want %d", recorded, wantRecorded)
						}
					})
				}
			}
		}
	}
}

// TestBlindRecorderFailWith: "FailWith makes every later valid send return err unchanged,
// recording nothing. A nil err restores recording."
func TestBlindRecorderFailWith(t *testing.T) {
	t.Parallel()
	plain := errors.New("blind plain")
	tests := []struct {
		name string
		err  error
	}{
		{"plain error", plain},
		{"fault of module 399", fault.New(blindErrProvider, "attempt", 1)},
		{"wrapped", fmt.Errorf("blind wrap: %w", plain)},
		{"a notify fault", fault.New(notify.ErrRateLimited, "status", 429)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var r notifytest.Recorder
			ctx := context.Background()
			r.FailWith(tt.err)
			for i := range 3 {
				if _, err := r.SendEmail(ctx, blindEmail()); err != tt.err {
					t.Fatalf("SendEmail %d = %v, want %v unchanged", i, err, tt.err)
				}
				if _, err := r.SendTemplate(ctx, blindTemplate()); err != tt.err {
					t.Fatalf("SendTemplate %d = %v, want %v unchanged", i, err, tt.err)
				}
			}
			if n := len(r.Emails()) + len(r.Templates()); n != 0 {
				t.Fatalf("recorded %d messages while failing", n)
			}
			r.FailWith(nil)
			rec, err := r.SendEmail(ctx, blindEmail())
			if err != nil || rec.ID != "recorded-1" {
				t.Fatalf("after FailWith(nil): %q, %v; want recorded-1 (failed sends are not counted)", rec.ID, err)
			}
			if len(r.Emails()) != 1 {
				t.Fatalf("Emails = %d, want 1", len(r.Emails()))
			}
		})
	}
}

// TestBlindRecorderReset: "Reset forgets the messages and the failure. The receipt counter keeps
// counting, so no ID is given twice."
func TestBlindRecorderReset(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	ctx := context.Background()
	if _, err := r.SendEmail(ctx, blindEmail()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendTemplate(ctx, blindTemplate()); err != nil {
		t.Fatal(err)
	}
	r.FailWith(errors.New("blind down"))
	r.Reset()
	if len(r.Emails()) != 0 || len(r.Templates()) != 0 {
		t.Fatalf("after Reset: %d emails, %d templates", len(r.Emails()), len(r.Templates()))
	}
	rec, err := r.SendTemplate(ctx, blindTemplate())
	if err != nil {
		t.Fatalf("after Reset the failure is forgotten, got %v", err)
	}
	if rec.ID != "recorded-3" {
		t.Fatalf("receipt after Reset = %q, want recorded-3", rec.ID)
	}
	if len(r.Templates()) != 1 || len(r.Emails()) != 0 {
		t.Fatalf("after one send: %d emails, %d templates", len(r.Emails()), len(r.Templates()))
	}
	r.Reset()
	r.Reset()
	rec, err = r.SendEmail(ctx, blindEmail())
	if err != nil || rec.ID != "recorded-4" {
		t.Fatalf("after two Resets: %q, %v; want recorded-4", rec.ID, err)
	}
}

// TestBlindRecorderDeepCopies: "SendEmail records a deep copy of msg"; "The result is a deep
// copy: changing it changes nothing the Recorder holds"; templates "as a deep copy".
func TestBlindRecorderDeepCopies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("email given", func(t *testing.T) {
		var r notifytest.Recorder
		m := blindEmail()
		if _, err := r.SendEmail(ctx, m); err != nil {
			t.Fatal(err)
		}
		m.To[0].Email = "changed@example.com"
		m.To[1].Name = "changed"
		m.Cc[2].Email = "changed@example.com"
		if got := r.Emails(); !reflect.DeepEqual(got, []notify.Email{blindEmail()}) {
			t.Errorf("changing the sent message changed the record: %+v", got[0])
		}
	})
	t.Run("email returned", func(t *testing.T) {
		var r notifytest.Recorder
		if _, err := r.SendEmail(ctx, blindEmail()); err != nil {
			t.Fatal(err)
		}
		got := r.Emails()
		got[0].To[0].Email = "changed@example.com"
		got[0].Cc[1].Name = "changed"
		got[0].Subject = "changed"
		got[0] = notify.Email{}
		got = append(got[:0], notify.Email{Subject: "appended"})
		_ = got
		if again := r.Emails(); !reflect.DeepEqual(again, []notify.Email{blindEmail()}) {
			t.Errorf("changing Emails' result changed the record: %+v", again)
		}
	})
	t.Run("email returned slices", func(t *testing.T) {
		var r notifytest.Recorder
		if _, err := r.SendEmail(ctx, blindEmail()); err != nil {
			t.Fatal(err)
		}
		got := r.Emails()
		got[0].To[1].Email = "changed@example.com"
		got[0].Cc[0].Email = "changed@example.com"
		if again := r.Emails(); !reflect.DeepEqual(again, []notify.Email{blindEmail()}) {
			t.Errorf("changing Emails' inner slices changed the record: %+v", again)
		}
	})
	t.Run("template given", func(t *testing.T) {
		var r notifytest.Recorder
		m := blindTemplate()
		if _, err := r.SendTemplate(ctx, m); err != nil {
			t.Fatal(err)
		}
		m.Body[0].Text = "changed"
		m.Buttons[0].Text = "changed"
		m.Buttons[0].Index = 7
		if got := r.Templates(); !reflect.DeepEqual(got, []notify.Template{blindTemplate()}) {
			t.Errorf("changing the sent template changed the record: %+v", got[0])
		}
	})
	t.Run("template returned", func(t *testing.T) {
		var r notifytest.Recorder
		if _, err := r.SendTemplate(ctx, blindTemplate()); err != nil {
			t.Fatal(err)
		}
		got := r.Templates()
		got[0].Body[1].Name = "changed"
		got[0].Buttons[0].Text = "changed"
		got[0].To = "+1000"
		if again := r.Templates(); !reflect.DeepEqual(again, []notify.Template{blindTemplate()}) {
			t.Errorf("changing Templates' result changed the record: %+v", again)
		}
	})
	t.Run("two reads are independent", func(t *testing.T) {
		var r notifytest.Recorder
		if _, err := r.SendEmail(ctx, blindEmail()); err != nil {
			t.Fatal(err)
		}
		a, b := r.Emails(), r.Emails()
		a[0].To[0].Name = "changed"
		if b[0].To[0].Name != blindEmail().To[0].Name {
			t.Error("two calls to Emails share their slices")
		}
	})
}

// TestBlindRecorderConcurrentReceipts: "it is safe for concurrent use" and "n counts every
// recorded message of either kind", so concurrent senders get exactly recorded-1..N, once each.
func TestBlindRecorderConcurrentReceipts(t *testing.T) {
	t.Parallel()
	const workers, each = 16, 50
	var r notifytest.Recorder
	ctx := context.Background()
	ids := make(chan string, workers*each)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range each {
				var rec notify.Receipt
				var err error
				if (w+i)%2 == 0 {
					m := blindEmail()
					m.Subject = fmt.Sprintf("w%d-%d", w, i)
					rec, err = r.SendEmail(ctx, m)
				} else {
					m := blindTemplate()
					m.Name = fmt.Sprintf("w%d_%d", w, i)
					rec, err = r.SendTemplate(ctx, m)
				}
				if err != nil {
					t.Errorf("send: %v", err)
					return
				}
				ids <- rec.ID
				_ = r.Emails()
				_ = r.Templates()
			}
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		if seen[id] {
			t.Errorf("receipt %q given twice", id)
		}
		seen[id] = true
	}
	for n := 1; n <= workers*each; n++ {
		if id := fmt.Sprintf("recorded-%d", n); !seen[id] {
			t.Errorf("receipt %q missing", id)
		}
	}
	if got := len(r.Emails()) + len(r.Templates()); got != workers*each {
		t.Errorf("recorded %d, want %d", got, workers*each)
	}
	// Each worker's emails appear in the order it sent them.
	last := map[int]int{}
	for _, e := range r.Emails() {
		var w, i int
		if _, err := fmt.Sscanf(e.Subject, "w%d-%d", &w, &i); err != nil {
			t.Fatalf("subject %q: %v", e.Subject, err)
		}
		if prev, ok := last[w]; ok && i <= prev {
			t.Errorf("worker %d: email %d recorded after %d", w, i, prev)
		}
		last[w] = i
	}
}

// TestBlindRecorderConcurrentFailWithAndReset: FailWith, Reset and the readers race the senders;
// every send ends in a receipt or FailWith's error, and no receipt is given twice ("no ID is given
// twice").
func TestBlindRecorderConcurrentFailWithAndReset(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	ctx := context.Background()
	sentinel := errors.New("blind flapping provider")
	stop := make(chan struct{})
	var ctl sync.WaitGroup
	ctl.Add(1)
	go func() {
		defer ctl.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			switch i % 3 {
			case 0:
				r.FailWith(sentinel)
			case 1:
				r.FailWith(nil)
			default:
				r.Reset()
			}
			_ = r.Emails()
			_ = r.Templates()
		}
	}()
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				var rec notify.Receipt
				var err error
				if (w+i)%2 == 0 {
					rec, err = r.SendEmail(ctx, blindEmail())
				} else {
					rec, err = r.SendTemplate(ctx, blindTemplate())
				}
				if err != nil {
					if err != sentinel {
						t.Errorf("err = %v, want nil or FailWith's error", err)
					}
					continue
				}
				mu.Lock()
				if seen[rec.ID] {
					t.Errorf("receipt %q given twice", rec.ID)
				}
				seen[rec.ID] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	close(stop)
	ctl.Wait()
}
