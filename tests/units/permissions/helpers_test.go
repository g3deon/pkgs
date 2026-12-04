package permissions_test

import (
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

// pairsOf reads the context pairs of a fault the only way fault offers: through its log value. Every
// value is returned as text, so an index 0 is "0".
func pairsOf(err error) map[string]string {
	lv, ok := err.(slog.LogValuer)
	if !ok {
		return nil
	}
	pairs := map[string]string{}
	for _, attr := range lv.LogValue().Group() {
		switch attr.Key {
		case "code", "message", "metadata", "cause":
			continue
		}
		pairs[attr.Key] = attr.Value.String()
	}
	return pairs
}

// codeNamed maps the error names of vectors.json to the module's codes; the vectors name errors, not
// numbers, so a renumbering never breaks another implementation.
func codeNamed(t testing.TB, name string) fault.Code {
	t.Helper()
	switch name {
	case "invalid_permission":
		return permissions.ErrInvalidPermission
	case "invalid_grant":
		return permissions.ErrInvalidGrant
	case "invalid_set":
		return permissions.ErrInvalidSet
	case "invalid_requirement":
		return permissions.ErrInvalidRequirement
	case "invalid_catalog":
		return permissions.ErrInvalidCatalog
	case "not_in_catalog":
		return permissions.ErrNotInCatalog
	}
	t.Fatalf("unknown error name %q in the vectors", name)
	return fault.Code{}
}

// wantFault checks that err is the fault of code with reason, and that the pairs named in wantPairs
// are exactly as given; a pair named with the value "-" must be absent.
func wantFault(t testing.TB, err error, code fault.Code, reason string, wantPairs map[string]string) {
	t.Helper()
	if err == nil {
		t.Fatalf("error = nil, want %v with reason %q", code, reason)
	}
	if !fault.Is(err, code) {
		t.Fatalf("error = %v, want code %v", err, code)
	}
	got := pairsOf(err)
	if got["reason"] != reason {
		t.Errorf("error = %v, reason = %q, want %q", err, got["reason"], reason)
	}
	for key, want := range wantPairs {
		value, present := got[key]
		if want == "-" {
			if present {
				t.Errorf("error = %v, pair %s = %q, want no such pair", err, key, value)
			}
			continue
		}
		if value != want {
			t.Errorf("error = %v, pair %s = %q, want %q", err, key, value, want)
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func repeat(s string, n int) string { return strings.Repeat(s, n) }
