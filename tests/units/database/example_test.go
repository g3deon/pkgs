package database_test

import (
	"fmt"

	"go.g3deon.com/pkgs/database/qb"
)

// A table is declared once, with the columns in the order a repository scans them, and its
// statements are built once, as package-level variables.
func Example_table() {
	orders := qb.NewTable(&qb.TableMetadata{
		Name:       "orders",
		Columns:    []string{"id", "user_id", "status", "version"},
		PrimaryKey: []string{"id"},
		Indexes:    []qb.Index{{Name: "user_id", Columns: []string{"user_id"}}},
	})
	insertOrder := orders.Insert()

	fmt.Println(insertOrder.SQL(func(int) string { return "?" }))
	// Output: INSERT INTO "orders" ("id", "user_id", "status", "version") VALUES (?, ?, ?, ?)
}
