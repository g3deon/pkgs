//go:build integration

package libsql_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/fault"
)

const (
	blindSecretToken = "blind-secret-token-7f3a"
	blindLeakMarker  = "BLIND-LEAK-MARKER"
)

// Module 399 belongs to the tests; the odd number keeps it clear of the other files' codes.
var blindErrDomain = fault.Define(39977, fault.FailedPrecondition, "Blind domain failure")

var blindSentinel = errors.New("blind sentinel")

// ---------------------------------------------------------------- helpers

type blindBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *blindBuffer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *blindBuffer) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

func blindLogger() (*slog.Logger, *blindBuffer) {
	buf := &blindBuffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

func blindDiscard() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func blindServerURL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("LIBSQL_TEST_URL")
	if u == "" {
		t.Skip("LIBSQL_TEST_URL is not set")
	}
	return u
}

func blindSuffix() string {
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func blindName(prefix string) string {
	return "blind_" + prefix + "_" + blindSuffix()
}

func blindCtx(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func blindOpenURL(t *testing.T, url, token string, pool int) *database.DB {
	t.Helper()
	db, err := libsql.Open(blindCtx(t, 20*time.Second), libsql.Config{URL: url, AuthToken: token, Pool: pool}, blindDiscard())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func blindOpen(t *testing.T, pool int) *database.DB {
	t.Helper()
	return blindOpenURL(t, blindServerURL(t), "", pool)
}

// blindRaw is a plain database/sql handle on the same server, for setup and for producing the driver's
// own errors. It relies on the driver being registered as "libsql" by the engine's import of it.
func blindRaw(t *testing.T) *sql.DB {
	t.Helper()
	u := blindServerURL(t)
	found := false
	for _, n := range sql.Drivers() {
		if n == "libsql" {
			found = true
		}
	}
	if !found {
		t.Fatal(`the package documents that importing it registers the driver "libsql" with database/sql, and it is not registered`)
	}
	raw, err := sql.Open("libsql", u)
	if err != nil {
		t.Fatalf("raw open: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	return raw
}

func blindExec(t *testing.T, raw *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := raw.ExecContext(blindCtx(t, 20*time.Second), q, args...); err != nil {
		t.Fatalf("exec %q: %v", q, err)
	}
}

func blindTableNames(ctx context.Context, raw *sql.DB) []string {
	rows, err := raw.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

func blindDropWhere(raw *sql.DB, keep func(string) bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for pass := 0; pass < 6; pass++ {
		tried := 0
		for _, n := range blindTableNames(ctx, raw) {
			if strings.HasPrefix(n, "sqlite_") || keep(n) {
				continue
			}
			tried++
			_, _ = raw.ExecContext(ctx, `DROP TABLE IF EXISTS "`+n+`"`)
		}
		if tried == 0 {
			return
		}
	}
}

func blindDrop(t *testing.T, raw *sql.DB) {
	t.Helper()
	t.Cleanup(func() {
		blindDropWhere(raw, func(n string) bool { return !strings.HasPrefix(n, "blind_") })
	})
}

func blindHasTable(t *testing.T, raw *sql.DB, name string) bool {
	t.Helper()
	var n int
	err := raw.QueryRowContext(blindCtx(t, 15*time.Second), "SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name).Scan(&n)
	if err != nil {
		t.Fatalf("has table %s: %v", name, err)
	}
	return n > 0
}

func blindCount(t *testing.T, raw *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := raw.QueryRowContext(blindCtx(t, 15*time.Second), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func blindWantFault(t *testing.T, err error, want fault.Code, label string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: want fault %v, got nil", label, want)
	}
	if !fault.Is(err, want) {
		t.Fatalf("%s: want fault %v, got code %v: %v", label, want, fault.CodeOf(err), err)
	}
}

func blindNoLeak(t *testing.T, label, text string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			t.Errorf("%s leaks %q: %s", label, s, text)
		}
	}
}

// blindProxy sits between the engine and sqld so a test can make the server fail on demand.
type blindProxy struct {
	srv    *httptest.Server
	status atomic.Int32
	stall  atomic.Bool
	abort  atomic.Bool
	hits   atomic.Int64
	done   chan struct{}

	mu    sync.Mutex
	auths []string
	urls  []string
}

func newBlindProxy(t *testing.T, target string) *blindProxy {
	t.Helper()
	tu, err := url.Parse(target)
	if err != nil {
		t.Fatalf("proxy target: %v", err)
	}
	rp := httputil.NewSingleHostReverseProxy(tu)
	rp.FlushInterval = -1
	rp.ErrorLog = log.New(io.Discard, "", 0)
	p := &blindProxy{done: make(chan struct{})}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.hits.Add(1)
		p.mu.Lock()
		p.auths = append(p.auths, r.Header.Get("Authorization"))
		p.urls = append(p.urls, r.URL.String())
		p.mu.Unlock()
		if p.abort.Load() {
			panic(http.ErrAbortHandler)
		}
		if p.stall.Load() {
			select {
			case <-r.Context().Done():
			case <-p.done:
			case <-time.After(30 * time.Second):
			}
			return
		}
		if s := int(p.status.Load()); s != 0 {
			w.WriteHeader(s)
			fmt.Fprintf(w, "%s token=%s url=http://%s%s", blindLeakMarker, blindSecretToken, r.Host, r.URL.String())
			return
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(p.srv.Close)
	t.Cleanup(func() { close(p.done) })
	return p
}

func (p *blindProxy) host() string { return strings.TrimPrefix(p.srv.URL, "http://") }

func (p *blindProxy) seen() (auths, urls []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.auths...), append([]string(nil), p.urls...)
}

// ---------------------------------------------------------------- Config and Open

func TestBlindOpenRefusesURLs(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	h := px.host()
	cases := []struct{ name, url string }{
		{"ws", "ws://" + h},
		{"wss", "wss://" + h},
		{"libsql scheme", "libsql://" + h},
		{"file with path", "file:/tmp/blind.db"},
		{"file relative", "file:blind.db"},
		{"memory", ":memory:"},
		{"user name", "http://blinduser@" + h},
		{"user and password", "http://blinduser:hunter2@" + h},
		{"https with credentials", "https://blinduser:hunter2@" + h},
		{"token in query", "http://" + h + "?authToken=hunter2"},
		{"query with path", "http://" + h + "/?x=hunter2"},
		{"no scheme", h},
		{"ftp", "ftp://" + h},
		{"scheme only", "http://"},
		{"unparsable", "http://%zz"},
		{"empty", ""},
		{"blank", "   "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logger, logs := blindLogger()
			db, err := libsql.Open(blindCtx(t, 10*time.Second), libsql.Config{URL: c.url, AuthToken: blindSecretToken}, logger)
			if err == nil {
				_ = db.Close()
				t.Fatalf("URL %q was accepted", c.url)
			}
			blindWantFault(t, err, database.ErrOpen, c.name)
			blindNoLeak(t, "error", err.Error(), "hunter2", "blinduser", blindSecretToken, c.url)
			blindNoLeak(t, "log", logs.String(), "hunter2", "blinduser", blindSecretToken)
			if c.url != "" && c.url != "   " {
				blindNoLeak(t, "log", logs.String(), c.url)
			}
		})
	}
	if n := px.hits.Load(); n != 0 {
		t.Errorf("refused URLs must not be dialed, the server saw %d requests", n)
	}
}

func TestBlindOpenMissingURL(t *testing.T) {
	logger, logs := blindLogger()
	db, err := libsql.Open(blindCtx(t, 5*time.Second), libsql.Config{AuthToken: blindSecretToken}, logger)
	if err == nil {
		_ = db.Close()
		t.Fatal("Open with no URL succeeded")
	}
	blindWantFault(t, err, database.ErrOpen, "missing URL")
	blindNoLeak(t, "error", err.Error(), blindSecretToken)
	blindNoLeak(t, "log", logs.String(), blindSecretToken)
}

func TestBlindOpenAndPing(t *testing.T) {
	u := blindServerURL(t)
	logger, logs := blindLogger()
	db, err := libsql.Open(blindCtx(t, 15*time.Second), libsql.Config{URL: u, AuthToken: blindSecretToken}, logger)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer db.Close()
	if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	out := logs.String()
	blindNoLeak(t, "log", out, blindSecretToken, "Bearer", u)
	pu, _ := url.Parse(u)
	if out != "" && !strings.Contains(out, pu.Hostname()) {
		t.Errorf("the docs say the log line names the host %q, got: %s", pu.Hostname(), out)
	}
	if out == "" {
		t.Log("Open logged nothing; the docs say the log line names the host")
	}
}

func TestBlindOpenPoolDefaults(t *testing.T) {
	for _, pool := range []int{0, 1, 10} {
		db := blindOpen(t, pool)
		if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
			t.Fatalf("pool %d: Ping: %v", pool, err)
		}
	}
}

func TestBlindOpenTrailingSlash(t *testing.T) {
	// Reading: a URL with an empty path is still "http://host"; a trailing slash is not a path to refuse.
	u := blindServerURL(t) + "/"
	db, err := libsql.Open(blindCtx(t, 15*time.Second), libsql.Config{URL: u}, blindDiscard())
	if err != nil {
		t.Fatalf("Open %q: %v", u, err)
	}
	defer db.Close()
	if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
		t.Fatalf("Ping: %v", err)
	}
}

func TestBlindOpenSendsTokenAsHeaderOnly(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	db := blindOpenURL(t, px.srv.URL, blindSecretToken, 0)
	if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	auths, urls := px.seen()
	if len(auths) == 0 {
		t.Fatal("the proxy saw no request")
	}
	for i, a := range auths {
		if a != "Bearer "+blindSecretToken {
			t.Errorf("request %d: Authorization = %q, want the bearer token", i, a)
		}
		blindNoLeak(t, "request URL", urls[i], blindSecretToken)
	}
}

func TestBlindOpenWithoutTokenSendsNoAuthorization(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	db := blindOpenURL(t, px.srv.URL, "", 0)
	if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
		t.Fatalf("Ping: %v", err)
	}
	auths, _ := px.seen()
	for i, a := range auths {
		if a != "" {
			t.Errorf("request %d: Authorization = %q with no token configured", i, a)
		}
	}
}

func TestBlindOpenUnreachable(t *testing.T) {
	// A listener opened and closed gives a port nobody answers on.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	for _, u := range []string{"http://127.0.0.1:1", deadURL} {
		logger, logs := blindLogger()
		start := time.Now()
		db, err := libsql.Open(blindCtx(t, 10*time.Second), libsql.Config{URL: u, AuthToken: blindSecretToken}, logger)
		if err == nil {
			_ = db.Close()
			t.Fatalf("Open %s succeeded", u)
		}
		blindWantFault(t, err, database.ErrOpen, u)
		if fault.Is(err, database.ErrQuery) {
			t.Errorf("%s: an unreachable server must not be reported as a query failure", u)
		}
		blindNoLeak(t, "error", err.Error(), u, blindSecretToken)
		blindNoLeak(t, "log", logs.String(), u, blindSecretToken)
		if time.Since(start) > 9*time.Second {
			t.Errorf("%s: Open took %v to fail", u, time.Since(start))
		}
	}
}

func TestBlindOpenServerFailures(t *testing.T) {
	for _, status := range []int{200, 400, 401, 403, 404, 429, 500, 502, 503, 504} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			px := newBlindProxy(t, blindServerURL(t))
			px.status.Store(int32(status))
			logger, logs := blindLogger()
			db, err := libsql.Open(blindCtx(t, 15*time.Second), libsql.Config{URL: px.srv.URL, AuthToken: blindSecretToken}, logger)
			if err == nil {
				_ = db.Close()
				t.Fatalf("Open succeeded against a server answering %d", status)
			}
			blindWantFault(t, err, database.ErrOpen, "status")
			blindNoLeak(t, "error", err.Error(), blindLeakMarker, blindSecretToken, px.srv.URL)
			// The host is named on purpose (ErrOpen's "host" pair, as PostgreSQL's and the object store's): it is
			// not a secret and is what an operator needs. The URL, the path and the token are not.
			blindNoLeak(t, "log", logs.String(), blindLeakMarker, blindSecretToken, px.srv.URL)
		})
	}
}

func TestBlindOpenDeadlineAndCancel(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	px.stall.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	db, err := libsql.Open(ctx, libsql.Config{URL: px.srv.URL}, blindDiscard())
	if err == nil {
		_ = db.Close()
		t.Fatal("Open against a stalled server succeeded")
	}
	blindWantFault(t, err, database.ErrOpen, "deadline")
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Open ignored its deadline, took %v", d)
	}

	cctx, ccancel := context.WithCancel(context.Background())
	ccancel()
	db, err = libsql.Open(cctx, libsql.Config{URL: blindServerURL(t)}, blindDiscard())
	if err == nil {
		_ = db.Close()
		t.Fatal("Open with a canceled context succeeded")
	}
	blindWantFault(t, err, database.ErrOpen, "canceled")
}

func TestBlindOpenFailureLeavesNothing(t *testing.T) {
	blindServerURL(t)
	runtime.GC()
	before := runtime.NumGoroutine()
	for i := 0; i < 30; i++ {
		db, err := libsql.Open(blindCtx(t, 10*time.Second), libsql.Config{URL: "http://127.0.0.1:1"}, blindDiscard())
		if err == nil {
			_ = db.Close()
			t.Fatal("Open succeeded")
		}
	}
	time.Sleep(time.Second)
	runtime.GC()
	if after := runtime.NumGoroutine(); after > before+10 {
		t.Errorf("goroutines grew from %d to %d after 30 failed Opens: something stays open", before, after)
	}
}

// ---------------------------------------------------------------- Ping and failures after Open

func TestBlindPingServerFailuresAreUnavailable(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500, 502, 503, 504} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			px := newBlindProxy(t, blindServerURL(t))
			db := blindOpenURL(t, px.srv.URL, blindSecretToken, 0)
			px.status.Store(int32(status))
			err := db.Ping(blindCtx(t, 15*time.Second))
			blindWantFault(t, err, database.ErrUnavailable, "Ping")
			blindNoLeak(t, "error", err.Error(), blindLeakMarker, blindSecretToken, px.srv.URL, px.host())
		})
	}
}

func TestBlindPingNetworkFailureIsUnavailable(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	db := blindOpenURL(t, px.srv.URL, blindSecretToken, 0)
	px.abort.Store(true)
	err := db.Ping(blindCtx(t, 15*time.Second))
	blindWantFault(t, err, database.ErrUnavailable, "connection reset")
	blindNoLeak(t, "error", err.Error(), blindSecretToken, px.srv.URL)

	px.abort.Store(false)
	px.srv.Close()
	err = db.Ping(blindCtx(t, 15*time.Second))
	blindWantFault(t, err, database.ErrUnavailable, "server gone")
	blindNoLeak(t, "error", err.Error(), blindSecretToken, px.srv.URL)
}

func TestBlindPingTimeoutCancelAndRecovery(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	db := blindOpenURL(t, px.srv.URL, "", 0)
	px.stall.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	err := db.Ping(ctx)
	cancel()
	blindWantFault(t, err, database.ErrTimeout, "deadline")

	cctx, ccancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, ccancel)
	err = db.Ping(cctx)
	blindWantFault(t, err, database.ErrCanceled, "cancel")

	px.stall.Store(false)
	if err := db.Ping(blindCtx(t, 10*time.Second)); err != nil {
		t.Errorf("the DB did not recover after the stall ended: %v", err)
	}
}

// ---------------------------------------------------------------- error classification
// The statements come from a plain handle, the classification from DB.Wrap: the docs say Wrap is
// the one place that classifies an engine error.

func TestBlindClassifyUnique(t *testing.T) {
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	tbl := blindName("uniq")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, email TEXT UNIQUE, a INTEGER, b INTEGER, UNIQUE (a, b))", tbl))
	blindExec(t, raw, fmt.Sprintf("INSERT INTO %s (id, email, a, b) VALUES (1, 'x@y', 1, 1)", tbl))
	ctx := blindCtx(t, 15*time.Second)

	cases := []struct{ name, stmt, key string }{
		{"column", fmt.Sprintf("INSERT INTO %s (id, email, a, b) VALUES (2, 'x@y', 2, 2)", tbl), tbl + ".email"},
		{"composite takes the first column", fmt.Sprintf("INSERT INTO %s (id, email, a, b) VALUES (3, 'z@y', 1, 1)", tbl), tbl + ".a"},
		{"primary key", fmt.Sprintf("INSERT INTO %s (id, email, a, b) VALUES (1, 'w@y', 9, 9)", tbl), tbl + ".id"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, rawErr := raw.ExecContext(ctx, c.stmt)
			if rawErr == nil {
				t.Fatal("the statement did not fail")
			}
			err := db.Wrap(rawErr, "op", "blind")
			blindWantFault(t, err, database.ErrUniqueViolation, c.name)
			if !database.IsUniqueViolation(err, c.key) {
				t.Errorf("IsUniqueViolation(%q) = false for %v", c.key, err)
			}
			if database.IsUniqueViolation(err, tbl+".nope") {
				t.Error("IsUniqueViolation is true for a key that was not violated")
			}
			if database.IsUniqueViolation(err, "email") {
				t.Error("IsUniqueViolation is true for a key without its table")
			}
			if database.IsUniqueViolation(rawErr, c.key) {
				t.Error("IsUniqueViolation is true for an error that did not come from Wrap")
			}
		})
	}
	if database.IsUniqueViolation(nil, tbl+".email") {
		t.Error("IsUniqueViolation(nil) is true")
	}
}

func TestBlindClassifyForeignKey(t *testing.T) {
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	parent, child := blindName("par"), blindName("chi")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY)", parent))
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, p INTEGER NOT NULL REFERENCES %s(id))", child, parent))
	blindExec(t, raw, fmt.Sprintf("INSERT INTO %s (id) VALUES (1)", parent))
	blindExec(t, raw, fmt.Sprintf("INSERT INTO %s (id, p) VALUES (1, 1)", child))
	ctx := blindCtx(t, 15*time.Second)

	_, err := raw.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (id, p) VALUES (2, 99)", child))
	blindWantFault(t, db.Wrap(err, "op", "blind"), database.ErrForeignKeyViolation, "missing parent")
	_, err = raw.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE id = 1", parent))
	blindWantFault(t, db.Wrap(err, "op", "blind"), database.ErrForeignKeyViolation, "parent in use")
	if database.IsUniqueViolation(db.Wrap(err), parent+".id") {
		t.Error("a foreign key violation is not a unique violation")
	}
}

func TestBlindClassifyQueryErrors(t *testing.T) {
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	tbl := blindName("q")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, n TEXT NOT NULL, c INTEGER CHECK (c > 0))", tbl))
	blindExec(t, raw, fmt.Sprintf("CREATE TRIGGER %s_trg BEFORE INSERT ON %s WHEN new.n = 'trigger' BEGIN SELECT RAISE(ABORT, 'blind refused'); END", tbl, tbl))
	ctx := blindCtx(t, 15*time.Second)

	cases := []struct{ name, stmt string }{
		{"not null", fmt.Sprintf("INSERT INTO %s (id, n) VALUES (1, NULL)", tbl)},
		{"check", fmt.Sprintf("INSERT INTO %s (id, n, c) VALUES (1, 'a', -1)", tbl)},
		{"trigger RAISE(ABORT)", fmt.Sprintf("INSERT INTO %s (id, n) VALUES (1, 'trigger')", tbl)},
		{"syntax", "SELEC 1"},
		{"missing table", "SELECT * FROM blind_no_such_table_zz"},
		{"missing column", fmt.Sprintf("SELECT nope FROM %s", tbl)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, rawErr := raw.ExecContext(ctx, c.stmt)
			if rawErr == nil {
				t.Fatal("the statement did not fail")
			}
			err := db.Wrap(rawErr, "op", "blind")
			blindWantFault(t, err, database.ErrQuery, c.name)
			for _, other := range []fault.Code{database.ErrUniqueViolation, database.ErrForeignKeyViolation, database.ErrUnavailable, database.ErrTimeout} {
				if fault.Is(err, other) {
					t.Errorf("%s is also %v", c.name, other)
				}
			}
		})
	}
}

// The docs say a trigger's RAISE(ABORT, ...) is ErrQuery. A trigger that raises the text of another
// class is the edge of classifying by phrases: the most reasonable reading is that the promise holds.
func TestBlindClassifyTrigger(t *testing.T) {
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	tbl := blindName("spoof")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, n TEXT)", tbl))
	// The server's answer to a RAISE carries no extended code (Hrana says SQLITE_CONSTRAINT for every
	// constraint, and the driver drops even that), so a message that imitates SQLite's is classified as
	// SQLite's: the limitation the docs state. Any other message is ErrQuery.
	for i, c := range []struct {
		msg  string
		want fault.Code
	}{
		{"blind trigger refused this row", database.ErrQuery},
		{"UNIQUE constraint failed: users.email", database.ErrUniqueViolation},
		{"FOREIGN KEY constraint failed", database.ErrForeignKeyViolation},
		{"database is locked", database.ErrUnavailable},
	} {
		blindExec(t, raw, fmt.Sprintf("CREATE TRIGGER %s_t%d BEFORE INSERT ON %s WHEN new.n = 'm%d' BEGIN SELECT RAISE(ABORT, '%s'); END", tbl, i, tbl, i, c.msg))
		_, rawErr := raw.ExecContext(blindCtx(t, 15*time.Second), fmt.Sprintf("INSERT INTO %s (n) VALUES ('m%d')", tbl, i))
		if rawErr == nil {
			t.Fatal("the trigger did not abort")
		}
		if err := db.Wrap(rawErr); !fault.Is(err, c.want) {
			t.Errorf("trigger raising %q: got %v (%v), want %v", c.msg, fault.CodeOf(err), err, c.want)
		}
	}
}

func TestBlindClassifyBusyIsUnavailable(t *testing.T) {
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	tbl := blindName("busy")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, v TEXT)", tbl))
	ctx := blindCtx(t, 30*time.Second)

	tx1, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	var n int
	if err := tx1.QueryRowContext(ctx, "SELECT count(*) FROM "+tbl).Scan(&n); err != nil {
		t.Fatal(err)
	}
	tx2, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx2.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (v) VALUES ('two')", tbl)); err != nil {
		t.Fatal(err)
	}
	if err := tx2.Commit(); err != nil {
		t.Fatal(err)
	}
	_, werr := tx1.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (v) VALUES ('one')", tbl))
	if werr == nil {
		t.Fatal("the docs promise a transaction that read before another committed fails at its write; it succeeded")
	}
	blindWantFault(t, db.Wrap(werr, "op", "blind"), database.ErrUnavailable, "database is locked")
}

func TestBlindClassifyExpiredWriteLockIsTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("takes more than 5 seconds by design")
	}
	raw, db := blindRaw(t), blindOpen(t, 0)
	blindDrop(t, raw)
	tbl := blindName("lock")
	blindExec(t, raw, fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, v TEXT)", tbl))
	ctx := blindCtx(t, 60*time.Second)

	tx1, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx1.Rollback()
	if _, err := tx1.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (v) VALUES ('holder')", tbl)); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		tx2, err := raw.BeginTx(ctx, nil)
		if err != nil {
			return
		}
		defer tx2.Rollback()
		_, _ = tx2.ExecContext(ctx, fmt.Sprintf("INSERT INTO %s (v) VALUES ('waiter')", tbl))
	}()
	time.Sleep(7 * time.Second)
	cerr := tx1.Commit()
	wg.Wait()
	if cerr == nil {
		t.Fatal("the docs say sqld ends a transaction holding the write lock over 5 seconds while another writer waits; the commit succeeded")
	}
	blindWantFault(t, db.Wrap(cerr, "op", "blind"), database.ErrTimeout, "commit after the server ended the transaction")
}

// ---------------------------------------------------------------- InTx

func TestBlindInTxCommitAndReturnsFnError(t *testing.T) {
	db := blindOpen(t, 0)
	ctx := blindCtx(t, 20*time.Second)
	calls := 0
	if err := db.InTx(ctx, func(context.Context) error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatalf("InTx = %v after %d calls", err, calls)
	}
	if err := db.InTx(ctx, func(context.Context) error { return blindSentinel }); err != blindSentinel {
		t.Fatalf("a plain error must come back unchanged, got %v", err)
	}
	dom := fault.New(blindErrDomain, "k", "v")
	err := db.InTx(ctx, func(context.Context) error { return dom })
	if err != dom {
		t.Fatalf("a domain fault must come back unchanged, got %v", err)
	}
	blindWantFault(t, err, blindErrDomain, "domain fault")
	if err := db.Atomic(ctx, func(context.Context) error { return dom }); err != dom {
		t.Fatalf("Atomic must behave as InTx, got %v", err)
	}
}

func TestBlindInTxPanicGoesOnAndReleasesTheConnection(t *testing.T) {
	db := blindOpen(t, 1)
	ctx := blindCtx(t, 20*time.Second)
	var got any
	func() {
		defer func() { got = recover() }()
		_ = db.InTx(ctx, func(context.Context) error { panic("blind-boom") })
	}()
	if got != "blind-boom" {
		t.Fatalf("the panic must go on with its value, recovered %v", got)
	}
	// Pool 1: a leaked connection would make this wait until the deadline.
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Fatalf("the connection was not released after a panic: %v", err)
	}
	got = nil
	func() {
		defer func() { got = recover() }()
		_ = db.Atomic(ctx, func(context.Context) error { panic(blindSentinel) })
	}()
	if got != blindSentinel {
		t.Fatalf("Atomic panic: recovered %v", got)
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Fatalf("Atomic leaked the connection after a panic: %v", err)
	}
}

func TestBlindInTxErrorReleasesTheConnection(t *testing.T) {
	db := blindOpen(t, 1)
	for i := 0; i < 5; i++ {
		_ = db.InTx(blindCtx(t, 10*time.Second), func(context.Context) error { return blindSentinel })
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Fatalf("the connection was not released after a failed transaction: %v", err)
	}
}

func TestBlindInTxEndedContextBeforeBegin(t *testing.T) {
	db := blindOpen(t, 0)
	called := false

	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := db.InTx(cctx, func(context.Context) error { called = true; return nil })
	blindWantFault(t, err, database.ErrCanceled, "canceled before begin")

	dctx, dcancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer dcancel()
	err = db.InTx(dctx, func(context.Context) error { called = true; return nil })
	blindWantFault(t, err, database.ErrTimeout, "deadline passed before begin")
	if called {
		t.Error("fn ran with a context that had already ended")
	}
}

func TestBlindInTxContextEndsBeforeCommit(t *testing.T) {
	db := blindOpen(t, 1)

	ctx, cancel := context.WithCancel(blindCtx(t, 20*time.Second))
	err := db.InTx(ctx, func(context.Context) error { cancel(); return nil })
	blindWantFault(t, err, database.ErrCanceled, "canceled in fn")

	dctx, dcancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer dcancel()
	err = db.InTx(dctx, func(context.Context) error { time.Sleep(500 * time.Millisecond); return nil })
	blindWantFault(t, err, database.ErrTimeout, "deadline in fn")

	// fn's own error wins and stays unchanged even when the context is what ended.
	ctx2, cancel2 := context.WithCancel(blindCtx(t, 20*time.Second))
	err = db.InTx(ctx2, func(context.Context) error { cancel2(); return context.Canceled })
	if err != context.Canceled {
		t.Errorf("fn's error must come back unchanged, got %v", err)
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Errorf("connection not released after the context ended: %v", err)
	}
}

func TestBlindInTxNested(t *testing.T) {
	db := blindOpen(t, 1) // pool 1: an inner InTx that took another connection would deadlock
	ctx := blindCtx(t, 20*time.Second)

	err := db.InTx(ctx, func(tc context.Context) error {
		return db.InTx(tc, func(context.Context) error { return nil })
	})
	if err != nil {
		t.Fatalf("nested InTx: %v", err)
	}

	dom := fault.New(blindErrDomain)
	err = db.InTx(ctx, func(tc context.Context) error {
		return db.InTx(tc, func(context.Context) error { return dom })
	})
	if err != dom {
		t.Fatalf("an inner error must reach the outer caller unchanged, got %v", err)
	}

	err = db.InTx(ctx, func(tc context.Context) error {
		_ = db.InTx(tc, func(context.Context) error { return blindSentinel })
		return nil
	})
	if err != nil {
		t.Fatalf("an inner error the outer fn swallows must not fail the outer commit on SQLite engines: %v", err)
	}

	var got any
	func() {
		defer func() { got = recover() }()
		_ = db.InTx(ctx, func(tc context.Context) error {
			return db.InTx(tc, func(context.Context) error { panic("inner") })
		})
	}()
	if got != "inner" {
		t.Fatalf("inner panic: recovered %v", got)
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Fatalf("connection not released after nested panic: %v", err)
	}
}

func TestBlindInTxHoldsOnePooledConnection(t *testing.T) {
	db := blindOpen(t, 1)
	ctx := blindCtx(t, 30*time.Second)

	err := db.InTx(ctx, func(context.Context) error {
		pctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		blindWantFault(t, db.Ping(pctx), database.ErrTimeout, "another context waits when the pool is full")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	pinged := make(chan error, 1)
	err = db.InTx(ctx, func(context.Context) error {
		go func() { pinged <- db.Ping(blindCtx(t, 15*time.Second)) }()
		time.Sleep(300 * time.Millisecond)
		close(release)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-release
	select {
	case perr := <-pinged:
		if perr != nil {
			t.Errorf("a call waiting for the pool failed once the transaction ended: %v", perr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a call waiting for the pool never got the connection back")
	}
}

func TestBlindInTxConcurrent(t *testing.T) {
	db := blindOpen(t, 2)
	ctx := blindCtx(t, 60*time.Second)
	const n = 60
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil && r != "blind-panic" {
					errs <- fmt.Errorf("worker %d: unexpected panic %v", i, r)
				}
			}()
			err := db.InTx(ctx, func(context.Context) error {
				time.Sleep(5 * time.Millisecond)
				switch i % 3 {
				case 0:
					return nil
				case 1:
					return blindSentinel
				}
				panic("blind-panic")
			})
			switch i % 3 {
			case 0:
				if err != nil {
					errs <- fmt.Errorf("worker %d: %w", i, err)
				}
			case 1:
				if !errors.Is(err, blindSentinel) {
					errs <- fmt.Errorf("worker %d: got %v, want the sentinel", i, err)
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Errorf("pool of 2 is exhausted after %d concurrent transactions: %v", n, err)
	}
}

func TestBlindInTxConcurrentWithCancellations(t *testing.T) {
	db := blindOpen(t, 3)
	var wg sync.WaitGroup
	var bad atomic.Int32
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), time.Duration(20+i*10)*time.Millisecond)
			defer cancel()
			err := db.InTx(ctx, func(context.Context) error {
				time.Sleep(100 * time.Millisecond)
				return nil
			})
			if err != nil && !fault.Is(err, database.ErrTimeout) && !fault.Is(err, database.ErrCanceled) {
				bad.Add(1)
				t.Errorf("worker %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Errorf("connections leaked by transactions whose context ended: %v", err)
	}
}

// ---------------------------------------------------------------- Migrate

func blindFS(files map[string]string) fstest.MapFS {
	m := fstest.MapFS{}
	for k, v := range files {
		m[k] = &fstest.MapFile{Data: []byte(v)}
	}
	return m
}

// blindMigrateEnv gives a DB and a plain handle, and drops what the history table and the test
// created, so each test starts from the server's state before it.
func blindMigrateEnv(t *testing.T, pool int) (*database.DB, *sql.DB) {
	t.Helper()
	raw := blindRaw(t)
	snap := map[string]bool{}
	for _, n := range blindTableNames(blindCtx(t, 15*time.Second), raw) {
		snap[n] = true
	}
	t.Cleanup(func() { blindDropWhere(raw, func(n string) bool { return snap[n] }) })
	return blindOpen(t, pool), raw
}

func blindStatus(t *testing.T, db *database.DB, fsys fstest.MapFS) []database.Migration {
	t.Helper()
	ms, err := database.MigrationStatus(blindCtx(t, 30*time.Second), db, fsys)
	if err != nil {
		t.Fatalf("MigrationStatus: %v", err)
	}
	return ms
}

func TestBlindMigrateRunsOnceAndTwice(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a, b := blindName("ma"), blindName("mb")
	fsys := blindFS(map[string]string{
		"0001_create_a.up.sql":      fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, v TEXT NOT NULL);\nINSERT INTO %s (id, v) VALUES (1, 'one');", a, a),
		"0002_create_b.up.sql":      fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, a_id INTEGER NOT NULL REFERENCES %s(id));\nINSERT INTO %s VALUES (1, 1);", b, a, b),
		"README.md":                 "ignored",
		"0003_not_sql.up.sql.bak":   "THIS IS NOT SQL",
		"sub/0009_elsewhere.up.sql": "THIS IS NOT SQL EITHER",
	})
	ctx := blindCtx(t, 30*time.Second)
	for i := 0; i < 2; i++ {
		if err := database.Migrate(ctx, db, fsys); err != nil {
			t.Fatalf("Migrate run %d: %v", i+1, err)
		}
	}
	if n := blindCount(t, raw, a); n != 1 {
		t.Errorf("table a has %d rows after two runs, want 1", n)
	}
	if n := blindCount(t, raw, b); n != 1 {
		t.Errorf("table b has %d rows after two runs, want 1", n)
	}
	ms := blindStatus(t, db, fsys)
	if len(ms) != 2 {
		t.Fatalf("status lists %d migrations, want 2: %+v", len(ms), ms)
	}
	for i, m := range ms {
		if m.Version != i+1 || !m.Applied {
			t.Errorf("migration %d: %+v", i, m)
		}
		if d := time.Since(m.AppliedAt); d < -time.Minute || d > time.Minute {
			t.Errorf("migration %d: AppliedAt %v is not within a minute of now (UTC handling?)", i, m.AppliedAt)
		}
		if m.Name == "" {
			t.Errorf("migration %d has no name", i)
		}
	}
	if !strings.Contains(ms[0].Name, "create_a") {
		t.Errorf("name %q does not say which file it is", ms[0].Name)
	}
}

func TestBlindMigrateStatusPending(t *testing.T) {
	db, _ := blindMigrateEnv(t, 0)
	a, b := blindName("sa"), blindName("sb")
	fsys := blindFS(map[string]string{
		"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a),
	})
	ms := blindStatus(t, db, fsys)
	if len(ms) != 1 || ms[0].Applied || !ms[0].AppliedAt.IsZero() {
		t.Fatalf("pending migration reported as %+v", ms)
	}
	if err := database.Migrate(blindCtx(t, 30*time.Second), db, fsys); err != nil {
		t.Fatal(err)
	}
	fsys["0002_b.up.sql"] = &fstest.MapFile{Data: []byte(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", b))}
	ms = blindStatus(t, db, fsys)
	if len(ms) != 2 || !ms[0].Applied || ms[1].Applied || !ms[1].AppliedAt.IsZero() || ms[1].Version != 2 {
		t.Fatalf("status = %+v", ms)
	}
}

func TestBlindMigrateEmptyDirectory(t *testing.T) {
	db, _ := blindMigrateEnv(t, 0)
	fsys := blindFS(map[string]string{"README.md": "nothing to run"})
	if err := database.Migrate(blindCtx(t, 30*time.Second), db, fsys); err != nil {
		t.Fatalf("Migrate with no migration files: %v", err)
	}
	if ms := blindStatus(t, db, fsys); len(ms) != 0 {
		t.Fatalf("status = %+v", ms)
	}
}

func TestBlindMigrateChangedOrRemovedFileIsRefused(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a, c := blindName("ca"), blindName("cc")
	body := fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a)
	fsys := blindFS(map[string]string{"0001_a.up.sql": body})
	ctx := blindCtx(t, 30*time.Second)
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatal(err)
	}

	changed := blindFS(map[string]string{
		"0001_a.up.sql": body + "\n-- edited after it ran\n",
		"0002_c.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", c),
	})
	blindWantFault(t, database.Migrate(ctx, db, changed), database.ErrMigrationChanged, "changed file")
	if blindHasTable(t, raw, c) {
		t.Error("a pending file ran although an applied one had changed: nothing may run")
	}
	_, err := database.MigrationStatus(ctx, db, changed)
	blindWantFault(t, err, database.ErrMigrationChanged, "status of a changed file")

	removed := blindFS(map[string]string{})
	blindWantFault(t, database.Migrate(ctx, db, removed), database.ErrMigrationChanged, "removed file")

	renamed := blindFS(map[string]string{"0001_other_name.up.sql": body})
	if err := database.Migrate(ctx, db, renamed); err == nil {
		t.Log("a renamed file with the same version and content was accepted (the docs speak of content and presence only)")
	}
}

func TestBlindMigratePendingOlderThanNewestIsRefused(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a, b, c := blindName("oa"), blindName("ob"), blindName("oc")
	ctx := blindCtx(t, 30*time.Second)
	fsys := blindFS(map[string]string{
		"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a),
		"0003_c.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", c),
	})
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatal(err)
	}
	fsys["0002_b.up.sql"] = &fstest.MapFile{Data: []byte(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", b))}
	blindWantFault(t, database.Migrate(ctx, db, fsys), database.ErrMigrationFiles, "late 0002")
	if blindHasTable(t, raw, b) {
		t.Error("the late file ran")
	}
	_, err := database.MigrationStatus(ctx, db, fsys)
	blindWantFault(t, err, database.ErrMigrationFiles, "status with a late file")
}

func TestBlindMigrateInvalidFilesRunNothing(t *testing.T) {
	cases := []struct {
		name  string
		extra map[string]string
	}{
		{"uppercase suffix", map[string]string{"0002_x.UP.SQL": "SELECT 1;"}},
		{"mixed case suffix", map[string]string{"0002_x.Up.Sql": "SELECT 1;"}},
		{"duplicate version", map[string]string{"0001_other.up.sql": "SELECT 1;"}},
		// Reading: only files NOT ending in .sql are ignored, so a .sql file with another shape is refused.
		{"sql file without the pattern", map[string]string{"init.sql": "SELECT 1;"}},
		{"down file", map[string]string{"0002_x.down.sql": "SELECT 1;"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db, raw := blindMigrateEnv(t, 0)
			a := blindName("ia")
			files := map[string]string{"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a)}
			for k, v := range c.extra {
				files[k] = v
			}
			fsys := blindFS(files)
			ctx := blindCtx(t, 30*time.Second)
			blindWantFault(t, database.Migrate(ctx, db, fsys), database.ErrMigrationFiles, "Migrate")
			if blindHasTable(t, raw, a) {
				t.Error("a valid file ran although another file was invalid: nothing may run")
			}
			_, err := database.MigrationStatus(ctx, db, fsys)
			blindWantFault(t, err, database.ErrMigrationFiles, "MigrationStatus")
		})
	}
}

func TestBlindMigrateBadStatementRollsBack(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a, c := blindName("ra"), blindName("rc")
	ctx := blindCtx(t, 30*time.Second)
	good1 := fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);\nINSERT INTO %s VALUES (1);", a, a)
	bad := fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);\nINSERT INTO %s VALUES (1);\nINSERT INTO blind_no_such_table_zz VALUES ('%s');", c, c, blindLeakMarker)
	fsys := blindFS(map[string]string{"0001_a.up.sql": good1, "0002_c.up.sql": bad})

	err := database.Migrate(ctx, db, fsys)
	blindWantFault(t, err, database.ErrMigrate, "bad statement")
	blindNoLeak(t, "error", err.Error(), blindLeakMarker, "INSERT", "http://")
	if blindHasTable(t, raw, c) {
		t.Error("the failed file left its table behind: it must roll back")
	}
	if n := blindCount(t, raw, a); n != 1 {
		t.Errorf("the file before the failure must stay applied, rows = %d", n)
	}
	ms := blindStatus(t, db, fsys)
	if len(ms) != 2 || !ms[0].Applied || ms[1].Applied {
		t.Fatalf("status after a failure = %+v", ms)
	}

	// A pending file may be fixed, since it never ran.
	fsys["0002_c.up.sql"] = &fstest.MapFile{Data: []byte(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);\nINSERT INTO %s VALUES (1);", c, c))}
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatalf("Migrate after fixing the failed file: %v", err)
	}
	if n := blindCount(t, raw, c); n != 1 {
		t.Errorf("rows after the fix = %d", n)
	}
}

func TestBlindMigrateFailingFirstFileRecordsNothing(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	tbl := blindName("ff")
	ctx := blindCtx(t, 30*time.Second)
	fsys := blindFS(map[string]string{
		"0001_bad.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY, n TEXT NOT NULL);\nINSERT INTO %s (id, n) VALUES (1, NULL);", tbl, tbl),
	})
	blindWantFault(t, database.Migrate(ctx, db, fsys), database.ErrMigrate, "not null in a migration")
	if blindHasTable(t, raw, tbl) {
		t.Error("table left behind")
	}
	if ms := blindStatus(t, db, fsys); len(ms) != 1 || ms[0].Applied {
		t.Fatalf("status = %+v", ms)
	}
	blindWantFault(t, database.Migrate(ctx, db, fsys), database.ErrMigrate, "second attempt")
}

func TestBlindMigrateStatementSplitting(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	tbl, log := blindName("sp"), blindName("splog")
	ctx := blindCtx(t, 30*time.Second)
	sqlText := fmt.Sprintf(`-- a comment with a semicolon; and 'quotes
CREATE TABLE %[1]s (id INTEGER PRIMARY KEY, v TEXT);
CREATE TABLE %[2]s (id INTEGER PRIMARY KEY, note TEXT);
/* block; comment */
INSERT INTO %[1]s (id, v) VALUES (1, 'a;b');
CREATE TRIGGER %[1]s_ai AFTER INSERT ON %[1]s BEGIN
  INSERT INTO %[2]s (note) VALUES ('inserted;' || new.v);
  INSERT INTO %[2]s (note) VALUES ('second');
END;
`, tbl, log)
	fsys := blindFS(map[string]string{"0001_split.up.sql": sqlText})
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatalf("Migrate of a file with semicolons in strings, comments and a trigger body: %v", err)
	}
	var v string
	if err := raw.QueryRowContext(ctx, "SELECT v FROM "+tbl+" WHERE id = 1").Scan(&v); err != nil || v != "a;b" {
		t.Fatalf("value = %q, %v", v, err)
	}
	blindExec(t, raw, fmt.Sprintf("INSERT INTO %s (id, v) VALUES (2, 'x')", tbl))
	if n := blindCount(t, raw, log); n != 2 {
		t.Errorf("the trigger wrote %d rows, want 2 (the migration's own insert fired it too would be 4)", n)
	}
}

func TestBlindMigrateRebuildKeepsReferencingRows(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	p, pn := blindName("rp"), blindName("rpn")
	cascade, setnull, noaction := blindName("rcc"), blindName("rcs"), blindName("rcn")
	ctx := blindCtx(t, 30*time.Second)
	setup := fmt.Sprintf(`CREATE TABLE %[1]s (id INTEGER PRIMARY KEY, name TEXT);
CREATE TABLE %[2]s (id INTEGER PRIMARY KEY, p INTEGER REFERENCES %[1]s(id) ON DELETE CASCADE);
CREATE TABLE %[3]s (id INTEGER PRIMARY KEY, p INTEGER REFERENCES %[1]s(id) ON DELETE SET NULL);
CREATE TABLE %[4]s (id INTEGER PRIMARY KEY, p INTEGER REFERENCES %[1]s(id));
INSERT INTO %[1]s VALUES (1, 'one'), (2, 'two');
INSERT INTO %[2]s VALUES (1, 1), (2, 2);
INSERT INTO %[3]s VALUES (1, 1), (2, 2);
INSERT INTO %[4]s VALUES (1, 1), (2, 2);
`, p, cascade, setnull, noaction)
	rebuild := fmt.Sprintf(`CREATE TABLE %[2]s (id INTEGER PRIMARY KEY, name TEXT, extra TEXT DEFAULT '');
INSERT INTO %[2]s (id, name) SELECT id, name FROM %[1]s;
DROP TABLE %[1]s;
ALTER TABLE %[2]s RENAME TO %[1]s;
`, p, pn)
	fsys := blindFS(map[string]string{"0001_setup.up.sql": setup, "0002_rebuild.up.sql": rebuild})
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatalf("Migrate of a rebuild of a referenced table: %v", err)
	}
	if n := blindCount(t, raw, p); n != 2 {
		t.Errorf("parent rows = %d, want 2", n)
	}
	if n := blindCount(t, raw, cascade); n != 2 {
		t.Errorf("the rebuild deleted CASCADE rows: %d left, want 2", n)
	}
	var nulls int
	if err := raw.QueryRowContext(ctx, "SELECT count(*) FROM "+setnull+" WHERE p IS NULL").Scan(&nulls); err != nil || nulls != 0 {
		t.Errorf("the rebuild nulled SET NULL rows: %d, %v", nulls, err)
	}
	if n := blindCount(t, raw, noaction); n != 2 {
		t.Errorf("no-action child rows = %d, want 2", n)
	}

	// References are checked before the commit: a file that leaves one dangling is rolled back.
	orphan := blindName("orphan")
	fsys["0003_orphan.up.sql"] = &fstest.MapFile{Data: []byte(fmt.Sprintf(
		"CREATE TABLE %[1]s (id INTEGER PRIMARY KEY);\nINSERT INTO %[2]s VALUES (99, 12345);", orphan, noaction))}
	err := database.Migrate(ctx, db, fsys)
	blindWantFault(t, err, database.ErrMigrate, "dangling reference")
	if blindHasTable(t, raw, orphan) {
		t.Error("the file with a dangling reference was committed")
	}
	if n := blindCount(t, raw, noaction); n != 2 {
		t.Errorf("the orphan row was committed: %d rows", n)
	}
	if ms := blindStatus(t, db, fsys); len(ms) != 3 || ms[2].Applied {
		t.Fatalf("status = %+v", ms)
	}
	if err := db.Ping(blindCtx(t, 5*time.Second)); err != nil {
		t.Errorf("DB unusable after a guarded rollback: %v", err)
	}

	// The connection must come back in the mode it had: the next file is still checked.
	fsys["0003_orphan.up.sql"] = &fstest.MapFile{Data: []byte(fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", orphan))}
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatalf("Migrate after fixing: %v", err)
	}
}

func TestBlindMigrateOnPoolOfOne(t *testing.T) {
	db, raw := blindMigrateEnv(t, 1)
	a, b := blindName("pa"), blindName("pb")
	fsys := blindFS(map[string]string{
		"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a),
		"0002_b.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", b),
	})
	ctx := blindCtx(t, 20*time.Second)
	if err := database.Migrate(ctx, db, fsys); err != nil {
		t.Fatalf("Migrate with a pool of 1 (the docs say one connection per file): %v", err)
	}
	if !blindHasTable(t, raw, b) {
		t.Error("second file did not run")
	}
	if ms := blindStatus(t, db, fsys); len(ms) != 2 || !ms[1].Applied {
		t.Fatalf("status = %+v", ms)
	}
}

func TestBlindMigrateConcurrentMigrators(t *testing.T) {
	_, raw := blindMigrateEnv(t, 0)
	a, b := blindName("ka"), blindName("kb")
	fsys := blindFS(map[string]string{
		"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);\nINSERT INTO %s VALUES (1);", a, a),
		"0002_b.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);\nINSERT INTO %s VALUES (1);", b, b),
	})
	const n = 4
	dbs := make([]*database.DB, n)
	for i := range dbs {
		dbs[i] = blindOpen(t, 0)
	}
	results := make([]error, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range dbs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = database.Migrate(blindCtx(t, 60*time.Second), dbs[i], fsys)
		}(i)
	}
	close(start)
	wg.Wait()
	winners := 0
	for i, err := range results {
		switch {
		case err == nil:
			winners++
		case fault.Is(err, database.ErrMigrate):
		default:
			t.Errorf("migrator %d: %v, the docs allow nil or ErrMigrate", i, err)
		}
	}
	if winners == 0 {
		t.Error("no migrator succeeded")
	}
	if got := blindCount(t, raw, a); got != 1 {
		t.Errorf("0001 ran %d times", got)
	}
	if got := blindCount(t, raw, b); got != 1 {
		t.Errorf("0002 ran %d times", got)
	}
	if err := database.Migrate(blindCtx(t, 30*time.Second), dbs[0], fsys); err != nil {
		t.Errorf("Migrate after the race: %v", err)
	}
	if ms := blindStatus(t, dbs[0], fsys); len(ms) != 2 || !ms[0].Applied || !ms[1].Applied {
		t.Errorf("status after the race = %+v", ms)
	}
}

func TestBlindMigrateRefusedInsideTransaction(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a := blindName("ta")
	fsys := blindFS(map[string]string{"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a)})
	ctx := blindCtx(t, 30*time.Second)
	err := db.InTx(ctx, func(tc context.Context) error {
		merr := database.Migrate(tc, db, fsys)
		blindWantFault(t, merr, database.ErrMigrate, "Migrate in InTx")
		if merr != nil && !strings.Contains(merr.Error(), "inside a transaction") {
			t.Errorf("the reason must read %q: %v", "inside a transaction", merr)
		}
		_, serr := database.MigrationStatus(tc, db, fsys)
		blindWantFault(t, serr, database.ErrMigrate, "MigrationStatus in InTx")
		return nil
	})
	if err != nil {
		t.Fatalf("the refusal must not break the outer transaction when swallowed: %v", err)
	}
	if blindHasTable(t, raw, a) {
		t.Error("Migrate ran inside a transaction")
	}
}

func TestBlindMigrateEndedContext(t *testing.T) {
	db, raw := blindMigrateEnv(t, 0)
	a := blindName("ea")
	fsys := blindFS(map[string]string{"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", a)})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := database.Migrate(ctx, db, fsys)
	if err == nil {
		t.Fatal("Migrate with a canceled context succeeded")
	}
	if fault.CodeOf(err) == fault.Internal && !fault.Is(err, database.ErrMigrate) {
		t.Errorf("an ended context produced a plain error: %v", err)
	}
	if blindHasTable(t, raw, a) {
		t.Error("Migrate ran with a canceled context")
	}
}

func TestBlindMigrateErrorsDoNotLeak(t *testing.T) {
	px := newBlindProxy(t, blindServerURL(t))
	db := blindOpenURL(t, px.srv.URL, blindSecretToken, 0)
	raw := blindRaw(t)
	snap := map[string]bool{}
	for _, n := range blindTableNames(blindCtx(t, 15*time.Second), raw) {
		snap[n] = true
	}
	t.Cleanup(func() { blindDropWhere(raw, func(n string) bool { return snap[n] }) })

	fsys := blindFS(map[string]string{"0001_a.up.sql": fmt.Sprintf("CREATE TABLE %s (id INTEGER PRIMARY KEY);", blindName("lk"))})
	px.status.Store(503)
	err := database.Migrate(blindCtx(t, 30*time.Second), db, fsys)
	if err == nil {
		t.Fatal("Migrate against a failing server succeeded")
	}
	blindNoLeak(t, "Migrate error", err.Error(), blindLeakMarker, blindSecretToken, px.srv.URL, px.host(), "CREATE TABLE")
	_, err = database.MigrationStatus(blindCtx(t, 30*time.Second), db, fsys)
	if err == nil {
		t.Fatal("MigrationStatus against a failing server succeeded")
	}
	blindNoLeak(t, "MigrationStatus error", err.Error(), blindLeakMarker, blindSecretToken, px.srv.URL, px.host())
}
