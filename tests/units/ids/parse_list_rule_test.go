package ids_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/ids"
	"go.g3deon.com/pkgs/snowflake"
)

// ids copies snowflake.Parse's rule instead of importing it, so this checks the copy has not
// drifted: any text without a comma is accepted by both, with the same value, or refused by both
// for the same reason (snowflake's "Empty" is ids' "Empty item", since "" is an empty list).
func FuzzParseList_ItemRuleIsSnowflakeParse(f *testing.F) {
	for _, seed := range []string{
		"", "0", "00", "01", "007", "1", "7", "12", "+1", "-1", "-0", " 1", "1 ", "1.5", "1e3", "0x1f",
		"1_000", "１", "٣", "\xff", "1\x00", "abc", "12a",
		"999999999999999999", "1000000000000000000", "9223372036854775806", "9223372036854775807",
		"9223372036854775808", "9223372036854775817", "9999999999999999999", "18446744073709551615",
		"18446744073709551616", "99999999999999999999", "1" + strings.Repeat("0", 40),
		strings.Repeat("1", 40) + "a", "0" + strings.Repeat("9", 30),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, item string) {
		if strings.Contains(item, ",") {
			t.Skip("a comma separates items")
		}
		want, wantErr := snowflake.Parse(item)
		got, err := ids.ParseList(item, 1)

		if wantErr == nil {
			if err != nil || len(got) != 1 || got[0] != int64(want) {
				t.Fatalf("ParseList(%q) = %v, %v; snowflake.Parse = %d, nil", item, got, err, want)
			}
			return
		}
		if err == nil {
			t.Fatalf("ParseList(%q) = %v, nil; snowflake.Parse refused it: %v", item, got, wantErr)
		}
		wantReason := strings.TrimPrefix(wantErr.Error(), "90501 Invalid ID reason=")
		if wantReason == "Empty" {
			if text := err.Error(); text != "91701 Invalid ID list reason=Empty" {
				t.Fatalf("ParseList(%q) error = %q, want reason=Empty", item, text)
			}
			return
		}
		if text, want := err.Error(), "91701 Invalid ID list reason="+wantReason+" index=0"; text != want {
			t.Fatalf("ParseList(%q) error = %q, want %q (snowflake.Parse: %v)", item, text, want, wantErr)
		}
	})
}
