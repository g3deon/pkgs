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

func ExampleAmount() {
	a, _ := currency.NewAmount(150025, currency.DOP)
	b, _ := currency.NewAmount(2500, currency.DOP)
	sum, _ := a.Add(b)
	fmt.Println(sum)

	body, _ := json.Marshal(struct {
		Total currency.Amount `json:"total"`
	}{sum})
	fmt.Println(string(body))

	hundred, _ := currency.NewAmount(10000, currency.DOP)
	for _, part := range hundred.Split(3) {
		fmt.Println(part)
	}

	one, _ := currency.NewAmount(100, currency.DOP)
	dollar, _ := currency.NewAmount(100, currency.USD)
	_, err := one.Add(dollar)
	fmt.Println(err)
	// Output:
	// 1525.25 DOP
	// {"total":{"amountMinor":152525,"currency":"DOP"}}
	// 33.34 DOP
	// 33.33 DOP
	// 33.33 DOP
	// 90304 The amounts are in different currencies currency=DOP otherCurrency=USD
}

func ExampleParseAmount() {
	a, err := currency.ParseAmount("1500.25", currency.DOP)
	fmt.Println(a.Minor(), err)

	_, err = currency.ParseAmount("1500.255", currency.DOP)
	fmt.Println(err)
	// Output:
	// 150025 <nil>
	// 90306 Invalid amount reason=Too many decimals minorUnits=2
}

func ExampleNewAmount() {
	// A repository scans two columns, the minor units and the currency's numeric code, and joins them.
	var minor int64 = 150025
	var cur currency.Currency
	_ = cur.Scan(int64(214))
	a, err := currency.NewAmount(minor, cur)
	fmt.Println(a, err)
	// Output:
	// 1500.25 DOP <nil>
}
