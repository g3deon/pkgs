package permissions

import (
	"slices"

	"go.g3deon.com/pkgs/fault"
)

// Requirement is what a call needs: a permission and, for a limited scope, the one resource the call
// acts on.
//
//	atta:jobs.retry                       no resource
//	atta:agents.edit.all                  no resource
//	atta:agents.edit.selected + "12"      the resource is required
//
// It is built once, usually as a route's constant, so the resource rules are checked there and
// Allows only looks things up. A Requirement keeps the two texts Allows looks up (its own and, for a
// limited scope, the permission's scope-all text), so Allows allocates nothing. The zero value is
// never allowed.
type Requirement struct {
	text string
	// allText is service:domain.action.all for a limited scope, "" for the other shapes: a grant of
	// it covers every limited scope of the permission.
	allText  string
	resource string
	// limited is a scope that is neither empty nor all; all is the scope all.
	limited, all bool
}

// NewRequirement checks the permission's text (ErrInvalidPermission, as Parse does) and then the
// resource against the scope, in this order: a resource on a permission without a scope is
// Resource without a scope; on scope all, Resource with scope all; a limited scope with no resource,
// Scope needs a resource; a resource that is not 1 to 64 bytes of A-Z a-z 0-9 _ -, Invalid resource.
// Pass "" for no resource.
func NewRequirement(permission, resource string) (Requirement, error) {
	p, reason := parsePermission(permission)
	if reason != "" {
		return Requirement{}, fault.New(ErrInvalidPermission, "reason", reason)
	}
	return withResource(requirementOf(p), resource)
}

// MustRequire is NewRequirement with no resource for a package-level constant, and panics with the
// fault on an invalid text only. Given a limited text such as atta:agents.edit.selected it returns a
// requirement with no resource, which Allows denies; Requirement.On gives one for a resource.
func MustRequire(permission string) Requirement {
	p, reason := parsePermission(permission)
	if reason != "" {
		panic(fault.New(ErrInvalidPermission, "reason", reason))
	}
	return requirementOf(p)
}

func requirementOf(p Permission) Requirement {
	r := Requirement{text: p.text}
	switch scope := p.Scope(); scope {
	case "":
	case "all":
		r.all = true
	default:
		r.limited = true
		r.allText = p.text[:p.scopeDot] + ".all"
	}
	return r
}

// On returns a copy of the requirement for one resource, checked as NewRequirement checks it: on an
// unscoped or scope-all requirement it is Resource without a scope or Resource with scope all. On the
// zero Requirement, which has no permission, it is ErrInvalidPermission with the reason Empty.
func (r Requirement) On(resource string) (Requirement, error) {
	if r.text == "" {
		return Requirement{}, fault.New(ErrInvalidPermission, "reason", reasonEmpty)
	}
	r.resource = ""
	return withResource(r, resource)
}

func withResource(r Requirement, resource string) (Requirement, error) {
	refuse := func(reason string) (Requirement, error) {
		return Requirement{}, fault.New(ErrInvalidRequirement, "permission", r.text, "reason", reason)
	}
	switch {
	case r.all && resource != "":
		return refuse(reasonResourceWithAll)
	case !r.limited && resource != "":
		return refuse(reasonResourceWithoutScope)
	case !r.limited:
		return r, nil
	case resource == "":
		return refuse(reasonScopeNeedsResource)
	case !validResource(resource):
		return refuse(reasonInvalidResource)
	}
	r.resource = resource
	return r, nil
}

// Permission is the requirement's permission text, "" for the zero Requirement.
func (r Requirement) Permission() string { return r.text }

// Resource is the resource the call acts on, "" when it has none.
func (r Requirement) Resource() string { return r.resource }

// Allows says whether the set grants what the requirement needs. It denies by default: an empty set,
// the zero Requirement, another service, another scope name. Comparison is bytewise on the exact
// text. The rules:
//
//   - a requirement without a scope, or with scope all, is satisfied only by a grant of exactly that
//     text: all never satisfies a requirement without a scope, nor the other way round, since they are
//     different permissions;
//   - a requirement of a limited scope and one resource is satisfied by a grant of scope all of the
//     same permission, or by a grant of the same scope name whose resources hold it; a limited grant
//     never answers under another scope name, so a selected grant never answers a teams requirement;
//   - a limited grant never satisfies scope all, nor a requirement without a scope;
//   - adding a grant never turns an allowed requirement into a denied one.
//
// Every scope of one permission selects the same kind of resource, the one its domain names
// (agents.edit.selected and a future agents.edit.own both select agents), which is why all covers
// them all. A different kind of resource is a different permission (teams.edit.selected), never a
// scope; a catalog cannot check this, so it is the author's rule.
//
// Allows reads no catalog: every grant shape but scope all can only satisfy a requirement with
// exactly its own text, so a grant the catalog would refuse is harmless, and scope all is the one that
// reaches past its text, which is why Host checks a set against the catalog when it loads it
// (Catalog.CheckSet). Allows is two map lookups and allocates nothing.
func Allows(granted Set, required Requirement) bool {
	if required.text == "" {
		return false
	}
	if !required.limited {
		_, ok := granted.grants[required.text]
		return ok
	}
	if required.resource == "" {
		return false
	}
	if _, ok := granted.grants[required.allText]; ok {
		return true
	}
	resources, ok := granted.grants[required.text]
	if !ok {
		return false
	}
	_, found := slices.BinarySearch(resources, required.resource)
	return found
}

// Can is Allows for a requirement with no resource, and false when the text is not a valid
// permission, so a Set fits httpserver.Principal (Require("atta:jobs.retry")). It parses its text on
// each call, which is cheap and allocates nothing. A limited text such as atta:agents.edit.selected
// always gives false, because it needs a resource: a route checks a limited scope inside its handler
// with Allows.
func (s Set) Can(permission string) bool {
	p, reason := parsePermission(permission)
	if reason != "" {
		return false
	}
	if scope := p.Scope(); scope != "" && scope != "all" {
		return false
	}
	_, ok := s.grants[permission]
	return ok
}

// Resources answers, for a limited permission service:domain.action.scope, whether the set holds
// service:domain.action.all and otherwise the sorted IDs of the grant of that scope: the filter a
// "list what I may see" handler needs. When all is true the list is nil, even if the set also lists
// resources under the limited scope: scope all covers them. For an unscoped, scope-all or invalid text
// it gives false and nil. The returned slice is a copy.
//
// False with no resources means nothing, never "no filter": a handler must answer an empty list, not
// run a query with an empty IN or no condition.
//
// Deprecated: use Coverage. It is removed before the first tag.
func (s Set) Resources(permission string) (all bool, resources []string) {
	p, reason := parsePermission(permission)
	if reason != "" {
		return false, nil
	}
	if scope := p.Scope(); scope == "" || scope == "all" {
		return false, nil
	}
	if _, ok := s.grants[p.text[:p.scopeDot]+".all"]; ok {
		return true, nil
	}
	return false, slices.Clone(s.grants[permission])
}
