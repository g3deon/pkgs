// Command pkgs starts only the real httpserver package; the benchmark lists the modules it compiles.
package main

import (
	"io"

	"go.g3deon.com/pkgs/httpserver"
	"go.g3deon.com/pkgs/logger"
)

func main() {
	log, err := logger.New(io.Discard, logger.Config{})
	if err != nil {
		panic(err)
	}
	srv, err := httpserver.New(httpserver.Config{}, log)
	if err != nil {
		panic(err)
	}
	_ = srv.Start()
}
