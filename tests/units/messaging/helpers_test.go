package messaging_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// requireRefusal checks that err is a fault with the code, naming the pair key=value and, when
// wantReason is not empty, the reason too. The pairs are read from the text because that is all a log
// line or a person sees.
func requireRefusal(t *testing.T, err error, code fault.Code, key, value, wantReason string) {
	t.Helper()
	if !fault.Is(err, code) {
		t.Fatalf("error = %v, want code %d", err, code.Number())
	}
	text := err.Error()
	if want := " " + key + "=" + value; !strings.Contains(text, want+" ") && !strings.HasSuffix(text, want) {
		t.Errorf("error = %q, want the pair %s=%s", text, key, value)
	}
	if wantReason != "" && !strings.Contains(text, " reason="+wantReason) {
		t.Errorf("error = %q, want the reason %q", text, wantReason)
	}
}

// hasPair reports whether err carries a "field" pair.
func hasPair(err error) bool {
	return err != nil && strings.Contains(err.Error(), " field=")
}
