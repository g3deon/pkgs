package database

import (
	"context"
	"database/sql"
	"log/slog"

	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// DB runs statements on one engine. It is safe for concurrent use.
type DB struct {
	sql     *sql.DB
	dialect Dialect
	logger  *slog.Logger
}

// New is called by engine modules, never by repositories. It panics on a nil argument: a DB without
// one of them is a wiring bug at program start.
func New(sqlDB *sql.DB, dialect Dialect, logger *slog.Logger) *DB {
	switch {
	case sqlDB == nil:
		panic("database: New needs a *sql.DB")
	case dialect == nil:
		panic("database: New needs a Dialect")
	case logger == nil:
		panic("database: New needs a *slog.Logger")
	}
	return &DB{sql: sqlDB, dialect: dialect, logger: logger}
}

// runner is what *sql.DB and *sql.Tx share, so a statement runs on whichever the context selects.
type runner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func (db *DB) runner(ctx context.Context) runner {
	if tx := db.txFrom(ctx); tx != nil {
		return tx
	}
	return db.sql
}

// bind renders stmt with the dialect's placeholders and takes its arguments from args by name. Keys
// of args that stmt does not name are ignored, so a repository passes one map to Insert and
// UpdateVersioned.
func (db *DB) bind(stmt *qb.Statement, args qb.M) (string, []any, error) {
	names := stmt.Names()
	values := make([]any, len(names))
	for i, name := range names {
		v, ok := args[name]
		if !ok {
			return "", nil, fault.New(ErrQuery, "argument", name)
		}
		values[i] = v
	}
	return stmt.SQL(db.dialect.Placeholder), values, nil
}

// Exec runs stmt, binding its parameters from args by name. A name missing from args runs nothing
// and is an ErrQuery fault; any other error is the engine's, as it came, for [DB.Wrap].
func (db *DB) Exec(ctx context.Context, stmt *qb.Statement, args qb.M) (sql.Result, error) {
	query, values, err := db.bind(stmt, args)
	if err != nil {
		return nil, err
	}
	return db.runner(ctx).ExecContext(ctx, query, values...)
}

// Query runs stmt like [DB.Exec] and returns its rows; the caller closes them.
func (db *DB) Query(ctx context.Context, stmt *qb.Statement, args qb.M) (*sql.Rows, error) {
	query, values, err := db.bind(stmt, args)
	if err != nil {
		return nil, err
	}
	return db.runner(ctx).QueryContext(ctx, query, values...)
}

// QueryRow runs stmt like [DB.Exec] and returns its first row. A missing argument is reported by Scan.
func (db *DB) QueryRow(ctx context.Context, stmt *qb.Statement, args qb.M) *Row {
	query, values, err := db.bind(stmt, args)
	if err != nil {
		return &Row{err: err}
	}
	return &Row{row: db.runner(ctx).QueryRowContext(ctx, query, values...)}
}

// UpdateVersioned runs a statement built by qb's UpdateVersioned. When it changes no row the row was
// changed since it was read, or deleted (one statement cannot tell, and the repository read it
// first), and the error is ErrConflict.
func (db *DB) UpdateVersioned(ctx context.Context, stmt *qb.Statement, args qb.M) error {
	res, err := db.Exec(ctx, stmt, args)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 0 {
		return fault.New(ErrConflict)
	}
	return nil
}

// Ping checks the database answers, for a readiness probe.
func (db *DB) Ping(ctx context.Context) error {
	return db.Wrap(db.sql.PingContext(ctx), "op", "database.Ping")
}

// Close closes the connection pool.
func (db *DB) Close() error {
	return db.Wrap(db.sql.Close(), "op", "database.Close")
}

// Row is the row QueryRow found. It exists because *sql.Row cannot carry the fault of a missing
// argument.
type Row struct {
	row *sql.Row
	err error
}

// Scan copies the row's columns into dest. Its errors are the engine's, as they came, sql.ErrNoRows
// included.
func (r *Row) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	return r.row.Scan(dest...)
}
