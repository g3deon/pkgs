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
// Set is a struct, not a map or a pointer, so httpserver takes it for a caller even when it is empty:
// an authenticator returns nil, never a zero Set, when there is no credential. Its zero value is an
// empty set that allows nothing. It is immutable and safe for concurrent use.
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
//
// Merging costs no more than the grants themselves: a grant that adds no resource allocates nothing,
// and a list grows by being copied once into room for twice its length. A Grant, and a Set that is
// finished, are never written to.
func NewSet(grants ...Grant) (Set, error) {
	if len(grants) > MaxGrants {
		return Set{}, fault.New(ErrInvalidSet, "reason", reasonTooManyGrants)
	}
	b := newBuild(len(grants))
	for i, g := range grants {
		if p := b.add(g); p != nil {
			return Set{}, p.fault(i)
		}
	}
	return b.set(), nil
}

// build is a set under construction by NewSet or ParseSet. It keeps beside the map which lists it
// allocated itself, because only those may be written to in place: any other list is a Grant's own
// array, or another Set's, and is copied before it grows. It is not part of the Set.
type build struct {
	grants map[string][]string
	// owned holds the permission texts whose list this build allocated. It is made on the first
	// merge, so a set without repeats never pays for it.
	owned map[string]struct{}
	// size is how many grants the build may be given, the most distinct permissions it can hold;
	// full is the number of permissions at which the map is rebuilt with more room.
	size, full int
}

// firstFull is the number of distinct permissions the map holds before the first rebuild: a set that
// small lets the map grow by itself.
const firstFull = 32

// growStep is how much a build's map is made larger each time its distinct permissions fill it.
const growStep = 8

// newBuild starts a build for at most size grants. The map starts without room and grows by itself up
// to firstFull permissions; past that, each time the distinct permissions fill it, it is rebuilt with
// room for growStep times as many (never more than size). So a thousand copies of one grant allocate
// what two do, a set of 1,024 distinct permissions is built with two rebuilds, and what the map holds
// is at most growStep times the distinct permissions, never what the input count says.
func newBuild(size int) *build {
	return &build{grants: make(map[string][]string), size: size, full: firstFull}
}

func (b *build) set() Set { return Set{grants: b.grants} }

// add puts g into the build, joining its resources with those of a grant already there. The cap holds
// after merging, so every Set ParseSet returns marshals to a document ParseSet accepts. The rule:
//
//  1. count the resources of g the list does not hold, in one pass over two sorted lists that
//     allocates nothing; none, and nothing more is done;
//  2. more than MaxResources in all: Too many resources, still with nothing allocated;
//  3. otherwise the list grows: a list the build owns and that has room is merged in place, from the
//     back; any other is copied once, into room for twice its length (at most MaxResources).
//
// So repeated grants add nothing to what ParseSet allocates: a valid document of MaxDocumentBytes
// allocates up to about twenty times its size in all (measured: 13.4 times with every grant full of
// decimal IDs, 19.0 times with one-byte resources), whatever repeats it holds.
func (b *build) add(g Grant) *problem {
	text := g.permission.text
	if text == "" {
		return &problem{code: ErrInvalidGrant, reason: reasonZeroGrant, resourceIndex: -1}
	}
	have, ok := b.grants[text]
	if !ok {
		b.insert(text, g.resources)
		return nil
	}
	added := countMissing(have, g.resources)
	if added == 0 {
		return nil
	}
	total := len(have) + added
	if total > MaxResources {
		return &problem{code: ErrInvalidGrant, permission: text, reason: reasonTooManyResources, resourceIndex: -1}
	}
	if _, owned := b.owned[text]; owned && cap(have) >= total {
		b.grants[text] = mergeInPlace(have, g.resources, total)
		return nil
	}
	room := min(max(2*len(have), total), MaxResources)
	b.grants[text] = mergeCopy(have, g.resources, room)
	if b.owned == nil {
		b.owned = make(map[string]struct{})
	}
	b.owned[text] = struct{}{}
	return nil
}

// insert stores a permission the build does not hold yet, first giving the map room when it is full.
func (b *build) insert(text string, resources []string) {
	if len(b.grants) == b.full {
		b.full *= growStep
		if room := min(b.full, b.size); room > len(b.grants) {
			bigger := make(map[string][]string, room)
			maps.Copy(bigger, b.grants)
			b.grants = bigger
		}
	}
	b.grants[text] = resources
}

// countMissing is how many elements of add the list have does not hold. Both are sorted and without
// repeats (a grant keeps its resources that way); it reads them once and allocates nothing.
func countMissing(have, add []string) int {
	missing, i := 0, 0
	for _, r := range add {
		for i < len(have) && have[i] < r {
			i++
		}
		if i < len(have) && have[i] == r {
			i++
			continue
		}
		missing++
	}
	return missing
}

// mergeCopy joins two sorted lists without repeats into a new slice with the given capacity. The
// inputs may be a Grant's own array and are never changed.
func mergeCopy(a, b []string, room int) []string {
	out := make([]string, 0, room)
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case j == len(b) || (i < len(a) && a[i] < b[j]):
			out = append(out, a[i])
			i++
		case i == len(a) || b[j] < a[i]:
			out = append(out, b[j])
			j++
		default: // equal: kept once
			out = append(out, a[i])
			i++
			j++
		}
	}
	return out
}

// mergeInPlace joins b into a, a list the build owns whose capacity holds total elements, writing
// from the back so no element is read after it was overwritten.
func mergeInPlace(a, b []string, total int) []string {
	i, j := len(a)-1, len(b)-1
	a = a[:total]
	for k := total - 1; j >= 0; k-- {
		switch {
		case i >= 0 && a[i] > b[j]:
			a[k] = a[i]
			i--
		case i >= 0 && a[i] == b[j]: // equal: kept once
			a[k] = a[i]
			i--
			j--
		default:
			a[k] = b[j]
			j--
		}
	}
	return a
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
