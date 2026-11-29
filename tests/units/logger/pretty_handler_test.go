package logger_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	dim    = "\x1b[2m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	blue   = "\x1b[34m"
	cyan   = "\x1b[36m"
	gray   = "\x1b[90m"
)

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// nilErr is an error type whose nil pointer a caller may log by mistake.
type nilErr struct{ msg string }

func (e *nilErr) Error() string { return e.msg }

func stripANSI(s string) string { return ansi.ReplaceAllString(s, "") }

// prettyHandler is the pretty handler New builds, writing to buf.
func prettyHandler(t *testing.T, buf *bytes.Buffer, level string) slog.Handler {
	t.Helper()
	l, err := logger.New(buf, logger.Config{Format: "pretty", Level: level})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return l.Handler()
}

// handle gives r to h and returns what h wrote to buf.
func handle(t *testing.T, h slog.Handler, buf *bytes.Buffer, r slog.Record) string {
	t.Helper()
	buf.Reset()
	if err := h.Handle(context.Background(), r); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	return buf.String()
}

// record has no time, so the line starts at the level.
func record(level slog.Level, msg string, attrs ...slog.Attr) slog.Record {
	r := slog.NewRecord(time.Time{}, level, msg, 0)
	r.AddAttrs(attrs...)
	return r
}

func TestNew_PrettyFormat(t *testing.T) {
	tests := []struct {
		giveFormat string
	}{
		{"pretty"},
		{"PRETTY"},
		{" pretty "},
	}
	for _, tt := range tests {
		t.Run(tt.giveFormat, func(t *testing.T) {
			l, buf := newLogger(t, logger.Config{Format: tt.giveFormat})

			l.Info("app.ready")

			if want := bold + "app.ready" + reset; !strings.Contains(buf.String(), want) {
				t.Errorf("output = %q, want it to contain %q", buf.String(), want)
			}
		})
	}
}

func TestPretty_Line_Exact(t *testing.T) {
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")
	r := record(slog.LevelInfo, "orders.createOrder.completed",
		slog.String("correlationID", "c-1"), slog.Int("orderID", 42), slog.Duration("took", 16*time.Millisecond))

	out := handle(t, h, &buf, r)

	want := green + "INFO " + reset + " " + bold + "orders.createOrder.completed" + reset +
		" " + cyan + "correlationID" + reset + "=c-1 " + cyan + "orderID" + reset + "=42 " + cyan + "took" + reset + "=16ms\n"
	if out != want {
		t.Errorf("line = %q, want %q", out, want)
	}
}

func TestPretty_Time_Format(t *testing.T) {
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")
	r := slog.NewRecord(time.Date(2026, 11, 29, 9, 5, 7, 12_000_000, time.Local), slog.LevelInfo, "app.ready", 0)

	out := handle(t, h, &buf, r)

	if want := dim + "09:05:07.012" + reset + " " + green + "INFO " + reset + " "; !strings.HasPrefix(out, want) {
		t.Errorf("line = %q, want prefix %q", out, want)
	}
}

// Not parallel: it swaps the process-wide time.Local, so the conversion is proven on any machine, even
// one whose zone is UTC.
func TestPretty_Time_Local(t *testing.T) {
	saved := time.Local
	time.Local = time.FixedZone("X", -4*3600)
	t.Cleanup(func() { time.Local = saved })
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")
	at := time.Date(2026, 11, 29, 9, 5, 7, 12_000_000, time.UTC)
	r := slog.NewRecord(at, slog.LevelInfo, "app.ready", 0)

	out := handle(t, h, &buf, r)

	if want := dim + "05:05:07.012" + reset + " "; !strings.HasPrefix(out, want) {
		t.Errorf("line = %q, want prefix %q (local time)", out, want)
	}
}

func TestPretty_LevelNamesAndColors(t *testing.T) {
	tests := []struct {
		name       string
		giveLevel  slog.Level
		wantPrefix string
	}{
		{"trace", logger.LevelTrace, gray + "TRACE" + reset},
		{"debug", slog.LevelDebug, blue + "DEBUG" + reset},
		{"info", slog.LevelInfo, green + "INFO " + reset},
		{"warn", slog.LevelWarn, yellow + "WARN " + reset},
		{"error", slog.LevelError, red + "ERROR" + reset},
		{"info plus 2", slog.LevelInfo + 2, green + "INFO+2" + reset},
		{"error plus 4", slog.LevelError + 4, red + "ERROR+4" + reset},
		{"below debug", slog.LevelDebug - 2, gray + "DEBUG-2" + reset},
	}
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "trace")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := handle(t, h, &buf, record(tt.giveLevel, "x"))

			if !strings.HasPrefix(out, tt.wantPrefix) {
				t.Errorf("line = %q, want prefix %q", out, tt.wantPrefix)
			}
		})
	}
}

func TestPretty_Values(t *testing.T) {
	tests := []struct {
		name     string
		giveAttr slog.Attr
		want     string
	}{
		{"plain", slog.String("s", "plain"), `s=plain`},
		{"unicode", slog.String("s", "Peña"), `s=Peña`},
		{"empty", slog.String("s", ""), `s=""`},
		{"space", slog.String("s", "two words"), `s="two words"`},
		{"equals", slog.String("s", "a=b"), `s="a=b"`},
		{"quote", slog.String("s", `say "hi"`), `s="say \"hi\""`},
		{"newline", slog.String("s", "line1\nline2"), `s="line1\nline2"`},
		{"escape", slog.String("s", "\x1b[31mred"), `s="\x1b[31mred"`},
		{"int", slog.Int64("n", -3), `n=-3`},
		{"uint", slog.Uint64("n", 7), `n=7`},
		{"float", slog.Float64("f", 1.5), `f=1.5`},
		{"bool", slog.Bool("b", true), `b=true`},
		{"duration", slog.Duration("d", 1500*time.Microsecond), `d=1.5ms`},
		{"time", slog.Time("at", time.Date(2026, 11, 29, 9, 5, 7, 0, time.UTC)), `at=2026-11-29T09:05:07Z`},
		{"error", slog.Any("err", errors.New("disk full")), `err="disk full"`},
		{"nil error pointer", slog.Any("err", (*nilErr)(nil)), `err=<nil>`},
		{"time keeps its zone", slog.Time("at", time.Date(2026, 11, 29, 9, 5, 7, 0, time.UTC).In(time.FixedZone("x", 3600))), `at=2026-11-29T10:05:07+01:00`},
		{"key with escape", slog.String("\x1b[31mk", "v"), `"\x1b[31mk"=v`},
		{"invalid utf-8 value", slog.String("s", "\x9b31mred"), `s="\x9b31mred"`},
		{"invalid utf-8 key", slog.String("k\xff", "v"), `"k\xff"=v`},
		{"key with newline", slog.String("a\nb", "v"), `"a\nb"=v`},
		{"group with space", slog.Group("my group", slog.String("k", "v")), `"my group.k"=v`},
		{"any", slog.Any("ids", []int{1, 2}), `ids="[1 2]"`},
	}
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := handle(t, h, &buf, record(slog.LevelInfo, "x", tt.giveAttr))

			if !strings.HasSuffix(stripANSI(out), " "+tt.want+"\n") {
				t.Errorf("line = %q, want it to end in %q", stripANSI(out), " "+tt.want+"\n")
			}
			if strings.Count(out, "\n") != 1 {
				t.Errorf("line = %q, want exactly one newline", out)
			}
			if strings.Contains(out, "\x1b[31m") {
				t.Errorf("line = %q, holds a color code from the value", out)
			}
			if strings.IndexByte(out, 0x9b) >= 0 || strings.IndexByte(out, 0xff) >= 0 {
				t.Errorf("line = %q, holds a raw invalid UTF-8 byte", out)
			}
		})
	}
}

func TestPretty_Message_Quoted(t *testing.T) {
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")

	out := handle(t, h, &buf, record(slog.LevelInfo, "bad\nmsg"))

	if want := bold + `"bad\nmsg"` + reset; !strings.Contains(out, want) {
		t.Errorf("line = %q, want it to contain %q", out, want)
	}
	if strings.Count(out, "\n") != 1 {
		t.Errorf("line = %q, want exactly one newline", out)
	}
}

func TestPretty_Message_InvalidUTF8_Quoted(t *testing.T) {
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")

	out := handle(t, h, &buf, record(slog.LevelInfo, "a\xffb"))

	if want := bold + `"a\xffb"` + reset; !strings.Contains(out, want) {
		t.Errorf("line = %q, want it to contain %q", out, want)
	}
	if strings.IndexByte(out, 0xff) >= 0 || strings.Count(out, "\n") != 1 {
		t.Errorf("line = %q, want one line and no raw 0xff byte", out)
	}
}

func TestPretty_Fault_DottedKeys(t *testing.T) {
	err := fault.Wrap(fault.New(errOrderNotFound, "orderID", 42), errSave, "op", "OrderRepository.Save")
	l, buf := newLogger(t, logger.Config{Format: "pretty"})

	l.Warn("http.request.failed", "error", err)

	want := `http.request.failed error.code=31001 error.message="Cannot save the order" error.op=OrderRepository.Save` +
		` error.cause.code=31002 error.cause.message="Order not found" error.cause.orderID=42` + "\n"
	if out := stripANSI(buf.String()); !strings.HasSuffix(out, want) {
		t.Errorf("line = %q, want it to end in %q", out, want)
	}
}

func TestPretty_Groups_Flattened(t *testing.T) {
	var buf bytes.Buffer
	h := prettyHandler(t, &buf, "info")
	r := record(slog.LevelInfo, "x",
		slog.Group("req", slog.String("method", "GET"), slog.Group("route", slog.String("path", "/orders"))),
		slog.Group("empty"),
		slog.Group("", slog.String("a", "b")),
		slog.Attr{},
	)

	out := handle(t, h, &buf, r)

	if want := "x req.method=GET req.route.path=/orders a=b\n"; !strings.HasSuffix(stripANSI(out), want) {
		t.Errorf("line = %q, want it to end in %q", stripANSI(out), want)
	}
}

func TestPretty_LevelFiltered(t *testing.T) {
	l, buf := newLogger(t, logger.Config{Format: "pretty", Level: "warn"})

	l.Info("x")
	if buf.Len() != 0 {
		t.Fatalf("Info wrote %q, want nothing at warn", buf.String())
	}

	l.Warn("x")
	if strings.Count(buf.String(), "\n") != 1 {
		t.Errorf("Warn wrote %q, want one line", buf.String())
	}
}
