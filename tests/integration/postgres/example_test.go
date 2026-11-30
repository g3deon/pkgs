//go:build integration

package postgres_test

import (
	"context"
	"fmt"
	"log"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/database/qb"
)

// A program opens the engine, migrates (from cmd/migrate, with an embed.FS in place of the map), and
// hands the *DB to its repositories, which run statements built once and wrap what the engine says.
func Example_repository() {
	ctx := context.Background()
	// A logger on stdout would print database.opened and database.migration.applied into the output.
	db, err := postgres.Open(ctx, postgres.Config{URL: exampleURL}, discard())
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	migrations := fstest.MapFS{"0001_orders.up.sql": {Data: []byte(
		`CREATE TABLE orders (id BIGINT PRIMARY KEY, status TEXT NOT NULL, version BIGINT NOT NULL);`)}}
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
	// Output:
	// 1 open 1
	// true
}
