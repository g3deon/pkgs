package logger

import (
	"log/slog"
	"strings"
)

// LevelTrace is below slog.LevelDebug: fx container events (the guide's "trace").
const LevelTrace = slog.Level(-8)

// parseLevel reports false for a name that is not a level, so New can say which value was wrong.
func parseLevel(name string) (slog.Level, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "trace":
		return LevelTrace, true
	case "debug":
		return slog.LevelDebug, true
	case "info", "":
		return slog.LevelInfo, true
	case "warn":
		return slog.LevelWarn, true
	case "error":
		return slog.LevelError, true
	}
	return 0, false
}

// levelName renames only LevelTrace: slog would print it as DEBUG-4, which no log pipeline filters on.
func levelName(l slog.Level) string {
	if l == LevelTrace {
		return "TRACE"
	}
	return l.String()
}

// replaceAttr writes a duration as its text (16ms), where slog's JSON gives nanoseconds, and names
// the trace level. Built-in attributes arrive with no groups, so a record under WithGroup still has
// its level renamed and a user attribute called "level" inside a group is left alone.
func replaceAttr(groups []string, a slog.Attr) slog.Attr {
	if a.Value.Kind() == slog.KindDuration {
		return slog.String(a.Key, a.Value.Duration().String())
	}
	if len(groups) == 0 && a.Key == slog.LevelKey {
		if level, ok := a.Value.Any().(slog.Level); ok {
			return slog.String(a.Key, levelName(level))
		}
	}
	return a
}
