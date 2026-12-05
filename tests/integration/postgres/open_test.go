//go:build integration

package postgres_test

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

func TestOpen_LogsHostAndDatabase_NeverPassword(t *testing.T) {
	t.Parallel()
	_, logs, _ := openTemp(t, 10)
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()

	got := logs.String()

	for _, want := range []string{
		`"msg":"database.opened"`,
		`"host":"` + u.Hostname() + `"`,
		`"database":"` + strings.TrimPrefix(u.Path, "/") + `"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log %q does not contain %s", got, want)
		}
	}
	if strings.Contains(got, password) {
		t.Errorf("log %q contains the password", got)
	}
}

func TestOpen_WrongPassword_ErrOpenWithoutPassword(t *testing.T) {
	t.Parallel()
	const wrong = "WRONG-pkgs-7f3a"
	giveURL := urlFor("public", func(u *url.URL) { u.User = url.UserPassword(u.User.Username(), wrong) })

	db, err := postgres.Open(t.Context(), postgres.Config{URL: giveURL}, discard())

	if db != nil {
		t.Fatal("Open() gave a database for a wrong password")
	}
	if !fault.Is(err, database.ErrOpen) {
		t.Fatalf("Open() error = %v, want ErrOpen", err)
	}
	if !strings.Contains(err.Error(), "SQLSTATE 28P01") {
		t.Errorf("Open() error = %q, want the server's SQLSTATE 28P01", err)
	}
	if strings.Contains(err.Error(), wrong) {
		t.Errorf("Open() error = %q, contains the password", err)
	}
	if line := logLine(err); strings.Contains(line, wrong) {
		t.Errorf("log line %q contains the password", line)
	}
}

func TestOpen_NilLogger_PanicsNamingItAndOpensNothing(t *testing.T) {
	t.Parallel()
	const want = "database: New needs a *slog.Logger"
	// A nil logger is a wiring bug at program start; it is refused before any connection is made, so the
	// panic leaves nothing open until the process ends. The proxy sees every connection the pool dials.
	p := newProxy(t, hostPort(t))
	var got any
	func() {
		defer func() { got = recover() }()
		postgres.Open(t.Context(), postgres.Config{URL: urlFor("public", func(u *url.URL) { u.Host = p.Addr() })}, nil)
	}()

	if got != want {
		t.Errorf("Open(nil logger) panic = %v, want %q", got, want)
	}
	if n := p.Accepted(); n != 0 {
		t.Errorf("Open(nil logger) dialed the server %d times, want none", n)
	}
}

func TestOpen_PoolCap_ExtraCallerWaits(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		givePool int
		wantHeld int
	}{
		{name: "two", givePool: 2, wantHeld: 2},
		{name: "zero is the default, not unlimited", givePool: 0, wantHeld: 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			db, _, _ := openTemp(t, tt.givePool)
			started := make(chan struct{}, tt.wantHeld)
			release := make(chan struct{})
			ended := make(chan error, tt.wantHeld)
			var wg sync.WaitGroup
			defer wg.Wait()
			// Every wait ends on ctx, and cancel runs before wg.Wait, so a failed assertion cannot leave
			// a transaction held.
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			for range tt.wantHeld {
				wg.Go(func() {
					ended <- db.InTx(ctx, func(ctx context.Context) error {
						if _, err := db.Exec(ctx, qb.Raw("SELECT 1"), nil); err != nil {
							return db.Wrap(err)
						}
						started <- struct{}{}
						select {
						case <-release:
							return nil
						case <-ctx.Done():
							return ctx.Err()
						}
					})
				})
			}
			for range tt.wantHeld {
				select {
				case <-started:
				case err := <-ended:
					t.Fatalf("a held transaction ended early: %v", err)
				case <-ctx.Done():
					t.Fatal("the transactions did not all start")
				}
			}

			waitCtx, cancelWait := context.WithTimeout(ctx, 300*time.Millisecond)
			defer cancelWait()
			var n int
			err := db.Wrap(db.QueryRow(waitCtx, qb.Raw("SELECT 1"), nil).Scan(&n))

			if !fault.Is(err, database.ErrTimeout) {
				t.Errorf("a call beyond the pool = %v, want ErrTimeout (it waits for a connection)", err)
			}
			close(release)
			for range tt.wantHeld {
				select {
				case err := <-ended:
					if err != nil {
						t.Errorf("InTx() error = %v", err)
					}
				case <-ctx.Done():
					t.Fatal("the transactions did not end")
				}
			}
			if err := db.QueryRow(ctx, qb.Raw("SELECT 1"), nil).Scan(&n); err != nil || n != 1 {
				t.Errorf("a call after the transactions ended = (%d, %v), want 1", n, err)
			}
		})
	}
}

func TestOpen_URLParameters_ReachEveryConnection(t *testing.T) {
	t.Parallel()
	db, _, schema := openTemp(t, 2)
	const query = "SELECT current_schema()"

	var inTx, other string
	err := db.InTx(t.Context(), func(ctx context.Context) error {
		if err := db.QueryRow(ctx, qb.Raw(query), nil).Scan(&inTx); err != nil {
			return db.Wrap(err)
		}
		// The transaction holds one connection, so this call is made on the second.
		return db.Wrap(db.QueryRow(context.Background(), qb.Raw(query), nil).Scan(&other))
	})

	if err != nil {
		t.Fatalf("InTx() error = %v", err)
	}
	if inTx != schema || other != schema {
		t.Errorf("current_schema() = %q and %q, want %q on both connections", inTx, other, schema)
	}
}
