//go:build integration

package libsql_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

func TestInTx_Commit_Persists(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	err := db.InTx(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1})
		return db.Wrap(err)
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	if n := count(t, db, "orgs"); n != 1 {
		t.Errorf("count(orgs) = %d, want 1", n)
	}
}

func TestInTx_Error_RollsBackEverything(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1}); err != nil {
			return db.Wrap(err)
		}
		return fault.New(errTest)
	})

	if !fault.Is(err, errTest) {
		t.Errorf("InTx() error = %v, want errTest", err)
	}
	if n := count(t, db, "orgs"); n != 0 {
		t.Errorf("count(orgs) = %d after the rollback, want 0", n)
	}
}

// A transaction is only visible to the connection that holds it until it commits.
func TestInTx_Uncommitted_InvisibleOutside(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1}); err != nil {
			return db.Wrap(err)
		}
		if n := count(t, db, "orgs"); n != 0 {
			t.Errorf("a call outside the transaction saw %d rows, want 0", n)
		}
		var inside int
		if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM orgs"), nil).Scan(&inside); err != nil || inside != 1 {
			t.Errorf("a call in the transaction saw %d rows, %v, want 1", inside, err)
		}
		return nil
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
}

// After a failed statement the server may already have ended the transaction, and the rollback database
// then runs finds none: the engine must not report that as a failed rollback.
func TestInTx_FailedStatement_RollsBackWithoutWarning(t *testing.T) {
	db, logs := openTemp(t)
	mustExec(t, db, tables)
	logs.Reset()
	ctx := context.Background()

	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1}); err != nil {
			return db.Wrap(err)
		}
		_, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1})
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Errorf("InTx() error = %v, want ErrUniqueViolation", err)
	}
	if strings.Contains(logs.String(), "database.rollback.failed") {
		t.Errorf("log %q has a rollback warning", logs.String())
	}
	if n := count(t, db, "orgs"); n != 0 {
		t.Errorf("count(orgs) = %d after the rollback, want 0", n)
	}
	// The connection the failed transaction used is still good.
	var one int
	if err := db.QueryRow(ctx, qb.Raw("SELECT 1"), nil).Scan(&one); err != nil || one != 1 {
		t.Errorf("SELECT 1 after it = %d, %v", one, err)
	}
}

// Two transactions read the same value and both want to write: sqld lets the first write and commit, and
// tells the other, at its write, that the database is locked (its snapshot is stale). The engine
// classifies it and leaves the retry to the caller.
func TestInTx_ConcurrentWriters_OneSucceedsOneBusy(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO counter (id, n) VALUES (1, 0)")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	read := qb.Raw("SELECT n FROM counter WHERE id = 1")
	write := qb.Raw("UPDATE counter SET n = :n WHERE id = 1")

	bothRead := make(chan struct{}, 2)
	proceed := make(chan struct{})
	winnerWrote := make(chan struct{})
	winner, loser := make(chan error, 1), make(chan error, 1)

	go func() {
		winner <- db.InTx(ctx, func(ctx context.Context) error {
			var n int
			if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil {
				return db.Wrap(err)
			}
			bothRead <- struct{}{}
			<-proceed
			if _, err := db.Exec(ctx, write, qb.M{"n": n + 1}); err != nil {
				return db.Wrap(err)
			}
			close(winnerWrote)
			// The other one's write is attempted while this one holds the lock, and ends when this commits.
			time.Sleep(300 * time.Millisecond)
			return nil
		})
	}()
	go func() {
		loser <- db.InTx(ctx, func(ctx context.Context) error {
			var n int
			if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil {
				return db.Wrap(err)
			}
			bothRead <- struct{}{}
			<-proceed
			<-winnerWrote
			_, err := db.Exec(ctx, write, qb.M{"n": n + 1})
			return db.Wrap(err)
		})
	}()
	for range 2 {
		select {
		case <-bothRead:
		case err := <-winner:
			t.Fatalf("the first writer ended before both had read: %v", err)
		case err := <-loser:
			t.Fatalf("the second writer ended before both had read: %v", err)
		case <-ctx.Done():
			t.Fatal("the transactions did not both read")
		}
	}
	close(proceed)

	loserErr := <-loser
	winnerErr := <-winner

	if winnerErr != nil {
		t.Errorf("the first writer's InTx() error = %v, want nil", winnerErr)
	}
	if !fault.Is(loserErr, database.ErrUnavailable) {
		t.Errorf("the second writer's InTx() error = %v, want ErrUnavailable (database is locked)", loserErr)
	}
	if line := logLine(loserErr); !strings.Contains(line, "database is locked") {
		t.Errorf("log line %q, want sqld's own words, database is locked", line)
	}
	var n int
	if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil || n != 1 {
		t.Errorf("n = %d, %v, want 1: exactly one of the writes", n, err)
	}
}

// sqld ends a transaction that holds the write lock past its limit (5 seconds) once another writer is
// waiting for it, and rolls it back. The engine says so as a timeout, which the caller may retry with a
// shorter transaction; a transaction nobody waits for is left alone.
func TestInTx_HeldWhileAnotherWaits_ErrTimeout(t *testing.T) {
	db := openSchema(t)
	mustExec(t, db, "INSERT INTO counter (id, n) VALUES (1, 0)")
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	held := make(chan struct{})
	waiterDone := make(chan error, 1)

	go func() {
		<-held
		// An autocommit write waits for the holder, and gets the lock when the server ends the holder's
		// transaction.
		_, err := db.Exec(ctx, qb.Raw("UPDATE counter SET n = 2 WHERE id = 1"), nil)
		waiterDone <- db.Wrap(err)
	}()
	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, qb.Raw("UPDATE counter SET n = 1 WHERE id = 1"), nil); err != nil {
			return db.Wrap(err)
		}
		close(held)
		select {
		case werr := <-waiterDone:
			if werr != nil {
				t.Errorf("the waiting write's error = %v, want it to get the lock", werr)
			}
		case <-ctx.Done():
		}
		return nil
	})

	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("InTx() error = %v, want ErrTimeout", err)
	}
	var n int
	if err := db.QueryRow(ctx, qb.Raw("SELECT n FROM counter WHERE id = 1"), nil).Scan(&n); err != nil || n != 2 {
		t.Errorf("n = %d, %v, want 2: the holder rolled back and the waiter wrote", n, err)
	}
}
