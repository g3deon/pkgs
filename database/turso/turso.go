package turso

import (
	"context"
	"database/sql"
	"log/slog"
	"runtime"
	"strings"

	tursogo "turso.tech/database/tursogo"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// Config is the engine's one setting; its tags are those config reads.
type Config struct {
	Path string `env:"DATABASE_PATH" yaml:"path" required:"true"` // the database file
}

// Open opens the database file at cfg.Path, creating it if missing (its directory must exist). Any
// failure is ErrOpen with the path, and nothing stays open: a file another process holds, and a driver
// library that cannot load, included.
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
	// The driver cuts a path at its first '?' and reads the rest as options (a VFS, encryption, the
	// experimental features) without ever unescaping it, so the file opened would not be the one named.
	if strings.Contains(cfg.Path, "?") {
		return nil, fault.New(database.ErrOpen, "path", cfg.Path)
	}
	// Written out although it is the driver's default: the engine's contract should not move with it.
	inner, err := tursogo.NewConnector(cfg.Path, tursogo.WithBusyTimeout(5000))
	if err != nil {
		return nil, fault.Wrap(err, database.ErrOpen, "path", cfg.Path)
	}
	sqlDB := sql.OpenDB(connector{inner: inner})
	// Every new connection pays the setup, and database/sql keeps only two idle by default: under
	// parallel reads the rest are closed and reopened over and over. Never fewer than that default, on
	// a machine with few cores.
	sqlDB.SetMaxIdleConns(max(2, runtime.GOMAXPROCS(0)))
	// No idle time or lifetime: the pool must always keep a connection, because Turso locks the file for
	// one process for as long as one is open; with none, another process could take it.

	// sql.OpenDB does not touch the file: the ping is what proves the path can be opened.
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fault.Wrap(err, database.ErrOpen, "path", cfg.Path)
	}
	db := database.New(sqlDB, dialect{}, logger)
	logger.InfoContext(ctx, "database.opened", "path", cfg.Path)
	return db, nil
}
