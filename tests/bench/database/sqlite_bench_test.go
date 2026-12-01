package database_test

import (
	"context"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
)

// The engine workload: one table of six columns, seedRows rows spread over orgCount orgs, so a read by
// org_id returns rowsPerOrg rows. The same shapes run on tests/bench/turso and tests/bench/postgres.
const (
	seedRows   = 1000
	orgCount   = 10
	rowsPerOrg = seedRows / orgCount
	txInserts  = 10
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

var sinkItem item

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

// seeded opens the engine, creates the table through Migrate and fills it in one transaction.
func seeded(b *testing.B) *database.DB {
	b.Helper()
	db := openSQLite(b)
	ctx := b.Context()
	if err := database.Migrate(ctx, db, itemsMigration()); err != nil {
		b.Fatal(err)
	}
	err := db.InTx(ctx, func(ctx context.Context) error {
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

func BenchmarkSQLite_Insert(b *testing.B) {
	db := seeded(b)
	ctx := b.Context()
	id := int64(seedRows)
	b.ReportAllocs()
	for b.Loop() {
		id++
		if _, err := db.Exec(ctx, insertItem, itemArgs(id, 1)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLite_PointRead(b *testing.B) {
	db := seeded(b)
	ctx := b.Context()
	id := int64(0)
	b.ReportAllocs()
	for b.Loop() {
		id = id%seedRows + 1
		if err := sinkItem.scan(db.QueryRow(ctx, getItem, qb.M{"id": id})); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSQLite_Select100(b *testing.B) {
	db := seeded(b)
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		rows, err := db.Query(ctx, listByOrg, qb.M{"org_id": 3})
		if err != nil {
			b.Fatal(err)
		}
		n := 0
		for rows.Next() {
			if err := sinkItem.scan(rows); err != nil {
				b.Fatal(err)
			}
			n++
		}
		if err := rows.Err(); err != nil {
			b.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			b.Fatal(err)
		}
		if n != rowsPerOrg {
			b.Fatalf("the select returned %d rows, want %d", n, rowsPerOrg)
		}
		sinkCount = n
	}
}

func BenchmarkSQLite_UpdateVersioned(b *testing.B) {
	db := seeded(b)
	ctx := b.Context()
	version := int64(1)
	b.ReportAllocs()
	for b.Loop() {
		args := itemArgs(1, version)
		args["status"] = "paid"
		if err := db.UpdateVersioned(ctx, updateItem, args); err != nil {
			b.Fatal(err)
		}
		version++
	}
}

func BenchmarkSQLite_InTx10Inserts(b *testing.B) {
	db := seeded(b)
	ctx := b.Context()
	id := int64(seedRows)
	b.ReportAllocs()
	for b.Loop() {
		err := db.InTx(ctx, func(ctx context.Context) error {
			for range txInserts {
				id++
				if _, err := db.Exec(ctx, insertItem, itemArgs(id, 1)); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			b.Fatal(err)
		}
	}
}
