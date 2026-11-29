package ncruces_test

import (
	"database/sql"
	"errors"
	"net/url"
	"testing"

	"github.com/ncruces/go-sqlite3"
	_ "github.com/ncruces/go-sqlite3/driver"
	"go.g3deon.com/pkgs/tests/bench/sqlite/benchkit"
)

// busy_timeout comes first: the driver's documentation says it, the keys and the locking mode
// must be the first pragmas set, in that order.
var candidate = benchkit.Candidate{
	Name: "ncruces",
	Open: func(path string) (*sql.DB, error) {
		q := url.Values{}
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "synchronous(NORMAL)")
		q.Add("_pragma", "foreign_keys(ON)")
		q.Set("_txlock", "immediate")
		return sql.Open("sqlite3", "file:"+path+"?"+q.Encode())
	},
	ExtendedCode: func(err error) (int, bool) {
		var e *sqlite3.Error
		if errors.As(err, &e) {
			return int(e.ExtendedCode()), true
		}
		return 0, false
	},
	Probe: "go.g3deon.com/pkgs/tests/bench/sqlite/probe/ncruces",
}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkDriver(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }
