package postgres_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/database"
	"go.g3deon.com/pkgs/database/postgres"
	"go.g3deon.com/pkgs/fault"
)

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

func TestOpen_Refused_NoPassword(t *testing.T) {
	tests := []struct {
		name     string
		giveCfg  postgres.Config
		wantText string
	}{
		{"empty URL", postgres.Config{}, "90409 Cannot open the database reason=empty URL"},
		{
			"negative pool",
			postgres.Config{URL: "postgres://u:S3CRET@127.0.0.1/db", Pool: -1},
			"90409 Cannot open the database reason=negative pool pool=-1",
		},
		{
			"bad port in a URL",
			postgres.Config{URL: "postgres://u:S3CRET@127.0.0.1:notaport/db"},
			"90409 Cannot open the database reason=invalid URL",
		},
		{
			"bad port in key=value",
			postgres.Config{URL: "host=127.0.0.1 password=S3CRET port=bad"},
			"90409 Cannot open the database reason=invalid URL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger, buf := jsonLogger()

			db, err := postgres.Open(context.Background(), tt.giveCfg, logger)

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
			if strings.Contains(tt.wantText, "S3CRET") || strings.Contains(logLine(err), "S3CRET") {
				t.Errorf("the password reached the error text or its log line: %q", logLine(err))
			}
		})
	}
}

func TestOpen_RefusedPort_ErrOpenWithoutPassword(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	logger, buf := jsonLogger()

	db, err := postgres.Open(ctx, postgres.Config{
		URL: "postgres://u:S3CRET-DIAL@127.0.0.1:1/appdb?sslmode=disable&connect_timeout=2",
	}, logger)

	if !fault.Is(err, database.ErrOpen) {
		t.Fatalf("Open() error = %v, want ErrOpen", err)
	}
	if db != nil {
		t.Errorf("Open() db = %v, want nil", db)
	}
	if !strings.Contains(err.Error(), "host=127.0.0.1 database=appdb") {
		t.Errorf("Open() error text = %q, want it to name host=127.0.0.1 database=appdb", err.Error())
	}
	if strings.Contains(err.Error(), "S3CRET-DIAL") || strings.Contains(logLine(err), "S3CRET-DIAL") {
		t.Errorf("the password reached the error text or its log line: %q", logLine(err))
	}
	if strings.Contains(buf.String(), "database.opened") {
		t.Errorf("Open() logged %q after failing, want no database.opened", buf.String())
	}
}
