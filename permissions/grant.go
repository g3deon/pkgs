package permissions

import (
	"slices"

	"go.g3deon.com/pkgs/fault"
)

// Grant is one permission given to a subject and, for a list, the resources it covers, or a denial of
// one:
//
//	atta:jobs.retry                      no resources allowed
//	atta:agents.edit.all                 no resources allowed: every resource of the kind
//	atta:agents.edit.own                 no resources allowed: the resources the caller owns
//	atta:agents.edit.selected + 12, 7    1 to 1,024 resources (any other scope name is a list)
//
// The resources are never part of the permission's text: the text stays a catalog entry, and the
// list can grow without the text growing. A Grant is immutable. Its zero value holds no permission,
// so NewSet refuses it and nothing it is part of allows anything.
type Grant struct {
	permission Permission
	// resources is sorted bytewise and has no repeats, so a lookup can bisect it and the canonical
	// JSON is just a walk over it. It is never changed after the Grant is built.
	resources []string
	// deny marks a denial: the same permission and resources, taking access away.
	deny bool
}

// NewGrant checks the permission's text (as Parse does) and then the resources:
//
//   - resources given on a permission with no scope, with scope all or with scope own: Resources not
//     allowed;
//   - a list with none: No resources;
//   - more than MaxResources as given, repeats included: Too many resources;
//   - the first resource, from the left, that is not 1 to 64 bytes of A-Z a-z 0-9 _ -: Invalid
//     resource, with the pair resourceIndex.
//
// Repeated resources are kept once. NewGrant(p) and NewGrant(p, []string{}...) are the same call, no
// resources: only JSON can say "resources": [] (and it is refused on a grant that takes none).
// Resources are compared as exact text, so "7", "007" and "-7" are three resources and callers use
// one canonical form for the ID they have (a Snowflake in decimal, a UUID in lowercase).
func NewGrant(permission string, resources ...string) (Grant, error) {
	g, p := buildGrant(permission, resources, len(resources) > 0, false)
	if p != nil {
		return Grant{}, p.fault(-1)
	}
	return g, nil
}

// NewDenial is NewGrant for a denial: a grant that takes access away. It checks the text, then the
// scope own, which cannot be denied (Own cannot be denied, whatever resources are given), then the
// resources as NewGrant does. A denial always wins over every grant of the set it is in.
//
// Resources are exact text, and a denial protects only a resource whose ID the issuer writes exactly as
// the service passes it to Requirement.On: a denial of "007" does not touch the resource the service
// calls "7", and an all grant allows it. A spelling that does not match loses a denial, which allows;
// it loses a grant too, which refuses, so denials need the one canonical form of the ID more than grants.
func NewDenial(permission string, resources ...string) (Grant, error) {
	g, p := buildGrant(permission, resources, len(resources) > 0, true)
	if p != nil {
		return Grant{}, p.fault(-1)
	}
	return g, nil
}

// IsDenial says whether the grant is a denial. Set.Grants returns denials among the grants, so a caller
// that copies a set entry by entry with NewGrant turns each denial into a grant: it checks IsDenial and
// calls NewDenial for those.
func (g Grant) IsDenial() bool { return g.deny }

// Permission is the grant's permission.
func (g Grant) Permission() Permission { return g.permission }

// Resources returns the resources the grant covers, sorted and without repeats, as a copy the caller
// may change. A grant that takes none gives nil.
func (g Grant) Resources() []string { return slices.Clone(g.resources) }

// problem is why a grant (or the merge of two) is refused. It is built without allocating a fault so
// a set can say which grant it was only once it knows the index.
type problem struct {
	code       fault.Code
	permission string // named in ErrInvalidGrant only once it parsed
	reason     string
	// resourceIndex is the zero-based index of the resource that failed, or -1.
	resourceIndex int
}

// fault turns the problem into the module's fault; grant is the grant's index inside a set, or -1
// when the grant stands alone.
func (p *problem) fault(grant int) error {
	args := make([]any, 0, 8)
	if p.code == ErrInvalidGrant && p.permission != "" {
		args = append(args, "permission", p.permission)
	}
	args = append(args, "reason", p.reason)
	if p.resourceIndex >= 0 {
		args = append(args, "resourceIndex", p.resourceIndex)
	}
	if grant >= 0 {
		args = append(args, "grant", grant)
	}
	return fault.New(p.code, args...)
}

// buildGrant is the rule shared by NewGrant, NewDenial and the JSON reader. present says whether the
// resources were given: in Go that is "any", in JSON it is "the key is there", so `[]` on a grant that
// takes none is refused while an absent key is fine. The checks are in this order: the text, own on a
// denial, then the resources.
func buildGrant(text string, resources []string, present, deny bool) (Grant, *problem) {
	p, reason := parsePermission(text)
	if reason != "" {
		return Grant{}, &problem{code: ErrInvalidPermission, reason: reason, resourceIndex: -1}
	}
	refuse := func(reason string, index int) (Grant, *problem) {
		return Grant{}, &problem{code: ErrInvalidGrant, permission: text, reason: reason, resourceIndex: index}
	}
	kind := p.kind()
	if deny && kind == kindOwn {
		return refuse(reasonOwnCannotBeDenied, -1)
	}
	if kind != kindList {
		if present {
			return refuse(reasonResourcesNotAllowed, -1)
		}
		return Grant{permission: p, deny: deny}, nil
	}
	switch {
	case len(resources) == 0:
		return refuse(reasonNoResources, -1)
	case len(resources) > MaxResources:
		return refuse(reasonTooManyResources, -1)
	}
	for i, r := range resources {
		if !validResource(r) {
			return refuse(reasonInvalidResource, i)
		}
	}
	sorted := slices.Clone(resources)
	slices.Sort(sorted)
	return Grant{permission: p, resources: slices.Compact(sorted), deny: deny}, nil
}

// validResource is 1 to 64 bytes of A-Z a-z 0-9 _ -, which leaves out URNs and emails on purpose.
func validResource(s string) bool {
	if s == "" || len(s) > MaxResourceBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}
