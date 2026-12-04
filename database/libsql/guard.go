package libsql

import (
	"context"
	"database/sql"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// dialect is a database.MigrationGuard: see that interface for why a migration needs foreign keys off.
// The pragma belongs to the server-side stream of the connection the pool gave, which Migrate keeps for
// the whole file, so it holds from BeforeMigration to AfterMigration.
var _ database.MigrationGuard = dialect{}

func (dialect) BeforeMigration(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF")
	return err
}

// CheckMigration runs the check SQLite offers in place of the enforcement that was off: any row is a
// reference that points at nothing. Only the child table is named, never the row.
func (dialect) CheckMigration(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if rows.Next() {
		var table string
		var rowid, parent, fkid any
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return err
		}
		return fault.New(database.ErrMigrate, "table", table)
	}
	return rows.Err()
}

func (dialect) AfterMigration(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
	return err
}
