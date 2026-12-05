package libsql_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// reply is what the fake server answers to one statement: rows, a SQL error the way sqld reports it
// (HTTP 200 with an error result), or a bare HTTP status.
type reply struct {
	rows   [][]int64
	err    string
	status int
	body   string
}

// fake speaks the part of sqld's Hrana-over-HTTP protocol the driver uses, so the unit tests need no
// server: the engine's own behavior is what they check, and sqld's real messages are the integration
// tests' business. An answer that has no rule is an empty success; PRAGMA foreign_keys says 1 and
// SELECT 1 says 1, as sqld does.
type fake struct {
	srv *httptest.Server

	mu         sync.Mutex
	rule       func(sql string) (reply, bool)
	statements []string
	auth       []string
	queries    []string

	// cloudStreams, with inTx, is closesStreams's behavior.
	cloudStreams bool
	inTx         bool
	expired      bool // expireStreams: a request that still carries a baton is refused
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// answer sets the rule consulted before the defaults.
func (f *fake) answer(rule func(sql string) (reply, bool)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rule = rule
}

func (f *fake) statementsRun() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.statements...)
}

func (f *fake) authHeaders() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auth...)
}

func (f *fake) rawQueries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.queries...)
}

func (f *fake) lookup(sql string) reply {
	f.mu.Lock()
	rule := f.rule
	f.mu.Unlock()
	if rule != nil {
		if r, ok := rule(sql); ok {
			return r
		}
	}
	switch strings.TrimSpace(sql) {
	case "PRAGMA foreign_keys", "SELECT 1":
		return reply{rows: [][]int64{{1}}}
	}
	return reply{}
}

type pipelineRequest struct {
	Baton    string `json:"baton"`
	Requests []struct {
		Type string `json:"type"`
		Stmt *struct {
			SQL string `json:"sql"`
		} `json:"stmt"`
	} `json:"requests"`
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	var req pipelineRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	expired := f.expired
	f.mu.Unlock()
	if expired && req.Baton != "" {
		// sqld answers an expired stream with a bare 400.
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.queries = append(f.queries, r.URL.RawQuery)
	f.mu.Unlock()

	results := []map[string]any{}
	for _, item := range req.Requests {
		if item.Type != "execute" || item.Stmt == nil {
			results = append(results, map[string]any{"type": "ok", "response": map[string]any{"type": item.Type}})
			continue
		}
		f.mu.Lock()
		f.statements = append(f.statements, item.Stmt.SQL)
		switch strings.ToUpper(strings.TrimSpace(item.Stmt.SQL)) {
		case "BEGIN":
			f.inTx = true
		case "COMMIT", "ROLLBACK":
			f.inTx = false
		}
		f.mu.Unlock()
		rep := f.lookup(item.Stmt.SQL)
		if rep.status != 0 {
			w.WriteHeader(rep.status)
			_, _ = w.Write([]byte(rep.body))
			return
		}
		if rep.err != "" {
			results = append(results, map[string]any{"type": "error", "error": map[string]any{"message": rep.err}})
			continue
		}
		rows := [][]map[string]any{}
		for _, row := range rep.rows {
			cells := []map[string]any{}
			for _, v := range row {
				cells = append(cells, map[string]any{"type": "integer", "value": strconv.FormatInt(v, 10)})
			}
			rows = append(rows, cells)
		}
		cols := []map[string]any{}
		if len(rep.rows) > 0 {
			for i := range rep.rows[0] {
				cols = append(cols, map[string]any{"name": "c" + strconv.Itoa(i), "decltype": nil})
			}
		}
		results = append(results, map[string]any{"type": "ok", "response": map[string]any{
			"type":   "execute",
			"result": map[string]any{"cols": cols, "rows": rows, "affected_row_count": 1, "last_insert_rowid": nil},
		}})
	}
	// A baton on every answer keeps the driver's stream open, as sqld does; Cloud's closes it once a
	// statement ends outside a transaction.
	baton := any("b")
	f.mu.Lock()
	if f.cloudStreams && !f.inTx {
		baton = nil
	}
	f.mu.Unlock()
	_ = json.NewEncoder(w).Encode(map[string]any{"baton": baton, "results": results})
}

func jsonLogger() (*slog.Logger, *bytes.Buffer) {
	buf := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(buf, nil)), buf
}

// logLine is what a service's logger writes for an error: the fault's own log group.
func logLine(err error) string {
	logger, buf := jsonLogger()
	logger.Error("x", "error", err)
	return buf.String()
}

// closesStreams makes the fake answer as Turso Cloud does (observed 2026-12-04): once a statement ends
// outside a transaction the stream is closed, so the answer carries no baton and the driver marks its
// connection unusable. sqld, the fake's default, keeps the stream.
func (f *fake) closesStreams() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cloudStreams = true
}

// expireStreams makes the server forget every stream opened so far, as sqld does after 10 seconds
// without a request: from now on a request that still names its baton is refused.
func (f *fake) expireStreams() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expired = true
}
