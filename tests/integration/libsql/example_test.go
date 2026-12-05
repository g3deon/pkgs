//go:build integration

package libsql_test

import (
	"context"
	"fmt"
	"log"
	"os"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
)

// A program opens the engine, migrates (from cmd/migrate, with an embed.FS in place of the map), and
// hands the *DB to its repositories, which run statements built once and wrap what the engine says.
//
// It has no Output comment: it needs an sqld, and an example cannot skip when there is none.
func Example_repository() {
	url := os.Getenv(envURL)
	ctx := context.Background()
	// A logger on stdout would print database.opened and database.migration.applied into the output.
	db, err := libsql.Open(ctx, libsql.Config{URL: url}, discard())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	for _, drop := range []string{"DROP TABLE IF EXISTS orders", "DROP TABLE IF EXISTS schema_migrations"} {
		if _, err := db.Exec(ctx, qb.Raw(drop), nil); err != nil {
			log.Fatal(err)
		}
	}

	migrations := fstest.MapFS{"0001_orders.up.sql": {Data: []byte(
		`CREATE TABLE orders (id INTEGER PRIMARY KEY, status TEXT NOT NULL, version INTEGER NOT NULL);`)}}
	if err := database.Migrate(ctx, db, migrations); err != nil {
		log.Fatal(err)
	}

	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "orders",
		Columns:    []string{"id", "status", "version"},
		PrimaryKey: []string{"id"},
	})
	order := qb.M{"id": 1, "status": "open", "version": 1}
	if _, err := db.Exec(ctx, orders.Insert(), order); err != nil {
		log.Fatal(db.Wrap(err))
	}

	var id, version int
	var status string
	if err := db.QueryRow(ctx, orders.Get(), qb.M{"id": 1}).Scan(&id, &status, &version); err != nil {
		log.Fatal(db.Wrap(err))
	}
	fmt.Println(id, status, version)

	_, err = db.Exec(ctx, orders.Insert(), order)
	fmt.Println(database.IsUniqueViolation(db.Wrap(err), "orders.id"))
}
