package database_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const deleteOrder1 = `DELETE FROM "orders" WHERE "id" = $1 [1]`

func TestInTx_FnSucceeds_Commits(t *testing.T) {
	db, state, _ := newFakeDB(t)

	err := db.InTx(context.Background(), func(ctx context.Context) error {
		_, err := db.Exec(ctx, orders.Delete(), qb.M{"id": 1})
		return err
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	want := []string{"begin", "tx exec " + deleteOrder1, "commit"}
	if got := state.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestInTx_FnFails_RollsBackReturnsFnError(t *testing.T) {
	db, state, _ := newFakeDB(t)

	err := db.InTx(context.Background(), func(context.Context) error {
		return fault.New(errOrderNotFound)
	})

	if got := fault.CodeOf(err); got != errOrderNotFound {
		t.Errorf("CodeOf(InTx()) = %v, want fn's code %v", got, errOrderNotFound)
	}
	got := state.logged()
	if len(got) == 0 || got[len(got)-1] != "rollback" {
		t.Errorf("log = %q, want it to end with rollback", got)
	}
	for _, line := range got {
		if line == "commit" {
			t.Errorf("log = %q, want no commit", got)
		}
	}
}

func TestInTx_Panic_RollsBackAndRepanics(t *testing.T) {
	db, state, _ := newFakeDB(t)

	func() {
		defer func() {
			if got := recover(); got != "boom" {
				t.Errorf("recover() = %v, want boom", got)
			}
		}()
		_ = db.InTx(context.Background(), func(context.Context) error { panic("boom") })
	}()

	got := state.logged()
	if len(got) == 0 || got[len(got)-1] != "rollback" {
		t.Errorf("log = %q, want it to end with rollback", got)
	}
	if err := db.InTx(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Errorf("InTx() after a panic error = %v, want nil: the connection must be back in the pool", err)
	}
	got = state.logged()
	if got[len(got)-1] != "commit" {
		t.Errorf("log = %q, want the next transaction to commit", got)
	}
}

func TestInTx_OuterContext_NotInTransaction(t *testing.T) {
	db, state, _ := newFakeDB(t)
	outer := context.Background()

	err := db.InTx(outer, func(ctx context.Context) error {
		if _, err := db.Exec(outer, orders.Delete(), qb.M{"id": 1}); err != nil {
			return err
		}
		_, err := db.Exec(ctx, orders.Delete(), qb.M{"id": 1})
		return err
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	want := []string{"begin", "exec " + deleteOrder1, "tx exec " + deleteOrder1, "commit"}
	if got := state.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestInTx_ContextOfAnotherDB_Ignored(t *testing.T) {
	db1, state1, _ := newFakeDB(t)
	db2, state2, _ := newFakeDB(t)

	err := db1.InTx(context.Background(), func(ctx context.Context) error {
		_, err := db2.Exec(ctx, orders.Delete(), qb.M{"id": 1})
		return err
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	want := []string{"exec " + deleteOrder1}
	if got := state2.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("second database log = %q, want %q", got, want)
	}
	if got, want := state1.logged(), []string{"begin", "commit"}; !reflect.DeepEqual(got, want) {
		t.Errorf("first database log = %q, want %q", got, want)
	}
}

func TestInTx_Nested_JoinsOuter(t *testing.T) {
	db, state, _ := newFakeDB(t)

	err := db.InTx(context.Background(), func(ctx context.Context) error {
		return db.InTx(ctx, func(ctx2 context.Context) error {
			_, err := db.Exec(ctx2, orders.Delete(), qb.M{"id": 1})
			return err
		})
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	want := []string{"begin", "tx exec " + deleteOrder1, "commit"}
	if got := state.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want one begin and one commit: %q", got, want)
	}
}

func TestInTx_NestedFails_OuterRollsBack(t *testing.T) {
	db, state, _ := newFakeDB(t)

	err := db.InTx(context.Background(), func(ctx context.Context) error {
		_ = db.InTx(ctx, func(context.Context) error { return fault.New(errOrderNotFound) })
		return fault.New(errOrderNotFound)
	})

	if got := fault.CodeOf(err); got != errOrderNotFound {
		t.Errorf("CodeOf(InTx()) = %v, want %v", got, errOrderNotFound)
	}
	if got, want := state.logged(), []string{"begin", "rollback"}; !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestInTx_CommitFails_WrappedFault(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.commitErr = &engineError{kind: "busy"}

	err := db.InTx(context.Background(), func(context.Context) error { return nil })

	if !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("InTx() error = %v, want code ErrUnavailable", err)
	}
	if err != nil && !strings.Contains(err.Error(), "op=database.InTx") {
		t.Errorf("InTx() error = %q, want the op pair", err)
	}
}

func TestInTx_BeginFails_FnNotRun(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.beginErr = &engineError{kind: "busy"}
	ran := false

	err := db.InTx(context.Background(), func(context.Context) error {
		ran = true
		return nil
	})

	if !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("InTx() error = %v, want code ErrUnavailable", err)
	}
	if ran {
		t.Error("fn ran, want it not to run without a transaction")
	}
}

func TestInTx_RollbackFails_LogsAndReturnsFnError(t *testing.T) {
	db, state, buf := newFakeDB(t)
	state.rollbackErr = &engineError{kind: "busy"}

	err := db.InTx(context.Background(), func(context.Context) error {
		return fault.New(errOrderNotFound)
	})

	if got := fault.CodeOf(err); got != errOrderNotFound {
		t.Errorf("CodeOf(InTx()) = %v, want fn's code %v", got, errOrderNotFound)
	}
	if !hasLog(buf, "database.rollback.failed", "WARN") {
		t.Errorf("log = %s, want a WARN database.rollback.failed line", buf)
	}
}

// hasLog reports whether buf, one JSON object per line, has a line with the message and level.
func hasLog(buf *bytes.Buffer, msg, level string) bool {
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		if entry["msg"] == msg && entry["level"] == level {
			return true
		}
	}
	return false
}

func TestInTx_CanceledContext_ErrCanceled(t *testing.T) {
	db, state, _ := newFakeDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false

	err := db.InTx(ctx, func(context.Context) error {
		ran = true
		return nil
	})

	if !fault.Is(err, database.ErrCanceled) {
		t.Errorf("InTx() error = %v, want code ErrCanceled", err)
	}
	if ran {
		t.Error("fn ran, want it not to run on a canceled context")
	}
	if got := state.logged(); len(got) != 0 {
		t.Errorf("log = %q, want nothing", got)
	}
}

func TestAtomic_SatisfiesTransactor(t *testing.T) {
	db, state, _ := newFakeDB(t)
	var transactor interface {
		Atomic(context.Context, func(context.Context) error) error
	} = db

	err := transactor.Atomic(context.Background(), func(ctx context.Context) error {
		_, err := db.Exec(ctx, orders.Delete(), qb.M{"id": 1})
		return err
	})

	if err != nil {
		t.Fatalf("Atomic() error = %v", err)
	}
	want := []string{"begin", "tx exec " + deleteOrder1, "commit"}
	if got := state.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
}
