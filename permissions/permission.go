package permissions

import (
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Permission is a parsed permission text, service:domain.action or service:domain.action.scope.
// Its zero value is the empty text, which is not a permission: nothing grants it and no constructor
// returns it without an error.
type Permission struct {
	text string
	// colon is where the service ends and scopeDot where the scope starts (the dot before it), both
	// byte offsets into text. A valid text is at most 127 bytes, so a byte holds them; scopeDot is 0
	// for a text without a scope because a dot can never be the first byte.
	colon, scopeDot uint8
}

// Parse reads the text of one permission. The grammar is
//
//	permission = service ":" domain "." action [ "." scope ]
//	segment    = [a-z] [a-z0-9_]{0,30}
//
// so a text has one spelling: no capitals, no spaces, no hyphen, no wildcard, and nothing is
// trimmed or folded, which keeps every implementation from disagreeing on a normalization. The
// word all is reserved as a service, a domain or an action; as a scope, all means every resource of
// the permission and own the resources the caller owns (see Allows), and any other word is a list.
//
// The first rule broken, in the order of the design, decides the fault's reason: Empty, Too long (over
// 127 bytes), Invalid character (the whole text is scanned, so a capital, a star or a non-ASCII byte
// lands here), No service, Too many colons, the service segment, Too few segments, Too many segments,
// each segment from the left (Empty segment, Segment too long, Segment must start with a letter) and
// last Reserved word. Because Reserved word is the last check, all:jobs is Too few segments and
// all:jobs.all is Reserved word, and :jobs.retry is Empty segment (the service is empty), not No
// service. The fault never holds the text given.
//
// The service is checked as a lone segment before the pieces after the colon are counted, so a dot in
// it (a.b:c.d) is Invalid character, not a text with a longer service.
func Parse(text string) (Permission, error) {
	p, reason := parsePermission(text)
	if reason != "" {
		return Permission{}, fault.New(ErrInvalidPermission, "reason", reason)
	}
	return p, nil
}

// parsePermission is Parse without a fault, so Set.Can can use it without allocating.
func parsePermission(text string) (Permission, string) {
	if text == "" {
		return Permission{}, reasonEmpty
	}
	if len(text) > MaxPermissionBytes {
		return Permission{}, reasonTooLong
	}
	colon, colons := -1, 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '_', c == '.':
		case c == ':':
			if colons == 0 {
				colon = i
			}
			colons++
		default:
			return Permission{}, reasonInvalidCharacter
		}
	}
	switch {
	case colons == 0:
		return Permission{}, reasonNoService
	case colons > 1:
		return Permission{}, reasonTooManyColons
	}
	// The service is checked before the pieces after the colon are counted. A dot in it (a.b:c.d)
	// is refused here, by the same helper a catalog's service goes through.
	if reason := checkSegment(text[:colon]); reason != "" {
		return Permission{}, reason
	}
	rest := text[colon+1:]
	dots := strings.Count(rest, ".")
	switch {
	case dots < 1:
		return Permission{}, reasonTooFewSegments
	case dots > 2:
		return Permission{}, reasonTooManySegments
	}

	// Each piece, left to right, so the first one to fail decides the reason.
	for start := colon + 1; ; {
		end := len(text)
		if i := strings.IndexByte(text[start:], '.'); i >= 0 {
			end = start + i
		}
		if reason := checkSegment(text[start:end]); reason != "" {
			return Permission{}, reason
		}
		if end == len(text) {
			break
		}
		start = end + 1
	}

	p := Permission{text: text, colon: uint8(colon)}
	if dots == 2 {
		p.scopeDot = uint8(colon + 1 + strings.LastIndexByte(rest, '.'))
	}

	if isReserved(p.Service()) || isReserved(p.domain()) || isReserved(p.action()) {
		return Permission{}, reasonReserved
	}
	return p, ""
}

// checkSegment is the rule of one segment, the same for the pieces of a permission and for a
// catalog's service and scopes, so the two cannot drift. Reserved words are the caller's business.
func checkSegment(s string) string {
	if s == "" {
		return reasonEmptySegment
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return reasonInvalidCharacter
		}
	}
	if len(s) > MaxSegmentBytes {
		return reasonSegmentTooLong
	}
	if s[0] < 'a' || s[0] > 'z' {
		return reasonSegmentStart
	}
	return ""
}

func isReserved(segment string) bool { return segment == "all" }

// scopeKind is what a scope is, decided by its word alone: allows reads no catalog, so the kind must be
// readable from the text of a grant. all and own are the two words with a kind of their own; every
// other word is a list.
type scopeKind uint8

const (
	kindNone scopeKind = iota // no scope
	kindAll
	kindOwn
	kindList
)

// kind is the kind of the permission's scope.
func (p Permission) kind() scopeKind {
	if p.scopeDot == 0 {
		return kindNone
	}
	switch p.text[p.scopeDot+1:] {
	case "all":
		return kindAll
	case "own":
		return kindOwn
	}
	return kindList
}

// String is the exact text; a valid text has one spelling, so parsing it again gives the same
// Permission.
func (p Permission) String() string { return p.text }

// Service is the part before the colon.
func (p Permission) Service() string { return p.text[:p.colon] }

// Name is domain.action, the entry a catalog declares.
func (p Permission) Name() string {
	if p.text == "" {
		return ""
	}
	return p.text[p.colon+1 : p.nameEnd()]
}

// Scope is the optional third segment, or "" when there is none.
func (p Permission) Scope() string {
	if p.scopeDot == 0 {
		return ""
	}
	return p.text[p.scopeDot+1:]
}

func (p Permission) nameEnd() int {
	if p.scopeDot == 0 {
		return len(p.text)
	}
	return int(p.scopeDot)
}

func (p Permission) domain() string {
	name := p.Name()
	return name[:strings.IndexByte(name, '.')]
}

func (p Permission) action() string {
	name := p.Name()
	return name[strings.IndexByte(name, '.')+1:]
}
