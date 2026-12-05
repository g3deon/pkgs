package libsql_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

// statement is what every error below answers to. Its text must never reach an error or a log line.
const statement = "INSERT INTO p (e) VALUES ('leaky-literal')"

// openFake opens the engine on a fake whose answer to statement is rep.
func openFake(t *testing.T, rep reply) *database.DB {
	t.Helper()
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) {
		if sql == statement {
			return rep, true
		}
		return reply{}, false
	})
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// The server's message is classified by its fixed phrase after "SQLite error: ", whatever precedes it:
// the HTTP protocol gives it alone and the WebSocket one behind the statement's text.
func TestWrap_ServerMessage_Classified(t *testing.T) {
	const ws = "unable to execute " + statement + ": "
	tests := []struct {
		name     string
		give     string
		wantCode fault.Code
		wantKey  string
	}{
		{"unique", "SQLite error: UNIQUE constraint failed: p.e", database.ErrUniqueViolation, "p.e"},
		{"unique, WebSocket form", ws + "SQLite error: UNIQUE constraint failed: p.e", database.ErrUniqueViolation, "p.e"},
		{"primary key", "SQLite error: UNIQUE constraint failed: p.id", database.ErrUniqueViolation, "p.id"},
		{"unique on several columns, first is the key", "SQLite error: UNIQUE constraint failed: members.org_id, members.user_id", database.ErrUniqueViolation, "members.org_id"},
		{"unique on an expression index, no key", "SQLite error: UNIQUE constraint failed: index 'handles_lower_name'", database.ErrUniqueViolation, ""},
		{"foreign key", "SQLite error: FOREIGN KEY constraint failed", database.ErrForeignKeyViolation, ""},
		{"foreign key, WebSocket form", ws + "SQLite error: FOREIGN KEY constraint failed", database.ErrForeignKeyViolation, ""},
		{"locked", "SQLite error: database is locked", database.ErrUnavailable, ""},
		{"locked, WebSocket form", ws + "SQLite error: database is locked", database.ErrUnavailable, ""},
		{"busy", "SQLite error: database is busy", database.ErrUnavailable, ""},
		{"table locked", "SQLite error: database table is locked", database.ErrUnavailable, ""},
		// SQLite's engine maps neither: consistency wins.
		{"not null", "SQLite error: NOT NULL constraint failed: p.e", database.ErrQuery, ""},
		{"check", "SQLite error: CHECK constraint failed: n > 0", database.ErrQuery, ""},
		{"trigger", "SQLite error: negative not allowed", database.ErrQuery, ""},
		{"no such table", "SQLite error: no such table: nope", database.ErrQuery, ""},
		{"a phrase with no SQLite error before it", "UNIQUE constraint failed: p.e", database.ErrQuery, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openFake(t, reply{err: tt.give})

			_, err := db.Exec(context.Background(), qb.Raw(statement), nil)
			got := db.Wrap(err, "op", "test")

			if !fault.Is(got, tt.wantCode) {
				t.Fatalf("Wrap() = %v, want %v", got, tt.wantCode)
			}
			if tt.wantKey != "" && !database.IsUniqueViolation(got, tt.wantKey) {
				t.Errorf("IsUniqueViolation(%v, %q) = false", got, tt.wantKey)
			}
			if tt.wantKey == "" && fault.Is(got, database.ErrUniqueViolation) && database.IsUniqueViolation(got, "p.e") {
				t.Errorf("got a key where none was wanted: %v", got)
			}
			// The statement is the caller's SQL and may carry literals: neither the error nor its log
			// line holds it, though the WebSocket form of the message does.
			for _, text := range []string{got.Error(), logLine(got)} {
				if strings.Contains(text, "leaky-literal") || strings.Contains(text, "unable to execute") {
					t.Errorf("the statement reached %q", text)
				}
			}
		})
	}
}

func TestWrap_ServerMessage_KeepsTheSQLiteMessageInTheLog(t *testing.T) {
	db := openFake(t, reply{err: "unable to execute " + statement + ": SQLite error: UNIQUE constraint failed: p.e"})

	_, err := db.Exec(context.Background(), qb.Raw(statement), nil)
	got := logLine(db.Wrap(err))

	if !strings.Contains(got, "SQLite error: UNIQUE constraint failed: p.e") {
		t.Errorf("log %q does not name the violated constraint", got)
	}
}

// A message that is not SQLite's may hold anything the server was asked: only a fixed text is kept.
func TestWrap_OtherServerMessages_NothingKept(t *testing.T) {
	tests := []struct {
		name string
		give reply
		want fault.Code
	}{
		{"parse error", reply{err: "SQL string could not be parsed: syntax error around L1:6: `leaky-literal`"}, database.ErrQuery},
		{"unknown", reply{err: "something about leaky-literal"}, database.ErrQuery},
		// sqld ends a transaction held past its limit and says only this.
		{"transaction timed out", reply{err: "Transaction timed out"}, database.ErrTimeout},
		// A transaction idle for more than 10 seconds: sqld forgets the stream and answers a bare 400 (an
		// empty body; every other 400 of its has a text), Cloud says the transaction was rolled back and then
		// that the stream is gone.
		{"stream expired, bare 400", reply{status: 400}, database.ErrTimeout},
		{"Cloud: transaction rolled back, idle", reply{err: "SQLite error: interactive transaction was rolled back because the stream was idle for too long"}, database.ErrTimeout},
		{"Cloud: stream not found", reply{status: 404, body: `{"error":"stream not found"}`}, database.ErrTimeout},
		{"404 of another kind", reply{status: 404, body: "leaky-literal"}, database.ErrQuery},
		{"404 with no body", reply{status: 404}, database.ErrQuery},
		// The answer did not arrive whole or is not the server's (a proxy's page, a captive portal): the
		// database could not be reached, and the statement is not at fault.
		{"200 that is not JSON", reply{status: 200, body: "<html>leaky-literal</html>"}, database.ErrUnavailable},
		{"body cut short", reply{cut: true}, database.ErrUnavailable},
		{"bad request", reply{status: 400, body: `{"error":"leaky-literal"}`}, database.ErrQuery},
		{"unauthorized", reply{status: 401, body: `{"error":"leaky-literal"}`}, database.ErrUnavailable},
		{"forbidden", reply{status: 403, body: "leaky-literal"}, database.ErrUnavailable},
		{"too many requests", reply{status: 429, body: "leaky-literal"}, database.ErrUnavailable},
		{"server error", reply{status: 500, body: "<html>leaky-literal</html>"}, database.ErrUnavailable},
		{"bad gateway", reply{status: 502, body: "leaky-literal"}, database.ErrUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openFake(t, tt.give)

			_, err := db.Exec(context.Background(), qb.Raw(statement), nil)
			got := db.Wrap(err)

			if !fault.Is(got, tt.want) {
				t.Errorf("Wrap() = %v, want %v", got, tt.want)
			}
			for _, text := range []string{got.Error(), logLine(got)} {
				if strings.Contains(text, "leaky-literal") {
					t.Errorf("the server's text reached %q", text)
				}
			}
		})
	}
}

func TestWrap_ServerDown_ErrUnavailableWithoutURL(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f.srv.Close()

	_, err = db.Exec(context.Background(), qb.Raw(statement), nil)
	got := db.Wrap(err)

	if !fault.Is(got, database.ErrUnavailable) {
		t.Errorf("Wrap() = %v, want ErrUnavailable", got)
	}
	if line := logLine(got); strings.Contains(line, "/v2/pipeline") || strings.Contains(line, "http://") {
		t.Errorf("the URL reached %q", line)
	}
}

func TestWrap_CanceledContext_ErrCanceled(t *testing.T) {
	db := openFake(t, reply{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := db.Exec(ctx, qb.Raw(statement), nil)

	if got := db.Wrap(err); !fault.Is(got, database.ErrCanceled) {
		t.Errorf("Wrap() = %v, want ErrCanceled", got)
	}
}

// Wrap reads what the engine's connection gives, and also what the driver says bare: a program that
// holds a *sql.DB of the same driver (a tool, a test) and wraps its errors must get the same codes.
func TestWrap_DriverErrorNotFromTheEngine_SameCode(t *testing.T) {
	tests := []struct {
		name string
		give reply
		want fault.Code
	}{
		{"transaction timed out", reply{err: "Transaction timed out"}, database.ErrTimeout},
		{"stream expired", reply{status: 400}, database.ErrTimeout},
		{"unique", reply{err: "SQLite error: UNIQUE constraint failed: p.e"}, database.ErrUniqueViolation},
		{"unauthorized", reply{status: 401, body: "leaky-literal"}, database.ErrUnavailable},
		{"bad request", reply{status: 400, body: "leaky-literal"}, database.ErrQuery},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			f.answer(func(sql string) (reply, bool) { return tt.give, sql == statement })
			raw, err := sql.Open("libsql", f.srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()

			_, err = raw.ExecContext(context.Background(), statement)
			got := db.Wrap(err)

			if !fault.Is(got, tt.want) {
				t.Errorf("Wrap() = %v, want %v", got, tt.want)
			}
		})
	}
}
