package database_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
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

func newGuardedDB(t *testing.T, g guardDialect) (*database.DB, *bytes.Buffer) {
	t.Helper()
	return newDB(t, &fakeConnector{state: g.state}, g)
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
	db, _ := newGuardedDB(t, guardDialect{state: state})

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
	db, _ := newGuardedDB(t, guardDialect{state: state, checkErr: fault.New(database.ErrMigrate, "table", "children")})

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
	db, _ := newGuardedDB(t, guardDialect{state: state, beforeErr: errors.New("pragma refused")})

	err := database.Migrate(context.Background(), db, oneFile)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	want := []string{"exec", "query", "before", "after"}
	if got := steps(state.logged()); !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %q, want %q", got, want)
	}
}

// The file is applied and committed by then: reporting a failure would invite a rerun of a migration
// that is recorded, so the failure is a warning, and the connection is discarded.
func TestMigrate_Guard_AfterFails_WarnsAndStaysApplied(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db, logs := newGuardedDB(t, guardDialect{state: state, afterErr: errors.New("pragma refused")})

	err := database.Migrate(context.Background(), db, oneFile)

	if err != nil {
		t.Errorf("Migrate() error = %v, want nil: the file is applied", err)
	}
	var warned, applied bool
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry struct {
			Msg     string `json:"msg"`
			Level   string `json:"level"`
			Version int    `json:"version"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		switch entry.Msg {
		case "database.migration.restoreFailed":
			warned = entry.Level == "WARN" && entry.Version == 1
		case "database.migration.applied":
			applied = true
		}
	}
	if !warned || !applied {
		t.Errorf("log = %s, want a WARN database.migration.restoreFailed with version 1 and database.migration.applied", logs)
	}
}

// A timeout while the guard checks the file is a timeout too.
func TestMigrate_Guard_CheckTimesOut_IsMigrateAndTimeout(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db, _ := newGuardedDB(t, guardDialect{state: state, checkErr: context.DeadlineExceeded})

	err := database.Migrate(context.Background(), db, oneFile)

	if !fault.Is(err, database.ErrMigrate) || !fault.Is(err, database.ErrTimeout) {
		t.Errorf("Migrate() error = %v, want ErrMigrate and ErrTimeout", err)
	}
}

// Inside a transaction the file would join it and the guard could not turn foreign keys off, so a
// migration there is refused before anything is read.
func TestMigrate_InsideTransaction_Refused(t *testing.T) {
	state := &fakeState{rowsAffected: 1}
	db, _ := newGuardedDB(t, guardDialect{state: state})

	var migrateErr, statusErr error
	_ = db.InTx(context.Background(), func(ctx context.Context) error {
		migrateErr = database.Migrate(ctx, db, oneFile)
		_, statusErr = database.MigrationStatus(ctx, db, oneFile)
		return errors.New("roll back")
	})

	for name, err := range map[string]error{"Migrate": migrateErr, "MigrationStatus": statusErr} {
		if !fault.Is(err, database.ErrMigrate) || !strings.Contains(err.Error(), "reason=inside a transaction") {
			t.Errorf("%s() error = %v, want ErrMigrate with the reason", name, err)
		}
	}
	if got, want := state.logged(), []string{"begin", "rollback"}; !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q: nothing read or applied", got, want)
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
				db, _ = newGuardedDB(t, guardDialect{state: state})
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

// A history table that cannot be created is a failed migration, whatever the engine said, so the
// second of two first migrators fails as Migrate's doc promises; the engine's code stays in the chain.
func TestMigrate_HistoryCreationFails_IsMigrate(t *testing.T) {
	state := &fakeState{execErr: &engineError{kind: "unique", key: "pg_type.typname"}, execErrFor: "CREATE TABLE IF NOT EXISTS schema_migrations"}
	db, _ := newDB(t, &fakeConnector{state: state}, fakeDialect{})

	err := database.Migrate(context.Background(), db, oneFile)

	if got := fault.CodeOf(err); got != database.ErrMigrate {
		t.Errorf("CodeOf(Migrate()) = %v, want ErrMigrate", got)
	}
	if !fault.Is(err, database.ErrUniqueViolation) {
		t.Errorf("Migrate() error = %v, want the engine's ErrUniqueViolation kept in the chain", err)
	}
	if _, err := database.MigrationStatus(context.Background(), db, oneFile); fault.CodeOf(err) != database.ErrMigrate {
		t.Errorf("CodeOf(MigrationStatus()) = %v, want ErrMigrate", fault.CodeOf(err))
	}
}
