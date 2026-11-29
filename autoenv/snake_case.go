package autoenv

import "strings"

// snakeCase converts a Go or JSON name to UPPER_SNAKE_CASE. A word starts at an uppercase letter
// after a lowercase letter or a digit (maxRetries), and at the last letter of an uppercase run when
// a lowercase letter follows (HTTPServer), unless that lowercase letter is followed by a digit,
// which keeps IPv4Config as one word. It works on bytes: names are ASCII in practice and a byte
// that is not an ASCII letter is kept as it is.
func snakeCase(name string) string {
	var b strings.Builder
	b.Grow(len(name) + 4)
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c == '.' || c == '-':
			b.WriteByte('_')
			continue
		case isUpper(c) && i > 0:
			prev := name[i-1]
			if isLower(prev) || isDigit(prev) || startsWordInRun(name, i) {
				b.WriteByte('_')
			}
		}
		b.WriteByte(c)
	}
	return strings.ToUpper(b.String())
}

// startsWordInRun reports whether the uppercase letter at i ends an uppercase run and begins a word
// of lowercase letters ("S" in HTTPServer), but not when that word is one letter and a digit ("P"
// in IPv4).
func startsWordInRun(name string, i int) bool {
	if !isUpper(name[i-1]) || i+1 >= len(name) || !isLower(name[i+1]) {
		return false
	}
	return i+2 >= len(name) || !isDigit(name[i+2])
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }
func isLower(c byte) bool { return c >= 'a' && c <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }
