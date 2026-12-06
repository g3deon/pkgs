package libsql

import (
	"context"
	"database/sql"
	"log/slog"
	"net/url"

	libsqlclient "github.com/tursodatabase/libsql-client-go/libsql" // registers the "libsql" driver

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// defaultPool is the guide's default number of connections, as PostgreSQL's.
const defaultPool = 10

// Config is the engine's settings; its tags are those config reads.
type Config struct {
	URL       string `env:"DATABASE_URL" required:"true"`           // secret: environment only; http:// or https://
	AuthToken string `env:"DATABASE_AUTH_TOKEN"`                    // secret: environment only; empty for an sqld that asks for none
	Pool      int    `env:"DATABASE_POOL" yaml:"pool" default:"10"` // open connections at most; 0 means 10, negative is refused
}

// Open connects to the database cfg.URL names and checks it answers and enforces foreign keys. Any
// failure is ErrOpen, and nothing stays open. No error or log line holds the URL or the token: a refused
// URL names a fixed "reason", and a failure of the server names its "host" (and port). A nil logger panics.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*database.DB, error) {
	// Before anything is opened: database.New refuses a nil logger by panicking, and by then the
	// pool would be open and never closed. The text is New's, which names a nil logger where logging
	// would meet it as a bare nil dereference.
	if logger == nil {
		panic("database: New needs a *slog.Logger")
	}
	if cfg.Pool < 0 {
		return nil, fault.New(database.ErrOpen, "reason", "negative pool", "pool", cfg.Pool)
	}
	host, reason := checkURL(cfg.URL)
	if reason != "" {
		return nil, fault.New(database.ErrOpen, "reason", reason)
	}
	pool := cfg.Pool
	if pool == 0 {
		pool = defaultPool
	}

	// The token is a connector option and not a "?authToken=" in the URL, which the driver forbids too:
	// a URL is printed by proxies, by errors and by tools, and a header is not.
	var options []libsqlclient.Option
	if cfg.AuthToken != "" {
		options = append(options, libsqlclient.WithAuthToken(cfg.AuthToken))
	}
	inner, err := libsqlclient.NewConnector(cfg.URL, options...)
	if err != nil {
		// No cause: the driver's text can repeat the URL.
		return nil, fault.New(database.ErrOpen, "reason", "invalid URL")
	}
	sqlDB := sql.OpenDB(connector{inner: inner})
	// database/sql keeps every connection it opens unless capped.
	sqlDB.SetMaxOpenConns(pool)
	sqlDB.SetMaxIdleConns(pool)

	// OpenDB does not connect: this query is what proves the server answers (and the token is accepted).
	// SQLite enforces foreign keys per connection and sqld starts every one with them on; the engine
	// does not set them (that would be a request per connection), so a server configured otherwise is
	// refused here, where the program starts, instead of losing a constraint without a word.
	var foreignKeys int
	if err := sqlDB.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		_ = sqlDB.Close()
		return nil, fault.Wrap(err, database.ErrOpen, "host", host)
	}
	if foreignKeys != 1 {
		_ = sqlDB.Close()
		return nil, fault.New(database.ErrOpen, "reason", "foreign keys are off", "host", host)
	}
	db := database.New(sqlDB, dialect{}, logger)
	logger.InfoContext(ctx, "database.opened", "host", host)
	return db, nil
}

// checkURL gives the URL's host (and port), or the reason the URL is refused. A reason is a fixed text:
// the URL may hold a secret (a token pasted as the URL, a password in its user info).
//
// Only http and https run a migration: the driver sends a WebSocket statement alone ("ws" and "wss"
// refuse a script), and it needs a database/sql driver for "file". libsql:// is a spelling of https that
// this engine leaves to the caller, who knows whether the server has TLS.
func checkURL(raw string) (host, reason string) {
	if raw == "" {
		return "", "empty URL"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", "invalid URL"
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return "", "URL scheme is not http or https"
	case u.Host == "":
		return "", "URL has no host"
	case u.User != nil:
		return "", "URL has credentials"
	case u.RawQuery != "" || u.ForceQuery:
		return "", "URL has a query"
	}
	return u.Host, ""
}
