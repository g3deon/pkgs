package objectstore

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// ValidateKey reports whether key is a valid object key, which every Store checks before anything
// else. A refused key is ErrInvalidKey with the pairs "argument" ("key") and "reason", never the key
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
// several segments are wrong in different ways.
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

	segments := strings.Split(s, "/")
	// A prefix's last segment is whatever the caller has typed so far: it may be empty or a dot.
	whole := segments
	if prefix {
		whole = segments[:len(segments)-1]
	}
	for _, seg := range whole {
		if seg == "" {
			return "Empty segment"
		}
	}
	for _, seg := range whole {
		if seg == "." || seg == ".." {
			return "Dot segment"
		}
	}
	for _, seg := range segments {
		if len(seg) > MaxSegmentBytes {
			return "Segment too long"
		}
	}
	return ""
}
