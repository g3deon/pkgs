// Command benchtable reads the output of `go test -bench . -benchmem -count N` on stdin and prints
// the Markdown table of every package's benchmarks, at the median of their runs.
package main

import (
	"fmt"
	"os"

	"go.g3deon.com/pkgs/tools/benchtable"
)

func main() {
	if err := benchtable.Command(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "benchtable:", err)
		os.Exit(1)
	}
}
