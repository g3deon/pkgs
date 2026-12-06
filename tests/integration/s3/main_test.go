//go:build integration

package s3_test

import (
	"fmt"
	"os"
	"testing"
)

// TestMain fails a run without a server instead of letting every test skip, as PostgreSQL's module
// does: a silent skip would make a green run mean nothing. `just integration` leaves this module out
// when the variable is unset; `just integration-s3` starts a MinIO.
func TestMain(m *testing.M) {
	if os.Getenv("OBJECTSTORE_S3_TEST_URL") == "" {
		fmt.Fprintln(os.Stderr, "OBJECTSTORE_S3_TEST_URL is not set: run just integration-s3")
		os.Exit(1)
	}
	os.Exit(m.Run())
}
