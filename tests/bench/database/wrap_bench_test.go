package database_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// engineErrors returns what the SQLite driver says to a duplicate key and to a missing parent, so Wrap
// classifies the errors a repository really gets. The tables are made here, outside the loop.
func engineErrors(b *testing.B, db *database.DB) (unique, foreignKey error) {
	b.Helper()
	ctx := b.Context()
	for _, ddl := range []string{
		"CREATE TABLE users (id INTEGER PRIMARY KEY, email TEXT NOT NULL UNIQUE)",
		"CREATE TABLE posts (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users (id))",
		"INSERT INTO users (id, email) VALUES (1, 'a@example.com')",
	} {
		if _, err := db.Exec(ctx, qb.Raw(ddl), nil); err != nil {
			b.Fatal(err)
		}
	}
	_, unique = db.Exec(ctx, qb.Raw("INSERT INTO users (id, email) VALUES (2, 'a@example.com')"), nil)
	_, foreignKey = db.Exec(ctx, qb.Raw("INSERT INTO posts (id, user_id) VALUES (1, 99)"), nil)
	if !fault.Is(db.Wrap(unique), database.ErrUniqueViolation) {
		b.Fatalf("the duplicate key is %v", db.Wrap(unique))
	}
	if !fault.Is(db.Wrap(foreignKey), database.ErrForeignKeyViolation) {
		b.Fatalf("the missing parent is %v", db.Wrap(foreignKey))
	}
	return unique, foreignKey
}

// benchWrap measures Wrap on err with the pairs a repository passes.
func benchWrap(b *testing.B, db *database.DB, err error) {
	b.Helper()
	b.ReportAllocs()
	for b.Loop() {
		sinkError = db.Wrap(err, "op", "ItemRepository.Find", "itemID", 42)
	}
}

func BenchmarkWrap_nil(b *testing.B) {
	benchWrap(b, openSQLite(b), nil)
}

func BenchmarkWrap_fault(b *testing.B) {
	benchWrap(b, openSQLite(b), fault.New(database.ErrConflict, "op", "ItemRepository.Update"))
}

func BenchmarkWrap_noRows(b *testing.B) {
	benchWrap(b, openSQLite(b), sql.ErrNoRows)
}

func BenchmarkWrap_canceled(b *testing.B) {
	benchWrap(b, openSQLite(b), context.Canceled)
}

func BenchmarkWrap_deadline(b *testing.B) {
	benchWrap(b, openSQLite(b), context.DeadlineExceeded)
}

func BenchmarkWrap_badConn(b *testing.B) {
	benchWrap(b, openSQLite(b), driver.ErrBadConn)
}

func BenchmarkWrap_uniqueViolation(b *testing.B) {
	db := openSQLite(b)
	unique, _ := engineErrors(b, db)
	benchWrap(b, db, unique)
}

func BenchmarkWrap_foreignKeyViolation(b *testing.B) {
	db := openSQLite(b)
	_, foreignKey := engineErrors(b, db)
	benchWrap(b, db, foreignKey)
}

func BenchmarkWrap_other(b *testing.B) {
	benchWrap(b, openSQLite(b), errors.New("some other failure"))
}

func BenchmarkIsUniqueViolation_match(b *testing.B) {
	db := openSQLite(b)
	unique, _ := engineErrors(b, db)
	err := db.Wrap(unique, "op", "UserRepository.Create")
	if !database.IsUniqueViolation(err, "users.email") {
		b.Fatalf("IsUniqueViolation(%v, users.email) = false", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		sinkBool = database.IsUniqueViolation(err, "users.email")
	}
}

func BenchmarkIsUniqueViolation_otherKey(b *testing.B) {
	db := openSQLite(b)
	unique, _ := engineErrors(b, db)
	err := db.Wrap(unique, "op", "UserRepository.Create")
	b.ReportAllocs()
	for b.Loop() {
		sinkBool = database.IsUniqueViolation(err, "users.id")
	}
}

func BenchmarkIsUniqueViolation_notUnique(b *testing.B) {
	db := openSQLite(b)
	err := db.Wrap(sql.ErrNoRows, "op", "UserRepository.Find")
	b.ReportAllocs()
	for b.Loop() {
		sinkBool = database.IsUniqueViolation(err, "users.email")
	}
}

// A missing argument is refused before anything runs, so this is the cost of binding a statement
// that fails, with no engine call in it.
func BenchmarkExec_missingArgument(b *testing.B) {
	db := openSQLite(b)
	ctx := b.Context()
	args := qb.M{"id": 1}
	b.ReportAllocs()
	for b.Loop() {
		_, sinkError = db.Exec(ctx, insertItem, args)
	}
	if sinkError == nil {
		b.Fatal("Exec accepted a missing argument")
	}
}
