package database_test

import (
	"strconv"
	"testing"

	"go.g3deon.com/pkgs/database/qb"
)

// question is the SQLite engine's placeholder, dollar PostgreSQL's: the dialects are unexported, so
// their rule is repeated here to measure the rendering a DB does on every call.
func question(int) string { return "?" }

func dollar(n int) string { return "$" + strconv.Itoa(n) }

const selectRecent = `SELECT "id", "org_id", "email", "name", "status", "version" FROM "items" ` +
	`WHERE "org_id" = :org_id AND "status" = :status AND "version" >= :version ` +
	`ORDER BY "id" DESC LIMIT :limit`

const selectLiterals = `SELECT "id", "created_at"::text FROM "items" ` +
	`WHERE "status" = 'it''s 10:30' AND "org_id" = :org_id`

func BenchmarkNewTable(b *testing.B) {
	b.ReportAllocs()
	md := itemsMetadata()
	for b.Loop() {
		sinkTable = qb.NewTable(md)
	}
}

func BenchmarkTable_Insert(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = items.Insert()
	}
}

func BenchmarkTable_Get(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = items.Get()
	}
}

func BenchmarkTable_UpdateVersioned(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = items.UpdateVersioned("version")
	}
}

func BenchmarkTable_Delete(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = items.Delete()
	}
}

func BenchmarkTable_SelectByIndexAll(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = items.SelectByIndexAll("org_id")
	}
}

func BenchmarkRaw_Select(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = qb.Raw(selectRecent)
	}
}

func BenchmarkRaw_Literals(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkStatement = qb.Raw(selectLiterals)
	}
}

func BenchmarkStatement_SQL_question(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkString = updateItem.SQL(question)
	}
}

func BenchmarkStatement_SQL_dollar(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkString = updateItem.SQL(dollar)
	}
}

func BenchmarkStatement_Names(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkNames = updateItem.Names()
	}
}
