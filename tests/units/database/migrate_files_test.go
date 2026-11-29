package database_test

import (
	"context"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

func file(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

func TestMigrate_InvalidFiles_RunsNothing(t *testing.T) {
	const create = "CREATE TABLE a (id INTEGER PRIMARY KEY);"
	tests := []struct {
		name      string
		giveFiles fstest.MapFS
	}{
		{"repeated version", fstest.MapFS{"0001_a.up.sql": file(create), "0001_b.up.sql": file(create)}},
		{"version without four digits", fstest.MapFS{"1_a.up.sql": file(create)}},
		{"uppercase name", fstest.MapFS{"0001_A.up.sql": file(create)}},
		{"no .up", fstest.MapFS{"0001_a.sql": file(create)}},
		{"a down file", fstest.MapFS{"0001_a.down.sql": file(create)}},
		{"version zero", fstest.MapFS{"0000_a.up.sql": file(create)}},
		{"uppercase extension", fstest.MapFS{"0001_x.UP.SQL": file(create)}},
		{"uppercase suffix only", fstest.MapFS{"0001_x.up.SQL": file(create)}},
		{"empty content", fstest.MapFS{"0001_a.up.sql": file("")}},
		{"only whitespace", fstest.MapFS{"0001_a.up.sql": file(" \n\t\n")}},
		{"a valid file beside an invalid one", fstest.MapFS{"0001_a.up.sql": file(create), "0002_b.sql": file(create)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, state, _ := newFakeDB(t)

			err := database.Migrate(context.Background(), db, tt.giveFiles)

			if !fault.Is(err, database.ErrMigrationFiles) {
				t.Errorf("Migrate() error = %v, want ErrMigrationFiles", err)
			}
			if got := state.logged(); len(got) != 0 {
				t.Errorf("Migrate() ran %q, want nothing", got)
			}
			_, err = database.MigrationStatus(context.Background(), db, tt.giveFiles)
			if !fault.Is(err, database.ErrMigrationFiles) {
				t.Errorf("MigrationStatus() error = %v, want ErrMigrationFiles", err)
			}
			if got := state.logged(); len(got) != 0 {
				t.Errorf("MigrationStatus() ran %q, want nothing", got)
			}
		})
	}
}

func TestMigrate_IgnoredEntries_AreNotFiles(t *testing.T) {
	db, state, _ := newFakeDB(t)
	files := fstest.MapFS{
		"README.md":             file("# migrations"),
		"notes.txt":             file(""),
		"archive/0001_a.sql":    file("not at the root"),
		"archive/0009_z.up.sql": file("not at the root"),
	}

	got, err := database.MigrationStatus(context.Background(), db, files)

	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("MigrationStatus() = %v, want no migrations", got)
	}
	if len(state.logged()) == 0 {
		t.Errorf("MigrationStatus() ran nothing, want it to read the history")
	}
}
