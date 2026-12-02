// Command currencytable writes currency/table.go from the two ISO 4217 lists SIX Group publishes.
// See currencytable.Command for the flags.
package main

import (
	"fmt"
	"os"

	"go.g3deon.com/pkgs/tools/currencytable"
)

func main() {
	if err := currencytable.Command(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "currencytable:", err)
		os.Exit(1)
	}
}
