package fieldmask

import (
	"slices"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// Mask is a set of dot-separated field paths. It is immutable, so it is safe for concurrent use; the
// zero Mask is the empty mask.
type Mask struct {
	paths []string
	root  *node
}

// node is one segment of the paths' tree. Walking the tree instead of the path list makes a lookup
// cost the path's length, not the mask's size.
type node struct {
	children map[string]*node
	// names are the children's names, sorted once when the mask is built, so a walk that must report
	// one thing out of several reports the same one every time, without sorting per call.
	names []string
	// whole is set when a path ends here, so everything under the node is named too.
	whole bool
}

const malformedPath = "Malformed path"

// New makes a mask of paths. Each path is trimmed; blank paths and repeats (the first wins) are
// dropped. Redundant paths are kept as given ("ship" and "ship.city"), because the caller wrote them
// and Paths and String report them back. Every malformed path (an empty segment or a comma) is
// listed at once in the fault, so a client fixes its request in one round.
func New(paths ...string) (Mask, error) {
	var kept []string
	var bad fault.Fields
	seen := make(map[string]struct{}, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		if malformed(p) {
			if bad == nil {
				bad = fault.Fields{}
			}
			bad[p] = malformedPath
			continue
		}
		kept = append(kept, p)
	}
	if err := fault.Wrap(bad, ErrInvalidMask); err != nil {
		return Mask{}, err
	}
	if len(kept) == 0 {
		return Mask{}, nil
	}
	return Mask{paths: kept, root: build(kept)}, nil
}

// Parse reads a comma-separated list, as a query parameter carries it: "name,ship.city".
func Parse(list string) (Mask, error) {
	return New(strings.Split(list, ",")...)
}

// malformed reports a comma or an empty segment ("a..b", ".a", "a."). Nothing else is refused by
// syntax: whether a segment names a field is for the type to say.
func malformed(path string) bool {
	return strings.Contains(path, ",") || strings.HasPrefix(path, ".") ||
		strings.HasSuffix(path, ".") || strings.Contains(path, "..")
}

func build(paths []string) *node {
	root := &node{}
	for _, p := range paths {
		n := root
		for rest := p; rest != ""; {
			var seg string
			seg, rest, _ = strings.Cut(rest, ".")
			child := n.children[seg]
			if child == nil {
				if n.children == nil {
					n.children = map[string]*node{}
				}
				child = &node{}
				n.children[seg] = child
			}
			n = child
		}
		n.whole = true
	}
	sortNames(root)
	return root
}

func sortNames(n *node) {
	for name, child := range n.children {
		n.names = append(n.names, name)
		sortNames(child)
	}
	slices.Sort(n.names)
}

// Paths returns a copy of the normalized paths, in the order given; nil when the mask is empty.
func (m Mask) Paths() []string {
	return slices.Clone(m.paths)
}

// String is the form Parse reads back: "name,ship.city".
func (m Mask) String() string {
	return strings.Join(m.paths, ",")
}

// IsEmpty reports whether the mask names nothing.
func (m Mask) IsEmpty() bool {
	return len(m.paths) == 0
}

// Covers reports whether path, or a path above it, is named: with the mask "ship", "ship.city" is
// covered, so an update takes its value from the mask's source. Segments match whole: "name" covers
// neither "na" nor "names".
func (m Mask) Covers(path string) bool {
	covered, _ := m.walk(path)
	return covered
}

// Touches reports whether something in path changes: path, a path under it, or a path above it is
// named. With the mask "bill.city", "bill" is touched but not covered.
func (m Mask) Touches(path string) bool {
	covered, reached := m.walk(path)
	return covered || reached
}

// walk follows path down the tree. covered is true when it meets a node a path ends at, on the way or
// at the last segment; reached is true when the whole path exists in the tree. It does not allocate.
func (m Mask) walk(path string) (covered, reached bool) {
	if m.root == nil || path == "" {
		return false, false
	}
	n := m.root
	// Following the separator, not the rest of the text, so "bill." has an empty last segment that
	// names nothing instead of being read as "bill".
	for rest, more := path, true; more; {
		var seg string
		seg, rest, more = strings.Cut(rest, ".")
		n = n.children[seg]
		if n == nil {
			return false, false
		}
		if n.whole {
			return true, true
		}
	}
	return false, true
}
