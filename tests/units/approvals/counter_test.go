package approvals_test

import (
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
)

// WebAuthn Level 3 section 6.1.1 and 7.2: both zero is accepted; otherwise the new count must exceed
// the stored one; a key with no stored count accepts any.
func TestCheckCounter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveStored  uint32
		giveKnown   bool
		giveGot     uint32
		wantRefused bool
	}{
		{"both zero", 0, true, 0, false},
		{"increase", 5, true, 6, false},
		{"increase by a lot", 5, true, 0xFFFFFFFF, false},
		{"from zero to one", 0, true, 1, false},
		{"equal", 5, true, 5, true},
		{"lower", 5, true, 4, true},
		{"stored positive, got zero", 5, true, 0, true},
		{"stored at the maximum, equal", 0xFFFFFFFF, true, 0xFFFFFFFF, true},
		{"unknown key, any count", 0, false, 0, false},
		{"unknown key, a positive count", 0, false, 9, false},
		{"unknown key ignores the stored value", 9, false, 3, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := approvals.CheckCounter(tt.giveStored, tt.giveKnown, tt.giveGot)
			if tt.wantRefused {
				if !fault.Is(err, approvals.ErrCounter) {
					t.Errorf("error = %v, want ErrCounter", err)
				}
				return
			}
			if err != nil {
				t.Errorf("error = %v, want accepted", err)
			}
		})
	}
}
