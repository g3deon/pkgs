//go:build integration

package turso_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/turso"
	"go.g3deon.com/pkgs/fault"
)

func TestOpen_NewFile_CreatesAndLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	var logs bytes.Buffer

	db, err := turso.Open(context.Background(), turso.Config{Path: path}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file does not exist after Open: %v", err)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping() error = %v", err)
	}
	var entry struct {
		Msg  string `json:"msg"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
		t.Fatalf("log %q is not one JSON line: %v", logs.String(), err)
	}
	if entry.Msg != "database.opened" || entry.Path != path {
		t.Errorf("log = %+v, want msg database.opened and path %q", entry, path)
	}
}

func TestOpen_EmptyPath_ErrOpen(t *testing.T) {
	db, err := turso.Open(context.Background(), turso.Config{}, discard())

	if !fault.Is(err, database.ErrOpen) {
		t.Errorf("Open() error = %v, want ErrOpen", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
}

// The driver cuts the path at the first '?' and reads the rest as its options (a VFS, encryption, the
// experimental features), never unescaping it, so such a path would open a different file than the one
// named. The SQLite engine opens that file; this one refuses, rather than open another.
func TestOpen_PathWithQuestionMark_ErrOpenAndNoFile(t *testing.T) {
	dir := t.TempDir()

	db, err := turso.Open(context.Background(), turso.Config{Path: filepath.Join(dir, "app?x.db")}, discard())

	if !fault.Is(err, database.ErrOpen) {
		t.Errorf("Open() error = %v, want ErrOpen", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("the directory holds %v (%v) after a refused Open, want nothing", entries, err)
	}
}

func TestOpen_MissingDirectory_ErrOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "x.db")

	db, err := turso.Open(context.Background(), turso.Config{Path: path}, discard())

	if !fault.Is(err, database.ErrOpen) {
		t.Fatalf("Open() error = %v, want ErrOpen", err)
	}
	if !strings.Contains(err.Error(), "path=") {
		t.Errorf("error %q does not name the path", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
}

func TestOpen_NotADatabase_ErrOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "garbage.db")
	if err := os.WriteFile(path, []byte(strings.Repeat("not a database ", 14)[:200]), 0o600); err != nil {
		t.Fatal(err)
	}

	db, err := turso.Open(context.Background(), turso.Config{Path: path}, discard())

	if !fault.Is(err, database.ErrOpen) {
		t.Errorf("Open() error = %v, want ErrOpen", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
}

// Foreign keys, synchronous and the busy timeout are per connection: the pool opens more than one,
// and each must carry them.
func TestOpen_EveryConnection_SettingsSet(t *testing.T) {
	db, _ := openTemp(t)
	tests := []struct {
		givePragma string
		want       string
	}{
		{"foreign_keys", "1"},
		{"synchronous", "1"}, // NORMAL
		{"journal_mode", "wal"},
		{"busy_timeout", "5000"},
	}
	for _, tt := range tests {
		t.Run(tt.givePragma, func(t *testing.T) {
			ctx := context.Background()
			const connections = 4
			stmt := qb.Raw("PRAGMA " + tt.givePragma)
			// Rows held open each hold their own connection, so the pool has to open four.
			for range connections {
				rows, err := db.Query(ctx, stmt, nil)
				if err != nil {
					t.Fatalf("Query() error = %v", err)
				}
				defer rows.Close()
				if !rows.Next() {
					t.Fatalf("PRAGMA %s returned no row: %v", tt.givePragma, rows.Err())
				}
				var got string
				if err := rows.Scan(&got); err != nil {
					t.Fatalf("Scan() error = %v", err)
				}
				if got != tt.want {
					t.Errorf("PRAGMA %s = %q, want %q", tt.givePragma, got, tt.want)
				}
			}
		})
	}
}

// Turso locks a file for one process: while this one holds it, another's Open is an error, not a hang
// or a corrupt file.
func TestOpen_FileHeldByAnotherProcess_ErrOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.db")
	db, err := turso.Open(context.Background(), turso.Config{Path: path}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	code, output := runChild(t, roleOpenHeld, path)

	if code != 0 {
		t.Errorf("child exit code = %d, want 0 (Open of a held file is ErrOpen); output:\n%s", code, output)
	}
}

// The driver's library loader panics when it cannot write its cache, and every later load dereferences
// nil: neither may reach the program.
func TestOpen_LibraryCannotLoad_ErrOpenNoPanic(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	code, output := runChild(t, roleOpenNoLibrary, filepath.Join(dir, "x.db"), "TURSO_GO_CACHE_DIR="+filepath.Join(file, "cache"))

	if code != 0 {
		t.Errorf("child exit code = %d, want 0 (every Open is ErrOpen, none panics); output:\n%s", code, output)
	}
}

// A nil logger is a wiring bug: it must stop with database.New's message, not a nil dereference, and
// before the file is opened: a handle left behind keeps the file locked on Windows and the file would
// exist for a program that never started.
func TestOpen_NilLogger_PanicsNamingItAndOpensNothing(t *testing.T) {
	const want = "database: New needs a *slog.Logger"
	path := filepath.Join(t.TempDir(), "x.db")
	var got any
	func() {
		defer func() { got = recover() }()
		_, _ = turso.Open(context.Background(), turso.Config{Path: path}, nil)
	}()

	if got != want {
		t.Errorf("Open(nil logger) panic = %v, want %q", got, want)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(%q) error = %v, want the file never created", path, err)
	}
}
