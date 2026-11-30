package telemetry

import (
	"fmt"
	"log/slog"
	"math"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// badKey is what log/slog and fault keep a value under when it has no key.
const badKey = "!BADKEY"

// attributes reads args as log/slog reads them (a slog.Attr, or a string key followed by its value),
// so a span call and a log call take the same arguments.
func attributes(args []any) []attribute.KeyValue {
	var out []attribute.KeyValue
	for len(args) > 0 {
		if attr, ok := args[0].(slog.Attr); ok {
			out = appendAttr(out, "", attr)
			args = args[1:]
			continue
		}
		key, ok := args[0].(string)
		switch {
		case !ok:
			out = appendAttr(out, "", slog.Any(badKey, args[0]))
			args = args[1:]
		case len(args) == 1:
			out = appendAttr(out, "", slog.String(badKey, key))
			args = args[1:]
		default:
			out = appendAttr(out, "", slog.Any(key, args[1]))
			args = args[2:]
		}
	}
	return out
}

// appendAttr adds attr under prefix. A group flattens to dotted keys and, like slog, an empty group
// adds nothing and a group without a key inlines its members.
func appendAttr(out []attribute.KeyValue, prefix string, attr slog.Attr) []attribute.KeyValue {
	value := attr.Value.Resolve()
	if value.Kind() == slog.KindGroup {
		members := value.Group()
		if attr.Key != "" {
			prefix += attr.Key + "."
		}
		for _, member := range members {
			out = appendAttr(out, prefix, member)
		}
		return out
	}
	return append(out, keyValue(prefix+attr.Key, value))
}

func keyValue(key string, value slog.Value) attribute.KeyValue {
	switch value.Kind() {
	case slog.KindString:
		return attribute.String(key, value.String())
	case slog.KindBool:
		return attribute.Bool(key, value.Bool())
	case slog.KindInt64:
		return attribute.Int64(key, value.Int64())
	case slog.KindUint64:
		// OpenTelemetry has no unsigned attribute: past int64's range the decimal text is the only
		// form that loses nothing.
		if u := value.Uint64(); u <= math.MaxInt64 {
			return attribute.Int64(key, int64(u))
		}
		return attribute.String(key, fmt.Sprint(value.Uint64()))
	case slog.KindFloat64:
		return attribute.Float64(key, value.Float64())
	case slog.KindDuration:
		return attribute.String(key, value.Duration().String())
	case slog.KindTime:
		return attribute.String(key, value.Time().Format(time.RFC3339Nano))
	}
	if ss, ok := value.Any().([]string); ok {
		return attribute.StringSlice(key, ss)
	}
	// Sprint, not Error(): it also covers an error and a Stringer, and it survives a nil receiver.
	return attribute.String(key, fmt.Sprint(value.Any()))
}
