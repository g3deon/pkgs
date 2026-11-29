// Package benchkit holds the gates, findings and benchmarks every SQLite candidate runs through
// database/sql, so each driver is measured by the same code. A driver package supplies only a
// Candidate; it is its own test binary because drivers may register the same database/sql name.
package benchkit

import (
	"context"
	"database/sql"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Candidate is one SQLite driver as the benchmark sees it.
type Candidate struct {
	Name string
	// Open applies WAL, synchronous=NORMAL, foreign_keys=ON and busy_timeout=5000 to every
	// connection and makes transactions immediate, the way the driver's documentation says.
	Open func(path string) (*sql.DB, error)
	// ExtendedCode reads the SQLite extended result code out of the driver's error.
	ExtendedCode func(error) (int, bool)
	// Probe is the import path of a program that opens a temp file, creates a table, inserts and
	// reads one row; the pure_go finding builds and runs it.
	Probe string
}

// say prints one result line. t.Output writes without the file:line prefix t.Logf adds, so the
// lines can be picked out of -v output by their first word.
func say(t *testing.T, kind, driver, name string, err error) {
	t.Helper()
	result := "pass"
	if err != nil {
		result = "FAIL " + strings.Join(strings.Fields(err.Error()), " ")
	}
	fmt.Fprintf(t.Output(), "%s %s %s: %s\n", kind, driver, name, result)
}

func open(tb testing.TB, c Candidate) *sql.DB {
	tb.Helper()
	db, err := c.Open(filepath.Join(tb.TempDir(), "bench.sqlite"))
	if err != nil {
		tb.Fatalf("open %s: %v", c.Name, err)
	}
	tb.Cleanup(func() { _ = db.Close() })
	return db
}

// RunGates reports the gates, then the findings, one line each. A check that fails is printed, not
// failed, so an ineligible candidate is a result and the run stays green.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	say(t, "gate", c.Name, "multi_statement_exec", gateMultiStatement(t, c))
	say(t, "gate", c.Name, "unique_code", gateUniqueCode(t, c))
	say(t, "gate", c.Name, "foreign_key_code", gateForeignKeyCode(t, c))
	say(t, "gate", c.Name, "immediate_concurrency", gateImmediateConcurrency(t, c))
	say(t, "finding", c.Name, "pure_go", findPureGo(t, c))
	say(t, "finding", c.Name, "unique_message", findUniqueMessage(t, c))
	say(t, "finding", c.Name, "time_round_trip", findTimeRoundTrip(t, c))
}

// findPureGo is a finding, not a gate: cgo is accepted (founder, 2026-11-29), so it only records
// which drivers need a C toolchain.
func findPureGo(t *testing.T, c Candidate) error {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return err
	}
	dir := t.TempDir()
	build := func(goos, goarch, out string) error {
		cmd := exec.Command(goBin, "build", "-o", out, c.Probe)
		cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("build %s/%s without cgo: %v: %s", goos, goarch, err, b)
		}
		return nil
	}
	for _, arch := range []string{"amd64", "arm64"} {
		if err := build("linux", arch, filepath.Join(dir, "probe-linux-"+arch)); err != nil {
			return err
		}
	}
	host := exec.Command(goBin, "env", "GOOS", "GOARCH")
	b, err := host.Output()
	if err != nil {
		return err
	}
	parts := strings.Fields(string(b))
	if len(parts) != 2 {
		return fmt.Errorf("go env GOOS GOARCH gave %q", b)
	}
	exe := filepath.Join(dir, "probe-host")
	if err := build(parts[0], parts[1], exe); err != nil {
		return err
	}
	if out, err := exec.Command(exe).CombinedOutput(); err != nil {
		return fmt.Errorf("probe built without cgo failed to run: %v: %s", err, out)
	}
	return nil
}

func gateMultiStatement(t *testing.T, c Candidate) error {
	db := open(t, c)
	const script = "CREATE TABLE a (x INT); CREATE TABLE b (x INT); INSERT INTO b VALUES (1);"
	if _, err := db.Exec(script); err != nil {
		return err
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM b").Scan(&n); err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("count(*) FROM b = %d, want 1", n)
	}
	var name string
	if err := db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'a'").Scan(&name); err != nil {
		return fmt.Errorf("table a missing: %w", err)
	}
	return nil
}

func expectCode(c Candidate, err error, want int) error {
	if err == nil {
		return fmt.Errorf("no error, want extended code %d", want)
	}
	got, ok := c.ExtendedCode(err)
	if !ok {
		return fmt.Errorf("no extended code in %T: %v", err, err)
	}
	if got != want {
		return fmt.Errorf("extended code %d, want %d (%v)", got, want, err)
	}
	return nil
}

func gateUniqueCode(t *testing.T, c Candidate) error {
	db := open(t, c)
	if _, err := db.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, c TEXT UNIQUE)"); err != nil {
		return err
	}
	if _, err := db.Exec("INSERT INTO t (id, c) VALUES (1, 'x')"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO t (id, c) VALUES (2, 'x')")
	if err := expectCode(c, err, 2067); err != nil {
		return fmt.Errorf("unique column: %w", err)
	}
	_, err = db.Exec("INSERT INTO t (id, c) VALUES (1, 'y')")
	if err := expectCode(c, err, 1555); err != nil {
		return fmt.Errorf("primary key: %w", err)
	}
	return nil
}

func gateForeignKeyCode(t *testing.T, c Candidate) error {
	db := open(t, c)
	if _, err := db.Exec("CREATE TABLE parent (id INTEGER PRIMARY KEY); CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parent (id))"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO child (id, parent_id) VALUES (1, 99)")
	return expectCode(c, err, 787)
}

func gateImmediateConcurrency(t *testing.T, c Candidate) error {
	const workers, rounds = 8, 25
	db := open(t, c)
	if _, err := db.Exec("CREATE TABLE counter (n INTEGER NOT NULL); INSERT INTO counter (n) VALUES (0)"); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	incr := func() error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT n FROM counter").Scan(&n); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE counter SET n = n + 1"); err != nil {
			return err
		}
		return tx.Commit()
	}
	errs := make([]error, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for range rounds {
				if err := incr(); err != nil {
					errs[w] = err
					return
				}
			}
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	var n int
	if err := db.QueryRow("SELECT n FROM counter").Scan(&n); err != nil {
		return err
	}
	if n != workers*rounds {
		return fmt.Errorf("counter = %d, want %d", n, workers*rounds)
	}
	return nil
}

func findUniqueMessage(t *testing.T, c Candidate) error {
	db := open(t, c)
	if _, err := db.Exec("CREATE TABLE t (c TEXT UNIQUE); INSERT INTO t (c) VALUES ('x')"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO t (c) VALUES ('x')")
	if err == nil {
		return fmt.Errorf("duplicate accepted")
	}
	if !strings.Contains(err.Error(), "UNIQUE constraint failed: t.c") {
		return fmt.Errorf("message is %q", err.Error())
	}
	return nil
}

// findTimeRoundTrip tries the declared types in order and reports the first one whose value comes
// back Equal; the passing line names it, because the engine must declare its columns that way.
func findTimeRoundTrip(t *testing.T, c Candidate) error {
	want := time.Date(2026, 11, 29, 9, 5, 7, 123456000, time.FixedZone("x", -4*3600))
	var tried []string
	for _, typ := range []string{"TIMESTAMP", "DATETIME", "TEXT"} {
		db := open(t, c)
		if _, err := db.Exec("CREATE TABLE t (at " + typ + ")"); err != nil {
			return err
		}
		if _, err := db.Exec("INSERT INTO t (at) VALUES (?)", want); err != nil {
			tried = append(tried, typ+": "+err.Error())
			continue
		}
		var got time.Time
		if err := db.QueryRow("SELECT at FROM t").Scan(&got); err != nil {
			tried = append(tried, typ+": "+err.Error())
			continue
		}
		if !got.Equal(want) {
			tried = append(tried, fmt.Sprintf("%s: got %s", typ, got.Format(time.RFC3339Nano)))
			continue
		}
		if typ == "TIMESTAMP" {
			return nil
		}
		return fmt.Errorf("TIMESTAMP does not round trip; %s does (%s)", typ, strings.Join(tried, "; "))
	}
	return fmt.Errorf("no type round trips (%s)", strings.Join(tried, "; "))
}

const seedRows = 10_000

// seeded opens a database with the item table holding seedRows rows.
func seeded(b *testing.B, c Candidate) *sql.DB {
	b.Helper()
	db := open(b, c)
	if _, err := db.Exec("CREATE TABLE item (id INTEGER PRIMARY KEY, name TEXT NOT NULL, n INTEGER NOT NULL)"); err != nil {
		b.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		b.Fatal(err)
	}
	for i := 1; i <= seedRows; i++ {
		if _, err := tx.Exec("INSERT INTO item (id, name, n) VALUES (?, ?, ?)", i, "item", i); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return db
}

// RunBenchmarks measures the operations the database package performs, through database/sql with
// no prepared statements, as the package calls it.
func RunBenchmarks(b *testing.B, c Candidate) {
	b.Run("Insert", func(b *testing.B) {
		db := seeded(b, c)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := db.Exec("INSERT INTO item (id, name, n) VALUES (?, ?, ?)", seedRows+1+i, "new", i); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PointRead", func(b *testing.B) {
		db := seeded(b, c)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var name string
			var n int
			if err := db.QueryRow("SELECT name, n FROM item WHERE id = ?", i%seedRows+1).Scan(&name, &n); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PointReadParallel", func(b *testing.B) {
		db := seeded(b, c)
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				var name string
				var n int
				if err := db.QueryRow("SELECT name, n FROM item WHERE id = ?", i%seedRows+1).Scan(&name, &n); err != nil {
					b.Error(err)
					return
				}
				i++
			}
		})
	})
	b.Run("Tx", func(b *testing.B) {
		db := seeded(b, c)
		ctx := context.Background()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			var name string
			var n int
			if err := tx.QueryRowContext(ctx, "SELECT name, n FROM item WHERE id = ?", i%seedRows+1).Scan(&name, &n); err != nil {
				b.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, "UPDATE item SET n = ? WHERE id = ?", n+1, i%seedRows+1); err != nil {
				b.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO item (id, name, n) VALUES (?, ?, ?)", seedRows+1+i, "new", i); err != nil {
				b.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Open", func(b *testing.B) {
		path := filepath.Join(b.TempDir(), "open.sqlite")
		first, err := c.Open(path)
		if err != nil {
			b.Fatal(err)
		}
		if _, err := first.Exec("CREATE TABLE t (x INT)"); err != nil {
			b.Fatal(err)
		}
		if err := first.Close(); err != nil {
			b.Fatal(err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			db, err := c.Open(path)
			if err != nil {
				b.Fatal(err)
			}
			var one int
			if err := db.QueryRow("SELECT 1").Scan(&one); err != nil {
				b.Fatal(err)
			}
			if err := db.Close(); err != nil {
				b.Fatal(err)
			}
		}
	})
}
