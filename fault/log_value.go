package fault

import (
	"log/slog"
	"maps"
	"slices"
)

// LogValue makes slog.Any("err", err) log a group of the code's number, its message, each context
// pair, the metadata and the cause, so a log pipeline can filter on code or orderID instead of
// parsing text. A cause that is a fault nests as a group of its own; any other cause is its text.
func (e *faultError) LogValue() slog.Value {
	attrs := make([]slog.Attr, 0, 4+len(e.pairs))
	attrs = append(attrs,
		slog.Int("code", e.code.Number()),
		slog.String("message", e.code.Message()),
	)
	for _, p := range e.pairs {
		attrs = append(attrs, slog.Any(p.key, p.value))
	}
	if len(e.metadata) > 0 {
		// Sorted, so the same fault logs the same line on every run.
		meta := make([]any, 0, len(e.metadata))
		for _, key := range slices.Sorted(maps.Keys(e.metadata)) {
			meta = append(meta, slog.String(key, e.metadata[key]))
		}
		attrs = append(attrs, slog.Group("metadata", meta...))
	}
	switch cause := e.cause.(type) {
	case nil:
	case *faultError:
		attrs = append(attrs, slog.Any("cause", cause))
	default:
		attrs = append(attrs, slog.String("cause", cause.Error()))
	}
	return slog.GroupValue(attrs...)
}
