package database_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

func TestCodes_NumbersKindsMessages(t *testing.T) {
	tests := []struct {
		name        string
		giveCode    fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"ErrNotFound", database.ErrNotFound, 90401, fault.NotFound, "Record not found"},
		{"ErrUniqueViolation", database.ErrUniqueViolation, 90402, fault.AlreadyExists, "Record already exists"},
		{"ErrForeignKeyViolation", database.ErrForeignKeyViolation, 90403, fault.FailedPrecondition, "A related record is missing or still in use"},
		{"ErrConflict", database.ErrConflict, 90404, fault.Aborted, "The record changed since it was read"},
		{"ErrTimeout", database.ErrTimeout, 90405, fault.DeadlineExceeded, "The database did not answer in time"},
		{"ErrCanceled", database.ErrCanceled, 90406, fault.Canceled, "The database call was canceled"},
		{"ErrUnavailable", database.ErrUnavailable, 90407, fault.Unavailable, "The database is unavailable"},
		{"ErrQuery", database.ErrQuery, 90408, fault.Internal, "Database query failed"},
		{"ErrOpen", database.ErrOpen, 90409, fault.Internal, "Cannot open the database"},
		{"ErrMigrationFiles", database.ErrMigrationFiles, 90410, fault.InvalidArgument, "The migration files are invalid"},
		{"ErrMigrationChanged", database.ErrMigrationChanged, 90411, fault.FailedPrecondition, "An applied migration was changed or removed"},
		{"ErrMigrate", database.ErrMigrate, 90412, fault.Internal, "A migration failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.giveCode.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.giveCode.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.giveCode.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}

func TestNew_NilArgument_Panics(t *testing.T) {
	sqlDB := sql.OpenDB(&fakeConnector{state: &fakeState{}})
	t.Cleanup(func() { _ = sqlDB.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tests := []struct {
		name        string
		giveSQL     *sql.DB
		giveDialect database.Dialect
		giveLogger  *slog.Logger
	}{
		{"nil sql.DB", nil, fakeDialect{}, logger},
		{"nil dialect", sqlDB, nil, logger},
		{"nil logger", sqlDB, fakeDialect{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				got := recover()
				if msg, ok := got.(string); !ok || !strings.HasPrefix(msg, "database: ") {
					t.Errorf("panic = %#v, want a string starting with %q", got, "database: ")
				}
			}()
			database.New(tt.giveSQL, tt.giveDialect, tt.giveLogger)
		})
	}
}

func TestExec_RendersDialectPlaceholdersAndBindsByName(t *testing.T) {
	db, state, _ := newFakeDB(t)

	_, err := db.Exec(context.Background(), orders.Insert(),
		qb.M{"id": int64(1), "user_id": int64(7), "status": "new", "version": int64(1), "extra": "x"})
	if err != nil {
		t.Fatalf("Exec() error = %v", err)
	}

	want := []string{`exec INSERT INTO "orders" ("id", "user_id", "status", "version") VALUES ($1, $2, $3, $4) [1 7 new 1]`}
	if got := state.logged(); !reflect.DeepEqual(got, want) {
		t.Errorf("log = %q, want %q", got, want)
	}
}

func TestExec_MissingArgument_RunsNothing(t *testing.T) {
	db, state, _ := newFakeDB(t)

	_, err := db.Exec(context.Background(), orders.Insert(), qb.M{"id": int64(1), "user_id": int64(7), "version": int64(1)})

	if !fault.Is(err, database.ErrQuery) {
		t.Errorf("Exec() error = %v, want code ErrQuery", err)
	}
	if err != nil && !strings.Contains(err.Error(), "argument=status") {
		t.Errorf("Exec() error = %q, want it to name argument=status", err)
	}
	if got := state.logged(); len(got) != 0 {
		t.Errorf("log = %q, want nothing run", got)
	}
}

func TestQueryRow_MissingArgument_ScanReturnsFault(t *testing.T) {
	db, state, _ := newFakeDB(t)

	var id int64
	err := db.QueryRow(context.Background(), orders.Get(), nil).Scan(&id)

	if !fault.Is(err, database.ErrQuery) {
		t.Errorf("Scan() error = %v, want code ErrQuery", err)
	}
	if got := state.logged(); len(got) != 0 {
		t.Errorf("log = %q, want no query", got)
	}
}

func TestQueryRow_NoRows_WrapsToNotFound(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.columns = []string{"id"}

	var id int64
	err := db.QueryRow(context.Background(), orders.Get(), qb.M{"id": int64(1)}).Scan(&id)

	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("Scan() error = %v, want sql.ErrNoRows as it came", err)
	}
	w := db.Wrap(err, "op", "OrderSQLRepository.Find")
	if !fault.Is(w, database.ErrNotFound) || !fault.Is(w, fault.NotFound) {
		t.Errorf("Wrap() = %v, want ErrNotFound of kind NotFound", w)
	}
	if !strings.Contains(w.Error(), "op=OrderSQLRepository.Find") {
		t.Errorf("Wrap() = %q, want the op pair", w)
	}
}

func TestQueryRow_Found_Scans(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.columns = []string{"id"}
	state.rows = [][]driver.Value{{int64(42)}}

	var id int64
	if err := db.QueryRow(context.Background(), orders.Get(), qb.M{"id": int64(42)}).Scan(&id); err != nil {
		t.Fatalf("Scan() error = %v", err)
	}
	if id != 42 {
		t.Errorf("id = %d, want 42", id)
	}
}

func TestQuery_ReturnsRowsInOrder(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.columns = []string{"id"}
	state.rows = [][]driver.Value{{int64(1)}, {int64(2)}}

	rows, err := db.Query(context.Background(), orders.SelectByIndexAll("user_id"), qb.M{"user_id": 7})
	if err != nil {
		t.Fatalf("Query() error = %v", err)
	}
	defer rows.Close()

	var got []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("Scan() error = %v", err)
		}
		got = append(got, id)
	}
	if want := []int64{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("ids = %v, want %v", got, want)
	}
}

func TestQuery_MissingArgument_RunsNothing(t *testing.T) {
	db, state, _ := newFakeDB(t)

	_, err := db.Query(context.Background(), orders.SelectByIndexAll("user_id"), qb.M{})

	if !fault.Is(err, database.ErrQuery) {
		t.Errorf("Query() error = %v, want code ErrQuery", err)
	}
	if got := state.logged(); len(got) != 0 {
		t.Errorf("log = %q, want nothing run", got)
	}
}

func TestUpdateVersioned_NoRowChanged_Conflict(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.rowsAffected = 0

	err := db.UpdateVersioned(context.Background(), orders.UpdateVersioned("version"),
		qb.M{"id": int64(1), "user_id": int64(7), "status": "paid", "version": int64(1)})

	if !fault.Is(err, database.ErrConflict) || !fault.Is(err, fault.Aborted) {
		t.Errorf("UpdateVersioned() error = %v, want ErrConflict of kind Aborted", err)
	}
}

func TestUpdateVersioned_OneRowChanged_Nil(t *testing.T) {
	db, _, _ := newFakeDB(t)

	err := db.UpdateVersioned(context.Background(), orders.UpdateVersioned("version"),
		qb.M{"id": int64(1), "user_id": int64(7), "status": "paid", "version": int64(1)})

	if err != nil {
		t.Errorf("UpdateVersioned() error = %v, want nil", err)
	}
}

func TestUpdateVersioned_ExecFails_EngineErrorAsItCame(t *testing.T) {
	db, state, _ := newFakeDB(t)
	state.execErr = &engineError{kind: "busy"}

	err := db.UpdateVersioned(context.Background(), orders.UpdateVersioned("version"),
		qb.M{"id": int64(1), "user_id": int64(7), "status": "paid", "version": int64(1)})

	var ee *engineError
	if !errors.As(err, &ee) {
		t.Errorf("UpdateVersioned() error = %v, want the engine's error for Wrap to classify", err)
	}
}

func TestPing_Fails_Fault(t *testing.T) {
	db, _ := newDB(t, failingConnector{err: &engineError{kind: "busy"}}, fakeDialect{})

	err := db.Ping(context.Background())

	if !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("Ping() error = %v, want code ErrUnavailable", err)
	}
}

func TestPing_Reachable_Nil(t *testing.T) {
	db, _, _ := newFakeDB(t)

	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping() error = %v, want nil", err)
	}
}
