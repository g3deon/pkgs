package libsql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// dialect is a database.MigrationGuard: see that interface for why a migration needs foreign keys off.
// Foreign keys are a setting of the server-side stream of the connection the pool gave, which Migrate
// keeps for the whole file. SQLite ignores the pragma inside a transaction, and Turso Cloud closes a
// stream when a statement ends outside one, so the pragma cannot be a request of its own: the
// connection sends it with the BEGIN (see conn.BeginTx), and BeforeMigration only asks for that.
var _ database.MigrationGuard = dialect{}

func (dialect) BeforeMigration(_ context.Context, c *sql.Conn) error {
	return c.Raw(func(driverConn any) error {
		cn, ok := driverConn.(*conn)
		if !ok {
			return errors.New("libsql: the connection is not the engine's")
		}
		cn.foreignKeysOffAtBegin = true
		return nil
	})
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

// AfterMigration turns foreign keys back on, on a server that keeps the stream (sqld). On one that
// closed it with the COMMIT (Cloud) the connection is already unusable and the setting went with the
// stream: nothing to restore, and the pool replaces the connection.
func (dialect) AfterMigration(ctx context.Context, c *sql.Conn) error {
	_ = c.Raw(func(driverConn any) error {
		if cn, ok := driverConn.(*conn); ok {
			cn.foreignKeysOffAtBegin = false // BeginTx never ran, or failed before it consumed the request
		}
		return nil
	})
	_, err := c.ExecContext(ctx, "PRAGMA foreign_keys=ON")
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) {
		return nil
	}
	return err
}
