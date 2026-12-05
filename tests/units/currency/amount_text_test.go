package currency_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

func TestParseAmount_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		giveText     string
		giveCurrency currency.Currency
		wantMinor    int64
	}{
		{"DOP two digits", "1500.25", currency.DOP, 150025},
		{"DOP one digit is padded", "1500.2", currency.DOP, 150020},
		{"DOP no point is padded", "1500", currency.DOP, 150000},
		{"DOP under one", "0.05", currency.DOP, 5},
		{"DOP negative under one", "-0.05", currency.DOP, -5},
		{"DOP leading zeros", "007.50", currency.DOP, 750},
		{"DOP negative zero", "-0.00", currency.DOP, 0},
		{"DOP MaxInt64", "92233720368547758.07", currency.DOP, math.MaxInt64},
		{"DOP MinInt64", "-92233720368547758.08", currency.DOP, math.MinInt64},
		{"JPY no digits", "1500", currency.JPY, 1500},
		{"BHD three digits", "1.234", currency.BHD, 1234},
		{"CLF four digits", "1.2345", currency.CLF, 12345},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.ParseAmount(tt.giveText, tt.giveCurrency)
			if err != nil {
				t.Fatalf("ParseAmount(%q, %v) error = %v", tt.giveText, tt.giveCurrency, err)
			}
			if got.Minor() != tt.wantMinor || got.Currency() != tt.giveCurrency {
				t.Errorf("ParseAmount(%q, %v) = %d %v, want %d %v", tt.giveText, tt.giveCurrency, got.Minor(), got.Currency(), tt.wantMinor, tt.giveCurrency)
			}
		})
	}
}

func TestParseAmount_Invalid(t *testing.T) {
	t.Parallel()
	const prefix = "90306 Invalid amount reason="
	tests := []struct {
		name         string
		giveText     string
		giveCurrency currency.Currency
		wantText     string
	}{
		{"empty", "", currency.DOP, prefix + "Empty"},
		{"point without fraction", "1500.", currency.DOP, prefix + "Not a decimal number"},
		{"no integer part", ".5", currency.DOP, prefix + "Not a decimal number"},
		{"plus sign", "+1", currency.DOP, prefix + "Not a decimal number"},
		{"exponent", "1e3", currency.DOP, prefix + "Not a decimal number"},
		{"leading space", " 1", currency.DOP, prefix + "Not a decimal number"},
		{"trailing space", "1 ", currency.DOP, prefix + "Not a decimal number"},
		{"grouping", "1,500", currency.DOP, prefix + "Not a decimal number"},
		{"only a sign", "-", currency.DOP, prefix + "Not a decimal number"},
		{"two signs", "--1", currency.DOP, prefix + "Not a decimal number"},
		{"two points", "1.2.3", currency.DOP, prefix + "Not a decimal number"},
		{"full-width digit", "１", currency.DOP, prefix + "Not a decimal number"},
		{"sign after a digit", "1-", currency.DOP, prefix + "Not a decimal number"},
		{"slash before the digits", "/1", currency.DOP, prefix + "Not a decimal number"},
		{"slash after the digits", "1/", currency.DOP, prefix + "Not a decimal number"},
		{"colon before the digits", ":1", currency.DOP, prefix + "Not a decimal number"},
		{"colon after the digits", "1:", currency.DOP, prefix + "Not a decimal number"},
		{"slash in the fraction", "1./", currency.DOP, prefix + "Not a decimal number"},
		{"colon in the fraction", "1.:", currency.DOP, prefix + "Not a decimal number"},
		{"slash after one fraction digit", "1.0/", currency.DOP, prefix + "Not a decimal number"},
		{"colon after one fraction digit", "1.0:", currency.DOP, prefix + "Not a decimal number"},
		{"garbage after a fraction", "1.2x", currency.DOP, prefix + "Not a decimal number"},
		{"garbage after too many decimals", "1.234x", currency.DOP, prefix + "Not a decimal number"},
		{"a second point after too many decimals", "1.234.5", currency.DOP, prefix + "Not a decimal number"},
		{"garbage after an overflow", "99999999999999999999x", currency.DOP, prefix + "Out of range"},
		{"DOP three decimals", "1.234", currency.DOP, prefix + "Too many decimals minorUnits=2"},
		{"JPY with a fraction", "1.5", currency.JPY, prefix + "Too many decimals minorUnits=0"},
		{"DOP above MaxInt64", "92233720368547758.08", currency.DOP, prefix + "Out of range"},
		{"DOP below MinInt64", "-92233720368547758.09", currency.DOP, prefix + "Out of range"},
		{"DOP whole part overflows after padding", "92233720368547759", currency.DOP, prefix + "Out of range"},
		{"one MiB of nines", strings.Repeat("9", 1<<20), currency.DOP, prefix + "Out of range"},
		{"JPY above MaxInt64", "9223372036854775808", currency.JPY, prefix + "Out of range"},
		{"no minor units XAU", "1", currency.XAU, prefix + "No minor units"},
		{"withdrawn BGN", "1", currency.BGN, prefix + "No minor units"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := currency.ParseAmount(tt.giveText, tt.giveCurrency)
			if !fault.Is(err, currency.ErrInvalidAmount) {
				t.Fatalf("ParseAmount(%.20q, %v) error = %v, want ErrInvalidAmount", tt.giveText, tt.giveCurrency, err)
			}
			if kind := fault.CodeOf(err).Kind(); kind != fault.InvalidArgument {
				t.Errorf("kind = %v, want InvalidArgument", kind)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
			if got != (currency.Amount{}) {
				t.Errorf("ParseAmount(%.20q, %v) = %v, want the zero Amount with an error", tt.giveText, tt.giveCurrency, got)
			}
		})
	}

	t.Run("an invalid currency", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			give     currency.Currency
			wantText string
		}{
			{"zero value", 0, "90302 The currency value is not a known currency numericCode=0"},
			{"not assigned", 1, "90302 The currency value is not a known currency numericCode=1"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				// The currency is checked before the text, so an empty one is still 90302.
				got, err := currency.ParseAmount("", tt.give)
				checkInvalidValue(t, "ParseAmount", err, tt.wantText)
				if got != (currency.Amount{}) {
					t.Errorf("ParseAmount(\"\", %v) = %v, want the zero Amount with an error", tt.give, got)
				}
			})
		}
	})
}

// The text a caller gave is the client's, so it never reaches a log through a fault.
func TestParseAmount_NeverHoldTheText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give string
	}{
		{"a secret", "s3cr3t"},
		{"too many decimals", "1234.5678"},
		{"out of range", "99999999999999999999.99"},
		{"one MiB", strings.Repeat("9", 1<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := currency.ParseAmount(tt.give, currency.DOP)
			if err == nil {
				t.Fatalf("ParseAmount(%.20q) error = nil, want an error", tt.give)
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
			for from, text := range map[string]string{"err.Error()": err.Error(), "the slog line": buf.String()} {
				if strings.Contains(text, tt.give) {
					t.Errorf("%s holds the text given %.20q", from, tt.give)
				}
			}
		})
	}
}

func TestAmount_AppendMajor(t *testing.T) {
	t.Parallel()
	var zero currency.Amount
	tests := []struct {
		name     string
		give     currency.Amount
		wantText string
		wantOK   bool
	}{
		{"DOP 150025", amount(t, 150025, currency.DOP), "1500.25", true},
		{"DOP negative under one", amount(t, -5, currency.DOP), "-0.05", true},
		{"DOP zero", amount(t, 0, currency.DOP), "0.00", true},
		{"DOP one minor unit", amount(t, 1, currency.DOP), "0.01", true},
		{"DOP fifty minor units", amount(t, 50, currency.DOP), "0.50", true},
		{"DOP minus fifty minor units", amount(t, -50, currency.DOP), "-0.50", true},
		{"DOP ninety-nine minor units", amount(t, 99, currency.DOP), "0.99", true},
		{"DOP one hundred minor units", amount(t, 100, currency.DOP), "1.00", true},
		{"BHD 123 minor units", amount(t, 123, currency.BHD), "0.123", true},
		{"BHD 1 minor unit", amount(t, 1, currency.BHD), "0.001", true},
		{"CLF 1 minor unit", amount(t, 1, currency.CLF), "0.0001", true},
		{"JPY no point", amount(t, 1500, currency.JPY), "1500", true},
		{"BHD three digits", amount(t, 1234, currency.BHD), "1.234", true},
		{"CLF four digits", amount(t, 12345, currency.CLF), "1.2345", true},
		{"DOP MinInt64", amount(t, math.MinInt64, currency.DOP), "-92233720368547758.08", true},
		{"DOP MaxInt64", amount(t, math.MaxInt64, currency.DOP), "92233720368547758.07", true},
		{"JPY MinInt64", amount(t, math.MinInt64, currency.JPY), "-9223372036854775808", true},
		{"no minor units XAU", amount(t, 5, currency.XAU), "", false},
		{"withdrawn BGN", amount(t, 5, currency.BGN), "", false},
		{"zero Amount", zero, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.give.AppendMajor(nil)
			if ok != tt.wantOK || string(got) != tt.wantText {
				t.Errorf("AppendMajor(nil) = %q, %v, want %q, %v", got, ok, tt.wantText, tt.wantOK)
			}
			prefixed, ok := tt.give.AppendMajor([]byte("x:"))
			if ok != tt.wantOK || string(prefixed) != "x:"+tt.wantText {
				t.Errorf("AppendMajor(\"x:\") = %q, %v, want %q, %v", prefixed, ok, "x:"+tt.wantText, tt.wantOK)
			}
		})
	}
}

func TestAmount_String(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give currency.Amount
		want string
	}{
		{"DOP", amount(t, 150025, currency.DOP), "1500.25 DOP"},
		{"JPY", amount(t, 1500, currency.JPY), "1500 JPY"},
		{"negative DOP", amount(t, -5, currency.DOP), "-0.05 DOP"},
		{"withdrawn BGN", amount(t, 150025, currency.BGN), "150025 minor units of BGN"},
		{"no minor units XAU", amount(t, -7, currency.XAU), "-7 minor units of XAU"},
		{"zero Amount", currency.Amount{}, "0 minor units of Currency(0)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

type premiumBody struct {
	Premium currency.Amount `json:"premium"`
}

func TestAmount_JSON_Unmarshal(t *testing.T) {
	t.Parallel()

	t.Run("reads a valid body", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name      string
			give      string
			wantMinor int64
			wantCur   currency.Currency
		}{
			{"alphabetic code", `{"premium":{"amountMinor":150025,"currency":"DOP"}}`, 150025, currency.DOP},
			{"lowercase code", `{"premium":{"amountMinor":150025,"currency":"dop"}}`, 150025, currency.DOP},
			{"members in the other order", `{"premium":{"currency":"USD","amountMinor":-7}}`, -7, currency.USD},
			{"member names in another case", `{"premium":{"AMOUNTMINOR":5,"CURRENCY":"DOP"}}`, 5, currency.DOP},
			{"MaxInt64", `{"premium":{"amountMinor":9223372036854775807,"currency":"DOP"}}`, math.MaxInt64, currency.DOP},
			{"MinInt64", `{"premium":{"amountMinor":-9223372036854775808,"currency":"DOP"}}`, math.MinInt64, currency.DOP},
			{"withdrawn BGN", `{"premium":{"amountMinor":5,"currency":"BGN"}}`, 5, currency.BGN},
			{"above 2^53, exact", `{"premium":{"amountMinor":9007199254740993,"currency":"DOP"}}`, 9007199254740993, currency.DOP},
			{"below -2^53, exact", `{"premium":{"amountMinor":-9007199254740993,"currency":"DOP"}}`, -9007199254740993, currency.DOP},
			{"repeated amountMinor, the last wins", `{"premium":{"amountMinor":1,"amountMinor":2,"currency":"DOP"}}`, 2, currency.DOP},
			{"repeated currency, the last wins", `{"premium":{"amountMinor":1,"currency":"DOP","currency":"USD"}}`, 1, currency.USD},
			{"repeated in another case, the last wins", `{"premium":{"amountMinor":1,"AMOUNTMINOR":2,"currency":"DOP"}}`, 2, currency.DOP},
			{"whitespace", "{\"premium\" : { \"amountMinor\" : 5 ,\n\"currency\" : \"DOP\" } }", 5, currency.DOP},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var got premiumBody
				if err := json.Unmarshal([]byte(tt.give), &got); err != nil {
					t.Fatalf("Unmarshal(%s) error = %v", tt.give, err)
				}
				if got.Premium.Minor() != tt.wantMinor || got.Premium.Currency() != tt.wantCur {
					t.Errorf("Unmarshal(%s) = %d %v, want %d %v", tt.give, got.Premium.Minor(), got.Premium.Currency(), tt.wantMinor, tt.wantCur)
				}
			})
		}
	})

	t.Run("null leaves the value as it was", func(t *testing.T) {
		t.Parallel()
		preset := amount(t, 7, currency.USD)
		got := premiumBody{Premium: preset}
		if err := json.Unmarshal([]byte(`{"premium":null}`), &got); err != nil {
			t.Fatalf("Unmarshal(null) error = %v", err)
		}
		if got.Premium != preset {
			t.Errorf("Unmarshal(null) = %v, want %v, unchanged", got.Premium, preset)
		}
		var fresh premiumBody
		if err := json.Unmarshal([]byte(`{"premium":null}`), &fresh); err != nil {
			t.Fatalf("Unmarshal(null) into a new struct error = %v", err)
		}
		if fresh.Premium != (currency.Amount{}) {
			t.Errorf("Unmarshal(null) into a new struct = %v, want the zero Amount", fresh.Premium)
		}
		direct := preset
		if err := direct.UnmarshalJSON([]byte("null")); err != nil || direct != preset {
			t.Errorf("UnmarshalJSON(null) = %v, %v, want %v, nil", direct, err, preset)
		}
	})

	// A direct call can pass bytes that encoding/json never would. null is only null with JSON
	// whitespace (space, tab, newline, carriage return) around it: bytes.TrimSpace would also trim \v,
	// \f, U+0085 and U+00A0, and a malformed body would read as a no-op.
	t.Run("null is recognised with JSON whitespace only", func(t *testing.T) {
		t.Parallel()
		preset := amount(t, 7, currency.USD)
		for _, give := range []string{"\vnull", "\fnull", "null\v", "null\f", "\u00a0null", "null\u00a0", "\u0085null", "nul", "nullx", "null null"} {
			got := preset
			if err := got.UnmarshalJSON([]byte(give)); err == nil {
				t.Errorf("UnmarshalJSON(%q) error = nil, want a syntax error", give)
			}
			if got != preset {
				t.Errorf("UnmarshalJSON(%q) = %v after a failure, want %v, unchanged", give, got, preset)
			}
		}
		for _, give := range []string{"null", " null", "null ", " \t\n\rnull \t\n\r"} {
			got := preset
			if err := got.UnmarshalJSON([]byte(give)); err != nil || got != preset {
				t.Errorf("UnmarshalJSON(%q) = %v, %v, want %v, nil", give, got, err, preset)
			}
		}
	})

	t.Run("a wrong type is encoding/json's own error, whose field path the outer decoder completes", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name       string
			give       string
			wantMember string // relative to the Amount; "" when the Amount itself is the wrong type
		}{
			{"a float", `{"premium":{"amountMinor":1.0,"currency":"DOP"}}`, "amountMinor"},
			{"an exponent", `{"premium":{"amountMinor":1e3,"currency":"DOP"}}`, "amountMinor"},
			{"a string", `{"premium":{"amountMinor":"150025","currency":"DOP"}}`, "amountMinor"},
			{"above MaxInt64", `{"premium":{"amountMinor":9223372036854775808,"currency":"DOP"}}`, "amountMinor"},
			{"below MinInt64", `{"premium":{"amountMinor":-9223372036854775809,"currency":"DOP"}}`, "amountMinor"},
			{"a number for the currency", `{"premium":{"amountMinor":5,"currency":214}}`, "currency"},
			{"an array", `{"premium":[1]}`, ""},
			{"a string, not an object", `{"premium":"x"}`, ""},
			{"a number, not an object", `{"premium":1}`, ""},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				preset := amount(t, 7, currency.USD)
				got := premiumBody{Premium: preset}
				err := json.Unmarshal([]byte(tt.give), &got)
				var typeErr *json.UnmarshalTypeError
				if !errors.As(err, &typeErr) {
					t.Fatalf("Unmarshal(%s) error = %v, want a *json.UnmarshalTypeError", tt.give, err)
				}
				if typeErr.Field != wantTypeErrorField("premium", tt.wantMember) {
					t.Errorf("Field = %q, want %q", typeErr.Field, wantTypeErrorField("premium", tt.wantMember))
				}
				if got.Premium != preset {
					t.Errorf("Premium = %v after a failure, want %v, unchanged", got.Premium, preset)
				}
			})
		}
	})

	t.Run("an unknown member is encoding/json's own error", func(t *testing.T) {
		t.Parallel()
		preset := amount(t, 7, currency.USD)
		got := premiumBody{Premium: preset}
		// No currency either: the decoder's error must come before "Missing currency".
		err := json.Unmarshal([]byte(`{"premium":{"amountMinor":5,"x":1}}`), &got)
		if err == nil || err.Error() != `json: unknown field "x"` {
			t.Fatalf("Unmarshal error = %v, want json: unknown field \"x\"", err)
		}
		if fault.Is(err, currency.ErrInvalidAmount) {
			t.Errorf("error %v is ErrInvalidAmount, want encoding/json's own", err)
		}
		if got.Premium != preset {
			t.Errorf("Premium = %v after a failure, want %v, unchanged", got.Premium, preset)
		}
	})

	t.Run("a missing member is ErrInvalidAmount", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			give     string
			wantText string
		}{
			{"no amountMinor", `{"premium":{"currency":"DOP"}}`, "90306 Invalid amount reason=Missing amountMinor"},
			{"null amountMinor", `{"premium":{"amountMinor":null,"currency":"DOP"}}`, "90306 Invalid amount reason=Missing amountMinor"},
			{"no currency", `{"premium":{"amountMinor":5}}`, "90306 Invalid amount reason=Missing currency"},
			{"null currency", `{"premium":{"amountMinor":5,"currency":null}}`, "90306 Invalid amount reason=Missing currency"},
			{"empty object", `{"premium":{}}`, "90306 Invalid amount reason=Missing amountMinor"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				preset := amount(t, 7, currency.USD)
				got := premiumBody{Premium: preset}
				err := json.Unmarshal([]byte(tt.give), &got)
				if !fault.Is(err, currency.ErrInvalidAmount) {
					t.Fatalf("Unmarshal(%s) error = %v, want ErrInvalidAmount", tt.give, err)
				}
				if kind := fault.CodeOf(err).Kind(); kind != fault.InvalidArgument {
					t.Errorf("kind = %v, want InvalidArgument", kind)
				}
				if text := err.Error(); text != tt.wantText {
					t.Errorf("err = %q, want %q", text, tt.wantText)
				}
				if got.Premium != preset {
					t.Errorf("Premium = %v after a failure, want %v, unchanged", got.Premium, preset)
				}
			})
		}
	})

	t.Run("an unknown currency is 90301, unwrapped", func(t *testing.T) {
		t.Parallel()
		preset := amount(t, 7, currency.USD)
		got := premiumBody{Premium: preset}
		err := json.Unmarshal([]byte(`{"premium":{"amountMinor":5,"currency":"XYZ"}}`), &got)
		if !fault.Is(err, currency.ErrUnknownCurrency) {
			t.Fatalf("Unmarshal error = %v, want ErrUnknownCurrency", err)
		}
		if want := "90301 Unknown currency reason=Not assigned"; err.Error() != want {
			t.Errorf("err = %q, want %q: the fault as it is, with no wrapper", err.Error(), want)
		}
		if got.Premium != preset {
			t.Errorf("Premium = %v after a failure, want %v, unchanged", got.Premium, preset)
		}
	})

	t.Run("a direct call refuses what is not one JSON value", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			give string
		}{
			{"empty", ``},
			{"truncated", `{"amountMinor":5,"currency":"DOP"`},
			{"trailing text", `{"amountMinor":5,"currency":"DOP"} x`},
			{"two values", `{"amountMinor":5,"currency":"DOP"}{"amountMinor":6,"currency":"DOP"}`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				preset := amount(t, 7, currency.USD)
				got := preset
				if err := got.UnmarshalJSON([]byte(tt.give)); err == nil {
					t.Errorf("UnmarshalJSON(%q) error = nil, want an error", tt.give)
				}
				if got != preset {
					t.Errorf("Amount = %v after a failure, want %v, unchanged", got, preset)
				}
			})
		}
	})
}

type taxBody struct {
	Total currency.Amount `json:"total"`
	Tax   currency.Amount `json:"tax,omitzero"`
}

func TestAmount_JSON_Marshal(t *testing.T) {
	t.Parallel()

	t.Run("writes minor units and the alphabetic code", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			give currency.Amount
			want string
		}{
			{"DOP", amount(t, 150025, currency.DOP), `{"amountMinor":150025,"currency":"DOP"}`},
			{"negative", amount(t, -5, currency.USD), `{"amountMinor":-5,"currency":"USD"}`},
			{"above 2^53", amount(t, 9007199254740993, currency.DOP), `{"amountMinor":9007199254740993,"currency":"DOP"}`},
			{"MaxInt64", amount(t, math.MaxInt64, currency.DOP), `{"amountMinor":9223372036854775807,"currency":"DOP"}`},
			{"MinInt64", amount(t, math.MinInt64, currency.DOP), `{"amountMinor":-9223372036854775808,"currency":"DOP"}`},
			{"withdrawn BGN", amount(t, 5, currency.BGN), `{"amountMinor":5,"currency":"BGN"}`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := json.Marshal(tt.give)
				if err != nil {
					t.Fatalf("Marshal(%v) error = %v", tt.give, err)
				}
				if string(got) != tt.want {
					t.Errorf("Marshal(%v) = %s, want %s", tt.give, got, tt.want)
				}
				var back currency.Amount
				if err := json.Unmarshal(got, &back); err != nil || back != tt.give {
					t.Errorf("Unmarshal(%s) = %v, %v, want %v, nil", got, back, err, tt.give)
				}
			})
		}
	})

	t.Run("the zero Amount without omitzero is ErrInvalidValue", func(t *testing.T) {
		t.Parallel()
		_, err := json.Marshal(premiumBody{})
		if !fault.Is(err, currency.ErrInvalidValue) {
			t.Fatalf("Marshal(zero Amount) error = %v, want ErrInvalidValue in the chain", err)
		}
		_, err = currency.Amount{}.MarshalJSON()
		checkInvalidValue(t, "MarshalJSON", err, "90302 The currency value is not a known currency numericCode=0")
	})

	// Open item 3: with no IsZero method, omitzero compares with the zero value, so a DOP 0.00 tax is
	// written and only the absent one (no currency) is left out.
	t.Run("omitzero writes DOP 0 and leaves out the zero Amount", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			give taxBody
			want string
		}{
			{"DOP 0", taxBody{Total: amount(t, 100, currency.DOP), Tax: amount(t, 0, currency.DOP)},
				`{"total":{"amountMinor":100,"currency":"DOP"},"tax":{"amountMinor":0,"currency":"DOP"}}`},
			{"absent", taxBody{Total: amount(t, 100, currency.DOP)},
				`{"total":{"amountMinor":100,"currency":"DOP"}}`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := json.Marshal(tt.give)
				if err != nil {
					t.Fatalf("Marshal error = %v", err)
				}
				if string(got) != tt.want {
					t.Errorf("Marshal = %s, want %s", got, tt.want)
				}
			})
		}
	})
}

// Open item 3, default (a): a go-money IsZero call ported as it is must fail to compile, so its meaning
// cannot change silently. "The amount is 0" is Sign() == 0.
func TestAmount_NoIsZero(t *testing.T) {
	t.Parallel()
	if _, ok := any(currency.Amount{}).(interface{ IsZero() bool }); ok {
		t.Error("Amount has an IsZero method, want none (design, round 2, Open item 3)")
	}
}

func TestAmount_EveryCurrencyRoundTrips(t *testing.T) {
	t.Parallel()
	withDigits := 0
	for n := 1; n <= 999; n++ {
		c, err := currency.FromNumeric(n)
		if err != nil {
			continue
		}
		for _, minor := range []int64{0, 1, -1, 5, 150025, math.MaxInt64, math.MinInt64} {
			a := amount(t, minor, c)
			wire, err := json.Marshal(a)
			if err != nil {
				t.Fatalf("Marshal(%v) error = %v", a, err)
			}
			var back currency.Amount
			if err := json.Unmarshal(wire, &back); err != nil || back != a {
				t.Errorf("JSON round trip of %d %v = %v, %v", minor, c, back, err)
			}
			text, ok := a.AppendMajor(nil)
			if _, has := c.MinorUnits(); has != ok {
				t.Errorf("AppendMajor ok = %v for %v, want %v", ok, c, has)
			}
			if !ok {
				continue
			}
			withDigits++
			if parsed, err := currency.ParseAmount(string(text), c); err != nil || parsed != a {
				t.Errorf("ParseAmount(%q, %v) = %v, %v, want %v", text, c, parsed, err, a)
			}
		}
	}
	if withDigits == 0 {
		t.Fatal("no currency with minor units was visited")
	}
}
