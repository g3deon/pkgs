package libsql_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/libsql"
	"go.g3deon.com/pkgs/database/qb"
	"go.g3deon.com/pkgs/fault"
)

func TestOpen_Refused_NoSecret(t *testing.T) {
	const notHTTP = "90409 Cannot open the database reason=URL scheme is not http or https"
	tests := []struct {
		name     string
		giveCfg  libsql.Config
		wantText string
	}{
		{"empty URL", libsql.Config{}, "90409 Cannot open the database reason=empty URL"},
		{"negative pool", libsql.Config{URL: "https://db.example.com", Pool: -1}, "90409 Cannot open the database reason=negative pool pool=-1"},
		{"file", libsql.Config{URL: "file:///tmp/S3CRET.db"}, notHTTP},
		{"file without slashes", libsql.Config{URL: "file:S3CRET.db"}, notHTTP},
		{"ws", libsql.Config{URL: "ws://db.example.com"}, notHTTP},
		{"wss", libsql.Config{URL: "wss://db.example.com"}, notHTTP},
		{"libsql", libsql.Config{URL: "libsql://db.example.com"}, notHTTP},
		{"no scheme", libsql.Config{URL: "db.example.com"}, notHTTP},
		{"token pasted as the URL", libsql.Config{URL: "S3CRET-token"}, notHTTP},
		{"garbage", libsql.Config{URL: "::S3CRET"}, "90409 Cannot open the database reason=invalid URL"},
		{"broken host", libsql.Config{URL: "http://[::1S3CRET"}, "90409 Cannot open the database reason=invalid URL"},
		{"no host", libsql.Config{URL: "http://"}, "90409 Cannot open the database reason=URL has no host"},
		{"credentials in the URL", libsql.Config{URL: "http://user:S3CRET@db.example.com"}, "90409 Cannot open the database reason=URL has credentials"},
		{"token in the query", libsql.Config{URL: "https://db.example.com?authToken=S3CRET"}, "90409 Cannot open the database reason=URL has a query"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger, buf := jsonLogger()

			db, err := libsql.Open(context.Background(), tt.giveCfg, logger)

			if !fault.Is(err, database.ErrOpen) {
				t.Fatalf("Open() error = %v, want ErrOpen", err)
			}
			if db != nil {
				t.Errorf("Open() db = %v, want nil", db)
			}
			if got := err.Error(); got != tt.wantText {
				t.Errorf("Open() error text = %q, want %q", got, tt.wantText)
			}
			if buf.Len() != 0 {
				t.Errorf("Open() logged %q, want nothing", buf.String())
			}
			if line := logLine(err); strings.Contains(line, "S3CRET") {
				t.Errorf("a secret reached the error's log line: %q", line)
			}
		})
	}
}

// A nil logger is refused before the server is asked anything: the pool the call would open is never
// closed once New panics.
func TestOpen_NilLogger_PanicsNamingItAndAsksNothing(t *testing.T) {
	f := newFake(t)
	const want = "database: New needs a *slog.Logger"

	var got any
	func() {
		defer func() { got = recover() }()
		_, _ = libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, nil)
	}()

	if got != want {
		t.Errorf("Open(nil logger) panic = %v, want %q", got, want)
	}
	if got := f.statementsRun(); len(got) != 0 {
		t.Errorf("Open(nil logger) ran %q on the server, want nothing", got)
	}
}

func TestOpen_Success_LogsHostNeverTokenOrURL(t *testing.T) {
	f := newFake(t)
	logger, buf := jsonLogger()

	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL, AuthToken: "tok-S3CRET"}, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	got := buf.String()
	host := strings.TrimPrefix(f.srv.URL, "http://")
	if !strings.Contains(got, `"msg":"database.opened"`) || !strings.Contains(got, `"host":"`+host+`"`) {
		t.Errorf("log %q, want database.opened with host %s", got, host)
	}
	if strings.Contains(got, "S3CRET") || strings.Contains(got, "http://") {
		t.Errorf("log %q holds the token or the URL", got)
	}
}

// The token travels as a header, never in the URL, where a proxy or an error could print it.
func TestOpen_AuthToken_SentAsBearerHeaderNotInURL(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL, AuthToken: "tok-S3CRET"}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	headers, queries := f.authHeaders(), f.rawQueries()

	if len(headers) == 0 {
		t.Fatal("the server saw no request")
	}
	for i, h := range headers {
		if h != "Bearer tok-S3CRET" {
			t.Errorf("request %d Authorization = %q, want the bearer token", i, h)
		}
		if queries[i] != "" {
			t.Errorf("request %d query = %q, want none", i, queries[i])
		}
	}
}

func TestOpen_NoToken_SendsNoAuthorization(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	defer db.Close()

	for i, h := range f.authHeaders() {
		if h != "" {
			t.Errorf("request %d Authorization = %q, want none", i, h)
		}
	}
}

func TestOpen_ForeignKeysOff_ErrOpen(t *testing.T) {
	f := newFake(t)
	f.answer(func(sql string) (reply, bool) {
		if sql == "PRAGMA foreign_keys" {
			return reply{rows: [][]int64{{0}}}, true
		}
		return reply{}, false
	})

	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())

	if !fault.Is(err, database.ErrOpen) || db != nil {
		t.Fatalf("Open() = %v, %v, want ErrOpen and no database", db, err)
	}
	if !strings.Contains(err.Error(), "reason=foreign keys are off") {
		t.Errorf("Open() error = %q, want reason=foreign keys are off", err)
	}
}

func TestOpen_ServerAnswers_ErrOpenWithoutSecrets(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"unauthorized", 401, `{"error":"Authorization failed: tok-S3CRET"}`},
		{"unavailable", 503, "<html>INSERT INTO users VALUES ('S3CRET')</html>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake(t)
			f.answer(func(string) (reply, bool) { return reply{status: tt.status, body: tt.body}, true })
			logger, buf := jsonLogger()

			db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL, AuthToken: "tok-S3CRET"}, logger)

			if !fault.Is(err, database.ErrOpen) || db != nil {
				t.Fatalf("Open() = %v, %v, want ErrOpen and no database", db, err)
			}
			if line := logLine(err); strings.Contains(line, "S3CRET") || strings.Contains(line, "INSERT") {
				t.Errorf("the error's log line holds the token or the body: %q", line)
			}
			if buf.Len() != 0 {
				t.Errorf("Open() logged %q, want nothing", buf.String())
			}
		})
	}
}

func TestOpen_ServerDown_ErrOpenWithoutURL(t *testing.T) {
	f := newFake(t)
	url := f.srv.URL
	f.srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	db, err := libsql.Open(ctx, libsql.Config{URL: url}, discard())

	if !fault.Is(err, database.ErrOpen) || db != nil {
		t.Fatalf("Open() = %v, %v, want ErrOpen and no database", db, err)
	}
	if line := logLine(err); strings.Contains(line, "/v2/pipeline") || strings.Contains(line, "http://") {
		t.Errorf("the error's log line holds the URL: %q", line)
	}
}

func TestPing_Reaches_TheServer(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	before := len(f.statementsRun())

	if err := db.Ping(context.Background()); err != nil {
		t.Fatalf("Ping() error = %v", err)
	}
	if got := len(f.statementsRun()); got != before+1 {
		// The driver's own ping is one database/sql never calls (its signature misses the context): a
		// readiness probe that answered without asking the server would stay green with the database down.
		t.Errorf("Ping() ran %d statements, want 1", got-before)
	}

	f.srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.Ping(ctx); !fault.Is(err, database.ErrUnavailable) {
		t.Errorf("Ping() with the server down = %v, want ErrUnavailable", err)
	}
}

func TestOpen_PoolCap_ExtraCallerWaits(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL, Pool: 1}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	held := make(chan struct{})
	release := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		ended <- db.InTx(context.Background(), func(context.Context) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var n int
	err = db.Wrap(db.QueryRow(ctx, qb.Raw("SELECT 1"), nil).Scan(&n))

	if !fault.Is(err, database.ErrTimeout) {
		t.Errorf("a call beyond the pool = %v, want ErrTimeout (it waits for a connection)", err)
	}
	close(release)
	if err := <-ended; err != nil {
		t.Errorf("InTx() error = %v", err)
	}
}

// Turso Cloud ends a stream once a statement finishes outside a transaction (no baton in the answer),
// and the driver then reports the connection as driver.ErrBadConn on its next use. database/sql retries
// that for statements on another connection but not for Ping, which would hand the caller a readiness
// probe that fails every other call with the database up.
func TestPing_ServerClosesStreams_AnswersEveryTime(t *testing.T) {
	f := newFake(t)
	f.closesStreams()
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for i := range 4 {
		if err := db.Ping(context.Background()); err != nil {
			t.Fatalf("Ping() number %d error = %v, want nil", i+1, err)
		}
		var n int
		if err := db.QueryRow(context.Background(), qb.Raw("SELECT 1"), nil).Scan(&n); err != nil {
			t.Fatalf("query number %d error = %v", i+1, err)
		}
	}
}

// A pooled connection that sat idle holds a baton the server has forgotten. database/sql resets a
// connection before it hands it out again, and the driver's reset drops the baton, so the next call opens
// a new stream instead of failing with HTTP 400. The wrapper must forward that reset.
func TestIdleConnection_ServerForgotItsStream_NextCallOpensANewOne(t *testing.T) {
	f := newFake(t)
	db, err := libsql.Open(context.Background(), libsql.Config{URL: f.srv.URL}, discard())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}

	f.expireStreams()

	var n int
	if err := db.QueryRow(context.Background(), qb.Raw("SELECT 1"), nil).Scan(&n); err != nil {
		t.Errorf("a call on an idle connection error = %v, want nil", err)
	}
}
