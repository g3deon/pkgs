package libsql_test

import (
	"log/slog"
	"testing/fstest"
)

// discard is a logger for tests that do not read the log.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// migrations is a directory of one migration file.
func migrations(name, content string) fstest.MapFS {
	return fstest.MapFS{name: {Data: []byte(content)}}
}
