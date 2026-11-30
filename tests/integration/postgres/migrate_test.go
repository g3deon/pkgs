//go:build integration

package postgres_test

import (
	"context"
	"reflect"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const (
	createOrders = "CREATE TABLE orders (id BIGINT PRIMARY KEY);"
	addStatus    = "ALTER TABLE orders ADD COLUMN status TEXT;"
)

func migration(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

// scanOne runs a query that returns one value and scans it into dest.
func scanOne(t *testing.T, db *database.DB, sql string, dest any) {
	t.Helper()
	if err := db.QueryRow(t.Context(), qb.Raw(sql), nil).Scan(dest); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
}

// historyVersions are the versions schema_migrations records, in order.
func historyVersions(t *testing.T, db *database.DB) []int {
	t.Helper()
	rows, err := db.Query(t.Context(), qb.Raw("SELECT version FROM schema_migrations ORDER BY version"), nil)
	if err != nil {
		t.Fatalf("reading the history: %v", db.Wrap(err))
	}
	defer rows.Close()
	var versions []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scanning the history: %v", err)
		}
		versions = append(versions, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("reading the history: %v", db.Wrap(err))
	}
	return versions
}

func TestMigrate_AppliesInOrderOnce(t *testing.T) {
	t.Parallel()
	db, _, _ := openTemp(t, 10)
	ctx := t.Context()
	files := fstest.MapFS{"0001_orders.up.sql": migration(createOrders), "0002_status.up.sql": migration(addStatus)}

	first := database.Migrate(ctx, db, files)
	second := database.Migrate(ctx, db, files)

	if first != nil || second != nil {
		t.Fatalf("Migrate() twice = %v, %v, want nil, nil", first, second)
	}
	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 || !status[0].Applied || !status[1].Applied || status[0].Version != 1 || status[1].Version != 2 {
		t.Errorf("MigrationStatus() = %+v, want versions 1 and 2, both applied", status)
	}
	// The current schema only: the other tests' schemas hold tables of their own.
	var n int
	scanOne(t, db, `SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema()
		AND table_name IN ('orders', 'schema_migrations')`, &n)
	if n != 2 {
		t.Errorf("tables orders and schema_migrations in the schema = %d, want 2", n)
	}
}

// PostgreSQL has transactional DDL: a file that fails halfway leaves none of its statements.
func TestMigrate_FailingFile_DDLRolledBack(t *testing.T) {
	t.Parallel()
	db, _, _ := openTemp(t, 10)
	ctx := t.Context()
	files := fstest.MapFS{
		"0001_orders.up.sql": migration(createOrders),
		"0002_half.up.sql":   migration("CREATE TABLE half (id BIGINT); INSERT INTO missing VALUES (1);"),
	}

	err := database.Migrate(ctx, db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Errorf("Migrate() error = %v, want ErrMigrate", err)
	}
	var absent bool
	scanOne(t, db, "SELECT to_regclass('half') IS NULL", &absent)
	if !absent {
		t.Error("table half exists after the failed file, want the DDL rolled back")
	}
	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, want 0001 applied and 0002 pending", status)
	}
}

// A file goes to the server as it is: the ':' of a body and the $$ quoting are not parameters.
func TestMigrate_PlpgsqlTrigger_RunsVerbatim(t *testing.T) {
	t.Parallel()
	db, _, _ := openTemp(t, 10)
	ctx := t.Context()
	files := fstest.MapFS{"0001_orders.up.sql": migration(`
CREATE TABLE orders (id BIGINT PRIMARY KEY, status TEXT NOT NULL, changed INT NOT NULL DEFAULT 0);
CREATE FUNCTION orders_touch() RETURNS trigger AS $$ DECLARE n int; BEGIN n := 1; NEW.changed := OLD.changed + n; RETURN NEW; END $$ LANGUAGE plpgsql;
CREATE TRIGGER orders_touch BEFORE UPDATE ON orders FOR EACH ROW EXECUTE FUNCTION orders_touch();
`)}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	mustExec(t, db, "INSERT INTO orders (id, status) VALUES (1, 'open')")
	mustExec(t, db, "UPDATE orders SET status = 'paid' WHERE id = 1")
	var changed int
	scanOne(t, db, "SELECT changed FROM orders WHERE id = 1", &changed)
	if changed != 1 {
		t.Errorf("changed = %d after one update, want 1 (the trigger ran)", changed)
	}
}

// The file runs in the migration's transaction, where PostgreSQL refuses CREATE INDEX CONCURRENTLY.
func TestMigrate_CreateIndexConcurrently_ErrMigrate(t *testing.T) {
	t.Parallel()
	db, _, _ := openTemp(t, 10)
	files := fstest.MapFS{
		"0001_orders.up.sql": migration(createOrders),
		"0002_idx.up.sql":    migration("CREATE INDEX CONCURRENTLY orders_id_idx ON orders (id);"),
	}

	err := database.Migrate(t.Context(), db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Errorf("Migrate() error = %v, want ErrMigrate", err)
	}
}

// There is no migration lock in v1 (founder decision): of two migrators at once one may lose the race
// and fail with ErrMigrate, but nothing is applied twice and the other one finishes.
func TestMigrate_TwoMigratorsAtOnce_NothingAppliedTwice(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveHistory bool
	}{
		{name: "fresh schema"},
		{name: "history exists", giveHistory: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			first, _, schema := openTemp(t, 10)
			second := openURL(t, urlFor(schema, nil), 10)
			ctx, cancel := context.WithTimeout(t.Context(), syncTimeout)
			defer cancel()
			files := fstest.MapFS{"0001_orders.up.sql": migration(createOrders), "0002_status.up.sql": migration(addStatus)}
			if tt.giveHistory {
				only := fstest.MapFS{"0001_orders.up.sql": files["0001_orders.up.sql"]}
				if err := database.Migrate(ctx, first, only); err != nil {
					t.Fatalf("Migrate() with 0001 only: %v", err)
				}
			}

			// Released together; the goroutines report on channels and never end the test.
			start := make(chan struct{})
			ended := make(chan error, 2)
			for _, db := range []*database.DB{first, second} {
				go func() {
					<-start
					ended <- database.Migrate(ctx, db, files)
				}()
			}
			close(start)
			errs := []error{result(ctx, t, ended), result(ctx, t, ended)}

			nils := 0
			for _, err := range errs {
				if err == nil {
					nils++
				} else if got := fault.CodeOf(err); got != database.ErrMigrate {
					t.Errorf("Migrate() error = %v, want nil or ErrMigrate", err)
				}
			}
			if nils == 0 {
				t.Errorf("Migrate() errors = %v, want at least one migrator to finish", errs)
			}
			if got, want := historyVersions(t, first), []int{1, 2}; !reflect.DeepEqual(got, want) {
				t.Errorf("recorded versions = %v, want %v", got, want)
			}
			status, err := database.MigrationStatus(ctx, first, files)
			if err != nil {
				t.Fatalf("MigrationStatus() error = %v", err)
			}
			if len(status) != 2 || !status[0].Applied || !status[1].Applied {
				t.Errorf("MigrationStatus() = %+v, want both applied", status)
			}
		})
	}
}
