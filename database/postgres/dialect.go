package postgres

import (
	"errors"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/fault"
)

type dialect struct{}

func (dialect) Name() string { return "postgres" }

func (dialect) Placeholder(n int) string { return "$" + strconv.Itoa(n) }

// Classify gives the common code of what database.Wrap has not already caught (no rows, the context's
// errors, driver.ErrBadConn). The zero Code for anything else makes Wrap say ErrQuery.
func (dialect) Classify(err error) (fault.Code, string) {
	// Before PgError: a login the server refuses is a ConnectError wrapping a PgError (28P01, 28000),
	// and it means the database cannot be reached, not that a query was wrong.
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		return database.ErrUnavailable, ""
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return classifyServer(pgErr)
	}
	// The connection died mid-call: the server said nothing, so there is no PgError.
	var netErr net.Error
	if errors.Is(err, pgconn.ErrConnClosed) || errors.As(err, &netErr) || errors.Is(err, io.ErrUnexpectedEOF) {
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

// classifyServer maps an error the server reported by its SQLSTATE.
func classifyServer(e *pgconn.PgError) (fault.Code, string) {
	switch e.Code {
	case "23505": // unique_violation
		return database.ErrUniqueViolation, uniqueKey(e)
	case "23503": // foreign_key_violation
		return database.ErrForeignKeyViolation, ""
	case "40001", "40P01": // serialization_failure, deadlock_detected
		return database.ErrConflict, ""
	case "57014": // query_canceled: a statement timeout; a canceled context never reaches here
		return database.ErrTimeout, ""
	case "57P01", "57P02", "57P03", // admin shutdown, crash shutdown, cannot connect now
		"53300", // too_many_connections
		"55P03": // lock_not_available (NOWAIT, lock_timeout)
		return database.ErrUnavailable, ""
	}
	if strings.HasPrefix(e.Code, "08") { // connection_exception
		return database.ErrUnavailable, ""
	}
	return fault.Code{}, ""
}

// uniqueKey is "table.column" of a unique violation, the first column of an index on several, built
// from the error's fields and never from the row's values:
//
//  1. Detail "Key (<cols>)=(<values>) already exists": the columns between the first "(" and the
//     first ")=(". The anchor is the parenthesis and not the word "Key", which the server translates
//     (lc_messages); columns come before values, so a value holding ")=(" cannot reach them.
//  2. Otherwise (Detail is empty when the role cannot SELECT the columns, and an expression index
//     lists lower(email), not a column) the constraint name by G3deon's naming <table>_<column>_key.
//  3. Otherwise "": a primary key without Detail, or a name that follows no convention.
//
// A column must match [a-z_][a-z0-9_]*, the identifiers qb allows.
func uniqueKey(e *pgconn.PgError) string {
	if e.TableName == "" {
		return ""
	}
	if column := detailColumn(e.Detail); column != "" {
		return e.TableName + "." + column
	}
	if column := nameColumn(e.TableName, e.ConstraintName); column != "" {
		return e.TableName + "." + column
	}
	return ""
}

// detailColumn is the first column in a Detail's column list, or "" when there is none or it is not
// an identifier.
func detailColumn(detail string) string {
	_, rest, ok := strings.Cut(detail, "(")
	if !ok {
		return ""
	}
	columns, _, ok := strings.Cut(rest, ")=(")
	if !ok {
		return ""
	}
	first, _, _ := strings.Cut(columns, ",")
	first = strings.TrimSpace(first)
	if !isIdentifier(first) {
		return ""
	}
	return first
}

// nameColumn is what is left of a constraint name after "<table>_" and "_key". It cuts the name by
// those two ends and never on "_", because table and column names hold underscores.
func nameColumn(table, constraint string) string {
	rest, ok := strings.CutPrefix(constraint, table+"_")
	if !ok {
		return ""
	}
	column, ok := strings.CutSuffix(rest, "_key")
	if !ok || !isIdentifier(column) {
		return ""
	}
	return column
}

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
