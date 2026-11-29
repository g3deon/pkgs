package qb

import (
	"fmt"
	"slices"
	"strings"
)

// Index names the columns a table is read by.
type Index struct {
	Name    string // the name the guide uses: its first column ("user_id")
	Columns []string
}

// TableMetadata declares a table. Table and column names are quoted with ", so they must match
// [a-z_][a-z0-9_]*.
type TableMetadata struct {
	Name       string
	Columns    []string // in the order a repository scans them
	PrimaryKey []string
	Indexes    []Index
}

// Table builds the statements of one table.
type Table struct {
	name       string
	columns    []string
	primaryKey []string
	indexes    []Index
}

// NewTable validates md and keeps a copy of it, so the caller changing md later does not change the
// table. It panics, naming the table, on an empty name, no columns, a repeated column, a key or index
// column that is not a column or is repeated within its key or index, an index without a name or
// columns, a repeated index name, or an identifier that is not [a-z_][a-z0-9_]*.
func NewTable(md *TableMetadata) *Table {
	t := &Table{
		name:       md.Name,
		columns:    slices.Clone(md.Columns),
		primaryKey: slices.Clone(md.PrimaryKey),
	}
	for _, ix := range md.Indexes {
		t.indexes = append(t.indexes, Index{Name: ix.Name, Columns: slices.Clone(ix.Columns)})
	}
	t.validate()
	return t
}

func (t *Table) validate() {
	if !isIdentifier(t.name) {
		t.fail("the table name must match [a-z_][a-z0-9_]*")
	}
	if len(t.columns) == 0 {
		t.fail("it has no columns")
	}
	for i, c := range t.columns {
		if !isIdentifier(c) {
			t.fail("column %q must match [a-z_][a-z0-9_]*", c)
		}
		if slices.Contains(t.columns[:i], c) {
			t.fail("column %q is repeated", c)
		}
	}
	for i, c := range t.primaryKey {
		if !slices.Contains(t.columns, c) {
			t.fail("primary key column %q is not a column", c)
		}
		if slices.Contains(t.primaryKey[:i], c) {
			t.fail("primary key column %q is repeated", c)
		}
	}
	seen := map[string]bool{}
	for _, ix := range t.indexes {
		if ix.Name == "" {
			t.fail("an index has no name")
		}
		if seen[ix.Name] {
			t.fail("index %q is repeated", ix.Name)
		}
		seen[ix.Name] = true
		if len(ix.Columns) == 0 {
			t.fail("index %q has no columns", ix.Name)
		}
		for i, c := range ix.Columns {
			if !slices.Contains(t.columns, c) {
				t.fail("index %q column %q is not a column", ix.Name, c)
			}
			if slices.Contains(ix.Columns[:i], c) {
				t.fail("index %q column %q is repeated", ix.Name, c)
			}
		}
	}
}

func (t *Table) fail(format string, args ...any) {
	panic(fmt.Sprintf("qb: table %q: %s", t.name, fmt.Sprintf(format, args...)))
}

// Insert inserts a row with every column.
func (t *Table) Insert() *Statement {
	var b builder
	b.write("INSERT INTO " + quote(t.name) + " (" + quoteAll(t.columns) + ") VALUES (")
	for i, c := range t.columns {
		if i > 0 {
			b.write(", ")
		}
		b.param(c)
	}
	return b.write(")").statement()
}

// Get reads a row, every column, by its primary key. It panics on a table without a primary key.
func (t *Table) Get() *Statement {
	t.needKey("Get")
	var b builder
	b.write("SELECT " + quoteAll(t.columns) + " FROM " + quote(t.name) + " WHERE ")
	t.equal(&b, t.primaryKey)
	return b.statement()
}

// UpdateVersioned sets every non-key column of the row at the version the caller read and raises
// versionColumn by one, so an update of a stale or deleted row changes nothing. The parameters are the
// columns to set, the primary key and the version read, in that order. It panics on a table without a
// primary key, and on a versionColumn that is not a column or is part of the key.
func (t *Table) UpdateVersioned(versionColumn string) *Statement {
	t.needKey("UpdateVersioned")
	if !slices.Contains(t.columns, versionColumn) {
		t.fail("UpdateVersioned: version column %q is not a column", versionColumn)
	}
	if slices.Contains(t.primaryKey, versionColumn) {
		t.fail("UpdateVersioned: version column %q is part of the primary key", versionColumn)
	}
	var b builder
	b.write("UPDATE " + quote(t.name) + " SET ")
	for _, c := range t.columns {
		if c == versionColumn || slices.Contains(t.primaryKey, c) {
			continue
		}
		b.write(quote(c) + " = ").param(c).write(", ")
	}
	b.write(quote(versionColumn) + " = " + quote(versionColumn) + " + 1 WHERE ")
	t.equal(&b, t.primaryKey)
	b.write(" AND " + quote(versionColumn) + " = ").param(versionColumn)
	return b.statement()
}

// Delete deletes a row by its primary key. It panics on a table without a primary key.
func (t *Table) Delete() *Statement {
	t.needKey("Delete")
	var b builder
	b.write("DELETE FROM " + quote(t.name) + " WHERE ")
	t.equal(&b, t.primaryKey)
	return b.statement()
}

// SelectByIndexAll reads every row, every column, whose index columns equal the parameters, newest
// first: ordered by every primary key column, descending. It panics on an unknown index and on a table
// without a primary key, which has no order to call newest.
func (t *Table) SelectByIndexAll(index string) *Statement {
	t.needKey("SelectByIndexAll")
	i := slices.IndexFunc(t.indexes, func(ix Index) bool { return ix.Name == index })
	if i < 0 {
		t.fail("SelectByIndexAll: unknown index %q", index)
	}
	var b builder
	b.write("SELECT " + quoteAll(t.columns) + " FROM " + quote(t.name) + " WHERE ")
	t.equal(&b, t.indexes[i].Columns)
	desc := make([]string, len(t.primaryKey))
	for j, c := range t.primaryKey {
		desc[j] = quote(c) + " DESC"
	}
	b.write(" ORDER BY " + strings.Join(desc, ", "))
	return b.statement()
}

func (t *Table) needKey(method string) {
	if len(t.primaryKey) == 0 {
		t.fail("%s needs a primary key", method)
	}
}

// equal writes `"a" = ? AND "b" = ?` for columns.
func (t *Table) equal(b *builder, columns []string) {
	for i, c := range columns {
		if i > 0 {
			b.write(" AND ")
		}
		b.write(quote(c) + " = ").param(c)
	}
}

func quote(identifier string) string { return `"` + identifier + `"` }

func quoteAll(identifiers []string) string {
	quoted := make([]string, len(identifiers))
	for i, id := range identifiers {
		quoted[i] = quote(id)
	}
	return strings.Join(quoted, ", ")
}

// isIdentifier reports whether s matches [a-z_][a-z0-9_]*, so quoting it needs no escaping.
func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '_' || c >= 'a' && c <= 'z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}
