//go:build integration

package postgres_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// PostgreSQL runs nothing more in a transaction after a failed statement, so a use case that ignores
// the failure finds out at the commit, with nothing kept.
func TestInTx_SwallowedStatementError_CommitFailsNothingKept(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	ctx := t.Context()
	org := qb.M{"id": 1, "name": "o1"}

	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), org); err != nil {
			return db.Wrap(err)
		}
		// The ignored error is the behaviour under test: the failed statement aborts the transaction.
		_, _ = db.Exec(ctx, orgs.Insert(), org)
		return nil
	})

	if !fault.Is(err, database.ErrQuery) {
		t.Errorf("InTx() error = %v, want ErrQuery", err)
	}
	if got := db.Wrap(db.QueryRow(ctx, orgs.Get(), qb.M{"id": 1}).Scan(new(int), new(*string))); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("org 1 after the failed commit: %v, want ErrNotFound", got)
	}
}

func TestInTx_Error_RollsBackEverything(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	ctx := t.Context()

	err := db.InTx(ctx, func(ctx context.Context) error {
		if _, err := db.Exec(ctx, orgs.Insert(), qb.M{"id": 1, "name": "o1"}); err != nil {
			return db.Wrap(err)
		}
		return fault.New(errTest)
	})

	if !fault.Is(err, errTest) {
		t.Errorf("InTx() error = %v, want errTest", err)
	}
	if got := db.Wrap(db.QueryRow(ctx, orgs.Get(), qb.M{"id": 1}).Scan(new(int), new(*string))); !fault.Is(got, database.ErrNotFound) {
		t.Errorf("org 1 after rollback: %v, want ErrNotFound", got)
	}
}

// Transactions that read a row FOR UPDATE and write it queue on the row lock: none fails, none loses
// an update.
func TestInTx_ConcurrentSelectForUpdate_AllCommit(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	mustExec(t, db, "INSERT INTO counter (id, n) VALUES (1, 0)")
	ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
	defer cancel()
	read := qb.Raw("SELECT n FROM counter WHERE id = 1 FOR UPDATE")
	write := qb.Raw("UPDATE counter SET n = :n WHERE id = 1")
	const workers, rounds = 8, 25

	// Goroutines report on a channel: a goroutine other than the test's must not end the test.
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

// A statement the context cuts short is a timeout, and the rollback that follows is not a warning:
// the server already ended the transaction when pgx canceled the query.
func TestInTx_ContextExpiresMidStatement_TimeoutPoolRecovers(t *testing.T) {
	t.Parallel()
	db, logs, _ := openTemp(t, 10)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	err := db.InTx(ctx, func(ctx context.Context) error {
		_, err := db.Exec(ctx, qb.Raw("SELECT pg_sleep(1)"), nil)
		return db.Wrap(err)
	})

	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("InTx() error = %v, want ErrTimeout", err)
	}
	if strings.Contains(logs.String(), "database.rollback.failed") {
		t.Errorf("logs = %s, want no database.rollback.failed", logs)
	}
	pingCtx, pingCancel := context.WithTimeout(t.Context(), callTimeout)
	defer pingCancel()
	if err := db.Ping(pingCtx); err != nil {
		t.Errorf("Ping() after the timeout = %v, want nil", err)
	}
}

func TestRaw_UpsertReturning(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	ctx := t.Context()
	upsert := qb.Raw(`INSERT INTO orgs (id, name) VALUES (:id, :name) ON CONFLICT (id) DO UPDATE SET name = excluded.name RETURNING name`)

	for _, want := range []string{"a", "b"} {
		var got string
		if err := db.QueryRow(ctx, upsert, qb.M{"id": 1, "name": want}).Scan(&got); err != nil || got != want {
			t.Errorf("upsert with name %q returned %q, %v", want, got, err)
		}
	}

	var n int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM orgs"), nil).Scan(&n); err != nil || n != 1 {
		t.Errorf("count(orgs) = %d, %v, want 1", n, err)
	}
}

// ::bigint is a cast, not a parameter named bigint; a parameter used twice is bound once.
func TestRaw_OptionalFilterWithCast(t *testing.T) {
	t.Parallel()
	db, _ := openSchema(t)
	ctx := t.Context()
	mustExec(t, db, `INSERT INTO orgs (id, name) VALUES (1, 'o1'), (2, 'o2')`)
	mustExec(t, db, `INSERT INTO users (id, org_id, email, version) VALUES (1, 1, 'a@x.com', 1), (2, 2, 'b@x.com', 1)`)
	count := qb.Raw(`SELECT count(*) FROM users WHERE (:org::bigint IS NULL OR org_id = :org)`)

	tests := []struct {
		name string
		give any
		want int
	}{
		{name: "no filter", give: nil, want: 2},
		{name: "one org", give: 1, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got int
			if err := db.QueryRow(ctx, count, qb.M{"org": tt.give}).Scan(&got); err != nil || got != tt.want {
				t.Errorf("count = %d, %v, want %d", got, err, tt.want)
			}
		})
	}
}
