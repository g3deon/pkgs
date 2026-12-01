package logger_test

// Blind tests: written only from the package's public header (go doc -all) and docs/ERRORS.md,
// without reading the implementation. Each test quotes the promise it checks.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

// blindLevels are the Config options in the order of their severity, with the slog level each
// one names.
var blindLevels = []struct {
	name  string
	level slog.Level
}{
	{"trace", logger.LevelTrace},
	{"debug", slog.LevelDebug},
	{"info", slog.LevelInfo},
	{"warn", slog.LevelWarn},
	{"error", slog.LevelError},
}

// blindWriter serializes writes so that a race report under -race can only come from the
// logger, never from the test's buffer.
type blindWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *blindWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *blindWriter) lines() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	text := strings.TrimSuffix(w.buf.String(), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func blindNew(t *testing.T, cfg logger.Config) (*slog.Logger, *blindWriter) {
	t.Helper()
	w := &blindWriter{}
	log, err := logger.New(w, cfg)
	if err != nil {
		t.Fatalf("New(%+v) error = %v", cfg, err)
	}
	if log == nil {
		t.Fatalf("New(%+v) returned a nil logger and no error", cfg)
	}
	return log, w
}

func blindDecode(t *testing.T, line string) map[string]any {
	t.Helper()
	var record map[string]any
	if err := json.Unmarshal([]byte(line), &record); err != nil {
		t.Fatalf("line %q is not one JSON object: %v", line, err)
	}
	return record
}

// "LevelTrace is below slog.LevelDebug". A trace level at or above debug would make fx's
// container events flood a debug log.
func TestBlindLevelTraceBelowDebug(t *testing.T) {
	t.Parallel()

	if logger.LevelTrace >= slog.LevelDebug {
		t.Errorf("LevelTrace = %v, want below %v", logger.LevelTrace, slog.LevelDebug)
	}
	if logger.LevelTrace != slog.Level(-8) {
		t.Errorf("LevelTrace = %d, want -8", int(logger.LevelTrace))
	}
}

// "The zero Config is a working info-level JSON logger." A program that sets nothing must still
// log, at info, in a form machines read.
func TestBlindZeroConfigIsInfoJSON(t *testing.T) {
	t.Parallel()

	log, w := blindNew(t, logger.Config{})
	ctx := context.Background()
	if log.Enabled(ctx, slog.LevelDebug) {
		t.Error("zero Config enables debug, want info and above only")
	}
	if !log.Enabled(ctx, slog.LevelInfo) {
		t.Error("zero Config does not enable info")
	}
	log.Debug("blind.debug_hidden")
	log.Info("blind.info_shown", "orderID", "A1")
	lines := w.lines()
	if len(lines) != 1 {
		t.Fatalf("got %d lines %q, want 1 (info shown, debug hidden)", len(lines), lines)
	}
	record := blindDecode(t, lines[0])
	if got := record["orderID"]; got != "A1" {
		t.Errorf("orderID = %v, want A1", got)
	}
	if !strings.Contains(lines[0], "blind.info_shown") {
		t.Errorf("line %q does not carry the message", lines[0])
	}
}

// The zero Config's defaults are "info" and "json" (the struct tags); naming them explicitly
// must behave exactly as leaving them empty.
func TestBlindExplicitDefaultsMatchZeroConfig(t *testing.T) {
	t.Parallel()

	log, w := blindNew(t, logger.Config{Level: "info", Format: "json"})
	if log.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("Level info enables debug")
	}
	log.Info("blind.explicit", "k", "v")
	lines := w.lines()
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1", len(lines))
	}
	if got := blindDecode(t, lines[0])["k"]; got != "v" {
		t.Errorf("k = %v, want v", got)
	}
}

// Every documented level option must enable exactly its own level and those above it, in both
// formats; an off-by-one here hides warnings or floods a log.
func TestBlindLevelMatrix(t *testing.T) {
	t.Parallel()

	for _, format := range []string{"json", "pretty"} {
		for _, configured := range blindLevels {
			t.Run(format+"/"+configured.name, func(t *testing.T) {
				log, w := blindNew(t, logger.Config{Level: configured.name, Format: format})
				wantLines := 0
				for _, probe := range blindLevels {
					want := probe.level >= configured.level
					if got := log.Enabled(context.Background(), probe.level); got != want {
						t.Errorf("Enabled(%s) = %v, want %v", probe.name, got, want)
					}
					log.Log(context.Background(), probe.level, "blind.probe_"+probe.name)
					if want {
						wantLines++
					}
				}
				lines := w.lines()
				if len(lines) != wantLines {
					t.Fatalf("got %d lines %q, want %d", len(lines), lines, wantLines)
				}
				for _, probe := range blindLevels {
					written := strings.Contains(strings.Join(lines, "\n"), "blind.probe_"+probe.name)
					if want := probe.level >= configured.level; written != want {
						t.Errorf("record at %s written = %v, want %v", probe.name, written, want)
					}
				}
			})
		}
	}
}

// "An unknown level or format is a fault, not a fallback, so a typo in a setting stops startup."
// Module 902's codes name which setting is wrong.
func TestBlindUnknownSettingsAreFaults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		give     logger.Config
		wantCode fault.Code
	}{
		{"misspelled level", logger.Config{Level: "inof"}, logger.ErrUnknownLevel},
		{"level not in the options", logger.Config{Level: "fatal"}, logger.ErrUnknownLevel},
		{"level as a number", logger.Config{Level: "-4"}, logger.ErrUnknownLevel},
		{"level with a valid format", logger.Config{Level: "verbose", Format: "pretty"}, logger.ErrUnknownLevel},
		{"misspelled format", logger.Config{Format: "jsno"}, logger.ErrUnknownFormat},
		{"format not in the options", logger.Config{Format: "text"}, logger.ErrUnknownFormat},
		{"format with a valid level", logger.Config{Level: "debug", Format: "logfmt"}, logger.ErrUnknownFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			_, err := logger.New(&buf, tt.give)
			if err == nil {
				t.Fatalf("New(%+v) error = nil, want %v", tt.give, tt.wantCode)
			}
			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Errorf("CodeOf() = %v, want %v", got, tt.wantCode)
			}
			if !fault.Is(err, fault.InvalidArgument) {
				t.Error("the fault is not of kind InvalidArgument")
			}
			if !fault.Expected(err) {
				t.Error("Expected() = false; a bad setting is the caller's to fix")
			}
			if buf.Len() != 0 {
				t.Errorf("New wrote %q to the writer while refusing the Config", buf.String())
			}
		})
	}

	t.Run("both unknown is one of the two", func(t *testing.T) {
		_, err := logger.New(&bytes.Buffer{}, logger.Config{Level: "loud", Format: "xml"})
		if !fault.Is(err, logger.ErrUnknownLevel) && !fault.Is(err, logger.ErrUnknownFormat) {
			t.Errorf("New() error = %v, want ErrUnknownLevel or ErrUnknownFormat", err)
		}
	})
}

// docs/ERRORS.md: 90201 carries context `level`, 90202 carries `format`. The pair is what tells an
// operator which setting to fix.
func TestBlindUnknownSettingsNameTheSetting(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		give    logger.Config
		wantKey string
	}{
		{"level", logger.Config{Level: "blindlevel"}, "level="},
		{"format", logger.Config{Format: "blindformat"}, "format="},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := logger.New(&bytes.Buffer{}, tt.give)
			if err == nil {
				t.Fatal("New() error = nil")
			}
			if !strings.Contains(err.Error(), tt.wantKey) {
				t.Errorf("Error() = %q, want the pair %s", err.Error(), tt.wantKey)
			}
		})
	}
}

// "What a line says is the caller's ... logger adds nothing to them." Keys and values the caller
// gave must arrive unchanged, whatever their type.
func TestBlindJSONKeepsCallerAttributes(t *testing.T) {
	t.Parallel()

	log, w := blindNew(t, logger.Config{Level: "debug", Format: "json"})
	log.Info("blind.order_created",
		"orderID", "A1",
		"count", 3,
		"paid", true,
		"text", "line one\nline two \"quoted\"",
		"unicode", "ñandú ✓",
	)
	lines := w.lines()
	if len(lines) != 1 {
		t.Fatalf("got %d lines %q, want 1: a value with a newline must not split a JSON record", len(lines), lines)
	}
	record := blindDecode(t, lines[0])
	tests := []struct {
		giveKey string
		want    any
	}{
		{"orderID", "A1"},
		{"count", float64(3)},
		{"paid", true},
		{"text", "line one\nline two \"quoted\""},
		{"unicode", "ñandú ✓"},
	}
	for _, tt := range tests {
		if got := record[tt.giveKey]; got != tt.want {
			t.Errorf("%s = %#v, want %#v", tt.giveKey, got, tt.want)
		}
	}
	found := false
	for _, v := range record {
		if v == "blind.order_created" {
			found = true
		}
	}
	if !found {
		t.Errorf("record %v does not carry the event name as a value", record)
	}
}

// Each record is one line: "The json format is for machines" (one JSON object per line), and
// the pretty format is "a colored line". Many records must give as many lines, in order.
func TestBlindOneLinePerRecord(t *testing.T) {
	t.Parallel()

	for _, format := range []string{"json", "pretty"} {
		t.Run(format, func(t *testing.T) {
			log, w := blindNew(t, logger.Config{Format: format})
			for i := range 5 {
				log.Info(fmt.Sprintf("blind.record_%d", i), "n", i)
			}
			lines := w.lines()
			if len(lines) != 5 {
				t.Fatalf("got %d lines %q, want 5", len(lines), lines)
			}
			for i, line := range lines {
				if !strings.Contains(line, fmt.Sprintf("blind.record_%d", i)) {
					t.Errorf("line %d = %q, want record %d", i, line, i)
				}
				if format == "json" {
					blindDecode(t, line)
				}
			}
		})
	}
}

// "the pretty format is for a person at a terminal": the message and the caller's values must be
// readable in the line, or the format is useless to that person.
func TestBlindPrettyShowsMessageAndValues(t *testing.T) {
	t.Parallel()

	log, w := blindNew(t, logger.Config{Format: "pretty"})
	log.Warn("blind.payment_declined", "orderID", "blindA1", "amount", 4200)
	lines := w.lines()
	if len(lines) != 1 {
		t.Fatalf("got %d lines %q, want 1", len(lines), lines)
	}
	for _, want := range []string{"blind.payment_declined", "orderID", "blindA1", "amount", "4200"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("line %q does not contain %q", lines[0], want)
		}
	}
}

// Derived loggers (With, WithGroup) are how the program adds request context; they must keep the
// configured level and format and the attributes they were given.
func TestBlindDerivedLoggersKeepSettings(t *testing.T) {
	t.Parallel()

	for _, format := range []string{"json", "pretty"} {
		t.Run(format, func(t *testing.T) {
			log, w := blindNew(t, logger.Config{Level: "warn", Format: format})
			derived := log.With("requestID", "blindR1").WithGroup("blindgroup").With("inner", "blindV2")
			if derived.Enabled(context.Background(), slog.LevelInfo) {
				t.Error("a derived logger enables info under a warn Config")
			}
			derived.Info("blind.hidden")
			derived.Warn("blind.shown", "late", "blindV3")
			log.Warn("blind.parent")
			lines := w.lines()
			if len(lines) != 2 {
				t.Fatalf("got %d lines %q, want 2", len(lines), lines)
			}
			for _, want := range []string{"blindR1", "blindV2", "blindV3", "blind.shown"} {
				if !strings.Contains(lines[0], want) {
					t.Errorf("derived line %q does not contain %q", lines[0], want)
				}
			}
			for _, leaked := range []string{"blindR1", "blindV2"} {
				if strings.Contains(lines[1], leaked) {
					t.Errorf("parent line %q carries %q from a derived logger", lines[1], leaked)
				}
			}
			if format == "json" {
				record := blindDecode(t, lines[0])
				if record["requestID"] != "blindR1" {
					t.Errorf("requestID = %v, want blindR1", record["requestID"])
				}
			}
		})
	}
}

// Two loggers built from two Configs must not share state: a program may build one per writer,
// and one's level must not change the other's.
func TestBlindLoggersAreIndependent(t *testing.T) {
	t.Parallel()

	debugLog, debugW := blindNew(t, logger.Config{Level: "debug"})
	errorLog, errorW := blindNew(t, logger.Config{Level: "error", Format: "pretty"})
	debugLog.Debug("blind.debug_one")
	errorLog.Debug("blind.debug_two")
	if got := len(debugW.lines()); got != 1 {
		t.Errorf("debug logger wrote %d lines, want 1", got)
	}
	if got := len(errorW.lines()); got != 0 {
		t.Errorf("error logger wrote %d lines, want 0", got)
	}
	if !debugLog.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("building an error-level logger changed the debug-level one")
	}
}

// A *slog.Logger is injected everywhere and used from every request's goroutine; each record must
// stay one whole line even when many goroutines log at once. Run with -race.
func TestBlindConcurrentLogging(t *testing.T) {
	t.Parallel()

	const goroutines, perGoroutine = 16, 100
	for _, format := range []string{"json", "pretty"} {
		t.Run(format, func(t *testing.T) {
			log, w := blindNew(t, logger.Config{Format: format})
			var wg sync.WaitGroup
			for g := range goroutines {
				wg.Go(func() {
					derived := log.With("worker", g)
					for i := range perGoroutine {
						derived.Info("blind.concurrent", "i", i, "payload", "blindpayload")
					}
				})
			}
			wg.Wait()
			lines := w.lines()
			if len(lines) != goroutines*perGoroutine {
				t.Fatalf("got %d lines, want %d", len(lines), goroutines*perGoroutine)
			}
			for _, line := range lines {
				if strings.Count(line, "blind.concurrent") != 1 || strings.Count(line, "blindpayload") != 1 {
					t.Fatalf("line %q is not exactly one record", line)
				}
				if format == "json" {
					blindDecode(t, line)
				}
			}
		})
	}
}
