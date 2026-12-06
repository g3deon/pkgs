package sqlite

import (
	"context"
	"database/sql"
	"log/slog"
	"net/url"
	"runtime"
	"strings"

	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" driver; dialect.go reads its errors

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// Config is the engine's one setting; its tags are those config reads.
type Config struct {
	Path string `env:"DATABASE_PATH" yaml:"path" required:"true"` // the database file
}

// uriPath keeps characters a URI gives meaning to inside the file name.
var uriPath = strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23")

// dsn carries the connection's settings in the DSN so that every connection the pool opens runs them,
// which a PRAGMA executed once would not guarantee.
func dsn(path string) string {
	q := url.Values{}
	q.Set("_busy_timeout", "5000")
	q.Set("_journal_mode", "WAL")
	q.Set("_synchronous", "NORMAL")
	q.Set("_foreign_keys", "ON")
	// BEGIN IMMEDIATE: a transaction that reads and then writes fails at once with SQLITE_BUSY when
	// another writer committed in between, and the busy timeout does not help; taking the write lock at
	// BEGIN makes concurrent transactions wait their turn.
	q.Set("_txlock", "immediate")
	return "file:" + uriPath.Replace(path) + "?" + q.Encode()
}

// Open opens the database file at cfg.Path, creating it if missing (its directory must exist). Any
// failure is ErrOpen with the path, and nothing stays open.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error) {
	// Before anything is opened: database.New refuses a nil logger by panicking, and by then the file or
	// the pool would be open and never closed (on Windows the file stays locked). The text is New's, which
	// names a nil logger where logging would meet it as a bare nil dereference.
	if logger == nil {
		panic("database: New needs a *slog.Logger")
	}
	if cfg.Path == "" {
		return nil, fault.New(database.ErrOpen, "path", cfg.Path)
	}
	sqlDB, err := sql.Open("sqlite3", dsn(cfg.Path))
	if err != nil {
		return nil, fault.Wrap(err, database.ErrOpen, "path", cfg.Path)
	}
	// Every new connection pays the pragma setup (about 230 microseconds), and database/sql keeps only
	// two idle by default: under parallel reads the rest are closed and reopened over and over. Never
	// fewer than that default, on a machine with few cores.
	sqlDB.SetMaxIdleConns(max(2, runtime.GOMAXPROCS(0)))
	// sql.Open does not touch the file: the ping is what proves the path can be opened.
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fault.Wrap(err, database.ErrOpen, "path", cfg.Path)
	}
	db := database.New(sqlDB, dialect{}, logger)
	logger.InfoContext(ctx, "database.opened", "path", cfg.Path)
	return db, nil
}
