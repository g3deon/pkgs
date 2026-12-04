package permissions

import (
	"maps"
	"slices"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Set is the grants and denials of one subject, in any number of services. It is immutable and safe
// for concurrent use. A denial always wins over every grant (see Allows).
//
// Set is a struct, not a map or a pointer, so an HTTP edge that takes any struct for a caller takes it
// even when it is empty: an authenticator returns nil, never a zero Set, when there is no credential.
// Its zero value is an empty set that allows nothing.
type Set struct {
	// grants and denials map a permission's exact text to the sorted resources of a list (nil for the
	// other shapes). A grant and a denial of one text are both kept, each in its own map.
	grants  map[string][]string
	denials map[string][]string
	// index is built once, when the set is, and only when it holds a denial: for a permission without a
	// scope its own text, for one with scopes its all text (service:domain.action.all), it says what the
	// set denies of it, the whole or the sorted IDs. It is what Allows, Denies and Set.Denied read.
	index map[string]denial
}

// newSet is a Set of the two maps, with the index of its denials.
func newSet(grants, denials map[string][]string) Set {
	return Set{grants: grants, denials: denials, index: buildIndex(denials)}
}

// buildIndex reads the denials into the index of a Set. A permission denied under one list name shares
// that list; under several, the lists are counted, copied into one list of their total, sorted and
// compacted, once per permission, so the cost follows the document and never the square of the number of
// names. A whole denial (a denial of the text without a scope, or of scope all) leaves no IDs.
func buildIndex(denials map[string][]string) map[string]denial {
	if len(denials) == 0 {
		return nil
	}
	index := make(map[string]denial, len(denials))
	var more map[string][][]string // the lists after the first one of a permission
	for text, ids := range denials {
		// The text parsed when the denial was built, so it parses again.
		p, _ := parsePermission(text)
		switch p.kind() {
		case kindNone, kindAll:
			index[text] = denial{all: true}
		case kindList:
			key := p.text[:p.scopeDot] + ".all"
			switch have, ok := index[key]; {
			case !ok:
				index[key] = denial{ids: ids}
			case have.all:
			default:
				if more == nil {
					more = make(map[string][][]string)
				}
				more[key] = append(more[key], ids)
			}
		}
	}
	for key, lists := range more {
		have := index[key]
		if have.all {
			continue
		}
		total := len(have.ids)
		for _, l := range lists {
			total += len(l)
		}
		joined := make([]string, 0, total)
		joined = append(joined, have.ids...)
		for _, l := range lists {
			joined = append(joined, l...)
		}
		slices.Sort(joined)
		index[key] = denial{ids: slices.Compact(joined)}
	}
	return index
}

// NewSet merges entries of the same kind with the same permission text (their resources are joined):
// grants with grants and denials with denials, and a grant and a denial of one text are both kept.
// It refuses more than MaxGrants entries as given (ErrInvalidSet, Too many grants), a zero Grant
// (ErrInvalidGrant, Zero grant) and a merge that takes one entry over MaxResources distinct resources
// (ErrInvalidGrant, Too many resources); the last two carry the pair grant, the zero-based index of the
// entry that failed, which for a merge is the later entry, the one that crossed the cap. A Set from
// NewSet may marshal to more than MaxDocumentBytes; MarshalJSON writes it anyway.
//
// Merging costs no more than the entries themselves: an entry that adds no resource allocates
// nothing, and a list grows by being copied once into room for twice its length. A list of at most 128
// entries, the ordinary set, gets its map with room for all of them at once; a longer one starts small
// and is given room as it meets new permissions, so a thousand copies of one grant allocate what two
// do. A Grant, and a Set that is finished, are never written to.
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

// side is one of the two maps of a build, with the bookkeeping of which lists the build allocated
// itself: only those may be written to in place, because any other list is a Grant's own array, or
// another Set's, and is copied before it grows.
type side struct {
	m map[string][]string
	// owned holds the permission texts whose list this build allocated. It is made on the first
	// merge, so a set without repeats never pays for it.
	owned map[string]struct{}
}

// build is a set under construction by NewSet or ParseSet. It is not part of the Set.
type build struct {
	grants, denials side
	// size is how many entries the build may be given, the most distinct permissions it can hold;
	// full is the number of permissions at which the map of grants is rebuilt with more room, or -1
	// when it is not rebuilt again.
	size, full int
}

// presizeMax is the most entries a set may be given and still be an ordinary one: its map of grants is
// made with room for all of them at once, which costs the map and nothing to grow it. firstRoom is how
// many distinct permissions a longer list is read before its map is given more room.
const (
	presizeMax = 128
	firstRoom  = 8
)

// newBuild starts a build for at most size entries. It is a value, so it stays on the stack. A list of
// at most presizeMax entries gets its map of grants with room for all of them at once. A longer one
// starts without room; when the map holds firstRoom permissions it is rebuilt with room for presizeMax,
// and when it holds presizeMax, with room for size. So a thousand copies of one grant allocate what two
// do, and a set of 1,024 distinct permissions is built with two rebuilds. The map of denials is made on
// the first denial, without room, and grows by itself.
func newBuild(size int) build {
	if size <= presizeMax {
		return build{grants: side{m: make(map[string][]string, size)}, size: size, full: -1}
	}
	return build{grants: side{m: make(map[string][]string)}, size: size, full: firstRoom}
}

func (b *build) set() Set { return newSet(b.grants.m, b.denials.m) }

// add puts g into the build, joining its resources with those of an entry of its kind already there.
// The cap holds after merging, so every Set ParseSet returns marshals to a document ParseSet accepts.
// The rule:
//
//  1. count the resources of g the list does not hold, in one pass over two sorted lists that
//     allocates nothing; none, and nothing more is done;
//  2. more than MaxResources in all: Too many resources, still with nothing allocated;
//  3. otherwise the list grows: a list the build owns and that has room is merged in place, from the
//     back; any other is copied once, into room for twice its length (at most MaxResources).
//
// So repeated entries add nothing to what ParseSet allocates: a valid document of MaxDocumentBytes
// allocates up to about twenty times its size in all (measured: 13.4 times with every grant full of
// decimal IDs, 19.0 times with one-byte resources, about twenty-one with denials: 20.2 and 20.9 for the
// two shapes of tests/units/permissions/memory_test.go), whatever repeats it holds.
func (b *build) add(g Grant) *problem {
	text := g.permission.text
	if text == "" {
		return &problem{code: ErrInvalidGrant, reason: reasonZeroGrant, resourceIndex: -1}
	}
	s := &b.grants
	if g.deny {
		s = &b.denials
		if s.m == nil {
			s.m = make(map[string][]string)
		}
	}
	have, ok := s.m[text]
	if !ok {
		if g.deny {
			s.m[text] = g.resources
		} else {
			b.insert(text, g.resources)
		}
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
	if _, owned := s.owned[text]; owned && cap(have) >= total {
		s.m[text] = mergeInPlace(have, g.resources, total)
		return nil
	}
	room := min(max(2*len(have), total), MaxResources)
	s.m[text] = mergeCopy(have, g.resources, room)
	if s.owned == nil {
		s.owned = make(map[string]struct{})
	}
	s.owned[text] = struct{}{}
	return nil
}

// insert stores a grant the build does not hold yet, first giving the map room when it is full.
func (b *build) insert(text string, resources []string) {
	if len(b.grants.m) == b.full {
		room, next := presizeMax, presizeMax
		if b.full == presizeMax {
			room, next = b.size, -1
		}
		b.full = next
		bigger := make(map[string][]string, room)
		maps.Copy(bigger, b.grants.m)
		b.grants.m = bigger
	}
	b.grants.m[text] = resources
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

// Len is the number of entries, grants and denials.
func (s Set) Len() int { return len(s.grants) + len(s.denials) }

// entry is a grant or a denial of a set, with the list it holds.
type entry struct {
	text      string
	resources []string
	denial    bool
}

// entries returns the grants and the denials in canonical order: by permission text, bytewise, and for
// one text the grant before the denial. An empty set gives nil.
func (s Set) entries() []entry {
	if s.Len() == 0 {
		return nil
	}
	out := make([]entry, 0, s.Len())
	for text, resources := range s.grants {
		out = append(out, entry{text: text, resources: resources})
	}
	for text, resources := range s.denials {
		out = append(out, entry{text: text, resources: resources, denial: true})
	}
	slices.SortFunc(out, func(a, b entry) int {
		if c := strings.Compare(a.text, b.text); c != 0 {
			return c
		}
		switch {
		case a.denial == b.denial:
			return 0
		case b.denial:
			return -1
		}
		return 1
	})
	return out
}

// grant turns an entry back into a Grant. The text parsed when the entry was built, so it parses again.
func (e entry) grant() Grant {
	p, _ := parsePermission(e.text)
	return Grant{permission: p, resources: e.resources, deny: e.denial}
}

// Grants returns the grants and the denials in canonical order: sorted by permission text bytewise
// and, for one text, the grant before the denial. It is the order MarshalJSON writes. An empty set
// gives nil. Denials are among the grants (see Grant.IsDenial): rebuilding a set from them with NewGrant
// would turn each denial into a grant.
func (s Set) Grants() []Grant {
	entries := s.entries()
	if len(entries) == 0 {
		return nil
	}
	out := make([]Grant, len(entries))
	for i, e := range entries {
		out[i] = e.grant()
	}
	return out
}
