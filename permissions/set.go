package permissions

import (
	"maps"
	"slices"

	"go.g3deon.com/pkgs/fault"
)

// Set is the grants of one user, in any number of services. It only grants: adding a grant never
// takes a permission away, which is what lets the rule be checked by properties and be the same in
// Go and Rust.
//
// Set is a struct, not a map or a pointer, so httpserver's nil check never mistakes it for an
// anonymous caller, and its zero value is an empty set that allows nothing. It is immutable and safe
// for concurrent use.
type Set struct {
	// grants maps a permission's exact text to the sorted resources of a limited grant (nil for
	// the other shapes). Allows is two lookups in it.
	grants map[string][]string
}

// NewSet merges grants with the same permission text (their resources are joined) and refuses more
// than MaxGrants as given (ErrInvalidSet, Too many grants), a zero Grant (ErrInvalidGrant, Zero
// grant) and a merge that takes one permission over MaxResources distinct resources (ErrInvalidGrant,
// Too many resources); the last two carry the pair grant, the zero-based index of the grant that
// failed, which for a merge is the later grant, the one that crossed the cap. A Set from NewSet may
// marshal to more than MaxDocumentBytes; MarshalJSON writes it anyway.
func NewSet(grants ...Grant) (Set, error) {
	if len(grants) > MaxGrants {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonTooManyGrants)
	}
	m := make(map[string][]string, len(grants))
	for i, g := range grants {
		if p := merge(m, g); p != nil {
			return Set{}, p.fault(i)
		}
	}
	return Set{grants: m}, nil
}

// merge adds g to m, joining its resources with those of a grant already there. The cap holds after
// merging, so every Set ParseSet returns marshals to a document ParseSet accepts.
func merge(m map[string][]string, g Grant) *problem {
	text := g.permission.text
	if text == "" {
		return &problem{code: ErrInvalidGrant, reason: reasonZeroGrant, resourceIndex: -1}
	}
	have, ok := m[text]
	if !ok {
		m[text] = g.resources
		return nil
	}
	if len(g.resources) == 0 {
		return nil
	}
	joined, ok := mergeSorted(have, g.resources, MaxResources)
	if !ok {
		return &problem{code: ErrInvalidGrant, permission: text, reason: reasonTooManyResources, resourceIndex: -1}
	}
	m[text] = joined
	return nil
}

// mergeSorted joins two lists that are already sorted and without repeats (a grant keeps its
// resources that way) in one pass, into a new slice: the inputs may be a Grant's own backing array and
// are never changed. It gives up as soon as the result would hold more than limit elements.
func mergeSorted(a, b []string, limit int) ([]string, bool) {
	out := make([]string, 0, min(len(a)+len(b), limit+1))
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		var next string
		switch {
		case j == len(b) || (i < len(a) && a[i] < b[j]):
			next = a[i]
			i++
		case i == len(a) || b[j] < a[i]:
			next = b[j]
			j++
		default: // equal: kept once
			next = a[i]
			i++
			j++
		}
		if len(out) == limit {
			return nil, false
		}
		out = append(out, next)
	}
	return out, true
}

// Len is the number of distinct permissions granted.
func (s Set) Len() int { return len(s.grants) }

// Grants returns the grants in canonical order, sorted by permission text bytewise. The order is the
// one MarshalJSON writes. An empty set gives nil.
func (s Set) Grants() []Grant {
	if len(s.grants) == 0 {
		return nil
	}
	out := make([]Grant, 0, len(s.grants))
	for _, text := range slices.Sorted(maps.Keys(s.grants)) {
		// The text parsed when the grant was built, so it parses again.
		p, _ := parsePermission(text)
		out = append(out, Grant{permission: p, resources: s.grants[text]})
	}
	return out
}
