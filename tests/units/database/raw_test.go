package database_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/database/qb"
)

func TestRaw_NamedParameters(t *testing.T) {
	tests := []struct {
		name      string
		giveSQL   string
		wantSQL   string
		wantNames []string
	}{
		{
			"repeated name",
			`SELECT "id" FROM "runs" WHERE "status" = :status AND ("id" = :id OR "parent_id" = :id)`,
			`SELECT "id" FROM "runs" WHERE "status" = ? AND ("id" = ? OR "parent_id" = ?)`,
			[]string{"status", "id", "id"},
		},
		{"colon in a literal", `SELECT '10:30', :at`, `SELECT '10:30', ?`, []string{"at"}},
		{"doubled quote in a literal", `SELECT 'it''s :x', :y`, `SELECT 'it''s :x', ?`, []string{"y"}},
		{"cast", `SELECT x::text FROM t WHERE a = :a`, `SELECT x::text FROM t WHERE a = ?`, []string{"a"}},
		{"adjacent names", `VALUES (:a,:b_2)`, `VALUES (?,?)`, []string{"a", "b_2"}},
		{"no names", `SELECT 1`, `SELECT 1`, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stmt := qb.Raw(tt.giveSQL)
			if got := stmt.SQL(question); got != tt.wantSQL {
				t.Errorf("SQL() = %s, want %s", got, tt.wantSQL)
			}
			got := stmt.Names()
			if len(got) != len(tt.wantNames) || (len(got) > 0 && !reflect.DeepEqual(got, tt.wantNames)) {
				t.Errorf("Names() = %v, want %v", got, tt.wantNames)
			}
		})
	}
}

func TestRaw_Invalid_Panics(t *testing.T) {
	tests := []struct {
		name    string
		giveSQL string
	}{
		{"empty", ""},
		{"unterminated literal", `SELECT ':x`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mustPanic(t, func() { qb.Raw(tt.giveSQL) })
		})
	}
}
