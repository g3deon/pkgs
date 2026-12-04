package permissions

import "slices"

// Extent says how much of a permission's resources a set covers. Its zero value is ExtentNone, so a
// value nobody set covers nothing.
type Extent uint8

const (
	// ExtentNone covers nothing: answer an empty list and run no query.
	ExtentNone Extent = iota
	// ExtentSome covers only the resources Coverage.Resources lists.
	ExtentSome
	// ExtentAll covers every resource of the kind: drop the filter by resource ID, and only that one.
	// The service's own bounds, the caller's organization first, still apply.
	ExtentAll
)

// String is "none", "some" or "all"; any other value is "none".
func (e Extent) String() string {
	switch e {
	case ExtentSome:
		return "some"
	case ExtentAll:
		return "all"
	}
	return "none"
}

// Coverage is what a set covers of one limited permission: the answer of Set.Coverage. Its zero
// value covers nothing. It prints how many resources it holds and never which (see Format).
type Coverage struct {
	extent Extent
	// resources is the set's own sorted list, held only for ExtentSome and never handed out: Resources
	// returns a copy.
	resources []string
}

// Coverage answers, for a limited permission service:domain.action.scope, how much of its resources
// the set covers, in three states that cannot be confused. It is the filter a "list what I may see"
// handler needs:
//
//   - ExtentAll: the set holds service:domain.action.all, even if it also lists resources under the
//     limited scope, which scope all covers. The handler drops its filter by resource ID and keeps
//     every other bound of its query, the caller's organization first: all means every resource
//     the caller's organization holds, never every row of the table.
//   - ExtentSome: otherwise, the set holds a grant of exactly that text. Coverage.Resources are its
//     IDs, sorted bytewise: the handler filters by exactly those. A handler that turns them into
//     another type skips the ones that do not convert, and if none is left it has nothing.
//   - ExtentNone: otherwise, and for a text that is invalid, has no scope or has the scope all. The
//     handler answers an empty list and runs no query.
//
// For every resource, Allows is true exactly when the extent is all, or some and the list holds it.
func (s Set) Coverage(permission string) Coverage {
	p, reason := parsePermission(permission)
	if reason != "" {
		return Coverage{}
	}
	if scope := p.Scope(); scope == "" || scope == "all" {
		return Coverage{}
	}
	if _, ok := s.grants[p.text[:p.scopeDot]+".all"]; ok {
		return Coverage{extent: ExtentAll}
	}
	if resources := s.grants[permission]; len(resources) > 0 {
		return Coverage{extent: ExtentSome, resources: resources}
	}
	return Coverage{}
}

// Extent is how much the set covers.
func (c Coverage) Extent() Extent { return c.extent }

// Resources returns the IDs the set covers, sorted bytewise, as a new copy on every call the caller
// may change. It is nil unless the extent is ExtentSome, so the extent is ExtentSome exactly when
// the list is not empty. Nil means nothing for ExtentNone and, for ExtentAll, every resource of the kind
// within the service's bounds, the caller's organization first, so a handler branches on Extent first and never reads an empty list as
// "no filter".
func (c Coverage) Resources() []string {
	if c.extent != ExtentSome {
		return nil
	}
	return slices.Clone(c.resources)
}
