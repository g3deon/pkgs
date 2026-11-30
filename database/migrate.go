package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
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

// A name that is a migration's but for its case is a typo that would otherwise skip the file silently
// on an engine with a case-sensitive file system (and apply it on one without).
var migrationFileNameAnyCase = regexp.MustCompile(`(?i)^\d{4}_[a-z0-9_]+\.up\.sql$`)

// MigrationGuard is what a Dialect implements when its engine cannot change some tables inside the
// transaction that holds the migration, and needs the connection around it.
//
// It exists for SQLite: rebuilding a table other tables reference (create the new one, copy, drop the
// old, rename) needs foreign keys off, or the drop silently deletes the rows that CASCADE on it and
// nulls those that SET NULL, and with no action it cannot run at all; and the setting is a no-op
// inside a transaction. So Migrate gives each file one connection, calls BeforeMigration on it, runs
// the file and its record in a transaction on it, calls CheckMigration before the commit, and calls
// AfterMigration whatever happened. An engine without it has its files run on the pool as they are.
type MigrationGuard interface {
	// BeforeMigration runs on the connection before its transaction begins.
	BeforeMigration(ctx context.Context, conn *sql.Conn) error

	// CheckMigration runs in the transaction after the file and its record; an error rolls it back.
	// It must not put row values in the error: it reaches the logs.
	CheckMigration(ctx context.Context, tx *sql.Tx) error

	// AfterMigration runs on the connection after the transaction ended, whether it committed or not,
	// and undoes what BeforeMigration did. When it fails the connection is discarded, so the pool never
	// hands out one left in the wrong mode, and Migrate logs a warning: the file is already applied.
	AfterMigration(ctx context.Context, conn *sql.Conn) error
}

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
// migrations (a program passes fs.Sub of its embed.FS); other files not ending in .sql are ignored,
// but a name that matches only when case is ignored (0001_x.UP.SQL) is refused as a typo.
//
// Nothing runs unless every file is valid (ErrMigrationFiles), every recorded migration is still a
// file with the checksum it had (ErrMigrationChanged), and no pending file is older than the newest
// recorded one (ErrMigrationFiles): it was written against an older schema. A file that fails is
// rolled back and the ones before it stay applied (ErrMigrate).
//
// Two migrators at once are safe: the second fails with ErrMigrate when it records a version the first
// recorded, so nothing is applied twice. Called with the context of an [DB.InTx] it is refused
// (ErrMigrate, reason "inside a transaction"), as is [MigrationStatus].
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
	// A file inside a transaction would join it, and the guard could not turn foreign keys off there: a
	// table rebuild would lose the rows that cascade from it without a word.
	if db.txFrom(ctx) != nil {
		return nil, nil, fault.New(ErrMigrate, "op", op, "reason", "inside a transaction")
	}
	files, err := readMigrationFiles(migrations)
	if err != nil {
		return nil, nil, err
	}
	if _, err := db.Exec(ctx, createHistory, nil); err != nil {
		// Two first migrators on PostgreSQL both pass IF NOT EXISTS, and the second fails on the
		// catalog's unique index: that is a migrator that lost the race, not a duplicate record.
		return nil, nil, fault.Wrap(db.Wrap(err, "op", op), ErrMigrate, "reason", "history table")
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
		if entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(name, ".sql") {
			if migrationFileNameAnyCase.MatchString(name) {
				return nil, fault.New(ErrMigrationFiles, "file", name)
			}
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
	run := func(ctx context.Context) error {
		// Straight to the executor: qb.Raw would read a ':' in a trigger body or a comment as a
		// parameter. Wrapped here so a timeout in the middle of the file is ErrTimeout too.
		if _, err := db.on(ctx).ExecContext(ctx, f.sql); err != nil {
			return db.Wrap(err, "op", "database.Migrate")
		}
		_, err := db.Exec(ctx, insertHistory, qb.M{
			"version":    f.version,
			"name":       f.name,
			"checksum":   f.checksum,
			"applied_at": time.Now().UTC().Format(time.RFC3339Nano),
		})
		return db.Wrap(err, "op", "database.Migrate")
	}

	var err error
	if guard, ok := db.dialect.(MigrationGuard); ok {
		err = db.applyGuarded(ctx, guard, f, run)
	} else {
		err = db.InTx(ctx, run)
	}
	if err != nil {
		return fault.Wrap(err, ErrMigrate, "version", f.version)
	}
	db.logger.InfoContext(ctx, "database.migration.applied", "version", f.version, "name", f.name, "took", time.Since(start))
	return nil
}

// applyGuarded runs run in a transaction on a connection of its own, between the guard's calls.
func (db *DB) applyGuarded(ctx context.Context, guard MigrationGuard, f migrationFile, run func(context.Context) error) error {
	conn, err := db.sql.Conn(ctx)
	if err != nil {
		return db.Wrap(err, "op", "database.Migrate")
	}
	defer conn.Close()

	// Deferred before BeforeMigration, which may fail halfway. It uses a context that cannot end: a
	// migration canceled in the middle must still get its connection back in order. A failure is a
	// warning and not the result: by then the file is committed, and an error would invite a rerun of a
	// migration the history records. The connection is discarded, so it never serves another statement
	// in the wrong mode.
	defer func() {
		if err := guard.AfterMigration(context.WithoutCancel(ctx), conn); err != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			db.logger.WarnContext(ctx, "database.migration.restoreFailed", "version", f.version, "error", err)
		}
	}()

	if err := guard.BeforeMigration(ctx, conn); err != nil {
		return db.Wrap(err, "op", "database.Migrate")
	}
	check := func(ctx context.Context, tx *sql.Tx) error {
		return db.Wrap(guard.CheckMigration(ctx, tx), "op", "database.Migrate")
	}
	return db.inTx(ctx, conn.BeginTx, check, run)
}
