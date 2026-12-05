// Package benchkit holds the gates, findings and benchmarks every remote libSQL driver is measured by,
// through database/sql and against a real server (sqld in Docker; Turso Cloud for the gates too when
// its variables are set). A candidate's package supplies only a Candidate; it is its own test binary
// because two drivers may register the same database/sql name ("libsql" is taken by both).
//
// Everything the harness creates on a server is a table whose name starts with pkgs_test_, and each
// one is dropped when its test ends: the Cloud database it may run on is shared with nothing, but the
// rule keeps it that way.
package benchkit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Candidate is one driver as the benchmark sees it.
type Candidate struct {
	Name string
	// Open returns a database/sql handle on the server at url. token is empty for an sqld that asks for
	// none. The harness sets the pool (10 connections, as the engine does) afterwards.
	Open func(url, token string) (*sql.DB, error)
	// TokenVia says how the driver takes a token, as a finding: "header" if an option sends it as a
	// request header, "url" if the only way is a query parameter on the address.
	TokenVia string
	// Probe is the import path of a program that opens a handle; the pure_go finding builds it for
	// several platforms with cgo off, with BuildTags if the candidate needs any.
	Probe     string
	BuildTags string
	// Platforms optionally says which platforms the driver ships native code for (read from its
	// module), as a finding.
	Platforms func() (string, error)
}

// Server is one server the gates run against. The benchmarks run on sqld only: against Cloud they
// would measure the network.
type Server struct{ Name, URL, Token string }

const (
	envSqld       = "LIBSQL_TEST_URL"
	envCloudURL   = "LIBSQL_CLOUD_TEST_URL"
	envCloudToken = "LIBSQL_CLOUD_TEST_TOKEN"
	// envIdle is how long the idle_reuse finding waits; sqld forgets a stream after 10 seconds, Cloud's
	// time is its own (run Cloud with 70s).
	envIdle = "LIBSQL_BENCH_IDLE"
)

// Servers returns the servers whose variables are set. Cloud's address may be written libsql://, as
// Turso prints it; both drivers take https.
func Servers() []Server {
	var list []Server
	if u := os.Getenv(envSqld); u != "" {
		list = append(list, Server{Name: "sqld", URL: u})
	}
	if u, tok := os.Getenv(envCloudURL), os.Getenv(envCloudToken); u != "" && tok != "" {
		if rest, ok := strings.CutPrefix(u, "libsql://"); ok {
			u = "https://" + rest
		}
		list = append(list, Server{Name: "cloud", URL: u, Token: tok})
	}
	return list
}

// say prints one result line. t.Output writes without the file:line prefix t.Logf adds, so the lines
// can be picked out of -v output by their first word. The text of an error is cut at 200 bytes and
// scrubbed of the secrets: a driver may quote the address (and, for one of them, the token inside it).
func say(t *testing.T, kind, driver, name string, err error) {
	t.Helper()
	result := "pass"
	if err != nil {
		text := scrub(strings.Join(strings.Fields(err.Error()), " "))
		if len(text) > 200 {
			text = text[:200] + "..."
		}
		result = "FAIL " + text
	}
	fmt.Fprintf(t.Output(), "%s %s %s: %s\n", kind, driver, name, result)
}

// scrub removes every server address and token from text before it is printed.
func scrub(text string) string {
	for _, s := range Servers() {
		if s.Name != "cloud" {
			continue
		}
		text = strings.ReplaceAll(text, s.Token, "<token>")
		text = strings.ReplaceAll(text, s.URL, "<cloud>")
		if _, host, ok := strings.Cut(s.URL, "://"); ok {
			text = strings.ReplaceAll(text, host, "<cloud-host>")
		}
	}
	return text
}

// noteLine prints a finding whose result is a fact, not a pass or a fail.
func noteLine(t *testing.T, driver, name, fact string) {
	t.Helper()
	fmt.Fprintf(t.Output(), "finding %s %s: %s\n", driver, name, scrub(fact))
}

var seq atomic.Int64

// table makes a table name no other call, process or candidate shares.
func table(c Candidate, role string) string {
	return fmt.Sprintf("pkgs_test_%s_%s_%d_%d", c.Name, role, os.Getpid(), seq.Add(1))
}

func open(tb testing.TB, c Candidate, s Server) *sql.DB {
	tb.Helper()
	db, err := c.Open(s.URL, s.Token)
	if err != nil {
		tb.Fatalf("open %s: %v", c.Name, err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(10)
	tb.Cleanup(func() { _ = db.Close() })
	return db
}

// drop removes tables when the test ends, even one whose test failed halfway. It uses a handle of
// its own: the one the test used may hold a stream the server has since forgotten, which is what some
// of the checks are about, and a table left behind on a shared database is not acceptable. A table it
// cannot drop is reported, not failed, as everything else the gates say.
func drop(tb testing.TB, c Candidate, s Server, names ...string) {
	tb.Helper()
	tb.Cleanup(func() {
		db, err := c.Open(s.URL, s.Token)
		if err != nil {
			fmt.Fprintln(tb.Output(), "cleanup", c.Name, "open:", scrub(err.Error()))
			return
		}
		defer func() { _ = db.Close() }()
		for _, n := range names {
			if _, err := db.Exec("DROP TABLE IF EXISTS " + n); err != nil {
				fmt.Fprintln(tb.Output(), "cleanup", c.Name, "dropping", n+":", scrub(strings.Join(strings.Fields(err.Error()), " ")))
			}
		}
	})
}

// RunGates reports the gates, then the findings, one line each, for every server that is set. A
// check that fails is printed, not failed, so an ineligible candidate is a result and the run stays
// green.
func RunGates(t *testing.T, c Candidate) {
	t.Helper()
	servers := Servers()
	if len(servers) == 0 {
		t.Skip(envSqld + " is not set: run `just bench libsql` against a throwaway sqld, or set it")
	}
	for _, s := range servers {
		name := c.Name + "/" + s.Name
		say(t, "gate", name, "multi_statement_exec", gateMultiStatement(t, c, s))
		say(t, "gate", name, "interactive_tx", gateInteractiveTx(t, c, s))
		say(t, "gate", name, "unique_message", gateUnique(t, c, s))
		say(t, "gate", name, "foreign_key_enforced", gateForeignKey(t, c, s))
		say(t, "gate", name, "foreign_keys_on", gateForeignKeysOn(t, c, s))
		say(t, "gate", name, "ping_reaches_server", gatePing(c))
		say(t, "finding", name, "idle_reuse", findIdleReuse(t, c, s))
		findErrorShape(t, c, s)
	}
	say(t, "finding", c.Name, "pure_go", findPureGo(t, c))
	noteLine(t, c.Name, "token_via", c.TokenVia)
	if c.Platforms != nil {
		p, err := c.Platforms()
		if err != nil {
			say(t, "finding", c.Name, "platforms", err)
		} else {
			noteLine(t, c.Name, "platforms", p)
		}
	}
}

func gateMultiStatement(t *testing.T, c Candidate, s Server) error {
	db := open(t, c, s)
	a, b := table(c, "a"), table(c, "b")
	drop(t, c, s, a, b)
	script := fmt.Sprintf("CREATE TABLE %s (x INT); CREATE TABLE %s (x INT); INSERT INTO %s VALUES (1);", a, b, b)
	if _, err := db.Exec(script); err != nil {
		return err
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM " + b).Scan(&n); err != nil {
		// Exec said nothing: a driver that runs only the first statement of a script and drops the rest
		// loses a migration without a word.
		return fmt.Errorf("Exec returned no error but the second statement did not take effect: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("count(*) FROM b = %d, want 1", n)
	}
	return nil
}

// gateInteractiveTx checks a transaction that spans calls: its own write is visible inside, a rollback
// discards it, a commit makes it visible to another connection.
func gateInteractiveTx(t *testing.T, c Candidate, s Server) error {
	db := open(t, c, s)
	tbl := table(c, "tx")
	drop(t, c, s, tbl)
	if _, err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	ctx := context.Background()
	count := func(q interface {
		QueryRowContext(context.Context, string, ...any) *sql.Row
	}) (int, error) {
		var n int
		err := q.QueryRowContext(ctx, "SELECT count(*) FROM "+tbl).Scan(&n)
		return n, err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+tbl+" (id) VALUES (1)"); err != nil {
		_ = tx.Rollback()
		return err
	}
	if n, err := count(tx); err != nil || n != 1 {
		_ = tx.Rollback()
		return fmt.Errorf("inside the transaction count = %d, %v, want 1", n, err)
	}
	if err := tx.Rollback(); err != nil {
		return fmt.Errorf("rollback: %w", err)
	}
	if n, err := count(db); err != nil || n != 0 {
		return fmt.Errorf("after rollback count = %d, %v, want 0", n, err)
	}
	tx, err = db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO "+tbl+" (id) VALUES (2)"); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if n, err := count(db); err != nil || n != 1 {
		return fmt.Errorf("after commit count = %d, %v, want 1", n, err)
	}
	return nil
}

func gateUnique(t *testing.T, c Candidate, s Server) error {
	db := open(t, c, s)
	tbl := table(c, "u")
	drop(t, c, s, tbl)
	if _, err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY, c TEXT UNIQUE)"); err != nil {
		return err
	}
	if _, err := db.Exec("INSERT INTO " + tbl + " (id, c) VALUES (1, 'x')"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO " + tbl + " (id, c) VALUES (2, 'x')")
	if err == nil {
		return errors.New("duplicate accepted")
	}
	// The engine's classifier reads this phrase: it is the whole of how a unique violation is told.
	if want := "UNIQUE constraint failed: " + tbl + ".c"; !strings.Contains(err.Error(), want) {
		return fmt.Errorf("message lacks %q", want)
	}
	return nil
}

func gateForeignKey(t *testing.T, c Candidate, s Server) error {
	db := open(t, c, s)
	parent, child := table(c, "p"), table(c, "c")
	drop(t, c, s, child, parent)
	if _, err := db.Exec("CREATE TABLE " + parent + " (id INTEGER PRIMARY KEY)"); err != nil {
		return err
	}
	if _, err := db.Exec("CREATE TABLE " + child + " (id INTEGER PRIMARY KEY, p INTEGER NOT NULL REFERENCES " + parent + " (id))"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO " + child + " (id, p) VALUES (1, 99)")
	if err == nil {
		return errors.New("orphan accepted")
	}
	if !strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
		return errors.New(`message lacks "FOREIGN KEY constraint failed"`)
	}
	return nil
}

// gateForeignKeysOn reads the setting on several connections at once: the engine does not set it, so
// the server must.
func gateForeignKeysOn(t *testing.T, c Candidate, s Server) error {
	db := open(t, c, s)
	ctx := context.Background()
	const n = 4
	conns := make([]*sql.Conn, 0, n)
	defer func() {
		for _, cn := range conns {
			_ = cn.Close()
		}
	}()
	for range n {
		cn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		conns = append(conns, cn)
		var on int
		if err := cn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil {
			return err
		}
		if on != 1 {
			return fmt.Errorf("PRAGMA foreign_keys = %d on a new connection, want 1", on)
		}
	}
	return nil
}

// gatePing opens a handle on a port nothing listens on: Ping must fail. A driver whose ping answers
// without a request keeps a readiness probe green with the database down.
func gatePing(c Candidate) error {
	db, err := c.Open("http://127.0.0.1:1", "")
	if err != nil {
		// Refusing the address at open is as good: the caller learns before serving.
		return nil
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err == nil {
		return errors.New("Ping() = nil with no server listening")
	}
	return nil
}

// findIdleReuse leaves a pooled connection idle longer than the server keeps its stream, then uses it,
// starting with a write, with a read, and after a transaction: a server closes the stream of a statement
// outside a transaction by itself, but one that ended a transaction may be left holding it.
func findIdleReuse(t *testing.T, c Candidate, s Server) error {
	idle := 12 * time.Second
	if v := os.Getenv(envIdle); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("%s: %w", envIdle, err)
		}
		idle = d
	}
	for _, first := range []string{"write", "read", "after a transaction"} {
		db := open(t, c, s)
		tbl := table(c, "idle")
		drop(t, c, s, tbl)
		if _, err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY)"); err != nil {
			return err
		}
		if _, err := db.Exec("INSERT INTO " + tbl + " (id) VALUES (1)"); err != nil {
			return err
		}
		if first == "after a transaction" {
			tx, err := db.BeginTx(context.Background(), nil)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO " + tbl + " (id) VALUES (3)"); err != nil {
				_ = tx.Rollback()
				return err
			}
			if err := tx.Commit(); err != nil {
				return err
			}
		}
		time.Sleep(idle)
		read := func() error {
			var n int
			return db.QueryRow("SELECT count(*) FROM " + tbl).Scan(&n)
		}
		write := func() error {
			_, err := db.Exec("INSERT INTO " + tbl + " (id) VALUES (2)")
			return err
		}
		steps := []func() error{write, read}
		if first == "read" {
			steps = []func() error{read, write}
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return fmt.Errorf("%s first, after %s idle: %w", first, idle, err)
			}
		}
	}
	return nil
}

// findErrorShape prints what the classifier has to work with: the Go types in a unique violation's
// chain, and whether the text carries the statement (a log line must not).
func findErrorShape(t *testing.T, c Candidate, s Server) {
	db := open(t, c, s)
	tbl := table(c, "shape")
	drop(t, c, s, tbl)
	name := c.Name + "/" + s.Name
	if _, err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY)"); err != nil {
		say(t, "finding", name, "error_shape", err)
		return
	}
	if _, err := db.Exec("INSERT INTO " + tbl + " (id) VALUES (1)"); err != nil {
		say(t, "finding", name, "error_shape", err)
		return
	}
	_, err := db.Exec("INSERT INTO " + tbl + " (id) VALUES (1)")
	if err == nil {
		say(t, "finding", name, "error_shape", errors.New("duplicate accepted"))
		return
	}
	var chain []string
	for e := err; e != nil; e = errors.Unwrap(e) {
		chain = append(chain, fmt.Sprintf("%T", e))
	}
	noteLine(t, name, "error_types", strings.Join(chain, " > "))
	noteLine(t, name, "error_holds_statement", fmt.Sprint(strings.Contains(err.Error(), "INSERT INTO")))
	noteLine(t, name, "error_has_code_method", fmt.Sprint(hasCode(err)))
}

// hasCode is whether anything in the chain exposes a machine-readable code (a Code, ExtendedCode or
// SQLState method), which the classifier could read instead of the message.
func hasCode(err error) bool {
	for e := err; e != nil; e = errors.Unwrap(e) {
		switch e.(type) {
		case interface{ Code() string }, interface{ Code() int }, interface{ ExtendedCode() int }, interface{ SQLState() string }:
			return true
		}
	}
	return false
}

// findPureGo builds the probe without cgo for the platforms G3deon's programs run or are built on.
// It passes when all of them build; it fails naming those that do not.
func findPureGo(t *testing.T, c Candidate) error {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return err
	}
	dir := t.TempDir()
	var failed []string
	for _, p := range []string{"linux/amd64", "linux/arm64", "darwin/arm64", "darwin/amd64", "windows/amd64"} {
		goos, goarch, _ := strings.Cut(p, "/")
		args := []string{"build", "-o", filepath.Join(dir, "probe-"+goos+"-"+goarch)}
		if c.BuildTags != "" {
			args = append(args, "-tags", c.BuildTags)
		}
		cmd := exec.Command(goBin, append(args, c.Probe)...)
		cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
		if b, err := cmd.CombinedOutput(); err != nil {
			text := strings.Join(strings.Fields(string(b)), " ")
			if len(text) > 80 {
				text = text[:80]
			}
			failed = append(failed, p+" ("+text+")")
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("does not build without cgo for %s", strings.Join(failed, "; "))
	}
	return nil
}

// seedRows is what the point queries run against.
const seedRows = 10_000

// seeded makes a table of seedRows rows with one statement, so the network does the seeding in one
// round trip, and returns its name.
func seeded(b *testing.B, c Candidate, s Server) (*sql.DB, string) {
	b.Helper()
	db := open(b, c, s)
	tbl := table(c, "item")
	drop(b, c, s, tbl)
	if _, err := db.Exec("CREATE TABLE " + tbl + " (id INTEGER PRIMARY KEY, name TEXT NOT NULL, n INTEGER NOT NULL)"); err != nil {
		b.Fatal(err)
	}
	seed := fmt.Sprintf("WITH RECURSIVE s(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM s WHERE x < %d) INSERT INTO %s (id, name, n) SELECT x, 'item', x FROM s", seedRows, tbl)
	if _, err := db.Exec(seed); err != nil {
		b.Fatal(err)
	}
	return db, tbl
}

// RunBenchmarks measures the operations the database package performs on a remote server, through
// database/sql with no prepared statements, as the package calls it. They run on sqld alone.
func RunBenchmarks(b *testing.B, c Candidate) {
	var s Server
	for _, one := range Servers() {
		if one.Name == "sqld" {
			s = one
		}
	}
	if s.URL == "" {
		b.Skip(envSqld + " is not set")
	}
	// libsql-client-go sends every request through http.DefaultClient, whose transport keeps 2 idle
	// connections per host. PointReadParallel runs one goroutine per CPU, so all but 2 requests open a
	// new TCP connection and leave it in TIME_WAIT, and by the fourth of -count 5 a Mac runs out of
	// ephemeral ports ("can't assign requested address"). Keeping as many idle connections as the
	// engine's default pool (10) measures the driver, not the port range. A program on the engine shares
	// its own DefaultTransport, so a busy one raises this too (CLAUDE.md, open items).
	if t, ok := http.DefaultTransport.(*http.Transport); ok && t.MaxIdleConnsPerHost < 10 {
		t.MaxIdleConnsPerHost = 10
	}
	b.Run("PointRead", func(b *testing.B) {
		db, tbl := seeded(b, c, s)
		q := "SELECT name, n FROM " + tbl + " WHERE id = ?"
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			var name string
			var n int
			if err := db.QueryRow(q, i%seedRows+1).Scan(&name, &n); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("PointReadParallel", func(b *testing.B) {
		db, tbl := seeded(b, c, s)
		q := "SELECT name, n FROM " + tbl + " WHERE id = ?"
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			i := 0
			for pb.Next() {
				var name string
				var n int
				if err := db.QueryRow(q, i%seedRows+1).Scan(&name, &n); err != nil {
					b.Error(err)
					return
				}
				i++
			}
		})
	})
	b.Run("Insert", func(b *testing.B) {
		db, tbl := seeded(b, c, s)
		q := "INSERT INTO " + tbl + " (id, name, n) VALUES (?, ?, ?)"
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := db.Exec(q, seedRows+1+i, "new", i); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Tx", func(b *testing.B) {
		db, tbl := seeded(b, c, s)
		ctx := context.Background()
		get := "SELECT name, n FROM " + tbl + " WHERE id = ?"
		upd := "UPDATE " + tbl + " SET n = ? WHERE id = ?"
		ins := "INSERT INTO " + tbl + " (id, name, n) VALUES (?, ?, ?)"
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			var name string
			var n int
			if err := tx.QueryRowContext(ctx, get, i%seedRows+1).Scan(&name, &n); err != nil {
				b.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, upd, n+1, i%seedRows+1); err != nil {
				b.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, ins, seedRows+1+i, "new", i); err != nil {
				b.Fatal(err)
			}
			if err := tx.Commit(); err != nil {
				b.Fatal(err)
			}
		}
	})
	// Migrate applies one migration file the way database.Migrate hands it over: a script of several
	// statements in one Exec (a table, an index, a row), and then removes it so the next iteration
	// starts clean; the removal is part of the time.
	b.Run("Migrate", func(b *testing.B) {
		db := open(b, c, s)
		base := table(c, "mig")
		for i := 0; i < b.N; i++ {
			tbl := fmt.Sprintf("%s_%d", base, i)
			script := fmt.Sprintf("CREATE TABLE %[1]s (id INTEGER PRIMARY KEY, name TEXT NOT NULL); CREATE INDEX %[1]s_name ON %[1]s (name); INSERT INTO %[1]s (id, name) VALUES (1, 'a');", tbl)
			if _, err := db.Exec(script); err != nil {
				_, _ = db.Exec("DROP TABLE IF EXISTS " + tbl)
				b.Skipf("a multi-statement script fails: %v", err)
			}
			if i == 0 {
				// A driver may run the first statement alone and say nothing; its time would be of
				// a migration that did not happen.
				var n int
				if err := db.QueryRow("SELECT count(*) FROM " + tbl).Scan(&n); err != nil || n != 1 {
					_, _ = db.Exec("DROP TABLE IF EXISTS " + tbl)
					b.Skipf("a multi-statement script does not run whole (count = %d, %v)", n, err)
				}
			}
			if _, err := db.Exec("DROP TABLE " + tbl); err != nil {
				b.Fatal(err)
			}
		}
	})
}
