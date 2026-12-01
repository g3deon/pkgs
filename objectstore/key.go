package objectstore

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// ValidateKey reports whether key is a valid object key, which every Store checks first (see Store
// for the order of checks). A refused key is ErrInvalidKey with the pairs "argument" ("key") and "reason", never the key
// itself. The first rule broken, in this order, is the reason: "Empty", "Too long" (over
// MaxKeyBytes), "Invalid UTF-8", "Control character" (unicode.IsControl), "Backslash", "Leading
// slash", "Trailing slash", "Empty segment" (//), "Dot segment" (. or ..) and "Segment too long"
// (over MaxSegmentBytes).
//
// Everything else is allowed: spaces, %, #, ?, ~, uppercase, any Unicode. Keys are compared as
// bytes: "A" and "a" are two keys, and so are "é" in NFC and in NFD.
func ValidateKey(key string) error {
	if reason := checkKey(key, false); reason != "" {
		return fault.New(ErrInvalidKey, "argument", "key", "reason", reason)
	}
	return nil
}

// ValidatePrefix reports whether prefix is a valid List prefix: "" (everything) or the rules of
// ValidateKey with "argument" "prefix", except that the last segment may be partial. It is not
// checked for "." or "..", so "a/." lists "a/.hidden", and "Empty" and "Trailing slash" do not apply,
// so "a/" is a prefix. Its length is still checked.
func ValidatePrefix(prefix string) error {
	if reason := checkKey(prefix, true); reason != "" {
		return fault.New(ErrInvalidKey, "argument", "prefix", "reason", reason)
	}
	return nil
}

// checkKey returns the first rule s breaks, or "" when it breaks none. Whole-string rules come first,
// then one pass over the segments per rule, so the reason follows the documented order even when
// several segments are wrong in different ways. It allocates nothing: every Store method runs it.
func checkKey(s string, prefix bool) string {
	if s == "" {
		if prefix {
			return ""
		}
		return "Empty"
	}
	if len(s) > MaxKeyBytes {
		return "Too long"
	}
	if !utf8.ValidString(s) {
		return "Invalid UTF-8"
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "Control character"
		}
	}
	if strings.Contains(s, `\`) {
		return "Backslash"
	}
	if s[0] == '/' {
		return "Leading slash"
	}
	if !prefix && s[len(s)-1] == '/' {
		return "Trailing slash"
	}

	// A prefix's last segment is whatever the caller has typed so far: it may be empty or a dot, so
	// the first two rules skip it.
	if anySegment(s, !prefix, isEmpty) {
		return "Empty segment"
	}
	if anySegment(s, !prefix, isDot) {
		return "Dot segment"
	}
	if anySegment(s, true, isTooLong) {
		return "Segment too long"
	}
	return ""
}

// anySegment reports whether bad holds for a segment of s, split at "/", without allocating. The last
// segment is tested only when includeLast is true.
func anySegment(s string, includeLast bool, bad func(segment string) bool) bool {
	for {
		segment, rest, found := strings.Cut(s, "/")
		if !found {
			return includeLast && bad(segment)
		}
		if bad(segment) {
			return true
		}
		s = rest
	}
}

func isEmpty(segment string) bool   { return segment == "" }
func isDot(segment string) bool     { return segment == "." || segment == ".." }
func isTooLong(segment string) bool { return len(segment) > MaxSegmentBytes }
