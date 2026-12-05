package clientgo_test

import (
	"database/sql"
	"testing"

	libsqlclient "github.com/tursodatabase/libsql-client-go/libsql"
	"go.g3deon.com/pkgs/tests/bench/libsql/benchkit"
)

// candidate is libsql-client-go as the engine uses it today: a connector with the token as an option,
// which sends it as an Authorization header.
var candidate = benchkit.Candidate{
	Name: "clientgo",
	Open: func(url, token string) (*sql.DB, error) {
		var opts []libsqlclient.Option
		if token != "" {
			opts = append(opts, libsqlclient.WithAuthToken(token))
		}
		c, err := libsqlclient.NewConnector(url, opts...)
		if err != nil {
			return nil, err
		}
		return sql.OpenDB(c), nil
	},
	TokenVia: "header (libsql.WithAuthToken)",
	Probe:    "go.g3deon.com/pkgs/tests/bench/libsql/probe/clientgo",
	Platforms: func() (string, error) {
		return "pure Go: every GOOS/GOARCH Go builds for", nil
	},
}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkDriver(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }
