package permissions

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.g3deon.com/pkgs/fault"
)

// Definition is one permission a service declares: a local name (domain.action, the service is the
// catalog's), what it is for, and the scopes a grant of it may carry. Without scopes the permission
// has the shape with no scope; with scopes, a grant must name one of them. The scopes all and own are
// declared like any other: all means every resource of the permission and own the resources the caller
// owns (see Allows); any other word is a list. A catalog declares no denials: what may be denied
// follows from what may be granted (see Check).
//
// Every scope of one permission selects the same kind of resource, the one its domain names
// (agents.edit.all and agents.edit.selected both act on agents). A different kind of resource is a
// different permission (teams.edit.selected), never a scope. A catalog cannot check this, so it is
// the author's rule, and Allows relies on it when scope all covers every scope.
type Definition struct {
	Name        string
	Description string
	Scopes      []string
}

// Catalog is what one service says it understands: the permissions an issuer may assign. It is
// immutable and its zero value declares nothing and has no service, which is what a failed load that
// was ignored leaves behind. It refuses everything, so an enforcer cannot skip the catalog by accident:
// Check, CheckSet and Admit return ErrInvalidCatalog with the reason Zero catalog (and no other pair),
// a zero Grant included.
type Catalog struct {
	service     string
	definitions []Definition
	// index maps a name to its place in definitions.
	index map[string]int
}

// NewCatalog checks the service and the definitions, in this order, and the first failure decides.
// The fault is ErrInvalidCatalog with the pairs field (service, permissions, name, description or
// scopes), index (the permission's, when there is one), reason, and name once the name is valid:
//
//   - the service is a lone segment: Empty segment, Invalid character, Segment too long, Segment must
//     start with a letter, then Reserved word for all;
//   - no definitions: No permissions; over MaxCatalogPermissions: Too many permissions;
//   - then each definition from the left: its name, its description, how many scopes it has, then its
//     scopes left to right.
//   - a name is domain.action: Empty, Too long (over 63 bytes), Invalid character (outside a-z 0-9 _
//     .), Not domain.action (not exactly two pieces), each segment's own reason, Reserved word (all as
//     the domain or the action), Repeated name (the later occurrence's index, with the pair name, which is valid);
//   - a description is 1 to 256 bytes with no control character, which is Unicode category Cc
//     (U+0000-U+001F and U+007F-U+009F, what Rust's char::is_control gives): Empty, Too long, Control
//     character;
//   - more than MaxScopes (32) scopes: Too many scopes, with the pair field scopes, checked before
//     any scope is looked at, so a document of 33 bad scopes is Too many scopes;
//   - a scope is a lone segment, as the service is (all is allowed), and a repeat is Repeated scope.
//
// Absent and empty Scopes are the same. The catalog keeps its own copies of what it was given.
func NewCatalog(service string, definitions ...Definition) (Catalog, error) {
	if reason := checkSegment(service); reason != "" {
		return Catalog{}, catalogFault("service", -1, reason, "")
	}
	if isReserved(service) {
		return Catalog{}, catalogFault("service", -1, reasonReserved, "")
	}
	switch {
	case len(definitions) == 0:
		return Catalog{}, catalogFault("permissions", -1, reasonNoPermissions, "")
	case len(definitions) > MaxCatalogPermissions:
		return Catalog{}, catalogFault("permissions", -1, reasonTooManyPermissions, "")
	}

	owned := make([]Definition, len(definitions))
	index := make(map[string]int, len(definitions))
	for i, d := range definitions {
		if reason := checkName(d.Name); reason != "" {
			return Catalog{}, catalogFault("name", i, reason, "")
		}
		if _, repeated := index[d.Name]; repeated {
			return Catalog{}, catalogFault("name", i, reasonRepeatedName, d.Name)
		}
		if reason := checkDescription(d.Description); reason != "" {
			return Catalog{}, catalogFault("description", i, reason, d.Name)
		}
		if len(d.Scopes) > MaxScopes {
			return Catalog{}, catalogFault("scopes", i, reasonTooManyScopes, d.Name)
		}
		seen := make(map[string]struct{}, len(d.Scopes))
		for _, scope := range d.Scopes {
			reason := checkSegment(scope)
			if _, repeated := seen[scope]; reason == "" && repeated {
				reason = reasonRepeatedScope
			}
			if reason != "" {
				return Catalog{}, catalogFault("scopes", i, reason, d.Name)
			}
			seen[scope] = struct{}{}
		}
		index[d.Name] = i
		owned[i] = Definition{Name: d.Name, Description: d.Description}
		if len(d.Scopes) > 0 {
			owned[i].Scopes = slices.Clone(d.Scopes)
		}
	}
	return Catalog{service: service, definitions: owned, index: index}, nil
}

// ParseCatalog reads a catalog from JSON:
//
//	{"service": "atta", "permissions": [
//	  {"name": "jobs.retry", "description": "Retry a failed job"},
//	  {"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "selected"]}
//	]}
//
// It reads like ParseSet: more than MaxDocumentBytes is Too large; then the structure of the whole
// document, all as Malformed JSON with no field (the same strictness as sets: a key other than
// service and permissions, or name, description and scopes, a repeated key, a missing service,
// permissions, name or description, a wrong type, null, a lone surrogate, trailing data); and then
// NewCatalog's rules, in its order. Like ParseSet it scans the whole structure but keeps no more than
// cap + 1 permissions, and cap + 1 scopes of a permission.
func ParseCatalog(data []byte) (Catalog, error) {
	if len(data) > MaxDocumentBytes {
		return Catalog{}, catalogFault("", -1, reasonTooLarge, "")
	}
	if !utf8.Valid(data) {
		return Catalog{}, catalogFault("", -1, reasonMalformedJSON, "")
	}
	service, definitions, ok := scanCatalog(data)
	if !ok {
		return Catalog{}, catalogFault("", -1, reasonMalformedJSON, "")
	}
	return NewCatalog(service, definitions...)
}

// Service is the service the catalog declares permissions for.
func (c Catalog) Service() string { return c.service }

// Permissions returns the definitions in the order they were declared, as copies the caller may
// change.
func (c Catalog) Permissions() []Definition {
	if len(c.definitions) == 0 {
		return nil
	}
	out := make([]Definition, len(c.definitions))
	for i, d := range c.definitions {
		out[i] = d
		out[i].Scopes = slices.Clone(d.Scopes)
	}
	return out
}

// Check says whether an issuer may assign the grant, or why not, as ErrNotInCatalog with the pairs
// permission and reason. The first rule broken decides: Other service, Unknown permission (the name
// is not declared), Scope not allowed (a scope on a permission declared without scopes), Scope
// required (no scope on one declared with scopes), Scope not admitted (a scope the definition does not
// list). A zero Grant is ErrInvalidGrant, Zero grant, on a catalog that has a service; the zero
// Catalog refuses every grant, a zero one included, as ErrInvalidCatalog with the reason Zero catalog.
//
// A denial is held to the rules of the grant of the same text, with one exception: the denial of scope
// all needs the permission to declare scopes, not to declare all, because it is the only way to deny a
// whole scoped permission. For a permission declared with scopes own and selected, the denial of
// ...all is admitted, the denial of ...selected with resources is admitted, the denial of ...teams is
// Scope not admitted; on a permission declared without scopes it is Scope not allowed, as the grant is;
// and a denial of a name the catalog does not declare is Unknown permission, which catches a mistyped
// denial before it protects nothing.
//
// The check is by permission and scope only: the resources of a list are the issuer's own data and
// are not looked up here.
func (c Catalog) Check(g Grant) error {
	if c.service == "" {
		return catalogFault("", -1, reasonZeroCatalog, "")
	}
	p := g.permission
	if p.text == "" {
		return fault.New(ErrInvalidGrant, "reason", reasonZeroGrant)
	}
	if reason := c.refusal(p, g.deny); reason != "" {
		return fault.New(ErrNotInCatalog, "permission", p.text, "reason", reason)
	}
	return nil
}

// refusal is why the catalog does not admit a grant (or, when deny, a denial) of a permission that
// parsed, in Check's order, or "" when it does. It reads the permission only, never the resources.
func (c Catalog) refusal(p Permission, deny bool) string {
	if p.Service() != c.service {
		return reasonOtherService
	}
	i, ok := c.index[p.Name()]
	if !ok {
		return reasonUnknownPermission
	}
	scopes, scope := c.definitions[i].Scopes, p.Scope()
	switch {
	case len(scopes) == 0 && scope != "":
		return reasonScopeNotAllowed
	case len(scopes) > 0 && scope == "":
		return reasonScopeRequired
	case deny && scope == "all":
		// The only way to deny a whole scoped permission: it needs scopes, not all among them.
		return ""
	case scope != "" && !slices.Contains(scopes, scope):
		return reasonScopeNotAdmitted
	}
	return ""
}

// CheckSet checks the grants and the denials of the catalog's own service, in canonical order, and
// returns the first failure as Check gives it (its pair permission names the entry). Entries of other
// services are not its business. It is nil exactly when Check accepts every entry of the service. The
// zero Catalog refuses every set, the empty one included, as ErrInvalidCatalog with the reason Zero
// catalog, so a program that ignored a failed load does not pass a set unchecked.
//
// It refuses a whole set over one entry, which is what an issuer wants when it assigns one: it checks a
// whole set with it; an enforcer, which must not refuse a caller over one stale grant, uses Admit.
func (c Catalog) CheckSet(s Set) error {
	if c.service == "" {
		return catalogFault("", -1, reasonZeroCatalog, "")
	}
	prefix := c.service + ":"
	for _, e := range s.entries() {
		if !strings.HasPrefix(e.text, prefix) {
			continue
		}
		if err := c.Check(e.grant()); err != nil {
			return err
		}
	}
	return nil
}

// Refused is a grant a catalog did not admit (never a denial: Admit keeps those): its permission text,
// which parsed and is a catalog word, and the reason Check gives (Unknown permission, Scope not
// allowed, Scope required or Scope not admitted). It never holds a resource, so it is safe to log.
type Refused struct {
	Permission string
	Reason     string
}

// Admit is what an enforcer calls on a set it loaded: it keeps the grants the catalog admits and lists
// the ones it refuses. CheckSet refuses the whole set over one entry, so a catalog that dropped a scope
// would lock out every subject who still holds it, and the easy way out is to skip the check; Admit
// drops the grant and keeps the caller.
//
// The entries are walked in canonical order. An entry of another service is in neither result: it is
// not this catalog's to admit, so an enforcer that serves two services admits with each catalog and
// joins the two sets (a denial only ever touches requirements of its own service, so nothing is lost
// between them). A grant Check accepts is in admitted with its resources; any other grant is one
// Refused, so refused is in canonical order and nil when there is none. Admit keeps every denial of the
// catalog's service, declared or not, and never lists one as refused: a denial can only take access
// away, and dropping one a catalog no longer declares would give back what it took.
//
// So admitted never allows what s does not, and denies, for the catalog's service, exactly what s
// denies. CheckSet(s) is nil exactly when Check accepts every entry of the service; when it is nil,
// Admit refuses nothing, and the grants Admit refuses are exactly the grants Check refuses.
//
// err is only ErrInvalidCatalog with the reason Zero catalog (and no other pair), on the zero
// Catalog, and then admitted is the zero Set and refused nil. An enforcer passes to Allows only the Set
// Admit returned: Allows reads no catalog, and scope all and scope own are the two that reach past
// their own text.
func (c Catalog) Admit(s Set) (admitted Set, refused []Refused, err error) {
	if c.service == "" {
		return Set{}, nil, catalogFault("", -1, reasonZeroCatalog, "")
	}
	prefix := c.service + ":"
	kept := make(map[string][]string, len(s.grants))
	var keptDenials map[string][]string
	for _, e := range s.entries() {
		if !strings.HasPrefix(e.text, prefix) {
			continue
		}
		if e.denial {
			// A denial only takes access away: it stays whether the catalog declares it or not.
			if keptDenials == nil {
				keptDenials = make(map[string][]string)
			}
			keptDenials[e.text] = e.resources
			continue
		}
		// The text parsed when the grant was built, so it parses again.
		p, _ := parsePermission(e.text)
		if reason := c.refusal(p, false); reason != "" {
			refused = append(refused, Refused{Permission: e.text, Reason: reason})
			continue
		}
		// The list is shared with s: both are immutable, and a later NewSet copies before it grows.
		kept[e.text] = e.resources
	}
	return newSet(kept, keptDenials), refused, nil
}

// checkName is the rule of a definition's name, domain.action.
func checkName(name string) string {
	if name == "" {
		return reasonEmpty
	}
	if len(name) > maxNameBytes {
		return reasonTooLong
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '.') {
			return reasonInvalidCharacter
		}
	}
	domain, action, ok := strings.Cut(name, ".")
	if !ok || strings.Contains(action, ".") {
		return reasonNotDomainAction
	}
	for _, segment := range [...]string{domain, action} {
		if reason := checkSegment(segment); reason != "" {
			return reason
		}
	}
	if isReserved(domain) || isReserved(action) {
		return reasonReserved
	}
	return ""
}

// checkDescription is 1 to 256 bytes with no control character, which is Unicode category Cc:
// U+0000-U+001F and U+007F-U+009F, the C1 block included (what Rust's char::is_control gives). The C1
// controls are two bytes in UTF-8, so the text is read by runes. A string that is not valid UTF-8 can
// only come from NewCatalog, since ParseCatalog refuses it first; its bytes read as U+FFFD, which is
// not a control character.
func checkDescription(d string) string {
	if d == "" {
		return reasonEmpty
	}
	if len(d) > MaxDescriptionBytes {
		return reasonTooLong
	}
	for _, r := range d {
		if unicode.IsControl(r) {
			return reasonControlCharacter
		}
	}
	return ""
}

// catalogFault builds the fault of a refused catalog. field "" and index -1 are left out, as is name
// "": a structural problem has no field, and a name is given only once it is valid.
func catalogFault(field string, index int, reason, name string) error {
	args := make([]any, 0, 8)
	if field != "" {
		args = append(args, "field", field)
	}
	if index >= 0 {
		args = append(args, "index", index)
	}
	args = append(args, "reason", reason)
	if name != "" {
		args = append(args, "name", name)
	}
	return fault.New(ErrInvalidCatalog, args...)
}

// scanCatalog reads the structure of a catalog document, as scanSet does for a set.
func scanCatalog(data []byte) (service string, definitions []Definition, ok bool) {
	s := &scanner{data: data}
	var seenService, seenPermissions bool
	ok = s.object(func(key string) bool {
		switch key {
		case "service":
			if seenService {
				return false
			}
			seenService = true
			var ok bool
			service, ok = s.str()
			return ok
		case "permissions":
			if seenPermissions {
				return false
			}
			seenPermissions = true
			return s.array(func() bool {
				d, ok := s.definition()
				// One past the cap is enough for NewCatalog to see it was crossed.
				if len(definitions) <= MaxCatalogPermissions {
					definitions = append(definitions, d)
				}
				return ok
			})
		}
		return false
	})
	return service, definitions, ok && seenService && seenPermissions && s.atEnd()
}

// definition reads one permission of a catalog: name and description are required, scopes is not.
func (s *scanner) definition() (Definition, bool) {
	var d Definition
	var seenName, seenDescription, seenScopes bool
	ok := s.object(func(key string) bool {
		var ok bool
		switch key {
		case "name":
			if seenName {
				return false
			}
			seenName = true
			d.Name, ok = s.str()
		case "description":
			if seenDescription {
				return false
			}
			seenDescription = true
			d.Description, ok = s.str()
		case "scopes":
			if seenScopes {
				return false
			}
			seenScopes = true
			d.Scopes, ok = s.strings(MaxScopes)
			if len(d.Scopes) == 0 {
				d.Scopes = nil
			}
		}
		return ok
	})
	return d, ok && seenName && seenDescription
}
