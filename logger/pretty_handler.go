package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiBlue   = "\x1b[34m"
	ansiCyan   = "\x1b[36m"
	ansiGray   = "\x1b[90m"
)

// prettyHandler writes one colored line per record for a person at a terminal. mu is shared by every
// handler derived from the first, so concurrent records never interleave on w.
type prettyHandler struct {
	level  slog.Level
	mu     *sync.Mutex
	w      io.Writer
	prefix string // open groups, dotted, ending in "."
	attrs  []byte // WithAttrs output, rendered once
}

func newPrettyHandler(w io.Writer, level slog.Level) *prettyHandler {
	return &prettyHandler{level: level, mu: &sync.Mutex{}, w: w}
}

func (h *prettyHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *prettyHandler) Handle(_ context.Context, r slog.Record) error {
	line := make([]byte, 0, 256)
	if !r.Time.IsZero() {
		line = append(line, ansiDim...)
		line = r.Time.Local().AppendFormat(line, "15:04:05.000")
		line = append(line, ansiReset...)
		line = append(line, ' ')
	}
	line = appendLevel(line, r.Level)
	line = append(line, ' ')
	line = append(line, ansiBold...)
	line = appendText(line, r.Message)
	line = append(line, ansiReset...)
	line = append(line, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		line = appendAttr(line, h.prefix, a)
		return true
	})
	line = append(line, '\n')

	h.mu.Lock()
	defer h.mu.Unlock()
	_, err := h.w.Write(line)
	return err
}

// WithAttrs renders the attributes now, under the groups open at this point, so Handle only copies
// bytes. The slice is copied, never appended to in place: two handlers derived from one parent must not
// write into the same spare capacity.
func (h *prettyHandler) WithAttrs(as []slog.Attr) slog.Handler {
	rendered := append(make([]byte, 0, len(h.attrs)+64), h.attrs...)
	for _, a := range as {
		rendered = appendAttr(rendered, h.prefix, a)
	}
	if len(rendered) == len(h.attrs) {
		return h
	}
	derived := *h
	derived.attrs = rendered
	return &derived
}

func (h *prettyHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	derived := *h
	derived.prefix = h.prefix + name + "."
	return &derived
}

// appendLevel pads the name to five so messages line up; a level between two names is colored by the
// highest name below it, and one below debug is gray like trace.
func appendLevel(line []byte, level slog.Level) []byte {
	color := ansiGray
	switch {
	case level >= slog.LevelError:
		color = ansiRed
	case level >= slog.LevelWarn:
		color = ansiYellow
	case level >= slog.LevelInfo:
		color = ansiGreen
	case level >= slog.LevelDebug:
		color = ansiBlue
	}
	name := levelName(level)

	line = append(line, color...)
	line = append(line, name...)
	for i := len(name); i < 5; i++ {
		line = append(line, ' ')
	}
	return append(line, ansiReset...)
}

// appendAttr flattens groups into dotted keys, so a fault's context reads as error.cause.orderID=42.
func appendAttr(line []byte, prefix string, a slog.Attr) []byte {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return line
	}
	if a.Value.Kind() == slog.KindGroup {
		if a.Key != "" {
			prefix += a.Key + "."
		}
		for _, member := range a.Value.Group() {
			line = appendAttr(line, prefix, member)
		}
		return line
	}

	line = append(line, ' ')
	line = append(line, ansiCyan...)
	line = appendText(line, prefix+a.Key)
	line = append(line, ansiReset...)
	line = append(line, '=')
	return appendValue(line, a.Value)
}

func appendValue(line []byte, v slog.Value) []byte {
	switch v.Kind() {
	case slog.KindString:
		return appendText(line, v.String())
	case slog.KindInt64:
		return strconv.AppendInt(line, v.Int64(), 10)
	case slog.KindUint64:
		return strconv.AppendUint(line, v.Uint64(), 10)
	case slog.KindFloat64:
		return strconv.AppendFloat(line, v.Float64(), 'g', -1, 64)
	case slog.KindBool:
		return strconv.AppendBool(line, v.Bool())
	case slog.KindDuration:
		return append(line, v.Duration().String()...)
	case slog.KindTime:
		return v.Time().AppendFormat(line, time.RFC3339Nano)
	}
	// fmt.Sprint calls Error() and recovers from a nil receiver, which a direct call would not: a log
	// call must never crash the program.
	return appendText(line, fmt.Sprint(v.Any()))
}

// appendText quotes what could break the line in two or inject color codes: a newline or an ESC is
// not printable, and a space or "=" would make a value read as several. A byte that is not valid UTF-8
// decodes as U+FFFD, which is printable, so it is checked apart: a lone 0x9b is an 8-bit CSI on some
// terminals and would inject what an ESC does.
func appendText(line []byte, s string) []byte {
	if s == "" || !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
		return r == ' ' || r == '=' || r == '"' || !unicode.IsPrint(r)
	}) {
		return strconv.AppendQuote(line, s)
	}
	return append(line, s...)
}
