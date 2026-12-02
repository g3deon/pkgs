package local

import (
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

const hexDigits = "0123456789abcdef"

// isPlain reports whether a byte keeps its own form in a file name. Everything else, uppercase
// included, is escaped, so two keys that differ only in case never name the same file on a
// case-insensitive file system.
func isPlain(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
}

// encodeSegment is the file name of one key segment: the plain bytes stay, a dot stays except as
// the first byte (no name starts with a dot: ".tmp" is the store's own), and every other byte is
// "%" and two lowercase hex digits. Escaping per byte, never per character, also keeps NFC and NFD
// spellings of the same text apart on a file system that normalizes names.
func encodeSegment(segment string) string {
	var b strings.Builder
	b.Grow(len(segment))
	for i := 0; i < len(segment); i++ {
		c := segment[i]
		if isPlain(c) && (c != '.' || i > 0) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hexDigits[c>>4])
		b.WriteByte(hexDigits[c&0x0f])
	}
	return b.String()
}

// decodeName is the key segment a file name stands for, and false for a name the store did not
// make: one that does not decode, that is not the escape of what it decodes to (an uppercase hex
// digit, a needless escape), or that decodes to something no key segment can be.
func decodeName(name string) (string, bool) {
	if name == "" || name[0] == '.' || len(name) > objectstore.MaxSegmentBytes {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c != '%' {
			b.WriteByte(c)
			continue
		}
		if i+2 >= len(name) {
			return "", false
		}
		hi, lo := unhex(name[i+1]), unhex(name[i+2])
		if hi < 0 || lo < 0 {
			return "", false
		}
		b.WriteByte(byte(hi<<4 | lo))
		i += 2
	}
	segment := b.String()
	// "/" escapes to %2f and round-trips, but it is a separator, not part of a segment; ValidateKey
	// refuses what is left (a dot segment, a control character, bad UTF-8, a long segment).
	if strings.Contains(segment, "/") || objectstore.ValidateKey(segment) != nil {
		return "", false
	}
	if encodeSegment(segment) != name {
		return "", false
	}
	return segment, true
}

// unhex is the value of a lowercase hex digit, and -1 for any other byte.
func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	}
	return -1
}

// pathOf validates key and returns its path under the root, in slash form (os.Root takes it so on
// both platforms). A segment whose escaped form is over 255 bytes is the one key the other drivers
// accept and this one refuses, so it is reported as a key fault, never as a disk error.
func pathOf(key string) (string, error) {
	if err := objectstore.ValidateKey(key); err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(len(key))
	rest := key
	for {
		segment, after, more := strings.Cut(rest, "/")
		escaped := encodeSegment(segment)
		if len(escaped) > objectstore.MaxSegmentBytes {
			return "", fault.New(objectstore.ErrInvalidKey, "argument", "key", "reason", "Segment too long for a directory")
		}
		b.WriteString(escaped)
		if !more {
			return b.String(), nil
		}
		b.WriteByte('/')
		rest = after
	}
}
