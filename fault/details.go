package fault

import (
	"maps"
	"slices"
	"strings"
)

// Fields maps a field to what is wrong with it. It is an error, so a validation failure can be the
// cause of a fault: Wrap(Fields{"items": "At least one item"}, errInvalidOrder).
type Fields map[string]string

// Error lists the pairs sorted by key, so the text does not change from one run to the next.
func (f Fields) Error() string {
	var b strings.Builder
	for i, key := range slices.Sorted(maps.Keys(f)) {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString(key)
		b.WriteString(": ")
		b.WriteString(f[key])
	}
	return b.String()
}

// Metadata is public information for the client to act on, such as how long to wait before a retry.
// It is never part of a fault's text: what the client may read must not leak into a log line or the
// other way round.
type Metadata map[string]string
