package messaging

// maxNameBytes leaves room for the ".retry.<delay>" suffix of a delay queue under AMQP's 255 bytes.
const maxNameBytes = 200

// The reasons of a refused name, shared by messages and subscriptions.
const (
	reasonEmpty     = "empty"
	reasonTooLong   = "too long"
	reasonMalformed = "malformed"
	reasonWildcard  = "wildcard"
)

// ValidName reports whether s is a name a topic, a queue or an exchange may have: dot-separated
// segments, each of one or more of A-Z, a-z, 0-9, "_" and "-", at most 200 bytes in all. So "order.paid"
// and "user.emailUpdated" are names, and "", "a..b", ".a", "a.", "a b", "order.*" and "order.#" are
// not. There are no wildcards: a broker that matched patterns would give a behavior memory does not
// have. A queue and an exchange have further rules of their own, which are not part of this one.
func ValidName(s string) bool { return nameReason(s) == "" }

// nameReason is "" for a valid name, else the reason it is refused: a wildcard is named as such even
// when the name is malformed in other ways too.
func nameReason(s string) string {
	switch {
	case s == "":
		return reasonEmpty
	case len(s) > maxNameBytes:
		return reasonTooLong
	}
	malformed := false
	segmentBytes := 0
	for i := range len(s) {
		switch c := s[i]; {
		case c == '*' || c == '#':
			return reasonWildcard
		case c == '.':
			malformed = malformed || segmentBytes == 0
			segmentBytes = 0
		case isNameByte(c):
			segmentBytes++
		default:
			malformed = true
		}
	}
	if malformed || segmentBytes == 0 {
		return reasonMalformed
	}
	return ""
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}
