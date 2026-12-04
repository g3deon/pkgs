package permissions

import "slices"

// Extent says how much of a permission's resources a set covers. Its zero value is ExtentNone, so a
// value nobody set covers nothing.
//
// A handler branches on it with a switch whose default answers nothing. One written for the first three
// values reaches the default on a set with own or a denial, and shows less than it could, never more.
type Extent uint8

const (
	// ExtentNone covers nothing: answer an empty list and run no query.
	ExtentNone Extent = iota
	// ExtentSome covers only the resources Coverage.Resources lists.
	ExtentSome
	// ExtentAll covers every resource of the kind: drop the filter by resource ID, and only that one.
	// The service's own bounds, the tenant first, still apply.
	ExtentAll
	// ExtentOwn covers the resources the caller owns, by the service's own rule of ownership.
	ExtentOwn
	// ExtentSomeOrOwn covers the resources Coverage.Resources lists and the ones the caller owns.
	ExtentSomeOrOwn
	// ExtentOwnExcept covers the resources the caller owns, except the IDs Coverage.Except lists.
	ExtentOwnExcept
	// ExtentSomeOrOwnExcept covers the resources Coverage.Resources lists, and the ones the caller owns
	// that Coverage.Except does not list.
	ExtentSomeOrOwnExcept
	// ExtentAllExcept covers every resource of the kind except the IDs Coverage.Except lists.
	ExtentAllExcept
)

// String is "none", "some", "all", "own", "some or own", "own except", "some or own except" or "all
// except"; any other value is "none".
func (e Extent) String() string {
	switch e {
	case ExtentSome:
		return "some"
	case ExtentAll:
		return "all"
	case ExtentOwn:
		return "own"
	case ExtentSomeOrOwn:
		return "some or own"
	case ExtentOwnExcept:
		return "own except"
	case ExtentSomeOrOwnExcept:
		return "some or own except"
	case ExtentAllExcept:
		return "all except"
	}
	return "none"
}

// Coverage is what a set covers of one permission's resources: the answer of Set.Coverage. Its zero
// value covers nothing. It prints how many resources it holds and never which (see Format).
type Coverage struct {
	extent Extent
	// listed is the IDs of a list the set grants, without the ones it denies, and except the IDs it
	// denies of the permission, both sorted. They may be the set's own arrays and are never handed out:
	// Resources and Except return copies.
	listed, except []string
}

// Coverage answers, for a resource scope service:domain.action.scope, how much of its resources
// the set covers. It is the filter a "list what I may see" handler needs, asked with the text of the
// resource scope the route's requirement has: the scope of a list (selected) or own.
//
// With W the set denying service:domain.action.all, A the set granting it, O the set granting
// service:domain.action.own, D the IDs the set denies under any list name of the permission and L the IDs
// it lists under the asked scope that are not in D (none when the scope is own):
//
//	W, or none of A, L, O              ExtentNone            nothing: answer an empty list, run no query
//	A, D empty                         ExtentAll             no filter by resource
//	A, D not empty                     ExtentAllExcept       id NOT IN (Except)
//	O, L empty, D empty                ExtentOwn             owner = caller
//	O, L empty, D not empty            ExtentOwnExcept       owner = caller AND id NOT IN (Except)
//	O, L not empty, D empty            ExtentSomeOrOwn       (id IN (Resources) OR owner = caller)
//	O, L not empty, D not empty        ExtentSomeOrOwnExcept (id IN (Resources) OR (owner = caller AND id NOT IN (Except)))
//	L not empty, no A, no O            ExtentSome            id IN (Resources)
//
// Each filter is one term, joined to the service's other bounds with AND; the parentheses of the two
// with OR are part of it.
//
// A text that is invalid, has no scope or has the scope all covers nothing. A handler drops its filter
// by resource ID only for ExtentAll and ExtentAllExcept, and keeps every other bound of its query, the
// tenant first: all means every resource the tenant holds, never every row of the table. "owner =
// caller" is the service's own rule of ownership, the same one it passes to
// Requirement.Owned.
//
// For every resource ID and ownership, Coverage.Covers is Allows of the requirement of the same text on
// it, and it is false for a string that is no resource ID, as there is no such requirement.
func (s Set) Coverage(permission string) Coverage {
	p, reason := parsePermission(permission)
	if reason != "" {
		return Coverage{}
	}
	kind := p.kind()
	if kind != kindOwn && kind != kindList {
		return Coverage{}
	}
	prefix := p.text[:p.scopeDot]
	d := s.index[prefix+".all"]
	if d.all {
		return Coverage{}
	}
	_, all := s.grants[prefix+".all"]
	_, own := s.grants[prefix+".own"]
	var listed []string
	if kind == kindList {
		listed = withoutAny(s.grants[permission], d.ids)
	}
	switch {
	case all && len(d.ids) == 0:
		return Coverage{extent: ExtentAll}
	case all:
		return Coverage{extent: ExtentAllExcept, except: d.ids}
	case own && len(listed) == 0 && len(d.ids) == 0:
		return Coverage{extent: ExtentOwn}
	case own && len(listed) == 0:
		return Coverage{extent: ExtentOwnExcept, except: d.ids}
	case own && len(d.ids) == 0:
		return Coverage{extent: ExtentSomeOrOwn, listed: listed}
	case own:
		return Coverage{extent: ExtentSomeOrOwnExcept, listed: listed, except: d.ids}
	case len(listed) > 0:
		return Coverage{extent: ExtentSome, listed: listed}
	}
	return Coverage{}
}

// withoutAny is the sorted list without the elements of the sorted list drop, the list itself when it
// holds none of them (so it is the set's own array, never changed), and nil when nothing is left.
func withoutAny(list, drop []string) []string {
	if len(list) == 0 {
		return nil
	}
	if len(drop) == 0 || countMissing(drop, list) == len(list) {
		return list
	}
	kept := make([]string, 0, len(list))
	for _, r := range list {
		if _, found := slices.BinarySearch(drop, r); !found {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// Extent is how much the set covers.
func (c Coverage) Extent() Extent { return c.extent }

// Resources returns the IDs the set lists, sorted bytewise, as a new copy on every call the caller may
// change; never one the set denies. It is not nil exactly for the three extents with "some" in their
// name. A handler branches on Extent first and never reads a nil list as "no filter".
func (c Coverage) Resources() []string {
	switch c.extent {
	case ExtentSome, ExtentSomeOrOwn, ExtentSomeOrOwnExcept:
		return slices.Clone(c.listed)
	}
	return nil
}

// Except returns the IDs the set denies of the permission, under any of its list names, sorted
// bytewise, as a new copy on every call the caller may change. It is not nil exactly for the three
// extents with "except" in their name. A handler that turns the IDs into another type skips the ones
// that do not convert: an ID that names no resource denies none.
func (c Coverage) Except() []string {
	switch c.extent {
	case ExtentOwnExcept, ExtentSomeOrOwnExcept, ExtentAllExcept:
		return slices.Clone(c.except)
	}
	return nil
}

// Covers says whether the coverage includes one resource, given whether the caller owns it (what the
// service would pass to Requirement.Owned). It is Allows of the requirement the coverage was asked with
// on that resource, for a handler that already holds the rows and filters them in memory, and it is so
// for every string: one that is not a resource ID (not 1 to 64 bytes of A-Za-z0-9_-, as an empty ID or a
// URN) has no such requirement, since Requirement.On refuses it, so it is never covered. It allocates
// nothing.
func (c Coverage) Covers(resource string, owned bool) bool {
	if c.extent == ExtentNone || !validResource(resource) {
		return false
	}
	if _, denied := slices.BinarySearch(c.except, resource); denied {
		return false
	}
	switch c.extent {
	case ExtentAll, ExtentAllExcept:
		return true
	case ExtentOwn, ExtentOwnExcept:
		return owned
	}
	if _, listed := slices.BinarySearch(c.listed, resource); listed {
		return true
	}
	return owned && c.extent != ExtentSome
}

// Denied is what a set denies of one permission, whatever it grants: the answer of Set.Denied. Unlike
// every other zero value of the package, its zero value is the permissive one: it denies nothing, so a
// Denied that was never asked for is "nothing denied". A handler always gets one from Set.Denied and tests
// All before it reads Resources. It never prints a resource (see Format).
type Denied struct {
	d denial
}

// Denied answers what the set denies of the permission of a text, under any scope: All is true when it
// denies the whole permission and then Resources is empty. For a scoped text that is a denial of
// service:domain.action.all; for a text without a scope, a denial of that same text. The two are
// different permissions, as in Allows: a denial of the text without a scope never touches its scoped
// texts, and a denial of scope all never touches the text without a scope. Otherwise Resources is
// every ID the set denies under any list name of the permission. A text that is not a valid permission
// gives All true, so a mistyped text never reads as "nothing denied". A handler that accepts either of
// two requirements asks it of each (or Denies) before it asks Allows of either; see Denies.
func (s Set) Denied(permission string) Denied {
	p, reason := parsePermission(permission)
	if reason != "" {
		return Denied{d: denial{all: true}}
	}
	switch p.kind() {
	case kindNone, kindAll:
		return Denied{d: s.index[permission]}
	}
	return Denied{d: s.index[p.text[:p.scopeDot]+".all"]}
}

// All says whether the whole permission is denied.
func (d Denied) All() bool { return d.d.all }

// Resources returns the denied IDs, sorted bytewise, as a new copy on every call the caller may change.
// It is nil both when All is true (everything is denied) and when nothing is denied, so a handler tests
// All first and never reads a nil list as "nothing denied": a filter built from Resources alone lists
// everything of a permission that is denied whole.
func (d Denied) Resources() []string { return slices.Clone(d.d.ids) }

// Covers says whether the resource is denied: always when All is true, otherwise when the IDs hold it.
// It is Denies for every resource ID. For a string that is no resource ID it is true only when All is
// true, since no denial can name it: "not among the denied", as Coverage.Covers's false is "not
// covered". (Denies of such a string is true for another reason, that On refuses it and nothing can
// satisfy the requirement; that is not a denial of the set, and Denied reports the set's denials.) It
// allocates nothing.
func (d Denied) Covers(resource string) bool { return d.d.covers(resource) }
