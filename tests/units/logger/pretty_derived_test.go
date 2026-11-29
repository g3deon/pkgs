package logger_test

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/logger"
)

func TestPretty_WithAttrs(t *testing.T) {
	l, buf := newLogger(t, logger.Config{Format: "pretty"})

	l.With("service", "orders").Info("app.ready", "port", 8080)

	if got, want := stripANSI(buf.String()), "app.ready service=orders port=8080\n"; !strings.HasSuffix(got, want) {
		t.Errorf("line = %q, want it to end in %q", got, want)
	}
}

func TestPretty_WithGroup(t *testing.T) {
	tests := []struct {
		name string
		log  func(l *slog.Logger)
		want string
	}{
		{"group then attrs", func(l *slog.Logger) { l.WithGroup("req").With("id", 7).Info("x", "path", "/a") }, "x req.id=7 req.path=/a\n"},
		{"nested", func(l *slog.Logger) {
			l.With("a", "b").WithGroup("G").With("c", "d").WithGroup("H").Info("x", "e", "f")
		}, "x a=b G.c=d G.H.e=f\n"},
		{"empty group prints nothing", func(l *slog.Logger) { l.WithGroup("G").Info("x") }, "x\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l, buf := newLogger(t, logger.Config{Format: "pretty"})

			tt.log(l)

			if got := stripANSI(buf.String()); !strings.HasSuffix(got, " "+tt.want) {
				t.Errorf("line = %q, want it to end in %q", got, tt.want)
			}
		})
	}
}

func TestPretty_Derived_DoNotShareAttrs(t *testing.T) {
	l, buf := newLogger(t, logger.Config{Format: "pretty"})
	// Three appends leave spare capacity in base's slice, where a naive append by siblings would
	// overwrite each other.
	base := l.With("a", 1).With("b", 2).With("c", 3)
	c1 := base.With("d", 4)
	c2 := base.With("e", 5)
	tests := []struct {
		name string
		log  *slog.Logger
		want string
	}{
		{"first child", c1, "x a=1 b=2 c=3 d=4\n"},
		{"second child", c2, "x a=1 b=2 c=3 e=5\n"},
		{"base", base, "x a=1 b=2 c=3\n"},
		{"root", l, "x\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()

			tt.log.Info("x")

			if got := stripANSI(buf.String()); !strings.HasSuffix(got, " "+tt.want) {
				t.Errorf("line = %q, want it to end in %q", got, tt.want)
			}
		})
	}
}

func TestPretty_Concurrent_LinesWhole(t *testing.T) {
	const goroutines, records = 50, 20
	l, buf := newLogger(t, logger.Config{Format: "pretty"})
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			child := l.With("g", i)
			for j := range records {
				child.Info("x", "n", j)
			}
		}()
	}
	wg.Wait()

	lines := strings.Split(buf.String(), "\n")
	if last := lines[len(lines)-1]; last != "" {
		t.Fatalf("output does not end in a newline, tail = %q", last)
	}
	lines = lines[:len(lines)-1]
	if len(lines) != goroutines*records {
		t.Fatalf("got %d lines, want %d", len(lines), goroutines*records)
	}
	seen := map[string]int{}
	for _, line := range lines {
		m := parsePretty(t, line)
		g, gok := m["g"].(string)
		n, nok := m["n"].(string)
		if !gok || !nok || m["msg"] != "x" {
			t.Fatalf("line %q parsed as %v, want msg x and keys g and n", line, m)
		}
		seen[fmt.Sprintf("%s/%s", g, n)]++
	}
	for i := range goroutines {
		for j := range records {
			if key := fmt.Sprintf("%d/%d", i, j); seen[key] != 1 {
				t.Errorf("pair %s appeared %d times, want once", key, seen[key])
			}
		}
	}
}
