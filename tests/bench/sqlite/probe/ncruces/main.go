// Command ncruces opens a temp file, creates a table, inserts and reads one row; the benchmark builds
// it without cgo to learn whether the driver works that way.
package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "github.com/ncruces/go-sqlite3/driver"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "probe")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	db, err := sql.Open("sqlite3", filepath.Join(dir, "probe.sqlite"))
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE t (x INTEGER)"); err != nil {
		return err
	}
	if _, err := db.Exec("INSERT INTO t (x) VALUES (7)"); err != nil {
		return err
	}
	var x int
	if err := db.QueryRow("SELECT x FROM t").Scan(&x); err != nil {
		return err
	}
	if x != 7 {
		return fmt.Errorf("read %d, want 7", x)
	}
	return nil
}
