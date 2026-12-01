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
// commits, so an inner InTx whose error the outer fn swallows is committed with the rest on SQLite.
// PostgreSQL runs nothing more in a transaction after a failed statement, and its commit fails
// (ErrQuery). fn's error
// comes back unchanged, so a domain fault stays one. A failure to begin or commit comes back already
// wrapped, because a use case calling [DB.Atomic] has no Wrap to call; a context that ended before
// the commit is ErrCanceled or ErrTimeout.
//
// A transaction is one connection: fn's context must not be used from several goroutines at once.
func (db *DB) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return db.inTx(ctx, db.sql.BeginTx, nil, fn)
}

// inTx is InTx on the connection begin chooses (the pool's, or one a migration holds), with a check
// that runs after fn and before the commit: its error rolls the transaction back.
func (db *DB) inTx(
	ctx context.Context,
	begin func(context.Context, *sql.TxOptions) (*sql.Tx, error),
	beforeCommit func(context.Context, *sql.Tx) error,
	fn func(ctx context.Context) error,
) error {
	if db.txFrom(ctx) != nil {
		return fn(ctx)
	}
	tx, err := begin(ctx, nil)
	if err != nil {
		return db.Wrap(err, "op", "database.InTx")
	}

	done := false
	defer func() {
		if done {
			return
		}
		// ErrTxDone: database/sql already rolled back on its own when ctx ended. Once ctx ended a
		// rollback may also fail for the context's sake (PostgreSQL's driver closes the connection when
		// it cancels a statement, and the server ends the transaction): no warning either.
		if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) && ctx.Err() == nil {
			db.logger.WarnContext(ctx, "database.rollback.failed", "error", err)
		}
	}()

	if err := fn(context.WithValue(ctx, txKey{db}, tx)); err != nil {
		return err
	}
	if beforeCommit != nil {
		if err := beforeCommit(ctx, tx); err != nil {
			return err
		}
	}
	// database/sql watches a context of its own, cancelled only after the caller's Done closes, so
	// Commit's own check can miss a context that has just ended and commit anyway. Checked here, the
	// transaction rolls back (not done) and never reaches the engine's commit.
	if err := ctx.Err(); err != nil {
		return db.Wrap(err, "op", "database.InTx")
	}
	if err := tx.Commit(); err != nil {
		// Not done: when ctx has ended, Commit returns ctx.Err() before it closes the transaction (the
		// rollback above then closes it), or sql.ErrTxDone when database/sql's goroutine rolled it back
		// first. Which one depends on timing, so both are reported as what ended the context.
		if errors.Is(err, sql.ErrTxDone) && ctx.Err() != nil {
			err = ctx.Err()
		}
		return db.Wrap(err, "op", "database.InTx")
	}
	done = true
	return nil
}

// Atomic is [DB.InTx] under the name the domain's Transactor port uses, so *DB satisfies it.
func (db *DB) Atomic(ctx context.Context, fn func(ctx context.Context) error) error {
	return db.InTx(ctx, fn)
}
