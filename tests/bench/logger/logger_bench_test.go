package logger_test

import (
	"io"
	"log/slog"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

// Module 398 belongs to the benchmarks.
var errSave = fault.Define(39801, fault.Internal, "Cannot save the order")

// The results go to this, so the compiler cannot drop the work that makes it.
var sinkLogger *slog.Logger

// Every record goes to io.Discard: the benchmarks measure the handler, not a terminal or a file.
func newLogger(b *testing.B, cfg logger.Config) *slog.Logger {
	b.Helper()
	l, err := logger.New(io.Discard, cfg)
	if err != nil {
		b.Fatal(err)
	}
	return l
}

func BenchmarkNew_JSON(b *testing.B) {
	cfg := logger.Config{Level: "info", Format: "json"}
	b.ReportAllocs()

	for b.Loop() {
		l, err := logger.New(io.Discard, cfg)
		if err != nil {
			b.Fatal(err)
		}
		sinkLogger = l
	}
}

func BenchmarkNew_Pretty(b *testing.B) {
	cfg := logger.Config{Level: "info", Format: "pretty"}
	b.ReportAllocs()

	for b.Loop() {
		l, err := logger.New(io.Discard, cfg)
		if err != nil {
			b.Fatal(err)
		}
		sinkLogger = l
	}
}

func BenchmarkInfo_JSON(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "json"})
	orderID, customerID, items, paid := "A1", "C9", 3, true
	b.ReportAllocs()

	for b.Loop() {
		l.Info("order.saved",
			"orderID", orderID,
			"customerID", customerID,
			"items", items,
			"paid", paid,
		)
	}
}

func BenchmarkInfo_Pretty(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "pretty"})
	orderID, customerID, items, paid := "A1", "C9", 3, true
	b.ReportAllocs()

	for b.Loop() {
		l.Info("order.saved",
			"orderID", orderID,
			"customerID", customerID,
			"items", items,
			"paid", paid,
		)
	}
}

// BenchmarkInfo_Pretty_With logs through a logger derived with two attributes, which the pretty
// handler renders once, so a record pays only for the two it carries itself.
func BenchmarkInfo_Pretty_With(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "pretty"}).With("service", "orders", "region", "eu-west-1")
	orderID, paid := "A1", true
	b.ReportAllocs()

	for b.Loop() {
		l.Info("order.saved", "orderID", orderID, "paid", paid)
	}
}

// BenchmarkDebug_Disabled is a call below the logger's level: what code pays for the log lines it
// leaves in on the hot path.
func BenchmarkDebug_Disabled(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "json"})
	orderID, customerID, items, paid := "A1", "C9", 3, true
	b.ReportAllocs()

	for b.Loop() {
		l.Debug("order.loaded",
			"orderID", orderID,
			"customerID", customerID,
			"items", items,
			"paid", paid,
		)
	}
}

// The two below log a fault as an attribute, as every failure is logged: its LogValue is a group of
// the code, the message, the pairs and the cause.
func faultToLog() error {
	orderID, table := "A1", "orders"
	return fault.Wrap(io.ErrUnexpectedEOF, errSave, "table", table, "orderID", orderID)
}

func BenchmarkError_JSON_Fault(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "json"})
	err := faultToLog()
	b.ReportAllocs()

	for b.Loop() {
		l.Error("order.save_failed", "err", err)
	}
}

func BenchmarkError_Pretty_Fault(b *testing.B) {
	l := newLogger(b, logger.Config{Level: "info", Format: "pretty"})
	err := faultToLog()
	b.ReportAllocs()

	for b.Loop() {
		l.Error("order.save_failed", "err", err)
	}
}
