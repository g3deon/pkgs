// Command xtext makes one lookup by alphabetic code with golang.org/x/text/currency, which has no
// lookup by number, so the size of its binary shows what the library and its tables add.
package main

import "golang.org/x/text/currency"

func main() {
	u, err := currency.ParseISO("USD")
	println(u.String(), err == nil)
}
