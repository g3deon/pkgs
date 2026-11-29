//go:build integration

package sqlite_test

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
