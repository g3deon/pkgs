//go:build cgo

package mattn_test

import (
	"database/sql"
	"errors"
	"net/url"
	"testing"

	"github.com/mattn/go-sqlite3"
	"go.g3deon.com/pkgs/tests/bench/sqlite/benchkit"
)

var candidate = benchkit.Candidate{
	Name: "mattn",
	Open: func(path string) (*sql.DB, error) {
		q := url.Values{}
		q.Set("_busy_timeout", "5000")
		q.Set("_journal_mode", "WAL")
		q.Set("_synchronous", "NORMAL")
		q.Set("_foreign_keys", "ON")
		q.Set("_txlock", "immediate")
		return sql.Open("sqlite3", "file:"+path+"?"+q.Encode())
	},
	ExtendedCode: func(err error) (int, bool) {
		var e sqlite3.Error
		if errors.As(err, &e) {
			return int(e.ExtendedCode), true
		}
		return 0, false
	},
	Probe: "go.g3deon.com/pkgs/tests/bench/sqlite/probe/mattn",
}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkDriver(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }
