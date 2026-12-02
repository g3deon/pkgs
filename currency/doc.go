// Package currency holds ISO 4217 currencies as a database stores them. A Currency is a uint16
// holding the numeric code (DOP is 214), so a column is an INTEGER and a value is 2 bytes that
// compares with ==, works as a map key and costs nothing to copy. Everything else about it, the
// alphabetic code, the English name, the minor units, comes from a table by that number, with no
// hashing, no scan and no allocation on a hit.
//
// The zero Currency is no currency: numeric code 0 is never assigned, and Valid is false. A required
// currency a program forgot to set therefore fails to encode instead of writing 0 or "". Parse
// accepts exactly three ASCII letters in any case and folds them to uppercase, so one currency has
// one spelling in what is written, and a value outside the table prints as "Currency(<n>)".
//
// The table is generated, never edited, from the ISO 4217 maintenance agency's published XML: every
// code of list one (current, published 2026-09-17), plus the withdrawn codes of list three
// (published 2026-01-01) whose numeric code no current currency uses, so a row that stored a code
// ISO has since withdrawn still reads. Those codes answer true to Withdrawn and report no minor
// units, because list three gives none. A numeric code ISO reassigned belongs to its current holder
// (532 is XCG, no longer ANG). The generator refuses an update that would leave a numeric code of the
// previous table unassigned, reassign it or drop a constant, unless a person allows that code.
//
// Every failure is a fault of module 903. Nothing is logged, nothing starts or stops, and the tables
// are never written, so everything is safe for concurrent use.
//
// # Faults
//
// ErrUnknownCurrency reaches a client as it is, since a client's code or number caused it; the other
// two are the program's own mistakes, are of kind Internal and reach a client as 12. No pair holds
// text a caller gave.
//
//	| Code    | Var                  | Kind            | Message                                    | Pairs |
//	|---------|----------------------|-----------------|--------------------------------------------|-------|
//	| `90301` | `ErrUnknownCurrency` | `InvalidArgument` | Unknown currency                         | `reason`: `Empty`, `Not three letters`, `Out of range`, `Not assigned`; `numericCode` (from `FromNumeric` only) |
//	| `90302` | `ErrInvalidValue`    | `Internal`      | The currency value is not a known currency | `numericCode` (`0` for the zero value) |
//	| `90303` | `ErrInvalidStored`   | `Internal`      | The stored currency is invalid             | `reason`: `NULL`, `Not an integer`, `Out of range`, `Not assigned`, `Unsupported type`; `numericCode` (with `Out of range` and `Not assigned`); `type` (with `Unsupported type`) |
//
// # Usage
//
// A request carries the alphabetic code, a column holds the numeric one, and the table answers the
// rest. A code is three ASCII letters in any case, and anything else is refused, with a fault that
// holds no text.
//
//	c, err := currency.Parse("DOP")
//	minor, ok := c.MinorUnits()
//	fmt.Println(c.Numeric(), c.Name(), err)
//	fmt.Println(minor, ok)
//
//	c, _ = currency.FromNumeric(392)
//	minor, ok = c.MinorUnits()
//	fmt.Println(c, minor, ok)
//
//	body, _ := json.Marshal(struct {
//		Currency currency.Currency `json:"currency"`
//	}{currency.USD})
//	fmt.Println(string(body))
//
//	c, _ = currency.Parse("usd")
//	fmt.Println(c)
//
//	_, err = currency.Parse("US")
//	fmt.Println(err)
//	// Output:
//	// 214 Dominican Peso <nil>
//	// 2 true
//	// JPY 0 true
//	// {"currency":"USD"}
//	// USD
//	// 90301 Unknown currency reason=Not three letters
//
// Runnable examples: tests/units/currency/example_test.go.
package currency
