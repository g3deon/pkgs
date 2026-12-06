//go:build integration

package sqlite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/sqlite"
	"go.g3deon.com/pkgs/fault"
)

func TestOpen_NewFile_CreatesAndLogs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	var logs bytes.Buffer

	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: path}, slog.New(slog.NewJSONHandler(&logs, nil)))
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
	db, err := sqlite.Open(context.Background(), sqlite.Config{}, discard())

	if !fault.Is(err, database.ErrOpen) {
		t.Errorf("Open() error = %v, want ErrOpen", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
}

func TestOpen_MissingDirectory_ErrOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing", "x.db")

	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: path}, discard())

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

func uriFileName() string {
	// Windows refuses '?' in a file name; the rest still reach SQLite as characters of a URI.
	if runtime.GOOS == "windows" {
		return "a#b%c&d=e.db"
	}
	return "a?b#c%d.db"
}

// A path with characters a URI gives meaning to must still open that very file.
func TestOpen_PathWithURICharacters_OpensThatFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), uriFileName())

	db, err := sqlite.Open(context.Background(), sqlite.Config{Path: path}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file %q does not exist: %v", path, err)
	}
}

// Foreign keys, WAL and the busy timeout are per connection: the pool opens more than one, and each
// must carry them.
func TestOpen_EveryConnection_PragmasSet(t *testing.T) {
	db, _ := openTemp(t)
	tests := []struct {
		givePragma string
		want       string
	}{
		{"foreign_keys", "1"},
		{"journal_mode", "wal"},
		{"busy_timeout", "5000"},
		{"synchronous", "1"}, // NORMAL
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

// A nil logger is a wiring bug: it must stop with database.New's message, not a nil dereference, and
// before the file is opened: a handle left behind keeps the file locked on Windows and the file would
// exist for a program that never started.
func TestOpen_NilLogger_PanicsNamingItAndOpensNothing(t *testing.T) {
	const want = "database: New needs a *slog.Logger"
	path := filepath.Join(t.TempDir(), "x.db")
	var got any
	func() {
		defer func() { got = recover() }()
		_, _ = sqlite.Open(context.Background(), sqlite.Config{Path: path}, nil)
	}()

	if got != want {
		t.Errorf("Open(nil logger) panic = %v, want %q", got, want)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat(%q) error = %v, want the file never created", path, err)
	}
}
