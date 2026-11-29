package database_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// guardDialect is a dialect that asks to be called around each migration file, and records when it is.
type guardDialect struct {
	fakeDialect
	state                         *fakeState
	beforeErr, checkErr, afterErr error
}

func (g guardDialect) hook(name string, err error) error {
	g.state.mu.Lock()
	defer g.state.mu.Unlock()
	g.state.record("%s", name)
	return err
}

func (g guardDialect) BeforeMigration(context.Context, *sql.Conn) error {
	return g.hook("before", g.beforeErr)
}

func (g guardDialect) CheckMigration(context.Context, *sql.Tx) error {
	return g.hook("check", g.checkErr)
}

func (g guardDialect) AfterMigration(context.Context, *sql.Conn) error {
	return g.hook("after", g.afterErr)
}

func newGuardedDB(t *testing.T, g guardDialect) *database.DB {
	t.Helper()
	db, _ := newDB(t, &fakeConnector{state: g.state}, g)
	return db
}

// steps reduces a log to what happened in what order: the two statements inside the transaction are
// "tx exec", the history's creation and read are "exec" and "query".
func steps(log []string) []string {
	out := make([]string, len(log))
	for i, line := range log {
		switch {
		case strings.HasPrefix(line, "tx exec"):
			out[i] = "tx exec"
		case strings.HasPrefix(line, "exec"):
			out[i] = "exec"
		case strings.HasPrefix(line, "query"):
			out[i] = "query"
		default:
			out[i] = line
		}
	}
	return out
}

var oneFile = fstest.MapFS{"0001_orders.up.sql": file("CREATE TABLE orders (id INTEGER PRIMARY KEY);")}

func TestMigrate_Guard_HooksAroundTheFile(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db := newGuardedDB(t, guardDialect{state: state})

	err := database.Migrate(context.Background(), db, oneFile)

	if err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	want := []string{"exec", "query", "before", "begin", "tx exec", "tx exec", "check", "commit", "after"}
	if got := steps(state.logged()); !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

func TestMigrate_Guard_CheckFails_RollsBackAndRunsAfter(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db := newGuardedDB(t, guardDialect{state: state, checkErr: fault.New(database.ErrMigrate, "table", "children")})

	err := database.Migrate(context.Background(), db, oneFile)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	for _, want := range []string{"version=1", "table=children"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() error = %q, want it to contain %q", err, want)
		}
	}
	want := []string{"exec", "query", "before", "begin", "tx exec", "tx exec", "check", "rollback", "after"}
	if got := steps(state.logged()); !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

func TestMigrate_Guard_BeforeFails_RunsNoFileButRunsAfter(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db := newGuardedDB(t, guardDialect{state: state, beforeErr: errors.New("pragma refused")})

	err := database.Migrate(context.Background(), db, oneFile)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	want := []string{"exec", "query", "before", "after"}
	if got := steps(state.logged()); !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

func TestMigrate_Guard_AfterFails_IsReported(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db := newGuardedDB(t, guardDialect{state: state, afterErr: errors.New("pragma refused")})

	err := database.Migrate(context.Background(), db, oneFile)

	if !fault.Is(err, database.ErrMigrate) {
		t.Errorf("Migrate() error = %v, want ErrMigrate", err)
	}
}

// A timeout in the middle of a file is both: the migration failed, and the database did not answer in
// time, so a caller that retries on timeouts can tell.
func TestMigrate_FileTimesOut_IsMigrateAndTimeout(t *testing.T) {
	tests := []struct {
		name    string
		guarded bool
	}{
		{"plain engine", false},
		{"engine with a guard", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := &fakeState{rowsAffected: 1, execErr: context.DeadlineExceeded, execErrFor: "CREATE TABLE orders"}
			var db *database.DB
			if tt.guarded {
				db = newGuardedDB(t, guardDialect{state: state})
			} else {
				db, _ = newDB(t, &fakeConnector{state: state}, fakeDialect{})
			}

			err := database.Migrate(context.Background(), db, oneFile)

			if !fault.Is(err, database.ErrMigrate) || !fault.Is(err, database.ErrTimeout) {
				t.Errorf("Migrate() error = %v, want ErrMigrate and ErrTimeout", err)
			}
		})
	}
}
