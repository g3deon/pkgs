package libsql_test

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"

	"go.g3deon.com/pkgs/database/libsql"
)

// A program opens the engine on the Turso Cloud database (or an sqld) its settings name, then hands the
// *database.DB to its repositories, as with any engine. It has no Output: it needs a server.
func Example() {
	ctx := context.Background()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	db, err := libsql.Open(ctx, libsql.Config{
		URL:       os.Getenv("DATABASE_URL"),        // https://<database>-<org>.turso.io
		AuthToken: os.Getenv("DATABASE_AUTH_TOKEN"), // sent as a header, never in the URL
	}, logger)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
}

// Only http and https URLs are accepted: a WebSocket URL cannot run a migration, and a file is not a
// remote database. The error never repeats the URL, which may hold a secret.
func Example_refused() {
	_, err := libsql.Open(context.Background(), libsql.Config{URL: "ws://db.example.com"}, slog.New(slog.DiscardHandler))
	fmt.Println(err)
	// Output: 90409 Cannot open the database reason=URL scheme is not http or https
}
