package permissions

import (
	"bytes"
	"unicode/utf16"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// ParseSet reads a set from JSON:
//
//	["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]},
//	 {"permission": "atta:agents.edit.selected", "resources": ["7"], "deny": true}]
//
// An entry is a string (a grant with no resources) or an object, so a document stays short when it
// holds no lists; an object may carry "deny": true to be a denial. It reads in this order, and the
// first failure decides:
//
//  1. more than MaxDocumentBytes: Too large;
//  2. the structure of the whole document, all of it as Malformed JSON: invalid JSON, invalid UTF-8,
//     a byte order mark, a \u escape of a lone surrogate, trailing data, a top level that is not an
//     array, an element that is neither a string nor an object, a key other than permission,
//     resources and deny (case-sensitive, compared after unescaping), a repeated key, a missing
//     permission, a value of the wrong JSON type, null included, and a deny that is not the literal
//     true or false (false is the same as no key);
//  3. more than MaxGrants elements: Too many grants. The reader still scans the whole structure (so
//     Malformed JSON outranks every cap) but keeps no more than cap + 1 elements of any list (the
//     grants of a set, the resources of a grant), so a hostile document the caps cut off costs a
//     few times its size in memory; a valid document of MaxDocumentBytes allocates up to about
//     twenty times its size in all (measured: 13.4 times with every grant full of decimal IDs, 19.0
//     times with one-byte resources), and repeated grants add nothing to it; denials add under one
//     (19.2 times for 1 MiB of denials of 1,024 one-byte IDs, 19.8 for 512 list names of 36 shared
//     IDs), so it is still about twenty;
//  4. each entry from the left, as NewGrant or NewDenial checks it, with the pair grant (its
//     zero-based index).
//
// The structure goes first and has one reason so that two JSON libraries never disagree on which
// structural problem they saw first. encoding/json cannot read it, because it folds the case of keys,
// keeps the last of two equal keys and turns a lone surrogate into U+FFFD, so the document is walked
// by a small reader of its own that accepts only this grammar.
//
// Entries with the same permission text and the same kind (grants with grants, denials with denials)
// are merged, and the resource cap holds after merging: the entry whose merge takes a permission over
// MaxResources distinct resources is Too many resources with its own grant index (the later entry, the
// one that crossed), so every set ParseSet returns marshals to a document ParseSet accepts. A set
// meets the catalog separately: Catalog.CheckSet when an issuer assigns it, Catalog.Admit when an
// enforcer loads it.
func ParseSet(data []byte) (Set, error) {
	if len(data) > MaxDocumentBytes {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonTooLarge)
	}
	if !utf8.Valid(data) {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonMalformedJSON)
	}
	raws, ok := scanSet(data)
	if !ok {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonMalformedJSON)
	}
	if len(raws) > MaxGrants {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonTooManyGrants)
	}
	b := newBuild(len(raws))
	for i, r := range raws {
		g, p := buildGrant(r.permission, r.resources, r.hasResources, r.deny)
		if p == nil {
			p = b.add(g)
		}
		if p != nil {
			return Set{}, p.fault(i)
		}
	}
	return b.set(), nil
}

// MarshalJSON writes the canonical form: entries sorted by permission text (bytewise) and, for one
// text, the grant before the denial; resources sorted and unique; a grant without resources as a plain
// string; an object's keys in the order permission, resources, deny; deny written only as true, so a
// denial is always an object; no whitespace and no escapes (every valid text and resource is ASCII
// that JSON writes as it is). The canonical form is never longer than the ParseSet input it came from.
func (s Set) MarshalJSON() ([]byte, error) {
	out := []byte{'['}
	for i, e := range s.entries() {
		if i > 0 {
			out = append(out, ',')
		}
		if len(e.resources) == 0 && !e.denial {
			out = append(out, '"')
			out = append(out, e.text...)
			out = append(out, '"')
			continue
		}
		out = append(out, `{"permission":"`...)
		out = append(out, e.text...)
		out = append(out, '"')
		if len(e.resources) > 0 {
			out = append(out, `,"resources":[`...)
			for j, r := range e.resources {
				if j > 0 {
					out = append(out, ',')
				}
				out = append(out, '"')
				out = append(out, r...)
				out = append(out, '"')
			}
			out = append(out, ']')
		}
		if e.denial {
			out = append(out, `,"deny":true`...)
		}
		out = append(out, '}')
	}
	return append(out, ']'), nil
}

// UnmarshalJSON is ParseSet, so a Set field of a larger document is read as strictly as a set on
// its own, and a null is refused like any other element that is not a set. It resets the receiver to
// the zero Set before it reads, so a failed decode leaves an empty set and never the one the receiver
// held before.
func (s *Set) UnmarshalJSON(data []byte) error {
	// A failed decode must not keep the set the receiver held before it.
	*s = Set{}
	set, err := ParseSet(data)
	if err != nil {
		return err
	}
	*s = set
	return nil
}

// rawGrant is a grant as written, before any rule about permissions or resources is applied.
type rawGrant struct {
	permission   string
	resources    []string
	hasResources bool
	// deny is the value of the key deny; false is the same as no key.
	deny bool
}

// scanSet reads the structure of a set document: it accepts exactly the grammar of ParseSet and
// nothing else, so anything it does not understand is Malformed JSON by construction. It does not
// stop at the cap: a bad element after the 1,025th is still malformed, which outranks Too many
// grants.
func scanSet(data []byte) ([]rawGrant, bool) {
	s := &scanner{data: data}
	var grants []rawGrant
	ok := s.array(func() bool {
		g, ok := s.grant()
		if len(grants) <= MaxGrants {
			grants = append(grants, g)
		}
		return ok
	})
	if !ok || !s.atEnd() {
		return nil, false
	}
	return grants, true
}

// grant reads one element: a permission string or an object.
func (s *scanner) grant() (rawGrant, bool) {
	var g rawGrant
	s.skipSpace()
	if s.peek() == '"' {
		permission, ok := s.str()
		g.permission = permission
		return g, ok
	}
	var seenPermission, seenDeny bool
	ok := s.object(func(key string) bool {
		switch key {
		case "deny":
			if seenDeny {
				return false
			}
			seenDeny = true
			var ok bool
			g.deny, ok = s.boolean()
			return ok
		case "permission":
			if seenPermission {
				return false
			}
			seenPermission = true
			var ok bool
			g.permission, ok = s.str()
			return ok
		case "resources":
			if g.hasResources {
				return false
			}
			g.hasResources = true
			var ok bool
			g.resources, ok = s.strings(MaxResources)
			return ok
		}
		return false
	})
	return g, ok && seenPermission
}

// scanner reads the JSON this package accepts. It is not a general JSON reader: every method reports
// false for anything outside the grammar it was asked for, which is how a type that is not the
// expected one (a number, null, a nested array) becomes Malformed JSON without being parsed.
type scanner struct {
	data []byte
	pos  int
}

// skipSpace skips the four whitespace bytes JSON has.
func (s *scanner) skipSpace() {
	for s.pos < len(s.data) {
		switch s.data[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			return
		}
	}
}

// peek is the next byte after whitespace, or 0 at the end (a NUL is never a valid token start).
func (s *scanner) peek() byte {
	s.skipSpace()
	if s.pos >= len(s.data) {
		return 0
	}
	return s.data[s.pos]
}

// consume takes c when it is the next byte after whitespace.
func (s *scanner) consume(c byte) bool {
	if s.peek() != c || s.pos >= len(s.data) {
		return false
	}
	s.pos++
	return true
}

// atEnd is true when only whitespace is left, so trailing data is refused.
func (s *scanner) atEnd() bool {
	s.skipSpace()
	return s.pos == len(s.data)
}

// boolean reads the literal true or false and nothing else: null, a number, a string and a capital are
// refused, and so is a literal glued to what follows it (the object's reader wants a comma or a brace
// next), which is what serde's bool refuses too.
func (s *scanner) boolean() (value, ok bool) {
	s.skipSpace()
	rest := s.data[s.pos:]
	switch {
	case bytes.HasPrefix(rest, []byte("true")):
		s.pos += len("true")
		return true, true
	case bytes.HasPrefix(rest, []byte("false")):
		s.pos += len("false")
		return false, true
	}
	return false, false
}

// array reads [ element, element ]; element reads one value and says whether it was well formed.
func (s *scanner) array(element func() bool) bool {
	if !s.consume('[') {
		return false
	}
	if s.consume(']') {
		return true
	}
	for {
		if !element() {
			return false
		}
		if s.consume(',') {
			continue
		}
		return s.consume(']')
	}
}

// object reads { "key": value, ... }; member reads the value of key (the colon is already taken) and
// says whether the key is known, not repeated and its value well formed.
func (s *scanner) object(member func(key string) bool) bool {
	if !s.consume('{') {
		return false
	}
	for {
		key, ok := s.str()
		if !ok || !s.consume(':') || !member(key) {
			return false
		}
		if s.consume(',') {
			continue
		}
		return s.consume('}')
	}
}

// strings reads an array of strings. An empty array is a non-nil empty slice, which is how a key
// that is present with no elements is told from an absent one.
//
// Every element is read, so a malformed one anywhere still decides, but no more than limit + 1 are
// kept: one past the cap is all the caller needs to see that the cap was crossed, and what is kept
// never grows with a document of empty strings.
func (s *scanner) strings(limit int) ([]string, bool) {
	list := []string{}
	ok := s.array(func() bool {
		item, ok := s.str()
		if len(list) <= limit {
			list = append(list, item)
		}
		return ok
	})
	return list, ok
}

// str reads a JSON string and returns its text with the escapes resolved. It refuses a control
// byte, an unknown escape and a \u surrogate that is not part of a pair. (Invalid UTF-8 was refused
// for the whole document before this reader ran.)
func (s *scanner) str() (string, bool) {
	if s.peek() != '"' {
		return "", false
	}
	s.pos++
	start := s.pos
	for s.pos < len(s.data) {
		switch c := s.data[s.pos]; {
		case c == '"':
			text := string(s.data[start:s.pos])
			s.pos++
			return text, true
		case c == '\\':
			return s.escaped(start)
		case c < 0x20:
			return "", false
		}
		s.pos++
	}
	return "", false
}

// escaped finishes a string that has an escape in it, from the start of its text.
func (s *scanner) escaped(start int) (string, bool) {
	buf := append([]byte(nil), s.data[start:s.pos]...)
	for s.pos < len(s.data) {
		c := s.data[s.pos]
		s.pos++
		switch {
		case c == '"':
			return string(buf), true
		case c < 0x20:
			return "", false
		case c != '\\':
			buf = append(buf, c)
			continue
		}
		if s.pos >= len(s.data) {
			return "", false
		}
		esc := s.data[s.pos]
		s.pos++
		switch esc {
		case '"', '\\', '/':
			buf = append(buf, esc)
		case 'b':
			buf = append(buf, '\b')
		case 'f':
			buf = append(buf, '\f')
		case 'n':
			buf = append(buf, '\n')
		case 'r':
			buf = append(buf, '\r')
		case 't':
			buf = append(buf, '\t')
		case 'u':
			r, ok := s.unicodeEscape()
			if !ok {
				return "", false
			}
			buf = utf8.AppendRune(buf, r)
		default:
			return "", false
		}
	}
	return "", false
}

// unicodeEscape reads the four hex digits after \u. A high surrogate must be followed by \u and a
// low one, and a low surrogate may not come alone: serde refuses both and Go's decoder would hide
// them as U+FFFD, so this is checked by hand.
func (s *scanner) unicodeEscape() (rune, bool) {
	first, ok := s.hex4()
	if !ok {
		return 0, false
	}
	switch {
	case first >= 0xD800 && first < 0xDC00:
		if s.pos+1 >= len(s.data) || s.data[s.pos] != '\\' || s.data[s.pos+1] != 'u' {
			return 0, false
		}
		s.pos += 2
		second, ok := s.hex4()
		if !ok || second < 0xDC00 || second >= 0xE000 {
			return 0, false
		}
		return utf16.DecodeRune(first, second), true
	case first >= 0xDC00 && first < 0xE000:
		return 0, false
	}
	return first, true
}

func (s *scanner) hex4() (rune, bool) {
	if s.pos+4 > len(s.data) {
		return 0, false
	}
	var r rune
	for _, c := range s.data[s.pos : s.pos+4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	s.pos += 4
	return r, true
}
