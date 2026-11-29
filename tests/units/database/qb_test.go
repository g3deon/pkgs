package database_test

import (
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/database/qb"
)

var (
	orders = qb.NewTable(&qb.TableMetadata{
		Name:       "orders",
		Columns:    []string{"id", "user_id", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "user_id", Columns: []string{"user_id"}}},
	})

	members = qb.NewTable(&qb.TableMetadata{
		Name:       "members",
		Columns:    []string{"org_id", "user_id", "role", "version"},
		PrimaryKey: []string{"org_id", "user_id"},
		Indexes:    []qb.Index{{Name: "org_id", Columns: []string{"org_id"}}},
	})

	question = func(int) string { return "?" }
	dollar   = func(n int) string { return "$" + strconv.Itoa(n) }
)

const wantInsertOrder = `INSERT INTO "orders" ("id", "user_id", "status", "version") VALUES (?, ?, ?, ?)`

func TestTable_Statements(t *testing.T) {
	tests := []struct {
		name      string
		giveStmt  *qb.Statement
		wantSQL   string
		wantNames []string
	}{
		{"insert", orders.Insert(), wantInsertOrder, []string{"id", "user_id", "status", "version"}},
		{"get", orders.Get(), `SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "id" = ?`, []string{"id"}},
		{
			"update versioned", orders.UpdateVersioned("version"),
			`UPDATE "orders" SET "user_id" = ?, "status" = ?, "version" = "version" + 1 WHERE "id" = ? AND "version" = ?`,
			[]string{"user_id", "status", "id", "version"},
		},
		{"delete", orders.Delete(), `DELETE FROM "orders" WHERE "id" = ?`, []string{"id"}},
		{
			"select by index", orders.SelectByIndexAll("user_id"),
			`SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "user_id" = ? ORDER BY "id" DESC`,
			[]string{"user_id"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.giveStmt.SQL(question); got != tt.wantSQL {
				t.Errorf("SQL() = %s, want %s", got, tt.wantSQL)
			}
			if got := tt.giveStmt.Names(); !reflect.DeepEqual(got, tt.wantNames) {
				t.Errorf("Names() = %v, want %v", got, tt.wantNames)
			}
		})
	}
}

func TestTable_CompositeKey_JoinsAndOrdersByEveryColumn(t *testing.T) {
	tests := []struct {
		name      string
		giveStmt  *qb.Statement
		wantSQL   string
		wantNames []string
	}{
		{
			"get", members.Get(),
			`SELECT "org_id", "user_id", "role", "version" FROM "members" WHERE "org_id" = ? AND "user_id" = ?`,
			[]string{"org_id", "user_id"},
		},
		{
			"update versioned", members.UpdateVersioned("version"),
			`UPDATE "members" SET "role" = ?, "version" = "version" + 1 WHERE "org_id" = ? AND "user_id" = ? AND "version" = ?`,
			[]string{"role", "org_id", "user_id", "version"},
		},
		{
			"select by index", members.SelectByIndexAll("org_id"),
			`SELECT "org_id", "user_id", "role", "version" FROM "members" WHERE "org_id" = ? ORDER BY "org_id" DESC, "user_id" DESC`,
			[]string{"org_id"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.giveStmt.SQL(question); got != tt.wantSQL {
				t.Errorf("SQL() = %s, want %s", got, tt.wantSQL)
			}
			if got := tt.giveStmt.Names(); !reflect.DeepEqual(got, tt.wantNames) {
				t.Errorf("Names() = %v, want %v", got, tt.wantNames)
			}
		})
	}
}

func TestStatement_DollarPlaceholders_NumberedInOrder(t *testing.T) {
	want := `INSERT INTO "orders" ("id", "user_id", "status", "version") VALUES ($1, $2, $3, $4)`
	if got := orders.Insert().SQL(dollar); got != want {
		t.Errorf("SQL(dollar) = %s, want %s", got, want)
	}
}

// mustPanic fails the test when f returns normally or panics with anything but a string that starts
// with "qb: ", the prefix every qb panic carries.
func mustPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		got := recover()
		if got == nil {
			t.Error("did not panic")
			return
		}
		msg, ok := got.(string)
		if !ok || !strings.HasPrefix(msg, "qb: ") {
			t.Errorf("panic = %#v, want a string starting with %q", got, "qb: ")
		}
	}()
	f()
}

func TestNewTable_Invalid_Panics(t *testing.T) {
	cols := []string{"id", "user_id"}
	tests := []struct {
		name         string
		giveMetadata qb.TableMetadata
	}{
		{"empty name", qb.TableMetadata{Columns: cols}},
		{"no columns", qb.TableMetadata{Name: "orders"}},
		{"repeated column", qb.TableMetadata{Name: "orders", Columns: []string{"id", "id"}}},
		{"key column missing", qb.TableMetadata{Name: "orders", Columns: cols, PrimaryKey: []string{"missing"}}},
		{"repeated key column", qb.TableMetadata{Name: "orders", Columns: cols, PrimaryKey: []string{"id", "id"}}},
		{"index column missing", qb.TableMetadata{Name: "orders", Columns: cols, Indexes: []qb.Index{{Name: "a", Columns: []string{"missing"}}}}},
		{"repeated index name", qb.TableMetadata{Name: "orders", Columns: cols, Indexes: []qb.Index{
			{Name: "a", Columns: []string{"id"}}, {Name: "a", Columns: []string{"user_id"}},
		}}},
		{"index without columns", qb.TableMetadata{Name: "orders", Columns: cols, Indexes: []qb.Index{{Name: "a"}}}},
		{"repeated index column", qb.TableMetadata{Name: "orders", Columns: cols, Indexes: []qb.Index{{Name: "a", Columns: []string{"id", "id"}}}}},
		{"empty index name", qb.TableMetadata{Name: "orders", Columns: cols, Indexes: []qb.Index{{Columns: []string{"id"}}}}},
		{"column not an identifier", qb.TableMetadata{Name: "orders", Columns: []string{"UserID"}}},
		{"table name injection", qb.TableMetadata{Name: `orders"; drop`, Columns: cols}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustPanic(t, func() { qb.NewTable(&tt.giveMetadata) })
		})
	}
}

func TestBuilders_Misuse_Panics(t *testing.T) {
	keyless := qb.NewTable(&qb.TableMetadata{
		Name:    "events",
		Columns: []string{"id", "version"},
		Indexes: []qb.Index{{Name: "id", Columns: []string{"id"}}},
	})
	tests := []struct {
		name      string
		giveBuild func()
	}{
		{"get without key", func() { keyless.Get() }},
		{"delete without key", func() { keyless.Delete() }},
		{"update without key", func() { keyless.UpdateVersioned("version") }},
		{"select by index without key", func() { keyless.SelectByIndexAll("id") }},
		{"version column missing", func() { orders.UpdateVersioned("missing") }},
		{"version column in the key", func() { orders.UpdateVersioned("id") }},
		{"unknown index", func() { orders.SelectByIndexAll("status") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustPanic(t, tt.giveBuild)
		})
	}
}

func TestStatement_SharedAcrossGoroutines_SameResult(t *testing.T) {
	stmt := orders.UpdateVersioned("version")
	wantSQL, wantNames := stmt.SQL(dollar), append([]string(nil), stmt.Names()...)

	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			for range 100 {
				if got := stmt.SQL(dollar); got != wantSQL {
					t.Errorf("SQL() = %s, want %s", got, wantSQL)
					return
				}
				if got := stmt.Names(); !reflect.DeepEqual(got, wantNames) {
					t.Errorf("Names() = %v, want %v", got, wantNames)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestNewTable_CallerMutatesMetadata_TableUnchanged(t *testing.T) {
	md := &qb.TableMetadata{
		Name:       "orders",
		Columns:    []string{"id", "user_id", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "user_id", Columns: []string{"user_id"}}},
	}
	tbl := qb.NewTable(md)

	md.Columns[1] = "changed"
	md.PrimaryKey[0] = "changed"
	md.Indexes[0].Columns[0] = "changed"
	md.Name = "x"

	if got := tbl.Insert().SQL(question); got != wantInsertOrder {
		t.Errorf("Insert().SQL() = %s, want %s", got, wantInsertOrder)
	}
	wantGet := `SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "id" = ?`
	if got := tbl.Get().SQL(question); got != wantGet {
		t.Errorf("Get().SQL() = %s, want %s", got, wantGet)
	}
	wantList := `SELECT "id", "user_id", "status", "version" FROM "orders" WHERE "user_id" = ? ORDER BY "id" DESC`
	if got := tbl.SelectByIndexAll("user_id").SQL(question); got != wantList {
		t.Errorf("SelectByIndexAll().SQL() = %s, want %s", got, wantList)
	}
}
