//go:build cgo

// Command cgo makes one lookup by numeric code and one by alphabetic code in the C tables, so the
// size of its binary shows what the Go wrapper and the C code add. The C arrays are in bss, which is
// not in the file's size.
package main

import (
	"os"

	"go.g3deon.com/pkgs/tests/bench/currency/cgo"
)

func main() {
	cgo.Set(840, "USD", 2)
	code, _, _, ok := cgo.ByNumeric(len(os.Args) + 839)
	n, ok2 := cgo.ByAlpha("USD")
	println(code, n, ok, ok2)
}
