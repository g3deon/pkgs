//go:build integration

package turso_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const (
	ok1 = "CREATE TABLE orgs (id INTEGER PRIMARY KEY);"
	ok2 = "CREATE TABLE users (id INTEGER PRIMARY KEY); INSERT INTO users VALUES (1);"
)

func migration(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

// tableExists asks sqlite_schema, so it works whatever the migrations created.
func tableExists(t *testing.T, db *database.DB, name string) bool {
	t.Helper()
	var n int
	row := db.QueryRow(context.Background(), qb.Raw("SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = :name"), qb.M{"name": name})
	if err := row.Scan(&n); err != nil {
		t.Fatalf("looking for table %q: %v", name, err)
	}
	return n == 1
}

// parentsAndChildren is a parent table with one child row that references it by the given clause.
func parentsAndChildren(onDelete string) string {
	return fmt.Sprintf(`CREATE TABLE parents (id INTEGER PRIMARY KEY, name TEXT NOT NULL);
CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parents (id) %s);
INSERT INTO parents (id, name) VALUES (1, 'a');
INSERT INTO children (id, parent_id) VALUES (10, 1);`, onDelete)
}

// rebuildParents is SQLite's way to change a table's definition: create the new one, copy, drop the
// old, rename.
const rebuildParents = `CREATE TABLE parents_new (id INTEGER PRIMARY KEY, name TEXT NOT NULL, extra TEXT NOT NULL DEFAULT '');
INSERT INTO parents_new (id, name) SELECT id, name FROM parents;
DROP TABLE parents;
ALTER TABLE parents_new RENAME TO parents;`

func TestMigrate_AppliesAndRecords(t *testing.T) {
	db, logs := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_users.up.sql": migration(ok2)}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 || !status[0].Applied || !status[1].Applied {
		t.Fatalf("MigrationStatus() = %+v, want 2 entries, both applied", status)
	}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	if got := strings.Count(logs.String(), `"database.migration.applied"`); got != 2 {
		t.Errorf("applied lines = %d, want 2 in all: the second run applies nothing", got)
	}
}

// Without the engine's help, dropping the parent either fails (no action) or silently deletes the
// children (CASCADE) or nulls their references (SET NULL), with foreign keys on.
func TestMigrate_RebuildReferencedTable_KeepsChildren(t *testing.T) {
	tests := []struct {
		name         string
		giveOnDelete string
	}{
		{"cascade", "ON DELETE CASCADE"},
		{"set null", "ON DELETE SET NULL"},
		{"no action", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _ := openTemp(t)
			ctx := context.Background()
			files := fstest.MapFS{
				"0001_parents.up.sql": migration(parentsAndChildren(tt.giveOnDelete)),
				"0002_rebuild.up.sql": migration(rebuildParents),
			}

			if err := database.Migrate(ctx, db, files); err != nil {
				t.Fatalf("Migrate() error = %v", err)
			}

			var children, referencing int
			err := db.QueryRow(ctx, qb.Raw("SELECT count(*), count(parent_id) FROM children"), nil).Scan(&children, &referencing)
			if err != nil || children != 1 || referencing != 1 {
				t.Errorf("children = %d, with a parent = %d, %v, want 1 and 1", children, referencing, err)
			}
			var extra string
			if err := db.QueryRow(ctx, qb.Raw("SELECT extra FROM parents WHERE id = 1"), nil).Scan(&extra); err != nil {
				t.Errorf("the rebuilt parent is not readable: %v", err)
			}
			foreignKeysOnEveryConnection(t, db)
		})
	}
}

func TestMigrate_DanglingReference_FailsAndRollsBack(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	dangling := fstest.MapFS{
		"0001_parents.up.sql":  migration(parentsAndChildren("")),
		"0002_dangling.up.sql": migration("INSERT INTO children (id, parent_id) VALUES (11, 99); CREATE TABLE after_it (x INT);"),
	}

	err := database.Migrate(ctx, db, dangling)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	for _, want := range []string{"version=2", "table=children"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate() error = %q, want it to contain %q", err, want)
		}
	}
	if strings.Contains(err.Error(), "99") {
		t.Errorf("Migrate() error = %q, want no row values", err)
	}
	if tableExists(t, db, "after_it") {
		t.Errorf("table after_it exists, want the file rolled back")
	}
	var children int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM children"), nil).Scan(&children); err != nil || children != 1 {
		t.Errorf("count(children) = %d, %v, want 1", children, err)
	}
	status, err := database.MigrationStatus(ctx, db, dangling)
	if err != nil || len(status) != 2 || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, %v, want 1 applied and 2 pending", status, err)
	}
	foreignKeysOnEveryConnection(t, db)
}

func TestMigrate_DanglingCompositeReference_Fails(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{
		"0001_pairs.up.sql": migration(`CREATE TABLE pairs (a INTEGER, b INTEGER, UNIQUE (a, b));
CREATE TABLE links (id INTEGER PRIMARY KEY, x INTEGER, y INTEGER, FOREIGN KEY (x, y) REFERENCES pairs (a, b));
INSERT INTO pairs (a, b) VALUES (1, 1);`),
		"0002_links.up.sql": migration("INSERT INTO links (id, x, y) VALUES (1, 1, 2);"),
	}

	err := database.Migrate(context.Background(), db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "table=links") {
		t.Errorf("Migrate() error = %q, want it to name table=links", err)
	}
}

// A clause that names only the parent table references its primary key.
func TestMigrate_ReferenceToParentKey_Checked(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{
		"0001_parents.up.sql": migration(`CREATE TABLE parents (id INTEGER PRIMARY KEY);
CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parents);
INSERT INTO parents (id) VALUES (1);
INSERT INTO children (id, parent_id) VALUES (10, 1);`),
		"0002_dangling.up.sql": migration("INSERT INTO children (id, parent_id) VALUES (11, 99);"),
	}

	err := database.Migrate(context.Background(), db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "table=children") {
		t.Errorf("Migrate() error = %q, want it to name table=children", err)
	}
}

func TestMigrate_SelfReference_Valid_Migrates(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{
		"0001_employees.up.sql": migration(`CREATE TABLE employees (id INTEGER PRIMARY KEY, manager_id INTEGER REFERENCES employees (id));
INSERT INTO employees (id, manager_id) VALUES (1, NULL);
INSERT INTO employees (id, manager_id) VALUES (2, 1);`),
		"0002_more.up.sql": migration("INSERT INTO employees (id, manager_id) VALUES (3, 2);"),
	}

	if err := database.Migrate(context.Background(), db, files); err != nil {
		t.Fatalf("Migrate() error = %v, want a valid self-reference to pass", err)
	}
}

func TestMigrate_SelfReference_Dangling_Fails(t *testing.T) {
	tests := map[string]string{
		"dangling":                          "INSERT INTO employees (id, manager_id) VALUES (3, 99);",
		"dangling beside a root of its own": "INSERT INTO employees (id, manager_id) VALUES (4, 4); INSERT INTO employees (id, manager_id) VALUES (3, 99);",
	}
	for name, give := range tests {
		t.Run(name, func(t *testing.T) {
			db, _ := openTemp(t)
			files := fstest.MapFS{
				"0001_employees.up.sql": migration(`CREATE TABLE employees (id INTEGER PRIMARY KEY, manager_id INTEGER REFERENCES employees (id));
INSERT INTO employees (id, manager_id) VALUES (1, NULL);`),
				"0002_dangling.up.sql": migration(give),
			}

			err := database.Migrate(context.Background(), db, files)

			if !fault.Is(err, database.ErrMigrate) {
				t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
			}
			if !strings.Contains(err.Error(), "table=employees") {
				t.Errorf("Migrate() error = %q, want it to name table=employees", err)
			}
		})
	}
}

func TestMigrate_ReferenceToDroppedParent_Fails(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{
		"0001_parents.up.sql": migration(parentsAndChildren("")),
		"0002_drop.up.sql":    migration("DROP TABLE parents;"),
	}

	err := database.Migrate(context.Background(), db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "table=children") {
		t.Errorf("Migrate() error = %q, want it to name table=children", err)
	}
	if !tableExists(t, db, "parents") {
		t.Errorf("table parents is missing, want the drop rolled back")
	}
}

func TestMigrate_ReferenceToMissingParentColumn_Fails(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{
		"0001_kinds.up.sql": migration(`CREATE TABLE kinds (id INTEGER PRIMARY KEY, code TEXT NOT NULL UNIQUE);
CREATE TABLE things (id INTEGER PRIMARY KEY, kind_code TEXT REFERENCES kinds (code));
INSERT INTO kinds (id, code) VALUES (1, 'k-771');
INSERT INTO things (id, kind_code) VALUES (1, 'k-771');`),
		"0002_rebuild_kinds.up.sql": migration(`CREATE TABLE kinds_new (id INTEGER PRIMARY KEY);
INSERT INTO kinds_new (id) SELECT id FROM kinds;
DROP TABLE kinds;
ALTER TABLE kinds_new RENAME TO kinds;`),
	}

	err := database.Migrate(ctx, db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "table=things") {
		t.Errorf("Migrate() error = %q, want it to name table=things", err)
	}
	if strings.Contains(err.Error(), "k-771") {
		t.Errorf("Migrate() error = %q, want no row values", err)
	}
	var code string
	if err := db.QueryRow(ctx, qb.Raw("SELECT code FROM kinds WHERE id = 1"), nil).Scan(&code); err != nil {
		t.Errorf("the original kinds.code is not readable: %v, want the rebuild rolled back", err)
	}
}

func TestMigrate_NullReference_Passes(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{
		"0001_parents.up.sql": migration(parentsAndChildren("")),
		"0002_null.up.sql":    migration("INSERT INTO children (id, parent_id) VALUES (12, NULL);"),
	}

	if err := database.Migrate(context.Background(), db, files); err != nil {
		t.Errorf("Migrate() error = %v, want a NULL reference to pass", err)
	}
}

func TestMigrate_FailingFile_RollsBackItKeepsEarlier(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	bad := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_bad.up.sql": migration("CREATE TABLE c (x INT); INSERT INTO missing VALUES (1);")}

	err := database.Migrate(ctx, db, bad)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "version=2") {
		t.Errorf("Migrate() error = %q, want it to name version=2", err)
	}
	if tableExists(t, db, "c") {
		t.Errorf("table c exists, want the failing file rolled back")
	}
	status, err := database.MigrationStatus(ctx, db, bad)
	if err != nil || len(status) != 2 || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, %v, want 1 applied and 2 pending", status, err)
	}

	fixed := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_bad.up.sql": migration(ok2)}
	if err := database.Migrate(ctx, db, fixed); err != nil {
		t.Fatalf("Migrate() after the fix error = %v", err)
	}
	status, err = database.MigrationStatus(ctx, db, fixed)
	if err != nil || len(status) != 2 || !status[0].Applied || !status[1].Applied {
		t.Errorf("MigrationStatus() after the fix = %+v, %v, want both applied", status, err)
	}
}

// foreignKeysOnEveryConnection holds several connections open at once, so the pool must hand out every
// idle one, and reads the setting on each: the connection a migration used must not go back to the
// pool with foreign keys off.
func foreignKeysOnEveryConnection(t *testing.T, db *database.DB) {
	t.Helper()
	const connections = 8
	ctx := context.Background()
	var scanned, finished sync.WaitGroup
	release := make(chan struct{})
	results := make(chan int, connections)
	for range connections {
		scanned.Add(1)
		finished.Add(1)
		go func() {
			defer finished.Done()
			rows, err := db.Query(ctx, qb.Raw("PRAGMA foreign_keys"), nil)
			if err != nil {
				t.Errorf("PRAGMA foreign_keys: %v", err)
				scanned.Done()
				return
			}
			var on int
			if !rows.Next() || rows.Scan(&on) != nil {
				t.Errorf("PRAGMA foreign_keys gave no value")
			}
			results <- on
			scanned.Done()
			<-release
			rows.Close()
		}()
	}
	scanned.Wait()
	close(release)
	finished.Wait()
	close(results)
	for on := range results {
		if on != 1 {
			t.Errorf("foreign_keys = %d on a pooled connection, want 1", on)
		}
	}
}
