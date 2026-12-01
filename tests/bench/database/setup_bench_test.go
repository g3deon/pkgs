package database_test

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/sqlite"
)

// itemsMetadata is the table every benchmark here builds on: six columns, a primary key, and one
// index on org_id, the shape of a typical repository's table.
func itemsMetadata() *qb.TableMetadata {
	return &qb.TableMetadata{
		Name:       "items",
		Columns:    []string{"id", "org_id", "email", "name", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "org_id", Columns: []string{"org_id"}}},
	}
}

// Statements are package-level variables, as a repository declares them, so the engine benchmarks
// run the same statements the builders benchmarks build.
var (
	items      = qb.NewTable(itemsMetadata())
	insertItem = items.Insert()
	getItem    = items.Get()
	listByOrg  = items.SelectByIndexAll("org_id")
	updateItem = items.UpdateVersioned("version")
)

// Sinks keep the compiler from discarding a result the loop computes.
var (
	sinkTable     *qb.Table
	sinkStatement *qb.Statement
	sinkString    string
	sinkNames     []string
	sinkError     error
	sinkBool      bool
	sinkCount     int
)

// openSQLite opens the SQLite engine on a file of its own and closes it when the benchmark ends.
func openSQLite(b *testing.B) *database.DB {
	b.Helper()
	path := filepath.Join(b.TempDir(), "bench.db")
	db, err := sqlite.Open(b.Context(), sqlite.Config{Path: path}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := db.Close(); err != nil {
			b.Error(err)
		}
	})
	return db
}

// itemsMigration creates the items table the engine workload runs on.
func itemsMigration() fstest.MapFS {
	return fstest.MapFS{
		"0001_items.up.sql": {Data: []byte(`CREATE TABLE items (
	id INTEGER PRIMARY KEY,
	org_id INTEGER NOT NULL,
	email TEXT NOT NULL,
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	version INTEGER NOT NULL
);
CREATE INDEX items_org_id ON items (org_id);`)},
	}
}

// tenMigrations is ten files of one table each, what a program a few months old carries.
func tenMigrations() fstest.MapFS {
	files := fstest.MapFS{}
	for i := 1; i <= 10; i++ {
		name := fmt.Sprintf("%04d_table_%d.up.sql", i, i)
		sql := fmt.Sprintf("CREATE TABLE table_%d (id INTEGER PRIMARY KEY, name TEXT NOT NULL, note TEXT);", i)
		files[name] = &fstest.MapFile{Data: []byte(sql)}
	}
	return files
}
