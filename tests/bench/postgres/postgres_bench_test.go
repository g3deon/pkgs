package postgres_test

import (
	"context"
	"testing"

	"go.g3deon.com/pkgs/database/qb"
)

func BenchmarkInsert(b *testing.B) {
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

func BenchmarkPointRead(b *testing.B) {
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

func BenchmarkSelect100(b *testing.B) {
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

func BenchmarkUpdateVersioned(b *testing.B) {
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

func BenchmarkInTx10Inserts(b *testing.B) {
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
