package notify

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// The limits are the design's. They keep a message inside what SMTP (RFC 5321, 5322) and Meta
// accept, and bound what a caller can make a driver hold or write.
const (
	maxRecipients    = 50 // To and Cc together; SES's limit
	maxLocalPart     = 64
	maxAddress       = 254
	maxLabel         = 63
	maxDisplayName   = 256
	maxSubject       = 512
	maxBody          = 1 << 20
	maxTemplateName  = 512
	maxLanguage      = 32
	maxParameters    = 100
	maxParameterName = 64
	maxParameterText = 4096
	maxButtons       = 10
	maxButtonText    = 2048
	maxButtonIndex   = maxButtons - 1

	minPhoneDigits = 7
	maxPhoneDigits = 15
)

// The reasons of ErrInvalidMessage: a closed set, documented in doc.go, so a value never needs to
// be quoted to say what is wrong with it.
const (
	reasonRequired    = "required"
	reasonTooLong     = "too long"
	reasonTooMany     = "too many"
	reasonControl     = "control character"
	reasonNotAddress  = "not an address"
	reasonNotASCII    = "not ASCII"
	reasonInvalidUTF8 = "invalid UTF-8"
	reasonNotE164     = "not E.164"
	reasonSpace       = "space"
	reasonMixed       = "mixed named and positional"
	reasonDuplicate   = "duplicate"
	reasonOutOfRange  = "out of range"
)

// invalid is the only way this package builds ErrInvalidMessage, so no refusal can carry the value.
func invalid(field, reason string) error {
	return fault.New(ErrInvalidMessage, "field", field, "reason", reason)
}

// Validate checks the address as Email.Validate checks each of its own: Email first, then Name. A
// failure names the field as Email or Name.
func (a Address) Validate() error { return validateAddress(a, "") }

// validateAddress prefixes the field with where the address sits ("To[1]."), so one checker serves
// the message and the caller who validates an address on its own.
func validateAddress(a Address, prefix string) error {
	if reason := checkEmail(a.Email); reason != "" {
		return invalid(prefix+"Email", reason)
	}
	if reason := checkText(a.Name, maxDisplayName, noControls); reason != "" {
		return invalid(prefix+"Name", reason)
	}
	return nil
}

// Validate returns nil or one ErrInvalidMessage naming the first field that fails, in the order of
// the struct's fields, except that the recipient counts come before any address and an address's
// Email comes before its Name. Every implementation calls it before any I/O.
func (e Email) Validate() error {
	// The counts (at least one To included) come before every address, From too, so a huge list
	// costs one comparison, not a scan.
	if len(e.To) == 0 {
		return invalid("To", reasonRequired)
	}
	if len(e.To) > maxRecipients {
		return invalid("To", reasonTooMany)
	}
	if len(e.To)+len(e.Cc) > maxRecipients {
		return invalid("Cc", reasonTooMany)
	}
	if e.From != (Address{}) {
		if err := validateAddress(e.From, "From."); err != nil {
			return err
		}
	}
	if err := validateAddresses(e.To, "To"); err != nil {
		return err
	}
	if err := validateAddresses(e.Cc, "Cc"); err != nil {
		return err
	}
	if e.ReplyTo != (Address{}) {
		if err := validateAddress(e.ReplyTo, "ReplyTo."); err != nil {
			return err
		}
	}
	if e.Subject == "" {
		return invalid("Subject", reasonRequired)
	}
	if reason := checkText(e.Subject, maxSubject, noControls); reason != "" {
		return invalid("Subject", reason)
	}
	if e.Text == "" && e.HTML == "" {
		return invalid("Text", reasonRequired)
	}
	if reason := checkText(e.Text, maxBody, layoutControls); reason != "" {
		return invalid("Text", reason)
	}
	if reason := checkText(e.HTML, maxBody, layoutControls); reason != "" {
		return invalid("HTML", reason)
	}
	return nil
}

func validateAddresses(list []Address, field string) error {
	for i, a := range list {
		if err := validateAddress(a, field+"["+strconv.Itoa(i)+"]."); err != nil {
			return err
		}
	}
	return nil
}

// Validate returns nil or one ErrInvalidMessage naming the first field that fails, in the order of
// the struct's fields. Every implementation calls it before any I/O.
//
// Meta's own rules are not repeated here (placeholder counts, the characters of a parameter's
// name): a copy from memory would refuse valid templates, so Meta's refusal comes back from the
// driver as ErrRejected.
func (t Template) Validate() error {
	if t.To == "" {
		return invalid("To", reasonRequired)
	}
	if !isE164(t.To) {
		return invalid("To", reasonNotE164)
	}
	if err := validateToken(t.Name, "Name", maxTemplateName); err != nil {
		return err
	}
	if err := validateToken(t.Language, "Language", maxLanguage); err != nil {
		return err
	}
	if err := validateBody(t.Body); err != nil {
		return err
	}
	return validateButtons(t.Buttons)
}

// validateToken checks a word that goes into the request as an identifier (a template's name, its
// language, a parameter's name): required, bounded, with no control character and no whitespace.
func validateToken(s, field string, maxLen int) error {
	if s == "" {
		return invalid(field, reasonRequired)
	}
	if reason := checkToken(s, maxLen); reason != "" {
		return invalid(field, reason)
	}
	return nil
}

func validateBody(body []Parameter) error {
	if len(body) > maxParameters {
		return invalid("Body", reasonTooMany)
	}
	if len(body) == 0 {
		return nil
	}
	named := body[0].Name != ""
	var seen map[string]struct{}
	if named {
		seen = make(map[string]struct{}, len(body))
	}
	for i, p := range body {
		field := "Body[" + strconv.Itoa(i) + "]."
		if (p.Name != "") != named {
			return invalid(field+"Name", reasonMixed)
		}
		if named {
			if reason := checkToken(p.Name, maxParameterName); reason != "" {
				return invalid(field+"Name", reason)
			}
			if _, dup := seen[p.Name]; dup {
				return invalid(field+"Name", reasonDuplicate)
			}
			seen[p.Name] = struct{}{}
		}
		if p.Text == "" {
			return invalid(field+"Text", reasonRequired)
		}
		// Controls are allowed: Meta decides what a parameter may hold, and JSON escapes them.
		if reason := checkText(p.Text, maxParameterText, anyControls); reason != "" {
			return invalid(field+"Text", reason)
		}
	}
	return nil
}

func validateButtons(buttons []URLButton) error {
	if len(buttons) > maxButtons {
		return invalid("Buttons", reasonTooMany)
	}
	var used [maxButtonIndex + 1]bool
	for i, b := range buttons {
		field := "Buttons[" + strconv.Itoa(i) + "]."
		if b.Index < 0 || b.Index > maxButtonIndex {
			return invalid(field+"Index", reasonOutOfRange)
		}
		if used[b.Index] {
			return invalid(field+"Index", reasonDuplicate)
		}
		used[b.Index] = true
		if b.Text == "" {
			return invalid(field+"Text", reasonRequired)
		}
		if reason := checkText(b.Text, maxButtonText, noControls); reason != "" {
			return invalid(field+"Text", reason)
		}
	}
	return nil
}

// isE164 matches ^\+[1-9][0-9]{6,14}$ by hand: the one form that cannot be read as another country.
func isE164(s string) bool {
	if len(s) < 1+minPhoneDigits || len(s) > 1+maxPhoneDigits || s[0] != '+' || s[1] < '1' || s[1] > '9' {
		return false
	}
	for i := 2; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// controls says which control characters a text may hold.
type controls int

const (
	noControls     controls = iota // none: a name, a subject, a button
	layoutControls                 // tab, CR and LF only: a body
	anyControls                    // no check: a template parameter
)

func isControl(r rune) bool { return r < 0x20 || (r >= 0x7f && r <= 0x9f) }

// checkText returns the reason s is not acceptable, or "" when it is. An empty s is acceptable: a
// caller that needs text checks required itself.
func checkText(s string, maxLen int, allow controls) string {
	if len(s) > maxLen {
		return reasonTooLong
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			return reasonInvalidUTF8
		case !isControl(r) || allow == anyControls:
		case allow == layoutControls && (r == '\t' || r == '\r' || r == '\n'):
		default:
			return reasonControl
		}
		i += size
	}
	return ""
}

// checkToken is checkText for a word: no control character and no whitespace. A space and a tab are
// reported as space, though a tab is also a control character: they are what a person types by
// mistake, and the word "space" tells them so.
func checkToken(s string, maxLen int) string {
	if len(s) > maxLen {
		return reasonTooLong
	}
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			return reasonInvalidUTF8
		case r == ' ' || r == '\t':
			return reasonSpace
		case isControl(r):
			return reasonControl
		case unicode.IsSpace(r):
			return reasonSpace
		}
		i += size
	}
	return ""
}

// checkEmail checks local@domain by hand, because net/mail accepts exactly the forms refused here:
// quoted local parts, domain literals, comments, groups and a display name. Anything that is not
// plain dot-atom@LDH, a control character included, is "not an address".
func checkEmail(s string) string {
	switch {
	case s == "":
		return reasonRequired
	case len(s) > maxAddress:
		return reasonTooLong
	case !isASCII(s):
		return reasonNotASCII
	}
	at := strings.IndexByte(s, '@')
	if at < 0 || at != strings.LastIndexByte(s, '@') {
		return reasonNotAddress
	}
	local, domain := s[:at], s[at+1:]
	if !isDotAtom(local) {
		return reasonNotAddress
	}
	if len(local) > maxLocalPart {
		return reasonTooLong
	}
	if !isDomain(domain) {
		return reasonNotAddress
	}
	return ""
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isDotAtom reports whether s is atext characters with single dots between them (RFC 5322).
func isDotAtom(s string) bool {
	if s == "" || s[0] == '.' || s[len(s)-1] == '.' {
		return false
	}
	prevDot := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '.' {
			if prevDot {
				return false
			}
			prevDot = true
			continue
		}
		prevDot = false
		if !isAtext(c) {
			return false
		}
	}
	return true
}

func isAtext(c byte) bool {
	return isAlnum(c) || strings.IndexByte("!#$%&'*+-/=?^_`{|}~", c) >= 0
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// isDomain reports whether s is LDH labels of 1 to 63 bytes joined by dots, each starting and ending
// with a letter or a digit.
func isDomain(s string) bool {
	if s == "" {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > maxLabel || !isAlnum(label[0]) || !isAlnum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			if c := label[i]; !isAlnum(c) && c != '-' {
				return false
			}
		}
	}
	return true
}
