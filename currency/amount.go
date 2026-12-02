package currency

import "go.g3deon.com/pkgs/fault"

// Amount is a sum of money: a whole number of the currency's minor units (cents for DOP) and the
// Currency. It is a 16-byte value. Two Amounts are equal with == when they hold the same minor units
// in the same currency. The zero Amount has no currency: it is not valid. Add, Sub, Compare and every
// encoder refuse it, and Split gives n zero Amounts.
//
// The fields are unexported so that the only invalid Amount is the zero one: NewAmount, ParseAmount
// and UnmarshalJSON never build one with an invalid currency. Every method then needs one check
// (cur != 0), not a table lookup.
type Amount struct {
	minor int64
	cur   Currency
}

// NewAmount is minor units of c. Any int64 is accepted, negative ones included: the sign is the
// domain's rule, and a refund or an adjustment is negative. c must be valid (ErrInvalidValue
// otherwise), so an Amount is either valid or zero. Withdrawn currencies and those without minor
// units are accepted, so every stored row reads.
func NewAmount(minor int64, c Currency) (Amount, error) {
	if !c.Valid() {
		return Amount{}, invalidValue(c)
	}
	return Amount{minor: minor, cur: c}, nil
}

// Minor is the minor units; 0 for the zero Amount.
func (a Amount) Minor() int64 { return a.minor }

// Currency is the currency; Currency(0) for the zero Amount.
func (a Amount) Currency() Currency { return a.cur }

// Valid reports whether a has a currency, that is, whether it is not the zero Amount.
func (a Amount) Valid() bool { return a.cur != 0 }

// Sign is -1, 0 or +1 by the minor units; 0 for the zero Amount.
func (a Amount) Sign() int {
	switch {
	case a.minor < 0:
		return -1
	case a.minor > 0:
		return 1
	}
	return 0
}

// SameCurrency reports whether both Amounts are valid and in one currency. The zero Amount has none,
// so it is the same as nothing, itself included.
func (a Amount) SameCurrency(b Amount) bool { return a.cur != 0 && a.cur == b.cur }

// Add is a + b. Different currencies are ErrCurrencyMismatch, a zero operand is ErrInvalidValue and
// a result outside int64 is ErrOverflow, never a wrapped value.
func (a Amount) Add(b Amount) (Amount, error) {
	if err := a.pair(b); err != nil {
		return Amount{}, err
	}
	s := a.minor + b.minor
	// Adding a positive b must raise the sum and a non-positive one must not: when it does not, the
	// sum wrapped. One compare and one branch, and math/bits is not needed for int64.
	if (s > a.minor) != (b.minor > 0) {
		return Amount{}, fault.New(ErrOverflow, "operation", "Add")
	}
	return Amount{minor: s, cur: a.cur}, nil
}

// Sub is a - b, and fails as Add does.
func (a Amount) Sub(b Amount) (Amount, error) {
	if err := a.pair(b); err != nil {
		return Amount{}, err
	}
	d := a.minor - b.minor
	// The same check as Add: subtracting a negative b must raise the difference.
	if (d > a.minor) != (b.minor < 0) {
		return Amount{}, fault.New(ErrOverflow, "operation", "Sub")
	}
	return Amount{minor: d, cur: a.cur}, nil
}

// Compare is -1, 0 or +1 as a is less than, equal to or greater than b. It fails as Add does, except
// that it cannot overflow: "less than" across currencies has no answer, so a mismatch is an error.
func (a Amount) Compare(b Amount) (int, error) {
	if err := a.pair(b); err != nil {
		return 0, err
	}
	switch {
	case a.minor < b.minor:
		return -1, nil
	case a.minor > b.minor:
		return 1, nil
	}
	return 0, nil
}

// pair checks the operands of a two-Amount operation, in this order: a zero operand first, then the
// currencies. A zero operand is the program's bug (a required amount nobody set), so it is
// ErrInvalidValue, Internal, as encoding a zero Currency is, and never a client's 400. The mismatch
// comes before any range check because it is the caller's mistake whatever the numbers are: DOP
// MaxInt64 plus USD 1 is a mismatch, not an overflow. The pairs hold alphabetic codes from the table,
// never text a caller gave.
func (a Amount) pair(b Amount) error {
	switch {
	case a.cur == 0 || b.cur == 0:
		return invalidValue(0)
	case a.cur != b.cur:
		return fault.New(ErrCurrencyMismatch, "currency", a.cur.Code(), "otherCurrency", b.cur.Code())
	}
	return nil
}

// Split divides a into n parts that sum exactly to a. Each part is a/n truncated toward zero, and the
// remainder's |a mod n| minor units are added one each, with a's sign, to the first parts. So the
// parts differ by at most one minor unit and the first ones are the largest in absolute value: DOP
// 1.00 in 3 is 0.34, 0.33, 0.33, and -1.00 is -0.34, -0.33, -0.33. The remainder goes first so that
// the order is fixed and a caller can say who gets the extra cent. The zero Amount splits into n zero
// Amounts. Split cannot overflow: with n of 1 the one part is a, and with more a part is at most
// |a|/2 + 1 in magnitude.
//
// It panics when n < 1: n is the caller's constant, never input (as ids.ParseList's max), and a
// caller that takes it from input bounds it first, because n parts cost 16·n bytes.
func (a Amount) Split(n int) []Amount {
	if n < 1 {
		panic("currency: Split needs n of at least 1")
	}
	parts := make([]Amount, n)
	q, r := a.minor/int64(n), a.minor%int64(n)
	step := int64(1)
	if r < 0 {
		step, r = -1, -r
	}
	for i := range parts {
		p := q
		if int64(i) < r {
			p += step
		}
		parts[i] = Amount{minor: p, cur: a.cur}
	}
	return parts
}
