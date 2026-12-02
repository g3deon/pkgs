// Command baseline does nothing with currencies: its binary is what the other probes are measured
// against, so the difference is what a library adds.
package main

import "os"

func main() {
	println(len(os.Args))
}
