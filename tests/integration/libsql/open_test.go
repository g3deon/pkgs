//go:build integration

package libsql_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

func TestOpen_PingAndLog(t *testing.T) {
	url := serverURL(t)
	db, logs := openTemp(t)

	if err := db.Ping(context.Background()); err != nil {
		t.Errorf("Ping() error = %v", err)
	}
	if strings.Contains(logs.String(), url) {
		t.Errorf("log %q holds the URL", logs.String())
	}
}

// foreign_keys is a setting of the connection, so what Open checked once must hold on every stream the
// pool opens later.
func TestOpen_ForeignKeysOnEveryConnection(t *testing.T) {
	db, _ := openTemp(t)
	const connections = 6
	var read, finished sync.WaitGroup
	release := make(chan struct{})
	results := make(chan int, connections)
	for range connections {
		read.Add(1)
		finished.Add(1)
		go func() {
			defer finished.Done()
			// A transaction holds its connection, so the six are six different ones.
			err := db.InTx(context.Background(), func(ctx context.Context) error {
				var on int
				if err := db.QueryRow(ctx, qb.Raw("PRAGMA foreign_keys"), nil).Scan(&on); err != nil {
					return err
				}
				results <- on
				read.Done()
				<-release
				return nil
			})
			if err != nil {
				t.Errorf("InTx() error = %v", err)
				read.Done()
			}
		}()
	}
	read.Wait()
	close(release)
	finished.Wait()
	close(results)

	n := 0
	for on := range results {
		n++
		if on != 1 {
			t.Errorf("PRAGMA foreign_keys = %d on a pooled connection, want 1", on)
		}
	}
	if n != connections {
		t.Errorf("read the setting on %d connections, want %d", n, connections)
	}
}

func TestOpen_Unreachable_ErrOpen(t *testing.T) {
	serverURL(t)
	// Nothing listens on port 1.
	db, err := libsql.Open(context.Background(), libsql.Config{URL: "http://127.0.0.1:1"}, discard())

	if !fault.Is(err, database.ErrOpen) || db != nil {
		t.Errorf("Open() = %v, %v, want ErrOpen and no database", db, err)
	}
}
