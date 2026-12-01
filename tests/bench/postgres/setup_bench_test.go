package postgres_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/database/qb"
)

// The engine workload: one table of six columns, seedRows rows spread over orgCount orgs, so a read by
// org_id returns rowsPerOrg rows. The same shapes run on tests/bench/database (SQLite) and
// tests/bench/turso.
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
	id BIGINT PRIMARY KEY,
	org_id BIGINT NOT NULL,
	email TEXT NOT NULL,
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	version BIGINT NOT NULL
);
CREATE INDEX items_org_id ON items (org_id);`)},
}

// setupTimeout bounds the harness's own calls, so a hung server fails a run instead of stalling it.
const setupTimeout = 30 * time.Second

var schemaCount atomic.Int64

// serverURL is the server the benchmarks run on; without it every benchmark is skipped.
func serverURL(b *testing.B) string {
	b.Helper()
	u := os.Getenv("POSTGRES_TEST_URL")
	if u == "" {
		b.Skip("needs POSTGRES_TEST_URL")
	}
	return u
}

// withSearchPath is baseURL with search_path set to schema, the query merged with what it carries.
func withSearchPath(b *testing.B, baseURL, schema string) string {
	b.Helper()
	u, err := url.Parse(baseURL)
	if err != nil {
		b.Fatalf("POSTGRES_TEST_URL is not a URL: %v", err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

// seeded opens the engine on a schema of its own, which it drops when the benchmark ends, creates the
// table through Migrate and fills it in one transaction.
func seeded(b *testing.B) *database.DB {
	b.Helper()
	baseURL := serverURL(b)
	ctx := b.Context()
	logger := slog.New(slog.DiscardHandler)

	admin, err := postgres.Open(ctx, postgres.Config{URL: baseURL, Pool: 1}, logger)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := admin.Close(); err != nil {
			b.Error(err)
		}
	})
	schema := fmt.Sprintf("pkgs_bench_%d_%d", os.Getpid(), schemaCount.Add(1))
	if _, err := admin.Exec(ctx, qb.Raw("CREATE SCHEMA "+schema), nil); err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		// The benchmark's context is canceled by the time cleanups run.
		ctx, cancel := context.WithTimeout(context.Background(), setupTimeout)
		defer cancel()
		if _, err := admin.Exec(ctx, qb.Raw("DROP SCHEMA "+schema+" CASCADE"), nil); err != nil {
			b.Error(err)
		}
	})

	db, err := postgres.Open(ctx, postgres.Config{URL: withSearchPath(b, baseURL, schema), Pool: 10}, logger)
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
