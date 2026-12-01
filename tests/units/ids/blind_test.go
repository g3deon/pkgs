package ids_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/ids"
)

// blindOther is a fault of a module that is not ids, to check that ids' codes
// are not matched by anything but themselves.
var blindOther = fault.Define(39901, fault.InvalidArgument, "Blind other")

const blindMaxInt64 = "9223372036854775807"

func blindPanics(f func()) (panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	f()
	return false
}

func blindJoin(n int, item func(i int) string) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = item(i)
	}
	return strings.Join(parts, ",")
}

func TestBlindCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		giveCode    fault.Code
		wantNumber  int
		wantMessage string
		wantString  string
	}{
		{"invalid list", ids.ErrInvalidList, 91701, "Invalid ID list", "91701 Invalid ID list"},
		{"too many ids", ids.ErrTooManyIDs, 91702, "Too many IDs", "91702 Too many IDs"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.giveCode.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.giveCode.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
			if got := tt.giveCode.String(); got != tt.wantString {
				t.Errorf("String() = %q, want %q", got, tt.wantString)
			}
			if got := tt.giveCode.Kind(); got != fault.InvalidArgument {
				t.Errorf("Kind() = %v, want InvalidArgument", got)
			}
			if !tt.giveCode.Expected() {
				t.Error("Expected() = false, want true: the client's text caused it")
			}
		})
	}
}

func TestBlindParseListValid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		giveRaw  string
		giveMax  int
		wantList []int64
	}{
		{"documented example", "12,7,12,99", 50, []int64{12, 7, 99}},
		{"single item", "1", 1, []int64{1}},
		{"first appearance fixes the order", "5,3,5,1,3,9", 10, []int64{5, 3, 1, 9}},
		{"descending order is kept", "9,8,7,6", 4, []int64{9, 8, 7, 6}},
		{"all the same", "4,4,4,4", 4, []int64{4}},
		{"repeat of the last item", "2,3,3", 3, []int64{2, 3}},
		{"zero inside a number", "10,100,1001", 3, []int64{10, 100, 1001}},
		{"largest int64", blindMaxInt64, 1, []int64{math.MaxInt64}},
		{"largest int64 repeated", blindMaxInt64 + "," + blindMaxInt64, 2, []int64{math.MaxInt64}},
		{"one below the largest", "9223372036854775806," + blindMaxInt64, 2, []int64{math.MaxInt64 - 1, math.MaxInt64}},
		{"smallest and largest", "1," + blindMaxInt64, 2, []int64{1, math.MaxInt64}},
		{"count equals the cap", "1,2,3", 3, []int64{1, 2, 3}},
		{"repeats count toward the cap even when they fit", "1,1,2", 3, []int64{1, 2}},
		{"cap far above the count", "8,9", 1000, []int64{8, 9}},
		{"cap is the largest int", "1,2", math.MaxInt, []int64{1, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err != nil {
				t.Fatalf("ParseList(%q, %d) error = %v, want nil", tt.giveRaw, tt.giveMax, err)
			}
			if !slices.Equal(got, tt.wantList) {
				t.Errorf("ParseList(%q, %d) = %v, want %v", tt.giveRaw, tt.giveMax, got, tt.wantList)
			}
		})
	}
}

func TestBlindParseListInvalid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		giveRaw string
		giveMax int
		wantErr string
	}{
		{"empty text", "", 5, "91701 Invalid ID list reason=Empty"},
		{"empty text with a cap of one", "", 1, "91701 Invalid ID list reason=Empty"},
		{"a lone comma is two empty items", ",", 5, "91701 Invalid ID list reason=Empty item index=0"},
		{"leading empty item", ",1", 5, "91701 Invalid ID list reason=Empty item index=0"},
		{"empty item in the middle", "1,,2", 5, "91701 Invalid ID list reason=Empty item index=1"},
		{"trailing comma", "1,2,", 5, "91701 Invalid ID list reason=Empty item index=2"},
		{"leading zero", "12,07", 50, "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"leading zero on the first", "01", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"plus sign", "+1", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"minus sign", "1,-5", 5, "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"minus on the smallest int64", "-9223372036854775808", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"space before", " 1", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"space after the comma", "1, 2", 5, "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"space before the comma", "1 ,2", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"space after", "1 ", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"only a space is not an empty item", " ", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"tab", "1,\t2", 5, "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"trailing newline", "1\n", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"hexadecimal", "0x1F", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"decimal point", "1.5", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"exponent", "1e3", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"digit separator", "1_000", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"letters", "abc", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"digits then a letter", "12a", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"a semicolon is not a separator", "1;2", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"fullwidth digits", "１２", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"arabic-indic digits", "١٢", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"invalid utf-8", "\xff", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"NUL after a digit", "1\x00", 5, "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"one past the largest int64", "9223372036854775808", 5, "91701 Invalid ID list reason=Out of range index=0"},
		{"two to the 64 plus one wraps to one", "18446744073709551617", 5, "91701 Invalid ID list reason=Out of range index=0"},
		{"twenty digits", "99999999999999999999", 5, "91701 Invalid ID list reason=Out of range index=0"},
		{"a one and thirty zeros", "1000000000000000000000000000000", 5, "91701 Invalid ID list reason=Out of range index=0"},
		{"out of range after a valid item", "5,9223372036854775808", 5, "91701 Invalid ID list reason=Out of range index=1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%q, %d) = %v, nil; want an error", tt.giveRaw, tt.giveMax, got)
			}
			if !fault.Is(err, ids.ErrInvalidList) {
				t.Errorf("fault.Is(err, ErrInvalidList) = false for %v", err)
			}
			if fault.Is(err, ids.ErrTooManyIDs) {
				t.Errorf("fault.Is(err, ErrTooManyIDs) = true for %v", err)
			}
			if got := err.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestBlindParseListZeroIsNotAnID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		giveRaw   string
		wantIndex string
	}{
		{"zero", "0", "index=0"},
		{"two zeros", "00", "index=0"},
		{"minus zero", "-0", "index=0"},
		{"zero after a valid item", "1,0", "index=1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ids.ParseList(tt.giveRaw, 5)
			if err == nil {
				t.Fatalf("ParseList(%q, 5) = %v, nil; IDs are positive, want an error", tt.giveRaw, got)
			}
			if !fault.Is(err, ids.ErrInvalidList) {
				t.Fatalf("fault.Is(err, ErrInvalidList) = false for %v", err)
			}
			text := err.Error()
			if !strings.HasPrefix(text, "91701 Invalid ID list reason=") {
				t.Errorf("Error() = %q, want it to start with the code and a reason", text)
			}
			if !strings.HasSuffix(text, " "+tt.wantIndex) {
				t.Errorf("Error() = %q, want it to end with %q", text, tt.wantIndex)
			}
		})
	}
}

func TestBlindParseListFirstBadItemDecides(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		giveRaw string
		wantErr string
	}{
		{"not a number before out of range", "1,x,9223372036854775808", "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"out of range before not a number", "9223372036854775808,x", "91701 Invalid ID list reason=Out of range index=0"},
		{"empty item before not a number", "1,,x", "91701 Invalid ID list reason=Empty item index=1"},
		{"not a number before empty item", "x,,", "91701 Invalid ID list reason=Not a decimal number index=0"},
		{"leading zero before out of range", "1,02,9223372036854775808", "91701 Invalid ID list reason=Not a decimal number index=1"},
		{"out of range before empty item", "1,9223372036854775808,", "91701 Invalid ID list reason=Out of range index=1"},
		{"empty item before out of range", ",9223372036854775808", "91701 Invalid ID list reason=Empty item index=0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ids.ParseList(tt.giveRaw, 10)
			if err == nil {
				t.Fatalf("ParseList(%q, 10) error = nil, want one", tt.giveRaw)
			}
			if got := err.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestBlindParseListIndexCountsItemsAsWritten(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		giveRaw string
		wantErr string
	}{
		{"repeats before the bad item", "1,1,1,x", "91701 Invalid ID list reason=Not a decimal number index=3"},
		{"repeats before an empty item", "7,7,", "91701 Invalid ID list reason=Empty item index=2"},
		{"repeats before an out of range item", "2,3,2,3,9223372036854775808", "91701 Invalid ID list reason=Out of range index=4"},
		{"leading zero after a repeat", "1,1,01", "91701 Invalid ID list reason=Not a decimal number index=2"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ids.ParseList(tt.giveRaw, 10)
			if err == nil {
				t.Fatalf("ParseList(%q, 10) error = nil, want one", tt.giveRaw)
			}
			if got := err.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestBlindParseListTooMany(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		giveRaw string
		giveMax int
		wantErr string
	}{
		{"documented example", "1,2,3", 2, "91702 Too many IDs count=3 max=2"},
		{"one over the cap", "1,2,3,4", 3, "91702 Too many IDs count=4 max=3"},
		{"cap of one", "1,2", 1, "91702 Too many IDs count=2 max=1"},
		{"repeats count", "1,1,1", 2, "91702 Too many IDs count=3 max=2"},
		{"repeats of one id over a cap of one", "1,1", 1, "91702 Too many IDs count=2 max=1"},
		{"empty items count", "1,,,,2", 3, "91702 Too many IDs count=5 max=3"},
		{"trailing comma counts as an item", "1,2,", 2, "91702 Too many IDs count=3 max=2"},
		{"only commas", ",,", 1, "91702 Too many IDs count=3 max=1"},
		{"cap is checked before any item is read: not numbers", "a,b,c", 2, "91702 Too many IDs count=3 max=2"},
		{"cap is checked before any item is read: out of range", "9223372036854775808,1,2", 2, "91702 Too many IDs count=3 max=2"},
		{"cap is checked before any item is read: leading zeros", "01,02,03,04", 3, "91702 Too many IDs count=4 max=3"},
		{"cap is checked before any item is read: bad item first", "x,1,2", 1, "91702 Too many IDs count=3 max=1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%q, %d) = %v, nil; want an error", tt.giveRaw, tt.giveMax, got)
			}
			if !fault.Is(err, ids.ErrTooManyIDs) {
				t.Errorf("fault.Is(err, ErrTooManyIDs) = false for %v", err)
			}
			if fault.Is(err, ids.ErrInvalidList) {
				t.Errorf("fault.Is(err, ErrInvalidList) = true for %v", err)
			}
			if got := err.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

func TestBlindParseListPanicsOnBadMax(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		giveRaw string
		giveMax int
	}{
		{"zero with a valid list", "1,2", 0},
		{"minus one with a valid list", "1", -1},
		{"zero with empty text", "", 0},
		{"zero with a list over any cap", "1,2,3,4,5", 0},
		{"zero with a bad item", "x", 0},
		{"smallest int", "1", math.MinInt},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if !blindPanics(func() { _, _ = ids.ParseList(tt.giveRaw, tt.giveMax) }) {
				t.Errorf("ParseList(%q, %d) did not panic, want a panic: the cap is a constant of the caller", tt.giveRaw, tt.giveMax)
			}
		})
	}
}

func TestBlindParseListSmallestValidMaxDoesNotPanic(t *testing.T) {
	t.Parallel()

	var (
		got []int64
		err error
	)
	if blindPanics(func() { got, err = ids.ParseList("7", 1) }) {
		t.Fatal("ParseList(\"7\", 1) panicked, want a result: 1 is the lowest valid cap")
	}
	if err != nil || !slices.Equal(got, []int64{7}) {
		t.Errorf("ParseList(\"7\", 1) = %v, %v; want [7], nil", got, err)
	}
}

func TestBlindParseListNeverHoldsTheText(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveRaw    string
		giveMax    int
		giveSecret string
	}{
		{"not a number", "zzsecret", 5, "zzsecret"},
		{"not a number after a valid item", "12,zzsecret", 5, "zzsecret"},
		{"not a number before empty items", "zzsecret,,", 5, "zzsecret"},
		{"leading zero", "07123456", 5, "07123456"},
		{"out of range", "9223372036854775808", 5, "9223372036854775808"},
		{"far out of range", "99999999999999999999999", 5, "99999999999999999999999"},
		{"with sign", "-424242424242", 5, "424242424242"},
		{"over the cap", "zzsecret1,zzsecret2,zzsecret3", 2, "zzsecret"},
		{"over the cap with numbers", "777777,888888,999999", 2, "777777"},
		{"over the cap with the same number", "646464646,646464646,646464646", 2, "646464646"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%q, %d) error = nil, want one", tt.giveRaw, tt.giveMax)
			}
			renderings := map[string]string{
				"Error":  err.Error(),
				"%v":     fmt.Sprintf("%v", err),
				"%s":     fmt.Sprintf("%s", err),
				"%+v":    fmt.Sprintf("%+v", err),
				"%#v":    fmt.Sprintf("%#v", err),
				"Fields": fmt.Sprint(fault.FieldsOf(err)),
				"Meta":   fmt.Sprint(fault.MetadataOf(err)),
			}
			for name, text := range renderings {
				if strings.Contains(text, tt.giveSecret) {
					t.Errorf("%s of the fault holds the text given (%q): %s", name, tt.giveSecret, text)
				}
			}
		})
	}
}

func TestBlindParseListInt64Boundaries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		giveRaw  string
		wantList []int64
		wantErr  string
	}{
		{"one", "1", []int64{1}, ""},
		{"max int64", blindMaxInt64, []int64{math.MaxInt64}, ""},
		{"max int64 minus one", "9223372036854775806", []int64{math.MaxInt64 - 1}, ""},
		{"max int64 plus one", "9223372036854775808", nil, "91701 Invalid ID list reason=Out of range index=0"},
		{"max int64 plus ten", "9223372036854775817", nil, "91701 Invalid ID list reason=Out of range index=0"},
		{"max uint64", "18446744073709551615", nil, "91701 Invalid ID list reason=Out of range index=0"},
		{"max uint64 plus one wraps to zero", "18446744073709551616", nil, "91701 Invalid ID list reason=Out of range index=0"},
		{"nineteen nines", "9999999999999999999", nil, "91701 Invalid ID list reason=Out of range index=0"},
		{"eighteen nines", "999999999999999999", []int64{999999999999999999}, ""},
		{"ten to the 18", "1000000000000000000", []int64{1000000000000000000}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := ids.ParseList(tt.giveRaw, 1)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ParseList(%q, 1) error = %v, want nil", tt.giveRaw, err)
				}
				if !slices.Equal(got, tt.wantList) {
					t.Errorf("ParseList(%q, 1) = %v, want %v", tt.giveRaw, got, tt.wantList)
				}
				return
			}
			if err == nil {
				t.Fatalf("ParseList(%q, 1) = %v, nil; want %q", tt.giveRaw, got, tt.wantErr)
			}
			if got := err.Error(); got != tt.wantErr {
				t.Errorf("Error() = %q, want %q", got, tt.wantErr)
			}
		})
	}
}

// The item rule is the one snowflake.Parse applies to a single ID: what is
// valid alone is valid in a list, and what is not is refused for the same
// reason, at the index it holds.
func TestBlindParseListItemRuleIsTheSameAloneAndInAList(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveItem   string
		wantReason string // empty when the item is valid
	}{
		{"small", "12", ""},
		{"largest", blindMaxInt64, ""},
		{"smallest", "1", ""},
		{"leading zero", "012", "Not a decimal number"},
		{"sign", "+12", "Not a decimal number"},
		{"negative", "-12", "Not a decimal number"},
		{"inner space", "1 2", "Not a decimal number"},
		{"letters", "twelve", "Not a decimal number"},
		{"overflow", "9223372036854775808", "Out of range"},
		{"long overflow", "123456789012345678901234567890", "Out of range"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			alone, aloneErr := ids.ParseList(tt.giveItem, 3)
			inList, listErr := ids.ParseList("5,"+tt.giveItem+",6", 3)

			if tt.wantReason == "" {
				want, parseErr := strconv.ParseInt(tt.giveItem, 10, 64)
				if parseErr != nil {
					t.Fatalf("test table: %q does not parse: %v", tt.giveItem, parseErr)
				}
				if aloneErr != nil || !slices.Equal(alone, []int64{want}) {
					t.Errorf("alone: ParseList(%q, 3) = %v, %v; want [%d], nil", tt.giveItem, alone, aloneErr, want)
				}
				if listErr != nil || !slices.Equal(inList, []int64{5, want, 6}) {
					t.Errorf("in a list: got %v, %v; want [5 %d 6], nil", inList, listErr, want)
				}
				return
			}

			wantAlone := "91701 Invalid ID list reason=" + tt.wantReason + " index=0"
			wantList := "91701 Invalid ID list reason=" + tt.wantReason + " index=1"
			if aloneErr == nil || aloneErr.Error() != wantAlone {
				t.Errorf("alone: error = %v, want %q", aloneErr, wantAlone)
			}
			if listErr == nil || listErr.Error() != wantList {
				t.Errorf("in a list: error = %v, want %q", listErr, wantList)
			}
		})
	}
}

func TestBlindParseListFaultChain(t *testing.T) {
	t.Parallel()

	_, invalidErr := ids.ParseList("x", 5)
	_, tooManyErr := ids.ParseList("1,2,3", 2)

	tests := []struct {
		name             string
		giveErr          error
		wantInvalid      bool
		wantTooMany      bool
		wantOther        bool
		wantKindArgument bool
	}{
		{"invalid list", invalidErr, true, false, false, true},
		{"too many ids", tooManyErr, false, true, false, true},
		{"invalid list wrapped", fault.Wrap(invalidErr, blindOther), true, false, true, true},
		{"too many ids wrapped", fault.Wrap(tooManyErr, blindOther, "k", "v"), false, true, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := fault.Is(tt.giveErr, ids.ErrInvalidList); got != tt.wantInvalid {
				t.Errorf("Is(ErrInvalidList) = %v, want %v", got, tt.wantInvalid)
			}
			if got := fault.Is(tt.giveErr, ids.ErrTooManyIDs); got != tt.wantTooMany {
				t.Errorf("Is(ErrTooManyIDs) = %v, want %v", got, tt.wantTooMany)
			}
			if got := fault.Is(tt.giveErr, blindOther); got != tt.wantOther {
				t.Errorf("Is(blindOther) = %v, want %v", got, tt.wantOther)
			}
			if got := fault.Is(tt.giveErr, fault.InvalidArgument); got != tt.wantKindArgument {
				t.Errorf("Is(InvalidArgument) = %v, want %v", got, tt.wantKindArgument)
			}
			if fault.Is(tt.giveErr, fault.Internal) {
				t.Error("Is(Internal) = true, want false")
			}
			if !fault.Expected(tt.giveErr) {
				t.Error("Expected() = false, want true: the client caused it")
			}
		})
	}
}

func TestBlindParseListErrorCodeIsTheOutermostFault(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		giveRaw  string
		giveMax  int
		wantCode fault.Code
	}{
		{"empty", "", 3, ids.ErrInvalidList},
		{"bad item", "1,a", 3, ids.ErrInvalidList},
		{"over the cap", "1,2,3,4", 3, ids.ErrTooManyIDs},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%q, %d) error = nil, want one", tt.giveRaw, tt.giveMax)
			}
			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Errorf("CodeOf(err) = %v, want %v", got, tt.wantCode)
			}
			var plain error = errors.New("plain")
			if fault.Is(plain, tt.wantCode) {
				t.Error("a plain error matches the code")
			}
		})
	}
}

func TestBlindParseListSuccessHasNilError(t *testing.T) {
	t.Parallel()

	got, err := ids.ParseList("3,1,2", 3)
	if err != nil {
		t.Fatalf("error = %v, want nil", err)
	}
	if got == nil {
		t.Fatal("list = nil on success, want the IDs")
	}
	if len(got) != 3 {
		t.Errorf("len(list) = %d, want 3", len(got))
	}
}

func TestBlindParseListResultsAreIndependent(t *testing.T) {
	t.Parallel()

	first, err := ids.ParseList("1,2,3", 3)
	if err != nil {
		t.Fatalf("first call: %v", err)
	}
	first[0] = 999
	first = append(first[:1], 888)
	_ = first

	second, err := ids.ParseList("1,2,3", 3)
	if err != nil {
		t.Fatalf("second call: %v", err)
	}
	if want := []int64{1, 2, 3}; !slices.Equal(second, want) {
		t.Errorf("second call = %v, want %v: calls must not share state", second, want)
	}
}

func TestBlindParseListLargeInput(t *testing.T) {
	t.Parallel()

	t.Run("over the cap is reported with the full count", func(t *testing.T) {
		t.Parallel()

		raw := strings.Repeat("1,", 500000) + "1"
		_, err := ids.ParseList(raw, 50)
		want := "91702 Too many IDs count=500001 max=50"
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	})

	t.Run("a megabyte of junk over the cap is still a cap error", func(t *testing.T) {
		t.Parallel()

		raw := blindJoin(100000, func(int) string { return "not-a-number" })
		_, err := ids.ParseList(raw, 10)
		want := "91702 Too many IDs count=100000 max=10"
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	})

	t.Run("a long list of distinct IDs keeps its order", func(t *testing.T) {
		t.Parallel()

		const n = 100000
		raw := blindJoin(n, func(i int) string { return strconv.Itoa(n - i) })
		got, err := ids.ParseList(raw, n)
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if len(got) != n {
			t.Fatalf("len = %d, want %d", len(got), n)
		}
		for i, id := range got {
			if id != int64(n-i) {
				t.Fatalf("list[%d] = %d, want %d", i, id, n-i)
			}
		}
	})

	t.Run("a long list of repeats keeps the first order", func(t *testing.T) {
		t.Parallel()

		const n = 100000
		raw := blindJoin(n, func(i int) string { return strconv.Itoa((i*7)%1000 + 1) })
		got, err := ids.ParseList(raw, n)
		if err != nil {
			t.Fatalf("error = %v, want nil", err)
		}
		if len(got) != 1000 {
			t.Fatalf("len = %d, want 1000", len(got))
		}
		for i, id := range got[:5] {
			if want := int64((i*7)%1000 + 1); id != want {
				t.Errorf("list[%d] = %d, want %d", i, id, want)
			}
		}
	})

	t.Run("a bad item at the end of a long list has the right index", func(t *testing.T) {
		t.Parallel()

		raw := strings.Repeat("1,", 9999) + "x"
		_, err := ids.ParseList(raw, 10000)
		want := "91701 Invalid ID list reason=Not a decimal number index=9999"
		if err == nil || err.Error() != want {
			t.Errorf("error = %v, want %q", err, want)
		}
	})
}

func TestBlindParseListConcurrent(t *testing.T) {
	t.Parallel()

	const workers = 16
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				got, err := ids.ParseList("9,4,9,"+strconv.Itoa(w+1), 10)
				want := []int64{9, 4}
				if w+1 != 9 && w+1 != 4 {
					want = append(want, int64(w+1))
				}
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("worker %d: got %v, %v; want %v, nil", w, got, err, want)
					return
				}
				if _, err := ids.ParseList("1,2,3", 2); !fault.Is(err, ids.ErrTooManyIDs) {
					t.Errorf("worker %d: over the cap error = %v", w, err)
					return
				}
			}
		}()
	}
	wg.Wait()
}
