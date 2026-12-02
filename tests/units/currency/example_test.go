package currency_test

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"go.g3deon.com/pkgs/currency"
)

func Example() {
	c, err := currency.Parse("DOP")
	minor, ok := c.MinorUnits()
	fmt.Println(c.Numeric(), c.Name(), err)
	fmt.Println(minor, ok)

	c, _ = currency.FromNumeric(392)
	minor, ok = c.MinorUnits()
	fmt.Println(c, minor, ok)

	body, _ := json.Marshal(struct {
		Currency currency.Currency `json:"currency"`
	}{currency.USD})
	fmt.Println(string(body))

	c, _ = currency.Parse("usd")
	fmt.Println(c)

	_, err = currency.Parse("US")
	fmt.Println(err)
	// Output:
	// 214 Dominican Peso <nil>
	// 2 true
	// JPY 0 true
	// {"currency":"USD"}
	// USD
	// 90301 Unknown currency reason=Not three letters
}

func ExampleCurrency_Withdrawn() {
	c, _ := currency.FromNumeric(975)
	minor, ok := c.MinorUnits()
	fmt.Println(c, c.Withdrawn(), minor, ok)
	// Output: BGN true 0 false
}

func ExampleCurrency_Scan() {
	var c currency.Currency
	if err := c.Scan(int64(214)); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(c)

	var optional sql.Null[currency.Currency]
	err := optional.Scan(nil)
	fmt.Println(optional.Valid, err)
	// Output:
	// DOP
	// false <nil>
}
