// Command pkgs makes one lookup by numeric code and one by alphabetic code with this package, so the
// size of its binary shows what the library and its tables add.
package main

import (
	"os"

	"go.g3deon.com/pkgs/currency"
)

func main() {
	// The numeric code depends on the arguments, so the lookup is not folded at compile time.
	n, err := currency.FromNumeric(len(os.Args) + 839)
	a, err2 := currency.Parse("USD")
	println(n.Code(), a.Numeric(), err == nil, err2 == nil)
}
