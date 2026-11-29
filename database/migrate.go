package database

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// Migration is one migration file and what the database knows of it.
type Migration struct {
	Version   int    // NNNN
	Name      string // the file's name
	Applied   bool
	AppliedAt time.Time // zero when pending
}

// A file is NNNN_<name>.up.sql: four digits so the directory listing is already in version order.
var migrationFileName = regexp.MustCompile(`^(\d{4})_[a-z0-9_]+\.up\.sql$`)

// The history table's types are the ones SQLite and PostgreSQL both accept, and applied_at is text so
// no engine's time type matters.
var (
	createHistory = qb.Raw(`CREATE TABLE IF NOT EXISTS schema_migrations (
	version BIGINT PRIMARY KEY,
	name TEXT NOT NULL,
	checksum TEXT NOT NULL,
	applied_at TEXT NOT NULL
)`)

	history = qb.NewTable(&qb.TableMetadata{
		Name:       "schema_migrations",
		Columns:    []string{"version", "name", "checksum", "applied_at"},
		PrimaryKey: []string{"version"},
	})
	insertHistory = history.Insert()
	selectHistory = qb.Raw(`SELECT "version", "name", "checksum", "applied_at" FROM "schema_migrations" ORDER BY "version"`)
)

type migrationFile struct {
	version  int
	name     string
	sql      string
	checksum string
}

type appliedMigration struct {
	version   int
	checksum  string
	appliedAt time.Time
}

// Migrate applies the files of migrations that the database has not recorded, in version order, each
// in its own transaction together with its record. Files are NNNN_<name>.up.sql at the root of
// migrations (a program passes fs.Sub of its embed.FS); other files not ending in .sql are ignored.
//
// Nothing runs unless every file is valid (ErrMigrationFiles), every recorded migration is still a
// file with the checksum it had (ErrMigrationChanged), and no pending file is older than the newest
// recorded one (ErrMigrationFiles): it was written against an older schema. A file that fails is
// rolled back and the ones before it stay applied (ErrMigrate).
//
// A program calls it from its migration command, never on startup, and never from a request.
func Migrate(ctx context.Context, db *DB, migrations fs.FS) error {
	files, applied, err := loadMigrations(ctx, db, migrations, "database.Migrate")
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, done := applied[f.version]; done {
			continue
		}
		if err := db.apply(ctx, f); err != nil {
			return err
		}
	}
	return nil
}

// MigrationStatus lists every file of migrations in version order with whether it was applied. It
// checks the files and the history as [Migrate] does and returns the same faults.
func MigrationStatus(ctx context.Context, db *DB, migrations fs.FS) ([]Migration, error) {
	files, applied, err := loadMigrations(ctx, db, migrations, "database.MigrationStatus")
	if err != nil {
		return nil, err
	}
	status := make([]Migration, len(files))
	for i, f := range files {
		status[i] = Migration{Version: f.version, Name: f.name}
		if a, ok := applied[f.version]; ok {
			status[i].Applied, status[i].AppliedAt = true, a.appliedAt
		}
	}
	return status, nil
}

// loadMigrations validates the files before it touches the database, so a bad directory runs nothing
// (not even the history table's creation), then checks them against the history.
func loadMigrations(ctx context.Context, db *DB, migrations fs.FS, op string) ([]migrationFile, map[int]appliedMigration, error) {
	files, err := readMigrationFiles(migrations)
	if err != nil {
		return nil, nil, err
	}
	if _, err := db.Exec(ctx, createHistory, nil); err != nil {
		return nil, nil, db.Wrap(err, "op", op)
	}
	recorded, err := db.readHistory(ctx, op)
	if err != nil {
		return nil, nil, err
	}
	if err := checkHistory(files, recorded); err != nil {
		return nil, nil, err
	}
	applied := make(map[int]appliedMigration, len(recorded))
	for _, a := range recorded {
		applied[a.version] = a
	}
	return files, applied, nil
}

// readMigrationFiles returns the valid files in version order: fs.ReadDir sorts by name, and four-digit
// versions sort the same as numbers.
func readMigrationFiles(migrations fs.FS) ([]migrationFile, error) {
	entries, err := fs.ReadDir(migrations, ".")
	if err != nil {
		return nil, fault.Wrap(err, ErrMigrationFiles, "file", ".")
	}
	var files []migrationFile
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".sql") {
			continue
		}
		match := migrationFileName.FindStringSubmatch(name)
		if match == nil {
			return nil, fault.New(ErrMigrationFiles, "file", name)
		}
		version, _ := strconv.Atoi(match[1])
		if version == 0 {
			return nil, fault.New(ErrMigrationFiles, "file", name)
		}
		if len(files) > 0 && files[len(files)-1].version == version {
			return nil, fault.New(ErrMigrationFiles, "file", name)
		}
		content, err := fs.ReadFile(migrations, name)
		if err != nil {
			return nil, fault.Wrap(err, ErrMigrationFiles, "file", name)
		}
		if len(strings.TrimSpace(string(content))) == 0 {
			return nil, fault.New(ErrMigrationFiles, "file", name)
		}
		sum := sha256.Sum256(content)
		files = append(files, migrationFile{version: version, name: name, sql: string(content), checksum: hex.EncodeToString(sum[:])})
	}
	return files, nil
}

// readHistory returns what the database recorded, in version order.
func (db *DB) readHistory(ctx context.Context, op string) ([]appliedMigration, error) {
	rows, err := db.Query(ctx, selectHistory, nil)
	if err != nil {
		return nil, db.Wrap(err, "op", op)
	}
	defer rows.Close()

	var recorded []appliedMigration
	for rows.Next() {
		var a appliedMigration
		var name, appliedAt string
		if err := rows.Scan(&a.version, &name, &a.checksum, &appliedAt); err != nil {
			return nil, db.Wrap(err, "op", op)
		}
		if a.appliedAt, err = time.Parse(time.RFC3339Nano, appliedAt); err != nil {
			return nil, fault.Wrap(err, ErrQuery, "op", op, "version", a.version)
		}
		recorded = append(recorded, a)
	}
	return recorded, db.Wrap(rows.Err(), "op", op)
}

// checkHistory refuses a history the files no longer match: an applied migration edited or removed
// (the guide: never edit an applied migration), or a new file numbered below an applied one.
func checkHistory(files []migrationFile, recorded []appliedMigration) error {
	byVersion := make(map[int]migrationFile, len(files))
	for _, f := range files {
		byVersion[f.version] = f
	}
	newest := 0
	done := make(map[int]bool, len(recorded))
	for _, a := range recorded {
		if f, ok := byVersion[a.version]; !ok || f.checksum != a.checksum {
			return fault.New(ErrMigrationChanged, "version", a.version)
		}
		done[a.version] = true
		newest = max(newest, a.version)
	}
	for _, f := range files {
		if !done[f.version] && f.version < newest {
			return fault.New(ErrMigrationFiles, "version", f.version)
		}
	}
	return nil
}

// apply runs one file and records it in one transaction, so a file that fails halfway leaves nothing.
func (db *DB) apply(ctx context.Context, f migrationFile) error {
	start := time.Now()
	err := db.InTx(ctx, func(ctx context.Context) error {
		// Straight to the executor: qb.Raw would read a ':' in a trigger body or a comment as a
		// parameter.
		if _, err := db.on(ctx).ExecContext(ctx, f.sql); err != nil {
			return err
		}
		_, err := db.Exec(ctx, insertHistory, qb.M{
			"version":    f.version,
			"name":       f.name,
			"checksum":   f.checksum,
			"applied_at": time.Now().UTC().Format(time.RFC3339Nano),
		})
		return err
	})
	if err != nil {
		return fault.Wrap(err, ErrMigrate, "version", f.version)
	}
	db.logger.InfoContext(ctx, "database.migration.applied", "version", f.version, "name", f.name, "took", time.Since(start))
	return nil
}
