package postgres

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// defaultPool is the guide's default number of connections.
const defaultPool = 10

// Config is the engine's settings; its tags are those config reads.
type Config struct {
	URL  string `env:"DATABASE_URL" required:"true"`           // secret: environment only
	Pool int    `env:"DATABASE_POOL" yaml:"pool" default:"10"` // open connections at most; 0 means 10
}

// Open connects to the server cfg.URL names and checks it answers. Any failure is ErrOpen, and
// nothing stays open.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error) {
	// Before anything is opened: database.New refuses a nil logger by panicking, and by then the
	// pool would be open and never closed. The text is New's, which names a nil logger where logging
	// would meet it as a bare nil dereference.
	if logger == nil {
		panic("database: New needs a *slog.Logger")
	}
	if cfg.URL == "" {
		return nil, fault.New(database.ErrOpen, "reason", "empty URL")
	}
	if cfg.Pool < 0 {
		return nil, fault.New(database.ErrOpen, "reason", "negative pool", "pool", cfg.Pool)
	}
	pool := cfg.Pool
	if pool == 0 {
		pool = defaultPool
	}
	connConfig, err := pgx.ParseConfig(cfg.URL)
	if err != nil {
		// No cause: pgx redacts the password in a parse error only on a best-effort basis.
		return nil, fault.New(database.ErrOpen, "reason", "invalid URL")
	}
	sqlDB := stdlib.OpenDB(*connConfig)
	// database/sql keeps every connection it opens unless capped.
	sqlDB.SetMaxOpenConns(pool)
	sqlDB.SetMaxIdleConns(pool)
	// OpenDB does not connect: the ping is what proves the server answers. pgx's error names the user,
	// the database and the address, never the password.
	if err := sqlDB.PingContext(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, fault.Wrap(err, database.ErrOpen, "host", connConfig.Host, "database", connConfig.Database)
	}
	db := database.New(sqlDB, dialect{}, logger)
	logger.InfoContext(ctx, "database.opened", "host", connConfig.Host, "database", connConfig.Database)
	return db, nil
}
