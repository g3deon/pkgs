package permissions

import (
	"slices"

	"go.g3deon.com/pkgs/fault"
)

// Requirement is what a call needs: a permission and, for a resource scope (own or a list), the one
// resource the call acts on and whether the caller owns it.
//
//	atta:jobs.retry                       no resource
//	atta:agents.edit.all                  no resource
//	atta:agents.edit.own + "12"           the resource is required
//	atta:agents.edit.selected + "12"      the resource is required
//
// It is built once, usually as a route's constant, so the resource rules are checked there and
// Allows only looks things up. A Requirement keeps the texts Allows looks up (its own and, for a
// resource scope, the all and own texts of its permission), so Allows allocates nothing. The zero value
// is never allowed, and Denies refuses it.
type Requirement struct {
	text string
	// allText and ownText are service:domain.action.all and service:domain.action.own for a resource
	// scope, "" for the other shapes: a grant of the first covers every resource scope of the
	// permission, and a grant of the second covers them when the caller owns the resource. They are
	// slices of one string, so building a requirement allocates once.
	allText, ownText string
	resource         string
	kind             scopeKind
	// owned is what the service said of the resource (Owned); it is cleared whenever the resource
	// changes.
	owned bool
}

// NewRequirement checks the permission's text (ErrInvalidPermission, as Parse does) and then the
// resource against the scope, in this order: a resource on a permission without a scope is
// Resource without a scope; on scope all, Resource with scope all; a resource scope (own or a list)
// with no resource, Scope needs a resource; a resource that is not 1 to 64 bytes of A-Z a-z 0-9 _ -,
// Invalid resource. Pass "" for no resource. The requirement is not owned (see Owned).
func NewRequirement(permission, resource string) (Requirement, error) {
	p, reason := parsePermission(permission)
	if reason != "" {
		return Requirement{}, fault.New(ErrInvalidPermission, "reason", reason)
	}
	return withResource(requirementOf(p), resource)
}

// MustRequire is NewRequirement with no resource for a package-level constant, and panics with the
// fault on an invalid text only. Given a text of a resource scope such as atta:agents.edit.selected
// it returns a requirement with no resource, which Allows refuses and Denies reports as denied;
// Requirement.On gives one for a resource.
func MustRequire(permission string) Requirement {
	p, reason := parsePermission(permission)
	if reason != "" {
		panic(fault.New(ErrInvalidPermission, "reason", reason))
	}
	return requirementOf(p)
}

func requirementOf(p Permission) Requirement {
	r := Requirement{text: p.text, kind: p.kind()}
	if r.kind == kindOwn || r.kind == kindList {
		// One string holds both texts, so the requirement costs one allocation.
		prefix := p.text[:p.scopeDot]
		both := prefix + ".all" + prefix + ".own"
		n := len(prefix) + len(".all")
		r.allText, r.ownText = both[:n], both[n:]
	}
	return r
}

// On returns a copy of the requirement for one resource, checked as NewRequirement checks it: on an
// unscoped or scope-all requirement it is Resource without a scope or Resource with scope all. On the
// zero Requirement, which has no permission, it is ErrInvalidPermission with the reason Empty. The copy
// is not owned, whatever the receiver was told, so a requirement owned for one resource never carries
// over to the next: ownership is of one resource.
func (r Requirement) On(resource string) (Requirement, error) {
	if r.text == "" {
		return Requirement{}, fault.New(ErrInvalidPermission, "reason", reasonEmpty)
	}
	r.resource, r.owned = "", false
	return withResource(r, resource)
}

func withResource(r Requirement, resource string) (Requirement, error) {
	refuse := func(reason string) (Requirement, error) {
		return Requirement{}, fault.New(ErrInvalidRequirement, "permission", r.text, "reason", reason)
	}
	switch {
	case r.kind == kindAll && resource != "":
		return refuse(reasonResourceWithAll)
	case r.kind == kindNone && resource != "":
		return refuse(reasonResourceWithoutScope)
	case r.kind == kindNone || r.kind == kindAll:
		return r, nil
	case resource == "":
		return refuse(reasonScopeNeedsResource)
	case !validResource(resource):
		return refuse(reasonInvalidResource)
	}
	r.resource = resource
	return r, nil
}

// Owned returns a copy of the requirement that says whether the caller owns the resource it is on. The
// package believes it: the service that holds the resource is the only one that knows, by its own rule
// (created by the caller, assigned to them, anything, as long as it is the same rule in the check of one
// resource and in the query of a list). Three rules keep it from failing open:
//
//   - ownership is of one resource: On returns a requirement that is not owned, and a requirement with no
//     resource is returned as it is, so a package-level constant cannot be made owned;
//   - not saying is not owned: a handler that forgets Owned loses the own grants and nothing else;
//   - Owned(true) only adds: it can turn a refusal into an allowance, and only through an own grant.
func (r Requirement) Owned(owned bool) Requirement {
	if r.resource == "" {
		return r
	}
	r.owned = owned
	return r
}

// IsOwned is what Owned was last told; false until then, and for a requirement with no resource.
func (r Requirement) IsOwned() bool { return r.owned }

// Permission is the requirement's permission text, "" for the zero Requirement.
func (r Requirement) Permission() string { return r.text }

// Resource is the resource the call acts on, "" when it has none.
func (r Requirement) Resource() string { return r.resource }

// denial is what a set denies of one permission, read from its index: the whole of it, or the resources.
type denial struct {
	all bool
	// ids is sorted without repeats, and nil when all is true.
	ids []string
}

// covers says whether the denial refuses the resource.
func (d denial) covers(resource string) bool {
	if d.all {
		return true
	}
	_, found := slices.BinarySearch(d.ids, resource)
	return found
}

// Allows says whether the set grants what the requirement needs and nothing denies it. It refuses by
// default: an empty set, the zero Requirement, another service, another list name. Comparison is
// bytewise on the exact text. The precedence, in the order Allows applies it:
//
//  1. denied: a denial wins over everything, all and ownership included. A denial of the permission
//     without a scope refuses that requirement; a denial of scope all refuses the whole permission,
//     the requirement of scope all and every requirement of a resource scope; a denial of resources
//     refuses those IDs under every scope of the permission, and the requirement of scope all, which
//     asks for every resource;
//  2. all: a grant of scope all satisfies every resource scope of its permission and itself;
//  3. listed or owned: a list satisfies a requirement under its own name when it holds the resource,
//     and an own grant satisfies any resource scope when the requirement is owned (Owned).
//
// A requirement without a scope, or with scope all, is satisfied only by a grant of exactly that text:
// all never satisfies a requirement without a scope, nor the other way round, since they are different
// permissions. A list or an own grant never satisfies all nor a requirement without a scope, a list never
// answers an own requirement, and a list answers only under its own name, so a selected grant never
// answers a teams requirement. Adding a grant that is not a denial never turns an allowed requirement
// into a refused one, and adding a denial never turns a refused one into an allowed one.
//
// Every scope of one permission selects the same kind of resource, the one its domain names
// (agents.edit.selected and agents.edit.own both select agents), which is why all covers them all, why
// an own grant answers under any of them and why a denied ID is denied under any of them. A different kind
// of resource is a different permission (teams.edit.selected), never a scope; a catalog cannot check this,
// so it is the author's rule.
//
// Allows reads no catalog: a list, or a grant without a scope, can only satisfy a requirement with exactly
// its own text, so a grant the catalog would refuse is harmless; scope all and scope own are the two that
// reach past their text, which is why an enforcer passes a set through the catalog when it loads it
// (Catalog.Admit). Allows is at most four map lookups and two binary searches, and allocates nothing; a
// set without denials pays one length check for them.
func Allows(granted Set, required Requirement) bool {
	if required.text == "" {
		return false
	}
	switch required.kind {
	case kindNone:
		if d, ok := granted.index[required.text]; ok && d.all {
			return false
		}
		_, ok := granted.grants[required.text]
		return ok
	case kindAll:
		// Any denial of the permission, of the whole or of resources, refuses the requirement of all.
		if _, denied := granted.index[required.text]; denied {
			return false
		}
		_, ok := granted.grants[required.text]
		return ok
	}
	if required.resource == "" {
		return false
	}
	if d, ok := granted.index[required.allText]; ok && d.covers(required.resource) {
		return false
	}
	if _, ok := granted.grants[required.allText]; ok {
		return true
	}
	if required.owned {
		if _, ok := granted.grants[required.ownText]; ok {
			return true
		}
	}
	if required.kind == kindOwn {
		return false
	}
	resources, ok := granted.grants[required.text]
	if !ok {
		return false
	}
	_, found := slices.BinarySearch(resources, required.resource)
	return found
}

// Denies says whether the requirement is refused whatever the set grants: it is true exactly when no
// grant added to the set could make Allows true. So it is true when a denial covers the requirement (the
// first column of Allows' rules), and for a requirement nothing can satisfy, the zero Requirement and a
// resource scope with no resource, on any set, the empty one included: a handler that ignored the
// error of On and holds a zero requirement is refused by the veto and not waved through. For every
// other requirement of a set without denials it is false. Wherever Denies is true, Allows is false, for
// the same requirement owned or not.
//
// A handler that accepts either of two requirements asks Denies of each before it asks Allows of
// either, because a denial wins inside one Allows but a || joins two answers:
//
//	if permissions.Denies(set, onAgent) || permissions.Denies(set, onTeam) {
//		return refused
//	}
//	if !permissions.Allows(set, onAgent) && !permissions.Allows(set, onTeam) {
//		return refused
//	}
//
// It allocates nothing.
func Denies(granted Set, required Requirement) bool {
	if required.text == "" {
		return true
	}
	switch required.kind {
	case kindNone:
		d, ok := granted.index[required.text]
		return ok && d.all
	case kindAll:
		_, denied := granted.index[required.text]
		return denied
	}
	if required.resource == "" {
		return true
	}
	d, ok := granted.index[required.allText]
	return ok && d.covers(required.resource)
}

// Can is Allows for a requirement with no resource, and false when the text is not a valid
// permission, so a Set fits an HTTP edge's principal (Require("atta:jobs.retry")). It parses its text
// on each call, which is cheap and allocates nothing. A text of a resource scope such as
// atta:agents.edit.selected or atta:agents.edit.own always gives false, because it needs a resource: a
// route checks one inside its handler with Allows. A denial is honoured as Allows honours it. Neither
// knows the tenant: the handler loads what it acts on within the caller's tenant first (see the
// package doc, Behind an HTTP edge).
func (s Set) Can(permission string) bool {
	p, reason := parsePermission(permission)
	if reason != "" {
		return false
	}
	switch p.kind() {
	case kindNone:
		if d, ok := s.index[permission]; ok && d.all {
			return false
		}
	case kindAll:
		if _, denied := s.index[permission]; denied {
			return false
		}
	default:
		return false
	}
	_, ok := s.grants[permission]
	return ok
}
