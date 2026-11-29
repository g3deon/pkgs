// Package qb builds SQL statements once, at program start, and renders them for any engine.
//
// A [Table] declares a table's columns, primary key and indexes, and its builders return the
// statements a repository needs. A [Statement] is immutable and knows no engine: its SQL is kept as
// the text between placeholders, so rendering it only joins those pieces with the placeholders the
// engine uses ("?" or "$1"), and its parameters are named, to be bound from an [M].
//
//	var orders = qb.NewTable(&qb.TableMetadata{
//		Name:       "orders",
//		Columns:    []string{"id", "user_id", "status", "version"},
//		PrimaryKey: []string{"id"},
//		Indexes:    []qb.Index{{Name: "user_id", Columns: []string{"user_id"}}},
//	})
//
//	var insertOrder = orders.Insert()
//
// What the builders do not cover (joins, upserts, aggregates) is written by hand with [Raw], whose
// parameters are written as :name.
//
// Statements are package-level variables, so a mistake in one is a bug and not a runtime condition:
// qb panics at program start, as fault.Define does, and cannot return database faults because
// database imports it.
package qb
