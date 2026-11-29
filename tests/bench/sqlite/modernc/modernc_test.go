package modernc_test

import (
	"database/sql"
	"errors"
	"net/url"
	"testing"

	"go.g3deon.com/pkgs/tests/bench/sqlite/benchkit"
	"modernc.org/sqlite"
)

// busy_timeout comes first: a pragma that needs the write lock then waits for it.
var candidate = benchkit.Candidate{
	Name: "modernc",
	Open: func(path string) (*sql.DB, error) {
		q := url.Values{}
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
		q.Add("_pragma", "foreign_keys(ON)")
		q.Set("_txlock", "immediate")
		return sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	},
	ExtendedCode: func(err error) (int, bool) {
		var e *sqlite.Error
		if errors.As(err, &e) {
			return e.Code(), true
		}
		return 0, false
	},
	Probe: "go.g3deon.com/pkgs/tests/bench/sqlite/probe/modernc",
}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkDriver(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }
