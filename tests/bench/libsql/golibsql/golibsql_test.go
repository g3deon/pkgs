//go:build cgo && golibsql

package golibsql_test

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/tursodatabase/go-libsql"
	"go.g3deon.com/pkgs/tests/bench/libsql/benchkit"
)

// This package builds only with -tags golibsql (and cgo): go-libsql's Rust static library is refused by
// Go 1.26.11 and 1.27.4 (golang/go#83126, "disallowed LTO section"), so with the tag off `just check` and
// `just bench-readme` still work on a current toolchain. Run it with Go 1.26.10 or earlier:
//
//	GOFLAGS=-tags=golibsql just bench libsql

// candidate is go-libsql in its remote mode: sql.Open("libsql", url). Its only way to pass a token to a
// remote database is the authToken query parameter of the address (the connector constructors are for
// embedded replicas and open a local file).
var candidate = benchkit.Candidate{
	Name: "golibsql",
	Open: func(url, token string) (*sql.DB, error) {
		if token != "" {
			url += "?authToken=" + token
		}
		return sql.Open("libsql", url)
	},
	TokenVia:  "url (the authToken query parameter)",
	Probe:     "go.g3deon.com/pkgs/tests/bench/libsql/probe/golibsql",
	BuildTags: "golibsql",
	Platforms: func() (string, error) {
		out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/tursodatabase/go-libsql").Output()
		if err != nil {
			return "", err
		}
		entries, err := os.ReadDir(filepath.Join(strings.TrimSpace(string(out)), "lib"))
		if err != nil {
			return "", err
		}
		var libs []string
		for _, e := range entries {
			if e.IsDir() && e.Name() != "include" {
				libs = append(libs, e.Name())
			}
		}
		return fmt.Sprintf("native libraries shipped for %s (the README names darwin amd64 too, its directory is absent)", strings.Join(libs, ", ")), nil
	},
}

func TestGates(t *testing.T)       { benchkit.RunGates(t, candidate) }
func BenchmarkDriver(b *testing.B) { benchkit.RunBenchmarks(b, candidate) }
