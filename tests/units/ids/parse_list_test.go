package ids_test

import (
	"bytes"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/ids"
)

func TestParseList_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveRaw  string
		giveMax  int
		wantList []int64
	}{
		{"single", "7", 10, []int64{7}},
		{"single at cap one", "7", 1, []int64{7}},
		{"many", "12,7,99", 10, []int64{12, 7, 99}},
		{"exactly max", "1,2,3", 3, []int64{1, 2, 3}},
		{"repeats dropped keeping order", "3,1,3,2,1", 10, []int64{3, 1, 2}},
		{"all repeats", "5,5,5", 3, []int64{5}},
		{"repeat adjacent to the end", "4,9,4", 3, []int64{4, 9}},
		{"largest", "9223372036854775807", 1, []int64{9223372036854775807}},
		{"largest among others", "1,9223372036854775807,2", 3, []int64{1, 9223372036854775807, 2}},
		{"long but in range", "1000000000000000000", 1, []int64{1000000000000000000}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err != nil {
				t.Fatalf("ParseList(%q, %d) error = %v", tt.giveRaw, tt.giveMax, err)
			}
			if !reflect.DeepEqual(got, tt.wantList) {
				t.Errorf("ParseList(%q, %d) = %v, want %v", tt.giveRaw, tt.giveMax, got, tt.wantList)
			}
		})
	}
}

func TestParseList_Invalid(t *testing.T) {
	t.Parallel()
	const (
		wantEmpty     = "91701 Invalid ID list reason=Empty"
		wantEmptyItem = "91701 Invalid ID list reason=Empty item index="
		wantShape     = "91701 Invalid ID list reason=Not a decimal number index="
		wantRange     = "91701 Invalid ID list reason=Out of range index="
	)
	tests := []struct {
		name     string
		giveRaw  string
		wantText string
	}{
		{"empty", "", wantEmpty},
		{"only a comma", ",", wantEmptyItem + "0"},
		{"empty item in the middle", "1,,2", wantEmptyItem + "1"},
		{"trailing comma", "1,", wantEmptyItem + "1"},
		{"leading comma", ",1", wantEmptyItem + "0"},
		{"empty item after a repeat", "1,1,", wantEmptyItem + "2"},
		{"letters", "abc", wantShape + "0"},
		{"plus sign", "+1", wantShape + "0"},
		{"minus sign", "-1", wantShape + "0"},
		{"minus zero", "-0", wantShape + "0"},
		{"zero", "0", wantRange + "0"},
		{"leading zero", "01", wantShape + "0"},
		{"leading zeros", "007", wantShape + "0"},
		{"leading space", " 1", wantShape + "0"},
		{"trailing space", "1 ", wantShape + "0"},
		{"space after comma", "1, 2", wantShape + "1"},
		{"only a space", " ", wantShape + "0"},
		{"decimal point", "1.5", wantShape + "0"},
		{"hexadecimal", "0x1f", wantShape + "0"},
		{"underscore", "1_000", wantShape + "0"},
		{"full-width digit", "１", wantShape + "0"},
		{"arabic-indic digit", "٣", wantShape + "0"},
		{"digit then non-ASCII digit", "12３", wantShape + "0"},
		{"newline", "1\n", wantShape + "0"},
		{"semicolon separator", "1;2", wantShape + "0"},
		{"one past the largest", "9223372036854775808", wantRange + "0"},
		{"twenty digits", "99999999999999999999", wantRange + "0"},
		{"one MiB of digits", "1" + strings.Repeat("0", 1<<20), wantRange + "0"},
		{"long with a letter at the end", strings.Repeat("1", 40) + "a", wantShape + "0"},
		{"out of range at index 2", "1,2,9223372036854775808", wantRange + "2"},
		{"first bad item decides", "1,x,9223372036854775808,", wantShape + "1"},
		{"range before later empty item", "1,9223372036854775808,,", wantRange + "1"},
		{"empty item before later shape error", "1,,x", wantEmptyItem + "1"},
		{"index counts repeats", "1,1,1,x", wantShape + "3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ids.ParseList(tt.giveRaw, 1<<21)
			if err == nil {
				t.Fatalf("ParseList(%.20q) = %v, want an error", tt.giveRaw, got)
			}
			if got != nil {
				t.Errorf("list = %v, want nil with an error", got)
			}
			if !fault.Is(err, ids.ErrInvalidList) {
				t.Errorf("fault.Is(err, ErrInvalidList) = false, err = %v", err)
			}
			if fault.Is(err, ids.ErrTooManyIDs) {
				t.Errorf("fault.Is(err, ErrTooManyIDs) = true, err = %v", err)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
		})
	}
}

func TestParseList_Cap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveRaw  string
		giveMax  int
		wantText string
	}{
		{"max plus one", "1,2,3,4", 3, "91702 Too many IDs count=4 max=3"},
		{"repeats count", "1,1,1", 2, "91702 Too many IDs count=3 max=2"},
		{"two items with cap one", "1,2", 1, "91702 Too many IDs count=2 max=1"},
		{"cap is checked before the items are read", "x,,y,z", 3, "91702 Too many IDs count=4 max=3"},
		{"empty items count", ",,,", 3, "91702 Too many IDs count=4 max=3"},
		{"long list of commas", strings.Repeat(",", 1000), 10, "91702 Too many IDs count=1001 max=10"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%.20q, %d) = %v, want an error", tt.giveRaw, tt.giveMax, got)
			}
			if got != nil {
				t.Errorf("list = %v, want nil with an error", got)
			}
			if !fault.Is(err, ids.ErrTooManyIDs) {
				t.Errorf("fault.Is(err, ErrTooManyIDs) = false, err = %v", err)
			}
			if fault.Is(err, ids.ErrInvalidList) {
				t.Errorf("fault.Is(err, ErrInvalidList) = true, err = %v", err)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
		})
	}
}

func TestFaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveCode    fault.Code
		wantNumber  int
		wantMessage string
	}{
		{"invalid list", ids.ErrInvalidList, 91701, "Invalid ID list"},
		{"too many", ids.ErrTooManyIDs, 91702, "Too many IDs"},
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
			if got := tt.giveCode.Kind(); got != fault.InvalidArgument {
				t.Errorf("Kind() = %v, want InvalidArgument", got)
			}
			if !tt.giveCode.Expected() {
				t.Error("Expected() = false, want true: the caller's list is at fault")
			}
		})
	}
}

func TestParseList_PanicsOnCapBelowOne(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveMax int
	}{
		{"zero", 0},
		{"minus one", -1},
		{"most negative", -1 << 62},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				v := recover()
				if v == nil {
					t.Fatalf("ParseList(\"1\", %d) did not panic", tt.giveMax)
				}
				if msg, ok := v.(string); !ok || !strings.Contains(msg, "max") {
					t.Errorf("panic value = %#v, want a plain message that names max", v)
				}
			}()
			_, _ = ids.ParseList("1", tt.giveMax)
		})
	}
}

func TestParseList_TextNeverInError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveRaw string
		giveMax int
	}{
		{"not a number", "1,s3cr3t-token,2", 10},
		{"out of range", "1,98765432109876543210", 10},
		{"too many", "s3cr3t,tok3n,xx", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ids.ParseList(tt.giveRaw, tt.giveMax)
			if err == nil {
				t.Fatalf("ParseList(%q, %d) error = nil, want an error", tt.giveRaw, tt.giveMax)
			}
			for _, part := range strings.Split(tt.giveRaw, ",") {
				if len(part) > 1 && strings.Contains(err.Error(), part) {
					t.Errorf("err = %q, holds the text %q", err, part)
				}
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
			for _, part := range strings.Split(tt.giveRaw, ",") {
				if len(part) > 3 && strings.Contains(buf.String(), part) {
					t.Errorf("log line = %s, holds the text %q", buf.String(), part)
				}
			}
		})
	}
}
