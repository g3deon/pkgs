package database_test

import (
	"testing"

	"go.g3deon.com/pkgs/database"
)

// migrated is a database that has applied the ten files, so Migrate and MigrationStatus measure what
// a migration command does on every run after the first: read the files, check the history.
func migrated(b *testing.B) *database.DB {
	b.Helper()
	db := openSQLite(b)
	files := tenMigrations()
	if err := database.Migrate(b.Context(), db, files); err != nil {
		b.Fatal(err)
	}
	return db
}

func BenchmarkMigrate_applied(b *testing.B) {
	db := migrated(b)
	files := tenMigrations()
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		if err := database.Migrate(ctx, db, files); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMigrationStatus(b *testing.B) {
	db := migrated(b)
	files := tenMigrations()
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		status, err := database.MigrationStatus(ctx, db, files)
		if err != nil {
			b.Fatal(err)
		}
		sinkCount = len(status)
	}
}
