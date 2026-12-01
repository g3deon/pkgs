// Command progress reads `go test -json` streams on stdin and draws the picture of the suite: on
// stdout, or, with -check, compared with the picture already on disk.
package main

import (
	"fmt"
	"os"

	"go.g3deon.com/pkgs/tools/progress"
)

func main() {
	if err := progress.Command(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "progress:", err)
		os.Exit(1)
	}
}
