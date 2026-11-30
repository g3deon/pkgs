package turso

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

// dialect is a database.MigrationGuard: see that interface for why a migration needs foreign keys off.
var _ database.MigrationGuard = dialect{}

func (dialect) BeforeMigration(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=OFF")
	return err
}

// CheckMigration checks every foreign key itself, because Turso's PRAGMA foreign_key_check returns no
// rows whatever the data: with enforcement off for the migration, it is the only thing left that can
// tell a file that leaves a reference pointing at nothing. Only the child table is named in the error,
// never a row.
func (dialect) CheckMigration(ctx context.Context, tx *sql.Tx) error {
	keys, err := readForeignKeys(ctx, tx)
	if err != nil {
		return err
	}
	tables, err := readTables(ctx, tx)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := checkForeignKey(ctx, tx, tables, key); err != nil {
			return err
		}
	}
	return nil
}

func (dialect) AfterMigration(ctx context.Context, conn *sql.Conn) error {
	_, err := conn.ExecContext(ctx, "PRAGMA foreign_keys=ON")
	return err
}

// foreignKey is one FOREIGN KEY clause: from and to are parallel column lists, to empty when the
// clause names only the parent table.
type foreignKey struct {
	child, parent string
	from, to      []string
}

// readForeignKeys lists the keys of every table, grouping the pragma's rows (one per column) by table
// and key id.
func readForeignKeys(ctx context.Context, tx *sql.Tx) ([]foreignKey, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name, f.id, f.seq, f."table", f."from", f."to"
FROM sqlite_schema m, pragma_foreign_key_list(m.name) f
WHERE m.type = 'table'
ORDER BY m.name, f.id, f.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []foreignKey
	lastID := -1
	for rows.Next() {
		var child, parent, from string
		var id, seq int
		var to sql.NullString
		if err := rows.Scan(&child, &id, &seq, &parent, &from, &to); err != nil {
			return nil, err
		}
		if n := len(keys); n == 0 || keys[n-1].child != child || lastID != id {
			keys = append(keys, foreignKey{child: child, parent: parent})
			lastID = id
		}
		key := &keys[len(keys)-1]
		key.from = append(key.from, from)
		// The pragma gives no column when the clause names only the parent, as empty text here and as
		// NULL in SQLite.
		if to.Valid && to.String != "" {
			key.to = append(key.to, to.String)
		}
	}
	return keys, rows.Err()
}

// readTables returns the names of the tables, lowercased: SQLite's identifiers ignore ASCII case, so
// REFERENCES Orgs (ID) names the table orgs and its column id.
func readTables(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	names, err := readNames(ctx, tx, "SELECT name FROM sqlite_schema WHERE type = 'table'")
	if err != nil {
		return nil, err
	}
	tables := make(map[string]bool, len(names))
	for _, name := range names {
		tables[asciiLower(name)] = true
	}
	return tables, nil
}

// checkForeignKey fails with the child table when the key cannot hold: its parent or one of the
// parent's columns is gone, the column lists do not pair up, or a row references a parent row that does
// not exist.
func checkForeignKey(ctx context.Context, tx *sql.Tx, tables map[string]bool, key foreignKey) error {
	broken := fault.New(database.ErrMigrate, "table", key.child)
	if !tables[asciiLower(key.parent)] {
		return broken
	}
	if len(key.to) == 0 {
		primary, err := readNames(ctx, tx, "SELECT name FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", key.parent)
		if err != nil {
			return err
		}
		key.to = primary
	}
	if len(key.from) == 0 || len(key.from) != len(key.to) {
		return broken
	}
	// Before the query is built, so a column that is gone is this fault and not the engine's "no such
	// column", which would carry no table.
	columns, err := readNames(ctx, tx, "SELECT name FROM pragma_table_info(?)", key.parent)
	if err != nil {
		return err
	}
	for _, name := range key.to {
		if !slices.ContainsFunc(columns, func(c string) bool { return asciiLower(c) == asciiLower(name) }) {
			return broken
		}
	}

	orphaned, err := hasRow(ctx, tx, orphanQuery(key))
	if err != nil {
		return err
	}
	if orphaned {
		return broken
	}
	return nil
}

// orphanQuery selects one row of the child that has a reference and no parent row. A reference with
// any NULL column is not checked, as SQLite does not enforce it. Both tables are aliased: a key that
// references its own table would otherwise bind the child's column to the subquery's table and
// compare each row with itself.
func orphanQuery(key foreignKey) string {
	var b strings.Builder
	b.WriteString("SELECT 1 FROM " + quote(key.child) + " AS c WHERE ")
	for _, column := range key.from {
		b.WriteString("c." + quote(column) + " IS NOT NULL AND ")
	}
	b.WriteString("NOT EXISTS (SELECT 1 FROM " + quote(key.parent) + " AS p WHERE ")
	for i, column := range key.to {
		if i > 0 {
			b.WriteString(" AND ")
		}
		b.WriteString("p." + quote(column) + " = c." + quote(key.from[i]))
	}
	b.WriteString(") LIMIT 1")
	return b.String()
}

// readNames reads the first column of a query as text and closes its rows, so the transaction's one
// connection is free for the next query.
func readNames(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// hasRow reports whether the query returns a row.
func hasRow(ctx context.Context, tx *sql.Tx, query string) (bool, error) {
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	found := rows.Next()
	return found, rows.Err()
}

// quote is an identifier as SQL writes it: in double quotes, a quote inside doubled.
func quote(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// asciiLower lowercases only A-Z, which is all SQLite folds in an identifier.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}
