// Command gomoney makes one lookup by numeric code and one by alphabetic code with go-money, so the
// size of its binary shows what the library and its tables add.
package main

import (
	"os"
	"strconv"

	money "github.com/Rhymond/go-money"
)

func main() {
	n := money.GetCurrencyByNumericCode(strconv.Itoa(len(os.Args) + 839))
	a := money.GetCurrency("USD")
	println(n != nil, a != nil)
}
