//go:build integration

package turso_test

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/turso"
	"go.g3deon.com/pkgs/fault"
)

// Transactions that read and then write must queue, not fail with "database snapshot is stale" (what
// the driver's plain BEGIN gives: 27 of 200 here): the engine takes the write lock when one begins.
func TestInTx_ConcurrentReadThenWrite_AllCommit(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	mustExec(t, db, "CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)")
	mustExec(t, db, "INSERT INTO counter (id, n) VALUES (1, 0)")
	read := qb.Raw("SELECT n FROM counter WHERE id = 1")
	write := qb.Raw("UPDATE counter SET n = :n WHERE id = 1")
	const workers, rounds = 8, 25

	errs := make(chan error, workers*rounds)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for range rounds {
				errs <- db.InTx(ctx, func(ctx context.Context) error {
					var n int
					if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil {
						return db.Wrap(err)
					}
					_, err := db.Exec(ctx, write, qb.M{"n": n + 1})
					return db.Wrap(err)
				})
			}
		})
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Errorf("InTx() error = %v", err)
		}
	}
	var n int
	if err := db.QueryRow(ctx, read, nil).Scan(&n); err != nil || n != workers*rounds {
		t.Errorf("n = %d, %v, want %d", n, err, workers*rounds)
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
	if got := db.Wrap(db.QueryRow(ctx, orgs.Get(), qb.M{"id": 1}).Scan(new(int))); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("org 1 after rollback: %v, want ErrNotFound", got)
	}
}

// The driver leaves a transaction open on its connection when COMMIT fails (a deferred foreign key):
// the engine rolls it back, so the connection the pool reuses starts clean. One connection is used
// again and again, one after another, so a leftover transaction would show at once.
func TestInTx_FailedCommit_ConnectionLeftClean(t *testing.T) {
	db := openSchema(t)
	ctx := context.Background()

	err := db.InTx(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, qb.Raw("INSERT INTO invites (id, org_id) VALUES (1, 99)"), nil)
		return db.Wrap(err)
	})
	if err == nil {
		t.Fatal("InTx() = nil, want the deferred foreign key to fail at COMMIT")
	}

	for i := range 20 {
		var n int
		if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM invites"), nil).Scan(&n); err != nil || n != 0 {
			t.Fatalf("round %d: count(*) FROM invites = %d, %v, want 0", i, n, err)
		}
		err := db.InTx(ctx, func(ctx context.Context) error {
			_, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": i + 1})
			return db.Wrap(err)
		})
		if err != nil {
			t.Fatalf("round %d: InTx() error = %v", i, err)
		}
	}
}

// database/sql throws away a transaction's connection when its context ends, unless the driver's
// connection can reset itself and say it is valid. The pool holds one connection after Open: losing it
// would release the file's lock, and another process could take the file from under the service.
func TestInTx_ContextEndsInside_FileStaysLocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.db")
	db, err := turso.Open(context.Background(), turso.Config{Path: path}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	err = db.InTx(ctx, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})

	if err == nil {
		t.Fatal("InTx() = nil, want the context's error")
	}
	if code, output := runChild(t, roleOpenHeld, path); code != 0 {
		t.Errorf("child exit code = %d, want 0 (the file is still held after the context ended); output:\n%s", code, output)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping() after the context ended: %v", err)
	}
}

// A ROLLBACK that fails leaves no way to know the connection is outside a transaction, so it must not
// go back to the pool. The only failing ROLLBACK a test can cause is one with no transaction to end:
// fn ends it itself, so COMMIT and the ROLLBACK after it both fail, and the pool throws the connection
// away. With one connection in the pool, that releases the file's lock.
func TestInTx_RollbackFails_ConnectionDiscarded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.db")
	db, err := turso.Open(context.Background(), turso.Config{Path: path}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()
	if code, output := runChild(t, roleOpenHeld, path); code != 0 {
		t.Fatalf("child exit code = %d before the test starts, want 0 (the file is held); output:\n%s", code, output)
	}

	err = db.InTx(context.Background(), func(ctx context.Context) error {
		_, err := db.Exec(ctx, qb.Raw("ROLLBACK"), nil)
		return db.Wrap(err)
	})

	if err == nil {
		t.Fatal("InTx() = nil, want COMMIT to fail with no transaction left")
	}
	if code, output := runChild(t, roleOpenHeld, path); code == 0 {
		t.Errorf("child could not open the file after the failed rollback, want the connection discarded; output:\n%s", output)
	}
	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping() after the discard: %v", err)
	}
}
