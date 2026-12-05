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
// # Amounts
//
// An Amount is a whole number of a currency's minor units (cents for DOP) and its Currency, 16 bytes
// that compare with ==. Its fields are unexported, so the only invalid Amount is the zero one, which
// has no currency: Valid is false, Add, Sub, Compare and the encoders refuse it as a program's bug
// (90302), and Split gives n zero Amounts. A program asks "absent?" with a == currency.Amount{}.
// There is no IsZero, so a DOP 0.00 field is not "zero" to encoding/json's omitzero; Sign is 0 for
// "the amount is 0".
//
// Arithmetic is checked, never wrapped: Add and Sub refuse two currencies (90304) before they look
// at the range, and a result outside int64 is 90305. There is no division, rate or rounding: those
// belong to the domain. Split divides into n parts that sum exactly to the Amount and differ by at
// most one minor unit; the remainder goes one unit each to the first parts, so DOP 1.00 in 3 is
// 0.34, 0.33, 0.33, and it panics when n is below 1, since n is the caller's constant.
//
// ParseAmount reads major units as decimal text ("1500.25"), strictly: no float, no rounding, no
// exponent, no sign but "-", and no more digits than the currency has. AppendMajor and String write
// them back with exactly that many digits. A currency without minor units (XAU, a withdrawn code) has
// no such text, but still holds an Amount. JSON is {"amountMinor":150025,"currency":"DOP"}, the
// integer as a number and the code in any case when read; a body of that shape is read without
// allocating, and anything else goes through encoding/json, so its errors name the field (relative to
// the Amount under json v2, the default since Go 1.27, where messaging and httpserver, which cannot prove
// the path of a type that decodes itself, give no field: see UnmarshalJSON).
//
// An Amount spans two columns, so it is neither a Scanner nor a Valuer: the repository scans the
// minor units and the Currency and joins them with NewAmount, as ExampleNewAmount shows:
//
//	var minor int64 = 150025
//	var cur currency.Currency
//	_ = cur.Scan(int64(214))
//	a, err := currency.NewAmount(minor, cur)
//	fmt.Println(a, err)
//	// 1500.25 DOP <nil>
//
// # Faults
//
// ErrUnknownCurrency, ErrCurrencyMismatch, ErrOverflow and ErrInvalidAmount reach a client as they
// are, since a client's code, number or amounts caused them; ErrInvalidValue and ErrInvalidStored are
// the program's own mistakes, are of kind Internal and reach a client as 12. No pair holds text a
// caller gave.
//
//	| Code    | Var                  | Kind            | Message                                    | Pairs |
//	|---------|----------------------|-----------------|--------------------------------------------|-------|
//	| `90301` | `ErrUnknownCurrency` | `InvalidArgument` | Unknown currency                         | `reason`: `Empty`, `Not three letters`, `Out of range`, `Not assigned`; `numericCode` (from `FromNumeric` only) |
//	| `90302` | `ErrInvalidValue`    | `Internal`      | The currency value is not a known currency | `numericCode` (`0` for the zero value); from encoding a zero or unassigned Currency, `NewAmount` and `ParseAmount` given one, `Add`, `Sub` and `Compare` with a zero Amount, and `MarshalJSON` of the zero Amount |
//	| `90303` | `ErrInvalidStored`   | `Internal`      | The stored currency is invalid             | `reason`: `NULL`, `Not an integer`, `Out of range`, `Not assigned`, `Unsupported type`; `numericCode` (with `Out of range` and `Not assigned`); `type` (with `Unsupported type`) |
//	| `90304` | `ErrCurrencyMismatch` | `InvalidArgument` | The amounts are in different currencies | `currency`, `otherCurrency` (alphabetic codes from the table) |
//	| `90305` | `ErrOverflow`        | `InvalidArgument` | The amount is out of range               | `operation`: `Add`, `Sub` |
//	| `90306` | `ErrInvalidAmount`   | `InvalidArgument` | Invalid amount                           | `reason`: `Empty`, `Not a decimal number`, `Too many decimals`, `Out of range`, `No minor units` (from `ParseAmount`); `Missing amountMinor`, `Missing currency` (from `UnmarshalJSON`); `minorUnits` (with `Too many decimals`) |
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
