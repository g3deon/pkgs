package database

import (
	"context"
	"database/sql"
	"errors"
)

// txKey carries a transaction in a context. It holds the DB the transaction belongs to, so a context
// that went through another DB's InTx is not mistaken for this one's, and two DBs can both have a
// transaction in one context.
type txKey struct{ db *DB }

func (db *DB) txFrom(ctx context.Context) *sql.Tx {
	tx, _ := ctx.Value(txKey{db}).(*sql.Tx)
	return tx
}

// InTx runs fn in a transaction. The context fn receives carries it: every statement run with that
// context joins the transaction, and one run with another context does not. The transaction commits
// when fn returns nil, and rolls back when fn returns an error or panics (the panic goes on).
//
// An InTx inside fn's context joins the outer transaction, with no savepoint: only the outermost
// commits. fn's error comes back unchanged, so a domain fault stays one. A failure to begin or commit
// comes back already wrapped, because a use case calling [DB.Atomic] has no Wrap to call.
func (db *DB) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if db.txFrom(ctx) != nil {
		return fn(ctx)
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return db.Wrap(err, "op", "database.InTx")
	}

	done := false
	defer func() {
		if done {
			return
		}
		// ErrTxDone: database/sql already rolled back on its own when ctx ended.
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
			db.logger.WarnContext(ctx, "database.rollback.failed", "error", err)
		}
	}()

	if err := fn(context.WithValue(ctx, txKey{db}, tx)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		// Not done: Commit on a context that has ended fails before it closes the transaction, and the
		// rollback above then closes it at once instead of leaving it to database/sql's goroutine.
		return db.Wrap(err, "op", "database.InTx")
	}
	done = true
	return nil
}

// Atomic is [DB.InTx] under the name the domain's Transactor port uses, so *DB satisfies it.
func (db *DB) Atomic(ctx context.Context, fn func(ctx context.Context) error) error {
	return db.InTx(ctx, fn)
}
