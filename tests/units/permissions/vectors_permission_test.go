package permissions_test

import (
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

func TestVectors_Permission(t *testing.T) {
	t.Parallel()
	for _, v := range vectorGroup(t, "permission") {
		t.Run(v.Text, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.Parse(v.Text)
			if !v.Valid {
				wantFault(t, err, codeNamed(t, v.Error), v.Reason, map[string]string{"grant": "-"})
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", v.Text, err)
			}
			if got.String() != v.Text || got.Service() != v.Service || got.Name() != v.Name || got.Scope() != v.Scope {
				t.Errorf("Parse(%q) = %q %q %q %q, want %q %q %q", v.Text,
					got.String(), got.Service(), got.Name(), got.Scope(), v.Service, v.Name, v.Scope)
			}
		})
	}
}
