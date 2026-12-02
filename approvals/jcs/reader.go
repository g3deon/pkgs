package jcs

import (
	"unicode"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// The reasons a document is refused, a closed list: a reason never quotes the document.
const (
	reasonTooLong       = "Too long"
	reasonBOM           = "Byte order mark"
	reasonSyntax        = "Syntax"
	reasonUTF8          = "Invalid UTF-8"
	reasonSurrogate     = "Lone surrogate"
	reasonControl       = "Control character"
	reasonNoncharacter  = "Noncharacter"
	reasonDuplicate     = "Duplicate name"
	reasonCaseCollision = "Case-colliding name"
	reasonNotInteger    = "Not an integer"
	reasonRange         = "Number out of range"
	reasonTooDeep       = "Too deep"
	reasonTrailing      = "Trailing text"
)

const (
	maxDepth = 32
	// maxInteger is 2^53-1, the largest integer an IEEE 754 double (and so every JSON reader of
	// RFC 7493 §2.2) holds exactly; RFC 8785 Appendix B note (1) says the same.
	maxInteger = 1<<53 - 1
	// maxIntegerDigits is the digits of maxInteger: a longer run is out of range without being added up.
	maxIntegerDigits = 16
)

// Kind is what a Value holds.
type Kind uint8

// The kinds of a Value. The zero Kind belongs to the zero Value, which no successful Parse returns.
const (
	KindNull Kind = iota + 1
	KindBool
	KindInteger
	KindString
	KindArray
	KindObject
)

// Member is one name and value of an object.
type Member struct {
	Name  string
	Value Value
}

// Value is a parsed document: null, bool, integer, string, array or object. Only Parse makes one.
type Value struct {
	kind    Kind
	b       bool
	n       int64
	s       string
	items   []Value
	members []Member
}

// Kind says which of the accessors holds the value; the zero Value has the zero Kind.
func (v Value) Kind() Kind { return v.kind }

// Bool is the value of a KindBool, false for any other kind.
func (v Value) Bool() bool { return v.b }

// Int is the value of a KindInteger, 0 for any other kind.
func (v Value) Int() int64 { return v.n }

// String is the unescaped text of a KindString, "" for any other kind.
func (v Value) String() string { return v.s }

// Items are the elements of a KindArray in order; the caller must not change them.
func (v Value) Items() []Value { return v.items }

// Members are the members of a KindObject in document order, names unescaped; the caller must not
// change them.
func (v Value) Members() []Member { return v.members }

// Lookup finds a member of a KindObject by its exact name. Names are never equal under case folding
// within one accepted object, so there is at most one reading of a name.
func (v Value) Lookup(name string) (Value, bool) {
	for _, m := range v.members {
		if m.Name == name {
			return m.Value, true
		}
	}
	return Value{}, false
}

// Parse reads doc with the strict reader (RFC 8259 grammar and the I-JSON subset of RFC 7493, plus
// the rules in the package comment) and returns its value, or ErrMalformed with part=json and one
// reason of the closed list. maxBytes is checked before anything else, so no work is done on a
// document over the caller's limit.
func Parse(doc []byte, maxBytes int) (Value, error) {
	v, reason := parse(doc, maxBytes)
	if reason != "" {
		return Value{}, fault.New(ErrMalformed, "part", "json", "reason", reason)
	}
	return v, nil
}

func parse(doc []byte, maxBytes int) (Value, string) {
	if len(doc) > maxBytes {
		return Value{}, reasonTooLong
	}
	// RFC 8259 §8.1: a parser may ignore a BOM, which is exactly the two-readings risk the strict
	// reader exists to remove; the client-data reader strips one itself before it comes here.
	if len(doc) >= 3 && doc[0] == 0xEF && doc[1] == 0xBB && doc[2] == 0xBF {
		return Value{}, reasonBOM
	}
	r := reader{doc: doc}
	v, reason := r.value(0)
	if reason != "" {
		return Value{}, reason
	}
	r.skipSpace()
	if r.pos != len(r.doc) {
		return Value{}, reasonTrailing
	}
	return v, ""
}

type reader struct {
	doc []byte
	pos int
}

// skipSpace skips the whitespace of RFC 8259 §2: space, tab, line feed and carriage return.
func (r *reader) skipSpace() {
	for r.pos < len(r.doc) {
		switch r.doc[r.pos] {
		case ' ', '\t', '\n', '\r':
			r.pos++
		default:
			return
		}
	}
}

// value reads one value; depth is the number of containers around it.
func (r *reader) value(depth int) (Value, string) {
	r.skipSpace()
	if r.pos >= len(r.doc) {
		return Value{}, reasonSyntax
	}
	switch c := r.doc[r.pos]; {
	case c == '{':
		return r.object(depth + 1)
	case c == '[':
		return r.array(depth + 1)
	case c == '"':
		s, reason := r.str()
		if reason != "" {
			return Value{}, reason
		}
		return Value{kind: KindString, s: s}, ""
	case c == 't':
		return r.literal("true", Value{kind: KindBool, b: true})
	case c == 'f':
		return r.literal("false", Value{kind: KindBool})
	case c == 'n':
		return r.literal("null", Value{kind: KindNull})
	case c == '-' || c >= '0' && c <= '9':
		return r.integer()
	}
	return Value{}, reasonSyntax
}

func (r *reader) literal(word string, v Value) (Value, string) {
	if len(r.doc)-r.pos < len(word) || string(r.doc[r.pos:r.pos+len(word)]) != word {
		return Value{}, reasonSyntax
	}
	r.pos += len(word)
	return v, ""
}

// integer reads -?(0|[1-9][0-9]*) and refuses everything else a number can be: -0, a leading zero, a
// fraction, an exponent, and anything outside ±(2^53-1).
func (r *reader) integer() (Value, string) {
	neg := false
	if r.doc[r.pos] == '-' {
		neg = true
		r.pos++
	}
	if r.pos >= len(r.doc) || r.doc[r.pos] < '0' || r.doc[r.pos] > '9' {
		return Value{}, reasonSyntax
	}
	start := r.pos
	if r.doc[r.pos] == '0' {
		r.pos++
		if neg {
			return Value{}, reasonNotInteger // -0
		}
		if r.pos < len(r.doc) && r.doc[r.pos] >= '0' && r.doc[r.pos] <= '9' {
			return Value{}, reasonNotInteger // leading zero
		}
	} else {
		for r.pos < len(r.doc) && r.doc[r.pos] >= '0' && r.doc[r.pos] <= '9' {
			r.pos++
		}
	}
	if r.pos < len(r.doc) {
		switch r.doc[r.pos] {
		case '.', 'e', 'E':
			return Value{}, reasonNotInteger
		}
	}
	digits := r.doc[start:r.pos]
	if len(digits) > maxIntegerDigits {
		return Value{}, reasonRange
	}
	var n int64
	for _, d := range digits {
		n = n*10 + int64(d-'0')
	}
	if n > maxInteger {
		return Value{}, reasonRange
	}
	if neg {
		n = -n
	}
	return Value{kind: KindInteger, n: n}, ""
}

func (r *reader) array(depth int) (Value, string) {
	if depth > maxDepth {
		return Value{}, reasonTooDeep
	}
	r.pos++ // [
	items := []Value{}
	r.skipSpace()
	if r.pos < len(r.doc) && r.doc[r.pos] == ']' {
		r.pos++
		return Value{kind: KindArray, items: items}, ""
	}
	for {
		item, reason := r.value(depth)
		if reason != "" {
			return Value{}, reason
		}
		items = append(items, item)
		r.skipSpace()
		if r.pos >= len(r.doc) {
			return Value{}, reasonSyntax
		}
		switch r.doc[r.pos] {
		case ',':
			r.pos++
		case ']':
			r.pos++
			return Value{kind: KindArray, items: items}, ""
		default:
			return Value{}, reasonSyntax
		}
	}
}

func (r *reader) object(depth int) (Value, string) {
	if depth > maxDepth {
		return Value{}, reasonTooDeep
	}
	r.pos++ // {
	members := []Member{}
	// folded holds each name under Unicode simple folding, the match encoding/json makes between a
	// document's name and a struct field (bytes.EqualFold), so two names that one executor could read
	// as one are refused here, whatever case or Kelvin-sign spelling they use.
	var folded map[string]struct{}
	r.skipSpace()
	if r.pos < len(r.doc) && r.doc[r.pos] == '}' {
		r.pos++
		return Value{kind: KindObject, members: members}, ""
	}
	for {
		r.skipSpace()
		if r.pos >= len(r.doc) || r.doc[r.pos] != '"' {
			return Value{}, reasonSyntax
		}
		name, reason := r.str()
		if reason != "" {
			return Value{}, reason
		}
		if folded == nil {
			folded = make(map[string]struct{}, 4)
		}
		key := foldName(name)
		if _, seen := folded[key]; seen {
			if hasMember(members, name) {
				return Value{}, reasonDuplicate
			}
			return Value{}, reasonCaseCollision
		}
		folded[key] = struct{}{}
		r.skipSpace()
		if r.pos >= len(r.doc) || r.doc[r.pos] != ':' {
			return Value{}, reasonSyntax
		}
		r.pos++
		val, reason := r.value(depth)
		if reason != "" {
			return Value{}, reason
		}
		members = append(members, Member{Name: name, Value: val})
		r.skipSpace()
		if r.pos >= len(r.doc) {
			return Value{}, reasonSyntax
		}
		switch r.doc[r.pos] {
		case ',':
			r.pos++
		case '}':
			r.pos++
			return Value{kind: KindObject, members: members}, ""
		default:
			return Value{}, reasonSyntax
		}
	}
}

func hasMember(members []Member, name string) bool {
	for _, m := range members {
		if m.Name == name {
			return true
		}
	}
	return false
}

// foldName maps a name to the smallest rune of each character's simple-folding orbit, so two names
// have the same result exactly when bytes.EqualFold says they are equal. The name is valid UTF-8.
func foldName(name string) string {
	ascii := true
	for i := 0; i < len(name); i++ {
		if name[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		b := []byte(name)
		for i, c := range b {
			if c >= 'a' && c <= 'z' {
				b[i] = c - 'a' + 'A' // the capital is the smallest of its orbit, as in the loop below
			}
		}
		return string(b)
	}
	out := make([]rune, 0, len(name))
	for _, c := range name {
		smallest := c
		for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
			if f < smallest {
				smallest = f
			}
		}
		out = append(out, smallest)
	}
	return string(out)
}

// str reads a string whose opening quote is at r.pos, checking UTF-8 (RFC 8259 §8.1), refusing
// unescaped controls (§7) and lone surrogate escapes (RFC 8785 §3.2.2.2, RFC 7493 §2.1).
func (r *reader) str() (string, string) {
	r.pos++ // opening quote
	start := r.pos
	run := r.pos // start of the bytes not yet copied to buf
	var buf []byte
	for {
		if r.pos >= len(r.doc) {
			return "", reasonSyntax
		}
		c := r.doc[r.pos]
		switch {
		case c == '"':
			var s string
			if buf == nil {
				s = string(r.doc[start:r.pos])
			} else {
				s = string(append(buf, r.doc[run:r.pos]...))
			}
			r.pos++
			return s, ""
		case c < 0x20:
			return "", reasonControl
		case c == '\\':
			buf = append(buf, r.doc[run:r.pos]...)
			r.pos++
			var reason string
			if buf, reason = r.escape(buf); reason != "" {
				return "", reason
			}
			run = r.pos
		case c < utf8.RuneSelf:
			r.pos++
		default:
			// DecodeRune reports RuneError with size 1 for an overlong form, an encoded surrogate, a
			// value above U+10FFFF, a stray continuation byte and a truncated sequence alike; the real
			// U+FFFD has size 3.
			rn, size := utf8.DecodeRune(r.doc[r.pos:])
			if rn == utf8.RuneError && size <= 1 {
				return "", reasonUTF8
			}
			if isNoncharacter(rn) {
				return "", reasonNoncharacter
			}
			r.pos += size
		}
	}
}

// escape reads the escape after a backslash (r.pos is on the byte after it) and appends what it
// stands for to buf.
func (r *reader) escape(buf []byte) ([]byte, string) {
	if r.pos >= len(r.doc) {
		return buf, reasonSyntax
	}
	e := r.doc[r.pos]
	r.pos++
	switch e {
	case '"', '\\', '/':
		return append(buf, e), ""
	case 'b':
		return append(buf, '\b'), ""
	case 'f':
		return append(buf, '\f'), ""
	case 'n':
		return append(buf, '\n'), ""
	case 'r':
		return append(buf, '\r'), ""
	case 't':
		return append(buf, '\t'), ""
	case 'u':
		u, ok := r.hex4()
		if !ok {
			return buf, reasonSyntax
		}
		switch {
		case u >= 0xD800 && u <= 0xDBFF:
			// A high surrogate needs a \u low surrogate straight after it.
			if len(r.doc)-r.pos < 2 || r.doc[r.pos] != '\\' || r.doc[r.pos+1] != 'u' {
				return buf, reasonSurrogate
			}
			r.pos += 2
			low, ok := r.hex4()
			if !ok {
				return buf, reasonSyntax
			}
			if low < 0xDC00 || low > 0xDFFF {
				return buf, reasonSurrogate
			}
			pair := 0x10000 + (u-0xD800)<<10 + (low - 0xDC00)
			if isNoncharacter(pair) {
				return buf, reasonNoncharacter
			}
			return utf8.AppendRune(buf, pair), ""
		case u >= 0xDC00 && u <= 0xDFFF:
			return buf, reasonSurrogate
		}
		if isNoncharacter(u) {
			return buf, reasonNoncharacter
		}
		return utf8.AppendRune(buf, u), ""
	}
	return buf, reasonSyntax
}

// isNoncharacter is a Unicode noncharacter: U+FDD0 to U+FDEF and the last two code points of each
// plane (RFC 7493 §2.1 forbids them in an I-JSON string).
func isNoncharacter(r rune) bool {
	return r >= 0xFDD0 && r <= 0xFDEF || r&0xFFFE == 0xFFFE
}

// hex4 reads four hexadecimal digits, either case.
func (r *reader) hex4() (rune, bool) {
	if len(r.doc)-r.pos < 4 {
		return 0, false
	}
	var u rune
	for _, c := range r.doc[r.pos : r.pos+4] {
		switch {
		case c >= '0' && c <= '9':
			u = u<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			u = u<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			u = u<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	r.pos += 4
	return u, true
}
