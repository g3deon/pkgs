package currency_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

func TestParse_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		giveCode      string
		want          currency.Currency
		wantNumeric   int
		wantWithdrawn bool
	}{
		{"dominican peso", "DOP", currency.DOP, 214, false},
		{"us dollar", "USD", currency.USD, 840, false},
		{"no currency", "XXX", currency.XXX, 999, false},
		{"withdrawn lev", "BGN", currency.BGN, 975, true},
		{"last letters of the alphabet", "ZWG", currency.ZWG, 924, false},
		{"lowercase", "usd", currency.USD, 840, false},
		{"capitalized", "Usd", currency.USD, 840, false},
		{"mixed case", "uSD", currency.USD, 840, false},
		{"lowercase dominican peso", "dop", currency.DOP, 214, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.Parse(tt.giveCode)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.giveCode, err)
			}
			if got != tt.want {
				t.Errorf("Parse(%q) = %v, want %v", tt.giveCode, got, tt.want)
			}
			if got.Code() != strings.ToUpper(tt.giveCode) {
				t.Errorf("Parse(%q).Code() = %q, want it in uppercase", tt.giveCode, got.Code())
			}
			if got.Numeric() != tt.wantNumeric {
				t.Errorf("Parse(%q).Numeric() = %d, want %d", tt.giveCode, got.Numeric(), tt.wantNumeric)
			}
			if got.Withdrawn() != tt.wantWithdrawn {
				t.Errorf("Parse(%q).Withdrawn() = %v, want %v", tt.giveCode, got.Withdrawn(), tt.wantWithdrawn)
			}
		})
	}
}

func TestParse_Invalid(t *testing.T) {
	t.Parallel()
	const (
		wantEmpty   = "90301 Unknown currency reason=Empty"
		wantShape   = "90301 Unknown currency reason=Not three letters"
		wantUnknown = "90301 Unknown currency reason=Not assigned"
	)
	tests := []struct {
		name     string
		giveCode string
		wantText string
	}{
		{"empty", "", wantEmpty},
		{"leading space", " USD", wantShape},
		{"trailing space", "USD ", wantShape},
		{"two letters", "US", wantShape},
		{"four letters", "USDD", wantShape},
		{"non-ASCII letter", "ÜSD", wantShape},
		{"digit inside", "U1D", wantShape},
		{"byte before A first", "@AA", wantShape},
		{"byte before A last", "AA@", wantShape},
		{"byte after Z first", "[AA", wantShape},
		{"byte after Z last", "ZZ[", wantShape},
		{"lowercase last, in no list", "ZZz", wantUnknown},
		{"backtick first", "`AA", wantShape},
		{"all before A", "@@@", wantShape},
		{"backtick second", "U`D", wantShape},
		{"at sign second", "U@D", wantShape},
		{"left bracket second", "U[D", wantShape},
		{"left brace second", "U{D", wantShape},
		{"backtick last", "US`", wantShape},
		{"left brace first", "{SD", wantShape},
		{"backtick second after a lowercase", "u`D", wantShape},
		{"left brace last", "US{", wantShape},
		{"at sign first", "@SD", wantShape},
		{"left bracket last", "US[", wantShape},
		{"Kelvin sign", "\u212a", wantShape},
		{"long s then letter", "\u017fD", wantShape},
		{"NUL after lowercase", "us\x00", wantShape},
		{"one MiB after a valid code", "USD" + strings.Repeat("D", 1<<20), wantShape},
		{"three letters in no list", "AAA", wantUnknown},
		{"code with no numeric code", "ANG", wantUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.Parse(tt.giveCode)
			if err == nil {
				t.Fatalf("Parse(%.20q) = %v, want an error", tt.giveCode, got)
			}
			if got != currency.Currency(0) {
				t.Errorf("Parse(%.20q) = %v, want the zero Currency with an error", tt.giveCode, got)
			}
			if !fault.Is(err, currency.ErrUnknownCurrency) {
				t.Errorf("fault.Is(err, ErrUnknownCurrency) = false, err = %v", err)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
		})
	}
}

func TestFromNumeric(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveCode int
		want     currency.Currency
		wantText string
	}{
		{"dominican peso", 214, currency.DOP, ""},
		{"leading zero in the list", 48, currency.BHD, ""},
		{"reassigned to the current holder", 532, currency.XCG, ""},
		{"withdrawn, kept for the later date", 891, currency.CSD, ""},
		{"zero", 0, 0, "90301 Unknown currency reason=Out of range numericCode=0"},
		{"negative", -1, 0, "90301 Unknown currency reason=Out of range numericCode=-1"},
		{"one past the last", 1000, 0, "90301 Unknown currency reason=Out of range numericCode=1000"},
		{"in range but not assigned", 1, 0, "90301 Unknown currency reason=Not assigned numericCode=1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.FromNumeric(tt.giveCode)
			if tt.wantText == "" {
				if err != nil {
					t.Fatalf("FromNumeric(%d) error = %v", tt.giveCode, err)
				}
				if got != tt.want {
					t.Errorf("FromNumeric(%d) = %v, want %v", tt.giveCode, got, tt.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("FromNumeric(%d) = %v, want an error", tt.giveCode, got)
			}
			if got != currency.Currency(0) {
				t.Errorf("FromNumeric(%d) = %v, want the zero Currency with an error", tt.giveCode, got)
			}
			if !fault.Is(err, currency.ErrUnknownCurrency) {
				t.Errorf("fault.Is(err, ErrUnknownCurrency) = false, err = %v", err)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
		})
	}
	if got, err := currency.FromNumeric(891); err != nil || !got.Withdrawn() {
		t.Errorf("FromNumeric(891) = %v, %v, want a withdrawn currency", got, err)
	}
}

func TestAccessors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		give          currency.Currency
		wantValid     bool
		wantNumeric   int
		wantCode      string
		wantString    string
		wantName      string
		wantMinor     int
		wantHasMinor  bool
		wantFund      bool
		wantWithdrawn bool
	}{
		{"two minor units", currency.DOP, true, 214, "DOP", "DOP", "Dominican Peso", 2, true, false, false},
		{"zero minor units", currency.JPY, true, 392, "JPY", "JPY", "Yen", 0, true, false, false},
		{"three minor units", currency.BHD, true, 48, "BHD", "BHD", "Bahraini Dinar", 3, true, false, false},
		{"fund with four minor units", currency.CLF, true, 990, "CLF", "CLF", "Unidad de Fomento", 4, true, true, false},
		{"no minor units", currency.XAU, true, 959, "XAU", "XAU", "Gold", 0, false, false, false},
		{"testing code", currency.XTS, true, 963, "XTS", "XTS", "Codes specifically reserved for testing purposes", 0, false, false, false},
		{"withdrawn", currency.BGN, true, 975, "BGN", "BGN", "Bulgarian Lev", 0, false, false, true},
		{"zero value", currency.Currency(0), false, 0, "", "Currency(0)", "", 0, false, false, false},
		{"unassigned", currency.Currency(1), false, 1, "", "Currency(1)", "", 0, false, false, false},
		{"first past the table", currency.Currency(1000), false, 1000, "", "Currency(1000)", "", 0, false, false, false},
		{"largest value", currency.Currency(65535), false, 65535, "", "Currency(65535)", "", 0, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Valid(); got != tt.wantValid {
				t.Errorf("Valid() = %v, want %v", got, tt.wantValid)
			}
			if got := tt.give.Numeric(); got != tt.wantNumeric {
				t.Errorf("Numeric() = %d, want %d", got, tt.wantNumeric)
			}
			if got := tt.give.Code(); got != tt.wantCode {
				t.Errorf("Code() = %q, want %q", got, tt.wantCode)
			}
			if got := tt.give.String(); got != tt.wantString {
				t.Errorf("String() = %q, want %q", got, tt.wantString)
			}
			if got := tt.give.Name(); got != tt.wantName {
				t.Errorf("Name() = %q, want %q", got, tt.wantName)
			}
			if gotMinor, gotHas := tt.give.MinorUnits(); gotMinor != tt.wantMinor || gotHas != tt.wantHasMinor {
				t.Errorf("MinorUnits() = %d, %v, want %d, %v", gotMinor, gotHas, tt.wantMinor, tt.wantHasMinor)
			}
			if got := tt.give.IsFund(); got != tt.wantFund {
				t.Errorf("IsFund() = %v, want %v", got, tt.wantFund)
			}
			if got := tt.give.Withdrawn(); got != tt.wantWithdrawn {
				t.Errorf("Withdrawn() = %v, want %v", got, tt.wantWithdrawn)
			}
		})
	}
}

func TestErrors_NeverHoldTheText(t *testing.T) {
	t.Parallel()
	const give = "s3cr3t"
	tests := []struct {
		name     string
		giveText string
	}{
		{"six characters", give},
		{"three lowercase characters", give[:3]},
		{"well-formed but not assigned", "AAA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := currency.Parse(tt.giveText)
			if err == nil {
				t.Fatalf("Parse(%q) error = nil, want an error", tt.giveText)
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
			for what, text := range map[string]string{"err.Error()": err.Error(), "the slog line": buf.String()} {
				if strings.Contains(text, tt.giveText) {
					t.Errorf("%s = %q, holds the text given %q", what, text, tt.giveText)
				}
			}
		})
	}
}

// FromNumeric's pair is the number given, never text, so only its fault line is checked here.
func TestErrors_FromNumericLine(t *testing.T) {
	t.Parallel()
	_, err := currency.FromNumeric(1)
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
	if !strings.Contains(buf.String(), "Not assigned") || !strings.Contains(buf.String(), `"numericCode":1`) {
		t.Errorf("slog line = %q, want the reason and the number", buf.String())
	}
}

func TestCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		give        fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"unknown currency", currency.ErrUnknownCurrency, 90301, fault.InvalidArgument, "Unknown currency"},
		{"invalid value", currency.ErrInvalidValue, 90302, fault.Internal, "The currency value is not a known currency"},
		{"invalid stored", currency.ErrInvalidStored, 90303, fault.Internal, "The stored currency is invalid"},
		{"currency mismatch", currency.ErrCurrencyMismatch, 90304, fault.InvalidArgument, "The amounts are in different currencies"},
		{"overflow", currency.ErrOverflow, 90305, fault.InvalidArgument, "The amount is out of range"},
		{"invalid amount", currency.ErrInvalidAmount, 90306, fault.InvalidArgument, "Invalid amount"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}
