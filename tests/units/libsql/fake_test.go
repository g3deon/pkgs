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
	"time"
)

// reply is what the fake server answers to one statement: rows, a SQL error the way sqld reports it
// (HTTP 200 with an error result), or a bare HTTP status.
type reply struct {
	rows   [][]int64
	err    string
	status int
	body   string
	// hold keeps the request unanswered for that long, or until the client gives up on it.
	hold time.Duration
	// cut announces a body and closes the connection after a few bytes of it.
	cut bool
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
	requests   [][]string // the statements of each HTTP request, so what shares a stream is visible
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

// requestsRun is the statements of each request the fake received, in order.
func (f *fake) requestsRun() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.requests...)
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

// batchCondition is the part of Hrana's conditions the driver sends: a step that went well, and a negation.
type batchCondition struct {
	Type string          `json:"type"`
	Step *int            `json:"step"`
	Cond *batchCondition `json:"cond"`
}

type pipelineRequest struct {
	Baton    string `json:"baton"`
	Requests []struct {
		Type string `json:"type"`
		Stmt *struct {
			SQL string `json:"sql"`
		} `json:"stmt"`
		Batch *struct {
			Steps []struct {
				Stmt struct {
					SQL string `json:"sql"`
				} `json:"stmt"`
				Condition *batchCondition `json:"condition"`
			} `json:"steps"`
		} `json:"batch"`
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

	var thisRequest []string
	results := []map[string]any{}
	for _, item := range req.Requests {
		switch {
		case item.Type == "execute" && item.Stmt != nil:
			thisRequest = append(thisRequest, item.Stmt.SQL)
			rep := f.run(item.Stmt.SQL)
			if f.refuse(w, r, rep) {
				f.record(thisRequest)
				return
			}
			if rep.err != "" {
				results = append(results, map[string]any{"type": "error", "error": map[string]any{"message": rep.err}})
				continue
			}
			results = append(results, map[string]any{"type": "ok", "response": map[string]any{"type": "execute", "result": stmtResult(rep)}})
		case item.Type == "batch" && item.Batch != nil:
			// The driver sends a script as a batch whose steps each depend on the one before, and ends it with a
			// ROLLBACK that runs if the last step failed.
			stepResults := make([]any, len(item.Batch.Steps))
			stepErrors := make([]any, len(item.Batch.Steps))
			for i, step := range item.Batch.Steps {
				if step.Condition != nil && !holds(step.Condition, stepResults, stepErrors) {
					continue
				}
				thisRequest = append(thisRequest, step.Stmt.SQL)
				rep := f.run(step.Stmt.SQL)
				if f.refuse(w, r, rep) {
					f.record(thisRequest)
					return
				}
				if rep.err != "" {
					stepErrors[i] = map[string]any{"message": rep.err}
					continue
				}
				stepResults[i] = stmtResult(rep)
			}
			results = append(results, map[string]any{"type": "ok", "response": map[string]any{
				"type":   "batch",
				"result": map[string]any{"step_results": stepResults, "step_errors": stepErrors},
			}})
		default:
			results = append(results, map[string]any{"type": "ok", "response": map[string]any{"type": item.Type}})
		}
	}
	f.record(thisRequest)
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

// run notes a statement, follows the transaction state and gives the answer the rules want for it.
func (f *fake) run(sql string) reply {
	f.mu.Lock()
	f.statements = append(f.statements, sql)
	switch strings.ToUpper(strings.TrimSpace(sql)) {
	case "BEGIN":
		f.inTx = true
	case "COMMIT", "ROLLBACK":
		f.inTx = false
	}
	f.mu.Unlock()
	return f.lookup(sql)
}

func (f *fake) record(statements []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, statements)
}

// refuse answers a request with what is not a SQL answer (a bare status, a body cut short, a request
// left hanging), and says whether it did.
func (f *fake) refuse(w http.ResponseWriter, r *http.Request, rep reply) bool {
	switch {
	case rep.hold > 0:
		select {
		case <-r.Context().Done():
		case <-time.After(rep.hold):
		}
		return true
	case rep.cut:
		w.Header().Set("Content-Length", "1000")
		_, _ = w.Write([]byte(`{"baton":"b","res`))
		w.(http.Flusher).Flush() // the headers and a part of the body leave before the connection closes
		panic(http.ErrAbortHandler)
	case rep.status != 0:
		w.WriteHeader(rep.status)
		_, _ = w.Write([]byte(rep.body))
		return true
	}
	return false
}

// holds evaluates the conditions the driver sends: a step that went well, and a negation of one.
func holds(c *batchCondition, results, errs []any) bool {
	switch c.Type {
	case "ok":
		return c.Step != nil && results[*c.Step] != nil
	case "not":
		return !holds(c.Cond, results, errs)
	}
	return false
}

func stmtResult(rep reply) map[string]any {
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
	return map[string]any{"cols": cols, "rows": rows, "affected_row_count": 1, "last_insert_rowid": nil}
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
