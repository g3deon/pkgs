package currency_test

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
)

func TestText(t *testing.T) {
	t.Parallel()

	t.Run("MarshalText", func(t *testing.T) {
		t.Parallel()
		got, err := currency.DOP.MarshalText()
		if err != nil || string(got) != "DOP" {
			t.Errorf("DOP.MarshalText() = %q, %v, want \"DOP\"", got, err)
		}
	})

	t.Run("AppendText keeps the prefix", func(t *testing.T) {
		t.Parallel()
		got, err := currency.DOP.AppendText([]byte("x:"))
		if err != nil || string(got) != "x:DOP" {
			t.Errorf("DOP.AppendText(\"x:\") = %q, %v, want \"x:DOP\"", got, err)
		}
	})

	t.Run("a currency that is not valid does not encode", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			give     currency.Currency
			wantText string
		}{
			{"zero value", 0, "90302 The currency value is not a known currency numericCode=0"},
			{"not assigned", 1, "90302 The currency value is not a known currency numericCode=1"},
			{"past the table", 1000, "90302 The currency value is not a known currency numericCode=1000"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got, err := tt.give.MarshalText()
				checkInvalidValue(t, "MarshalText", err, tt.wantText)
				if got != nil {
					t.Errorf("MarshalText() = %q, want nil with an error", got)
				}
				prefix := []byte("x:")
				got, err = tt.give.AppendText(prefix)
				checkInvalidValue(t, "AppendText", err, tt.wantText)
				if string(got) != "x:" {
					t.Errorf("AppendText() = %q, want the buffer given with an error", got)
				}
			})
		}
	})

	t.Run("UnmarshalText sets the currency", func(t *testing.T) {
		t.Parallel()
		var got currency.Currency
		if err := got.UnmarshalText([]byte("DOP")); err != nil || got != currency.DOP {
			t.Errorf("UnmarshalText(\"DOP\") = %v, %v, want DOP", got, err)
		}
	})

	t.Run("UnmarshalText folds lowercase to uppercase", func(t *testing.T) {
		t.Parallel()
		var got currency.Currency
		if err := got.UnmarshalText([]byte("usd")); err != nil || got != currency.USD {
			t.Errorf("UnmarshalText(\"usd\") = %v, %v, want USD", got, err)
		}
	})

	t.Run("UnmarshalText refuses what Parse refuses and keeps the value", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			give     string
			wantText string
		}{
			{"empty", "", "90301 Unknown currency reason=Empty"},
			{"leading space", " USD", "90301 Unknown currency reason=Not three letters"},
			{"non-ASCII", "ÜSD", "90301 Unknown currency reason=Not three letters"},
			{"one MiB", strings.Repeat("U", 1<<20), "90301 Unknown currency reason=Not three letters"},
			{"not assigned", "AAA", "90301 Unknown currency reason=Not assigned"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := currency.USD
				err := got.UnmarshalText([]byte(tt.give))
				if !fault.Is(err, currency.ErrUnknownCurrency) {
					t.Fatalf("UnmarshalText(%.20q) error = %v, want ErrUnknownCurrency", tt.give, err)
				}
				if text := err.Error(); text != tt.wantText {
					t.Errorf("err = %q, want %q", text, tt.wantText)
				}
				if got != currency.USD {
					t.Errorf("target = %v after a refusal, want USD, its earlier value", got)
				}
			})
		}
	})
}

func TestJSON(t *testing.T) {
	t.Parallel()
	type body struct {
		C currency.Currency         `json:"currency"`
		M map[currency.Currency]int `json:"m"`
	}

	t.Run("round trip, map keys included", func(t *testing.T) {
		t.Parallel()
		give := body{C: currency.DOP, M: map[currency.Currency]int{currency.USD: 1}}
		got, err := json.Marshal(give)
		if err != nil {
			t.Fatalf("Marshal error = %v", err)
		}
		const want = `{"currency":"DOP","m":{"USD":1}}`
		if string(got) != want {
			t.Errorf("Marshal = %s, want %s", got, want)
		}
		var back body
		if err := json.Unmarshal(got, &back); err != nil {
			t.Fatalf("Unmarshal error = %v", err)
		}
		if back.C != currency.DOP || len(back.M) != 1 || back.M[currency.USD] != 1 {
			t.Errorf("Unmarshal = %+v, want %+v", back, give)
		}
	})

	t.Run("a number is a type error", func(t *testing.T) {
		t.Parallel()
		var got body
		err := json.Unmarshal([]byte(`{"currency":214}`), &got)
		if !errors.As(err, new(*json.UnmarshalTypeError)) {
			t.Errorf("err = %v, want a *json.UnmarshalTypeError", err)
		}
		if got.C != 0 {
			t.Errorf("C = %v after a refusal, want the zero Currency", got.C)
		}
	})

	t.Run("null leaves the field as it was", func(t *testing.T) {
		t.Parallel()
		got := body{C: currency.USD}
		if err := json.Unmarshal([]byte(`{"currency":null}`), &got); err != nil {
			t.Fatalf("Unmarshal error = %v, want nil (the caller refuses zero)", err)
		}
		if got.C != currency.USD {
			t.Errorf("C = %v, want USD, the value it had", got.C)
		}
	})

	t.Run("a text that is not a code is a fault, unwrapped", func(t *testing.T) {
		t.Parallel()
		var got body
		err := json.Unmarshal([]byte(`{"currency":"d0p"}`), &got)
		if !fault.Is(err, currency.ErrUnknownCurrency) {
			t.Fatalf("err = %v, want ErrUnknownCurrency", err)
		}
		if errors.As(err, new(*json.UnmarshalTypeError)) {
			t.Errorf("err = %v, a json type error, want the fault as it is", err)
		}
	})

	t.Run("lowercase reads as the currency", func(t *testing.T) {
		t.Parallel()
		var got body
		if err := json.Unmarshal([]byte(`{"currency":"dop"}`), &got); err != nil || got.C != currency.DOP {
			t.Errorf("Unmarshal = %v, %v, want DOP and a nil error", got.C, err)
		}
	})

	t.Run("a lowercase map key reads as the currency and is written in uppercase", func(t *testing.T) {
		t.Parallel()
		var m map[currency.Currency]int
		if err := json.Unmarshal([]byte(`{"dop":1}`), &m); err != nil {
			t.Fatalf("Unmarshal error = %v", err)
		}
		if got := fmt.Sprint(m); got != "map[DOP:1]" {
			t.Errorf("Unmarshal = %s, want map[DOP:1]", got)
		}
		back, err := json.Marshal(m)
		if err != nil || string(back) != `{"DOP":1}` {
			t.Errorf("Marshal = %s, %v, want {\"DOP\":1}", back, err)
		}
	})

	t.Run("a zero field fails to marshal", func(t *testing.T) {
		t.Parallel()
		_, err := json.Marshal(body{})
		if !fault.Is(err, currency.ErrInvalidValue) {
			t.Errorf("Marshal error = %v, want ErrInvalidValue in the chain", err)
		}
		var got *json.MarshalerError
		if !errors.As(err, &got) {
			t.Errorf("Marshal error = %v, want json's *MarshalerError around the fault", err)
		}
	})

	t.Run("omitzero leaves a zero field out", func(t *testing.T) {
		t.Parallel()
		got, err := json.Marshal(struct {
			C currency.Currency `json:"currency,omitzero"`
			N int               `json:"n"`
		}{N: 1})
		if err != nil || string(got) != `{"n":1}` {
			t.Errorf("Marshal = %s, %v, want {\"n\":1}", got, err)
		}
	})

	t.Run("a pointer is absent when nil", func(t *testing.T) {
		t.Parallel()
		var got struct {
			C *currency.Currency `json:"currency"`
		}
		if err := json.Unmarshal([]byte(`{"currency":"USD"}`), &got); err != nil || got.C == nil || *got.C != currency.USD {
			t.Errorf("Unmarshal = %+v, %v, want a pointer to USD", got, err)
		}
	})
}

func TestValue(t *testing.T) {
	t.Parallel()

	t.Run("an int64", func(t *testing.T) {
		t.Parallel()
		got, err := currency.DOP.Value()
		if err != nil {
			t.Fatalf("DOP.Value() error = %v", err)
		}
		if n, ok := got.(int64); !ok || n != 214 {
			t.Errorf("DOP.Value() = %#v, want int64(214)", got)
		}
	})

	t.Run("the default converter finds the Valuer", func(t *testing.T) {
		t.Parallel()
		got, err := driver.DefaultParameterConverter.ConvertValue(currency.DOP)
		if err != nil {
			t.Fatalf("ConvertValue error = %v", err)
		}
		if n, ok := got.(int64); !ok || n != 214 {
			t.Errorf("ConvertValue = %#v, want int64(214)", got)
		}
	})

	t.Run("a currency that is not valid is not written", func(t *testing.T) {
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
				got, err := tt.give.Value()
				checkInvalidValue(t, "Value", err, tt.wantText)
				if got != nil {
					t.Errorf("Value() = %#v, want nil with an error", got)
				}
			})
		}
	})

	t.Run("a null currency is nil", func(t *testing.T) {
		t.Parallel()
		got, err := sql.Null[currency.Currency]{}.Value()
		if got != nil || err != nil {
			t.Errorf("Null.Value() = %#v, %v, want nil, nil", got, err)
		}
	})

	t.Run("a valid null currency is its number", func(t *testing.T) {
		t.Parallel()
		got, err := sql.Null[currency.Currency]{V: currency.USD, Valid: true}.Value()
		if n, ok := got.(int64); err != nil || !ok || n != 840 {
			t.Errorf("Null.Value() = %#v, %v, want int64(840)", got, err)
		}
	})
}

func TestScan(t *testing.T) {
	t.Parallel()

	t.Run("accepted", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			giveSrc any
			want    currency.Currency
		}{
			{"int64", int64(214), currency.DOP},
			{"bytes", []byte("214"), currency.DOP},
			{"string", "840", currency.USD},
			{"bytes without the leading zero", []byte("48"), currency.BHD},
			{"string with the leading zero", "008", currency.ALL},
			{"withdrawn", int64(975), currency.BGN},
			{"largest numeric code", "999", currency.XXX},
			{"reassigned code", int64(532), currency.XCG},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var got currency.Currency
				if err := got.Scan(tt.giveSrc); err != nil {
					t.Fatalf("Scan(%#v) error = %v", tt.giveSrc, err)
				}
				if got != tt.want {
					t.Errorf("Scan(%#v) = %v, want %v", tt.giveSrc, got, tt.want)
				}
			})
		}
	})

	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		const (
			wantInt    = "90303 The stored currency is invalid reason=Not an integer"
			wantNull   = "90303 The stored currency is invalid reason=NULL"
			wantRange  = "90303 The stored currency is invalid reason=Out of range numericCode="
			wantAssign = "90303 The stored currency is invalid reason=Not assigned numericCode="
			wantUnsupp = "90303 The stored currency is invalid reason=Unsupported type type="
		)
		tests := []struct {
			name     string
			giveSrc  any
			wantText string
		}{
			{"zero as text", "0", wantRange + "0"},
			{"not assigned as text", "001", wantAssign + "1"},
			{"NULL", nil, wantNull},
			{"zero", int64(0), wantRange + "0"},
			{"one past the last", int64(1000), wantRange + "1000"},
			{"negative", int64(-5), wantRange + "-5"},
			{"not assigned", int64(1), wantAssign + "1"},
			{"empty bytes", []byte(""), wantInt},
			{"empty string", "", wantInt},
			{"space inside", "2 14", wantInt},
			{"hex", "0x10", wantInt},
			{"four digits", "1000", wantInt},
			{"letters", "abc", wantInt},
			{"sign", "+214", wantInt},
			{"leading space", " 214", wantInt},
			{"non-ASCII digit", "٢١٤", wantInt},
			{"float64", float64(214), wantUnsupp + "float64"},
			{"time", time.Time{}, wantUnsupp + "time.Time"},
			{"bool", true, wantUnsupp + "bool"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				got := currency.USD
				err := got.Scan(tt.giveSrc)
				if !fault.Is(err, currency.ErrInvalidStored) {
					t.Fatalf("Scan(%#v) error = %v, want ErrInvalidStored", tt.giveSrc, err)
				}
				if kind := fault.CodeOf(err).Kind(); kind != fault.Internal {
					t.Errorf("kind = %v, want Internal", kind)
				}
				if text := err.Error(); text != tt.wantText {
					t.Errorf("err = %q, want %q", text, tt.wantText)
				}
				if got != currency.USD {
					t.Errorf("target = %v after a refusal, want USD, its earlier value", got)
				}
			})
		}
	})
}

func TestNullScan(t *testing.T) {
	t.Parallel()

	t.Run("NULL", func(t *testing.T) {
		t.Parallel()
		got := sql.Null[currency.Currency]{V: currency.USD, Valid: true}
		if err := got.Scan(nil); err != nil {
			t.Fatalf("Scan(nil) error = %v", err)
		}
		if got.Valid {
			t.Errorf("Valid = true after NULL, want false")
		}
	})

	t.Run("a number", func(t *testing.T) {
		t.Parallel()
		var got sql.Null[currency.Currency]
		if err := got.Scan(int64(840)); err != nil {
			t.Fatalf("Scan(840) error = %v", err)
		}
		if !got.Valid || got.V != currency.USD {
			t.Errorf("Scan(840) = %+v, want USD and Valid", got)
		}
	})
}

// A client's text must reach neither the error nor its log line, whatever it is: a code, a number
// or a secret sent to the wrong field.
func TestEncoding_NeverHoldTheText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give string
	}{
		{"a secret", "s3cr3t"},
		{"digit in a code", "us1"},
		{"leading space", " USD"},
		{"non-ASCII", "ÜSD"},
		{"digits and a letter", "21x"},
		{"one MiB", strings.Repeat("9", 1<<20)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var c currency.Currency
			errs := map[string]error{
				"UnmarshalText":     c.UnmarshalText([]byte(tt.give)),
				"Scan(string)":      c.Scan(tt.give),
				"Scan([]byte)":      c.Scan([]byte(tt.give)),
				"Scan(Unsupported)": c.Scan(struct{ s string }{tt.give}),
			}
			for what, err := range errs {
				if err == nil {
					t.Errorf("%s(%.20q) error = nil, want an error", what, tt.give)
					continue
				}
				var buf bytes.Buffer
				slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
				for from, text := range map[string]string{"err.Error()": err.Error(), "the slog line": buf.String()} {
					if strings.Contains(text, tt.give) {
						t.Errorf("%s: %s holds the text given %.20q", what, from, tt.give)
					}
				}
			}
		})
	}
}

// Every numeric code the table assigns survives a trip through the database form and the wire form.
func TestEncoding_EveryCurrencyRoundTrips(t *testing.T) {
	t.Parallel()
	valid := 0
	for n := 1; n <= 999; n++ {
		c, err := currency.FromNumeric(n)
		if err != nil {
			continue
		}
		valid++
		v, err := c.Value()
		if err != nil {
			t.Fatalf("%v.Value() error = %v", c, err)
		}
		var viaSQL currency.Currency
		if err := viaSQL.Scan(v); err != nil || viaSQL != c {
			t.Fatalf("Scan(%v) = %v, %v, want %v", v, viaSQL, err, c)
		}
		var viaText currency.Currency
		if err := viaText.Scan(strconv.Itoa(n)); err != nil || viaText != c {
			t.Fatalf("Scan(%q) = %v, %v, want %v", strconv.Itoa(n), viaText, err, c)
		}
		text, err := c.MarshalText()
		if err != nil {
			t.Fatalf("%v.MarshalText() error = %v", c, err)
		}
		var viaWire currency.Currency
		if err := viaWire.UnmarshalText(text); err != nil || viaWire != c {
			t.Fatalf("UnmarshalText(%q) = %v, %v, want %v", text, viaWire, err, c)
		}
	}
	if valid == 0 {
		t.Fatal("no numeric code from 1 to 999 is assigned")
	}
}

func checkInvalidValue(t *testing.T, what string, err error, wantText string) {
	t.Helper()
	if !fault.Is(err, currency.ErrInvalidValue) {
		t.Fatalf("%s error = %v, want ErrInvalidValue", what, err)
	}
	if kind := fault.CodeOf(err).Kind(); kind != fault.Internal {
		t.Errorf("%s kind = %v, want Internal", what, kind)
	}
	if text := err.Error(); text != wantText {
		t.Errorf("%s err = %q, want %q", what, text, wantText)
	}
}

func FuzzUnmarshalText(f *testing.F) {
	for _, seed := range []string{"", "DOP", "usd", " USD", "ÜSD", "AAA", "\x00\x00\x00", "\xff\xff\xff"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, give string) {
		want, wantErr := currency.Parse(give)
		got := currency.Currency(65535)
		err := got.UnmarshalText([]byte(give))
		if (err == nil) != (wantErr == nil) {
			t.Fatalf("UnmarshalText(%q) error = %v, Parse error = %v, want both or neither", give, err, wantErr)
		}
		if err != nil {
			if got != 65535 {
				t.Fatalf("UnmarshalText(%q) changed the target to %v on an error", give, got)
			}
			return
		}
		if got != want {
			t.Fatalf("UnmarshalText(%q) = %v, Parse = %v", give, got, want)
		}
	})
}

func FuzzScanText(f *testing.F) {
	for _, seed := range []string{"", "0", "1", "008", "214", "999", "1000", "+214", " 214", "2 14", "0x10", "٢١٤", "\x00"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, give string) {
		fromString, fromBytes := currency.Currency(65535), currency.Currency(65535)
		errString, errBytes := fromString.Scan(give), fromBytes.Scan([]byte(give))
		if (errString == nil) != (errBytes == nil) || fromString != fromBytes {
			t.Fatalf("Scan(%q) = %v, %v as a string and %v, %v as bytes, want the same", give, fromString, errString, fromBytes, errBytes)
		}
		if errString != nil {
			if fromString != 65535 || !fault.Is(errString, currency.ErrInvalidStored) {
				t.Fatalf("Scan(%q) = %v, %v, want the target unchanged and ErrInvalidStored", give, fromString, errString)
			}
			return
		}
		n, err := strconv.Atoi(give)
		if err != nil || len(give) > 3 || n != fromString.Numeric() || !fromString.Valid() {
			t.Fatalf("Scan(%q) = %v, want a valid currency whose number is the digits", give, fromString)
		}
	})
}
