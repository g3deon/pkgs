package logger_test

import (
	"bytes"
	"log/slog"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/slogtest"

	"go.g3deon.com/pkgs/logger"
)

var clockToken = regexp.MustCompile(`^\d{2}:\d{2}:\d{2}\.\d{3}$`)

// parsePretty reads a pretty line into the map shape slogtest expects from JSON: built-in fields at
// the top, dotted keys as nested maps, every leaf a string.
func parsePretty(t *testing.T, line string) map[string]any {
	t.Helper()
	rest := strings.TrimSuffix(stripANSI(line), "\n")
	next := func(stopAtEquals bool) string {
		rest = strings.TrimLeft(rest, " ")
		if strings.HasPrefix(rest, `"`) {
			quoted, err := strconv.QuotedPrefix(rest)
			if err != nil {
				t.Fatalf("line %q: bad quoted token at %q: %v", line, rest, err)
			}
			s, err := strconv.Unquote(quoted)
			if err != nil {
				t.Fatalf("line %q: cannot unquote %q: %v", line, quoted, err)
			}
			rest = rest[len(quoted):]
			return s
		}
		end := strings.IndexByte(rest, ' ')
		if stopAtEquals {
			if eq := strings.IndexByte(rest, '='); eq >= 0 && (end < 0 || eq < end) {
				end = eq
			}
		}
		if end < 0 {
			end = len(rest)
		}
		s := rest[:end]
		rest = rest[end:]
		return s
	}

	m := map[string]any{}
	first := next(false)
	if clockToken.MatchString(first) {
		m[slog.TimeKey] = first
		first = next(false)
	}
	m[slog.LevelKey] = first
	m[slog.MessageKey] = next(false)

	for strings.TrimLeft(rest, " ") != "" {
		key := next(true)
		if !strings.HasPrefix(rest, "=") {
			t.Fatalf("line %q: token %q has no '='", line, key)
		}
		rest = rest[1:]
		value := next(false)

		parts := strings.Split(key, ".")
		node := m
		for _, part := range parts[:len(parts)-1] {
			child, ok := node[part].(map[string]any)
			if !ok {
				child = map[string]any{}
				node[part] = child
			}
			node = child
		}
		node[parts[len(parts)-1]] = value
	}
	return m
}

func TestParsePretty_Helper(t *testing.T) {
	line := dim + "09:05:07.012" + reset + " " + green + "INFO " + reset + " " + bold + "msg" + reset + " " +
		cyan + "G.c" + reset + `="two words"` + " " + cyan + "k" + reset + "=v\n"
	want := map[string]any{
		"time": "09:05:07.012", "level": "INFO", "msg": "msg",
		"G": map[string]any{"c": "two words"}, "k": "v",
	}

	if got := parsePretty(t, line); !reflect.DeepEqual(got, want) {
		t.Errorf("parsePretty() = %v, want %v", got, want)
	}
}

func TestPretty_Slogtest(t *testing.T) {
	var buf *bytes.Buffer
	newHandler := func(t *testing.T) slog.Handler {
		buf = &bytes.Buffer{}
		l, err := logger.New(buf, logger.Config{Format: "pretty"})
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		return l.Handler()
	}
	result := func(t *testing.T) map[string]any { return parsePretty(t, buf.String()) }

	slogtest.Run(t, newHandler, result)
}
