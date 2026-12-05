//go:build integration

package libsql_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const (
	ok1 = "CREATE TABLE orgs (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);"
	ok2 = "CREATE TABLE users (id INTEGER PRIMARY KEY); INSERT INTO users VALUES (1);"
)

func appliedCount(logs *bytes.Buffer) int {
	return strings.Count(logs.String(), `"msg":"database.migration.applied"`)
}

func TestMigrate_TwiceIsANoOp(t *testing.T) {
	db, logs := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_users.up.sql": migration(ok2)}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}
	if got := appliedCount(logs); got != 2 {
		t.Fatalf("first run applied %d files, want 2", got)
	}
	logs.Reset()
	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}

	if got := appliedCount(logs); got != 0 {
		t.Errorf("second run applied %d files, want 0", got)
	}
	if n := count(t, db, "users"); n != 1 {
		t.Errorf("count(users) = %d, want 1: the second file ran once", n)
	}
	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil || len(status) != 2 || !status[0].Applied || !status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, %v, want both applied", status, err)
	}
}

func TestMigrate_AppliedFileChanged_Refused(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	if err := database.Migrate(ctx, db, fstest.MapFS{"0001_orgs.up.sql": migration(ok1)}); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	err := database.Migrate(ctx, db, fstest.MapFS{"0001_orgs.up.sql": migration(ok1 + " -- edited")})

	if !fault.Is(err, database.ErrMigrationChanged) {
		t.Errorf("Migrate() error = %v, want ErrMigrationChanged", err)
	}
}

func TestMigrate_FailingFile_RollsBackAndKeepsEarlierOnes(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{
		"0001_orgs.up.sql": migration(ok1),
		"0002_bad.up.sql":  migration("CREATE TABLE half (id INTEGER); INSERT INTO nope VALUES (1);"),
	}

	err := database.Migrate(ctx, db, files)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if line := logLine(err); strings.Contains(line, "INSERT INTO nope") {
		t.Errorf("the log line holds the statement: %q", line)
	}
	var halves int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM sqlite_schema WHERE name = 'half'"), nil).Scan(&halves); err != nil || halves != 0 {
		t.Errorf("table half exists = %d, %v, want the file rolled back", halves, err)
	}
	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, %v, want 1 applied and 2 pending", status, err)
	}
}

// A trigger that refuses a row with RAISE(ABORT, ...) is the repository's own rule; its message is the
// developer's and is kept in the log, and it is no violation of a constraint.
func TestTrigger_RaiseAbort_IsAQueryErrorWithItsMessage(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{
		"0001_orgs.up.sql": migration(ok1 + `
CREATE TRIGGER orgs_name_guard BEFORE INSERT ON orgs WHEN NEW.name = 'bad' BEGIN SELECT RAISE(ABORT, 'bad name not allowed'); END;`),
	}
	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	_, err := db.Exec(ctx, qb.Raw("INSERT INTO orgs (id, name) VALUES (1, 'bad')"), nil)
	got := db.Wrap(err)

	if !fault.Is(got, database.ErrQuery) {
		t.Fatalf("Wrap(%v) = %v, want ErrQuery", err, got)
	}
	if line := logLine(got); !strings.Contains(line, "bad name not allowed") || strings.Contains(line, "INSERT") {
		t.Errorf("log line %q, want the trigger's message and no statement", line)
	}
	if n := count(t, db, "orgs"); n != 0 {
		t.Errorf("count(orgs) = %d, want the insert refused", n)
	}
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

// Without the guard, dropping the parent either fails (no action) or silently deletes the children
// (CASCADE) or nulls their references (SET NULL), with foreign keys on.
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
		})
	}
}

// The connection a migration used goes back to the pool with foreign keys on again.
func TestMigrate_ForeignKeysEnforcedAfterwards(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	if err := database.Migrate(ctx, db, fstest.MapFS{"0001_parents.up.sql": migration(parentsAndChildren(""))}); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	for range 6 {
		_, err := db.Exec(ctx, qb.Raw("INSERT INTO children (id, parent_id) VALUES (99, 12345)"), nil)
		if got := db.Wrap(err); !fault.Is(got, database.ErrForeignKeyViolation) {
			t.Fatalf("an orphan insert after Migrate: %v, want ErrForeignKeyViolation", got)
		}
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
	var tables int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM sqlite_schema WHERE name = 'after_it'"), nil).Scan(&tables); err != nil || tables != 0 {
		t.Errorf("table after_it exists = %d, %v, want the file rolled back", tables, err)
	}
	if n := count(t, db, "children"); n != 1 {
		t.Errorf("count(children) = %d, want 1", n)
	}
	status, err := database.MigrationStatus(ctx, db, dangling)
	if err != nil || len(status) != 2 || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, %v, want 1 applied and 2 pending", status, err)
	}
}
