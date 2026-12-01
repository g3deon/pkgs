// Command fault defines one fault code and makes one fault, as currency's miss path does, so the
// size of its binary shows what fault costs a program on its own: it pulls in fmt, reflect and
// log/slog. It is what the currency probe's size is split against.
package main

import (
	"os"

	"go.g3deon.com/pkgs/fault"
)

var errProbe = fault.Define(90399, fault.InvalidArgument, "Probe")

func main() {
	err := fault.New(errProbe, "n", len(os.Args))
	println(err != nil, fault.Is(err, errProbe))
}
