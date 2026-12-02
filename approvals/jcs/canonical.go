package jcs

import (
	"cmp"
	"slices"
	"strconv"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// Canonicalize returns the RFC 8785 form of an accepted document: members sorted by their names'
// UTF-16 code units (§3.2.3), no whitespace (§3.2.1), strings escaped as §3.2.2.2 says, integers in
// decimal (§3.2.2.3 for the integers the reader accepts). A refused document is ErrMalformed, part=json.
func Canonicalize(doc []byte, maxBytes int) ([]byte, error) {
	v, reason := parse(doc, maxBytes)
	if reason != "" {
		return nil, fault.New(ErrMalformed, "part", "json", "reason", reason)
	}
	// Whitespace only shrinks the document and every escape is at least as long as what it stands
	// for, so the canonical form never outgrows the input.
	return v.appendCanonical(make([]byte, 0, len(doc))), nil
}

// CanonicalizeArgs is Canonicalize for the caller's own arguments: the same rules, but a refusal is
// ErrInvalidArgs, because the arguments are the caller's to fix, not a received document. It also
// refuses null anywhere (reason "Null"), as Decode does: arguments the executor could not decode must
// never be approved.
func CanonicalizeArgs(doc []byte, maxBytes int) ([]byte, error) {
	v, reason := parse(doc, maxBytes)
	if reason != "" {
		return nil, fault.New(ErrInvalidArgs, "reason", reason)
	}
	if hasNull(v) {
		return nil, fault.New(ErrInvalidArgs, "reason", reasonNull)
	}
	return v.appendCanonical(make([]byte, 0, len(doc))), nil
}

// Canonical is the RFC 8785 form of an accepted value, the bytes Canonicalize returns for the
// document it was parsed from; a caller that has parsed a document already uses it to compare the
// document with its canonical form without parsing twice.
func (v Value) Canonical() []byte { return v.appendCanonical(nil) }

func (v Value) appendCanonical(dst []byte) []byte {
	switch v.kind {
	case KindNull:
		return append(dst, "null"...)
	case KindBool:
		return strconv.AppendBool(dst, v.b)
	case KindInteger:
		return strconv.AppendInt(dst, v.n, 10)
	case KindString:
		return appendString(dst, v.s)
	case KindArray:
		dst = append(dst, '[')
		for i, item := range v.items {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = item.appendCanonical(dst)
		}
		return append(dst, ']')
	case KindObject:
		// The members are sorted on a copy: a Value keeps the document's order for the caller.
		sorted := slices.Clone(v.members)
		slices.SortFunc(sorted, func(a, b Member) int { return compareUTF16(a.Name, b.Name) })
		dst = append(dst, '{')
		for i, m := range sorted {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendString(dst, m.Name)
			dst = append(dst, ':')
			dst = m.Value.appendCanonical(dst)
		}
		return append(dst, '}')
	}
	return dst
}

const hexDigits = "0123456789abcdef"

// appendString writes s as RFC 8785 §3.2.2.2: the five short escapes, other controls as lowercase
// \u00xx, quote and backslash escaped, everything else (including / and DEL) as it is.
func appendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"':
			dst = append(dst, '\\', '"')
		case c == '\\':
			dst = append(dst, '\\', '\\')
		case c == '\b':
			dst = append(dst, '\\', 'b')
		case c == '\t':
			dst = append(dst, '\\', 't')
		case c == '\n':
			dst = append(dst, '\\', 'n')
		case c == '\f':
			dst = append(dst, '\\', 'f')
		case c == '\r':
			dst = append(dst, '\\', 'r')
		case c < 0x20:
			dst = append(dst, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"')
}

// compareUTF16 orders two valid UTF-8 strings by their UTF-16 code units (RFC 8785 §3.2.3), which
// is not the byte order: U+1F600 is the units D83D DE00 and sorts before U+FB33, though its UTF-8
// bytes sort after. Two runes that differ and are both below U+10000 compare as themselves; a
// supplementary one compares by its high surrogate against a BMP rune, and by its low surrogate
// against another with the same high one.
func compareUTF16(a, b string) int {
	for a != "" && b != "" {
		ra, sa := utf8.DecodeRuneInString(a)
		rb, sb := utf8.DecodeRuneInString(b)
		if ra != rb {
			if ua, ub := firstUnit(ra), firstUnit(rb); ua != ub {
				return cmp.Compare(ua, ub)
			}
			return cmp.Compare(ra, rb) // same high surrogate: the low one, in the same order as the rune
		}
		a, b = a[sa:], b[sb:]
	}
	// One is a prefix of the other, or both are empty: the shorter sorts first.
	return cmp.Compare(len(a), len(b))
}

func firstUnit(r rune) uint16 {
	if r < 0x10000 {
		return uint16(r)
	}
	return uint16(0xD800 + (r-0x10000)>>10)
}
