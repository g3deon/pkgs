package turso_test

import (
	"context"
	"log/slog"
	"path/filepath"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/database/turso"
)

// The engine workload: one table of six columns, seedRows rows spread over orgCount orgs, so a read by
// org_id returns rowsPerOrg rows. The same shapes run on tests/bench/database (SQLite) and
// tests/bench/postgres.
const (
	seedRows   = 1000
	orgCount   = 10
	rowsPerOrg = seedRows / orgCount
	txInserts  = 10
)

var (
	items = qb.NewTable(&qb.TableMetadata{
		Name:       "items",
		Columns:    []string{"id", "org_id", "email", "name", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "org_id", Columns: []string{"org_id"}}},
	})
	insertItem = items.Insert()
	getItem    = items.Get()
	listByOrg  = items.SelectByIndexAll("org_id")
	updateItem = items.UpdateVersioned("version")
)

// Sinks keep the compiler from discarding a result the loop computes.
var (
	sinkItem  item
	sinkCount int
)

type item struct {
	ID      int64
	OrgID   int64
	Email   string
	Name    string
	Status  string
	Version int64
}

type scanner interface{ Scan(dest ...any) error }

func (it *item) scan(s scanner) error {
	return s.Scan(&it.ID, &it.OrgID, &it.Email, &it.Name, &it.Status, &it.Version)
}

// itemArgs binds every column of an item: a statement refuses a missing argument.
func itemArgs(id, version int64) qb.M {
	return qb.M{
		"id":      id,
		"org_id":  id % orgCount,
		"email":   "user@example.com",
		"name":    "item",
		"status":  "open",
		"version": version,
	}
}

var itemsMigration = fstest.MapFS{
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

// seeded opens the engine on a file of its own (one process holds a Turso file at a time, so each
// benchmark closes its database before the next opens one), creates the table through Migrate, fills
// it in one transaction, and closes the database when the benchmark ends.
func seeded(b *testing.B) *database.DB {
	b.Helper()
	ctx := b.Context()
	path := filepath.Join(b.TempDir(), "bench.db")
	db, err := turso.Open(ctx, turso.Config{Path: path}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := db.Close(); err != nil {
			b.Error(err)
		}
	})
	if err := database.Migrate(ctx, db, itemsMigration); err != nil {
		b.Fatal(err)
	}
	err = db.InTx(ctx, func(ctx context.Context) error {
		for id := int64(1); id <= seedRows; id++ {
			if _, err := db.Exec(ctx, insertItem, itemArgs(id, 1)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		b.Fatal(err)
	}
	return db
}
