//go:build integration

package sqlite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

const (
	ok1 = "CREATE TABLE orgs (id INTEGER PRIMARY KEY);"
	ok2 = "CREATE TABLE users (id INTEGER PRIMARY KEY); INSERT INTO users VALUES (1);"
)

func migration(content string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(content)} }

// tableExists asks sqlite_master, so it works whatever the migrations created.
func tableExists(t *testing.T, db *database.DB, name string) bool {
	t.Helper()
	var n int
	row := db.QueryRow(context.Background(), qb.Raw("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = :name"), qb.M{"name": name})
	if err := row.Scan(&n); err != nil {
		t.Fatalf("looking for table %q: %v", name, err)
	}
	return n == 1
}

// appliedLogs are the versions of the "database.migration.applied" lines in logs, in order.
func appliedLogs(t *testing.T, logs *bytes.Buffer) []int {
	t.Helper()
	var versions []int
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var entry struct {
			Msg     string `json:"msg"`
			Level   string `json:"level"`
			Version int    `json:"version"`
			Name    string `json:"name"`
			Took    *int64 `json:"took"`
		}
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		if entry.Msg != "database.migration.applied" {
			continue
		}
		if entry.Level != "INFO" || entry.Took == nil || entry.Name == "" {
			t.Errorf("log line %q: want level INFO with name and took", line)
		}
		versions = append(versions, entry.Version)
	}
	return versions
}

func TestMigrate_AppliesInOrderOnce(t *testing.T) {
	db, logs := openTemp(t)
	ctx := context.Background()
	files := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_users.up.sql": migration(ok2), "README.md": migration("# migrations")}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	var users int
	if err := db.QueryRow(ctx, qb.Raw("SELECT count(*) FROM users"), nil).Scan(&users); err != nil || users != 1 {
		t.Errorf("count(users) = %d, %v, want 1", users, err)
	}
	if got, want := appliedLogs(t, logs), []int{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("applied lines = %v, want %v", got, want)
	}

	if err := database.Migrate(ctx, db, files); err != nil {
		t.Fatalf("second Migrate() error = %v", err)
	}
	if got, want := appliedLogs(t, logs), []int{1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("applied lines after a second run = %v, want %v", got, want)
	}

	status, err := database.MigrationStatus(ctx, db, files)
	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 {
		t.Fatalf("MigrationStatus() = %v, want 2 entries", status)
	}
	for i, want := range []struct {
		version int
		name    string
	}{{1, "0001_orgs.up.sql"}, {2, "0002_users.up.sql"}} {
		got := status[i]
		if got.Version != want.version || got.Name != want.name || !got.Applied || got.AppliedAt.IsZero() {
			t.Errorf("status[%d] = %+v, want version %d, name %q, applied with a time", i, got, want.version, want.name)
		}
	}
}

func TestMigrate_FailingFile_RollsBackItKeepsEarlier(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	bad := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_bad.up.sql": migration("CREATE TABLE c (x INT); INSERT INTO missing VALUES (1);")}

	err := database.Migrate(ctx, db, bad)

	if !fault.Is(err, database.ErrMigrate) {
		t.Fatalf("Migrate() error = %v, want ErrMigrate", err)
	}
	if !strings.Contains(err.Error(), "version=2") {
		t.Errorf("Migrate() error = %q, want it to name version=2", err)
	}
	if tableExists(t, db, "c") {
		t.Errorf("table c exists, want the failing file rolled back")
	}
	if !tableExists(t, db, "orgs") {
		t.Errorf("table orgs is missing, want the earlier file kept")
	}
	status, err := database.MigrationStatus(ctx, db, bad)
	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 || !status[0].Applied || status[1].Applied {
		t.Errorf("MigrationStatus() = %+v, want 1 applied and 2 pending", status)
	}

	fixed := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_bad.up.sql": migration(ok2)}
	if err := database.Migrate(ctx, db, fixed); err != nil {
		t.Fatalf("Migrate() after the fix error = %v", err)
	}
	if !tableExists(t, db, "users") {
		t.Errorf("table users is missing after the fixed file ran")
	}
}

func TestMigrate_ChangedAppliedFile_RefusesAll(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	if err := database.Migrate(ctx, db, fstest.MapFS{"0001_orgs.up.sql": migration(ok1)}); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	edited := fstest.MapFS{"0001_orgs.up.sql": migration(ok1 + "\n-- edited"), "0002_users.up.sql": migration(ok2)}

	err := database.Migrate(ctx, db, edited)

	if !fault.Is(err, database.ErrMigrationChanged) {
		t.Fatalf("Migrate() error = %v, want ErrMigrationChanged", err)
	}
	if !strings.Contains(err.Error(), "version=1") {
		t.Errorf("Migrate() error = %q, want it to name version=1", err)
	}
	if tableExists(t, db, "users") {
		t.Errorf("table users exists, want nothing to run when an applied file changed")
	}
}

func TestMigrate_RemovedAppliedFile_Refuses(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	both := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_users.up.sql": migration(ok2)}
	if err := database.Migrate(ctx, db, both); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}

	err := database.Migrate(ctx, db, fstest.MapFS{"0002_users.up.sql": migration(ok2)})

	if !fault.Is(err, database.ErrMigrationChanged) {
		t.Errorf("Migrate() error = %v, want ErrMigrationChanged", err)
	}
}

func TestMigrate_OlderPendingFile_Refused(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	applied := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0003_c.up.sql": migration("CREATE TABLE c (x INT);")}
	if err := database.Migrate(ctx, db, applied); err != nil {
		t.Fatalf("first Migrate() error = %v", err)
	}
	applied["0002_users.up.sql"] = migration(ok2)

	err := database.Migrate(ctx, db, applied)

	if !fault.Is(err, database.ErrMigrationFiles) {
		t.Fatalf("Migrate() error = %v, want ErrMigrationFiles", err)
	}
	if !strings.Contains(err.Error(), "version=2") {
		t.Errorf("Migrate() error = %q, want it to name version=2", err)
	}
	if tableExists(t, db, "users") {
		t.Errorf("table users exists, want the older file not run")
	}
}

func TestMigrationStatus_ChangedAppliedFile_SameFault(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	if err := database.Migrate(ctx, db, fstest.MapFS{"0001_orgs.up.sql": migration(ok1)}); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	_, err := database.MigrationStatus(ctx, db, fstest.MapFS{"0001_orgs.up.sql": migration(ok1 + "\n-- edited")})

	if !fault.Is(err, database.ErrMigrationChanged) {
		t.Errorf("MigrationStatus() error = %v, want ErrMigrationChanged", err)
	}
}

func TestMigrationStatus_FreshDatabase_AllPending(t *testing.T) {
	db, _ := openTemp(t)
	files := fstest.MapFS{"0001_orgs.up.sql": migration(ok1), "0002_users.up.sql": migration(ok2)}

	status, err := database.MigrationStatus(context.Background(), db, files)

	if err != nil {
		t.Fatalf("MigrationStatus() error = %v", err)
	}
	if len(status) != 2 {
		t.Fatalf("MigrationStatus() = %+v, want 2 entries", status)
	}
	for _, m := range status {
		if m.Applied || !m.AppliedAt.IsZero() {
			t.Errorf("entry %+v, want pending with a zero time", m)
		}
	}
	if !tableExists(t, db, "schema_migrations") {
		t.Errorf("schema_migrations is missing")
	}
	for _, name := range []string{"orgs", "users"} {
		if tableExists(t, db, name) {
			t.Errorf("table %q exists, want status to create only schema_migrations", name)
		}
	}
}

// A trigger body has ':' and ';' that a statement parser would mistake for parameters or ends.
func TestMigrate_TriggerFile_RunsVerbatim(t *testing.T) {
	db, _ := openTemp(t)
	ctx := context.Background()
	trigger := `CREATE TABLE audit (note TEXT);
CREATE TABLE items (id INTEGER PRIMARY KEY);
-- note: the trigger below writes ':id'
CREATE TRIGGER items_audit AFTER INSERT ON items BEGIN INSERT INTO audit VALUES ('inserted:' || NEW.id); END;`

	if err := database.Migrate(ctx, db, fstest.MapFS{"0001_items.up.sql": migration(trigger)}); err != nil {
		t.Fatalf("Migrate() error = %v", err)
	}

	mustExec(t, db, "INSERT INTO items (id) VALUES (7)")
	var note string
	if err := db.QueryRow(ctx, qb.Raw("SELECT note FROM audit"), nil).Scan(&note); err != nil || note != "inserted:7" {
		t.Errorf("audit note = %q, %v, want inserted:7", note, err)
	}
}
