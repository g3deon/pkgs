package permissions_test

import (
	"reflect"
	"strconv"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

func TestVectors_Requirement(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "requirement") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			req, err := permissions.NewRequirement(v.Permission, v.Resource)
			if !v.Valid {
				// An invalid requirement names its permission; a text that is not one never appears.
				pairs := map[string]string{"grant": "-", "permission": "-"}
				if v.Error == "invalid_requirement" {
					pairs["permission"] = v.Permission
				}
				wantFault(t, err, codeNamed(t, v.Error), v.Reason, pairs)
				return
			}
			if err != nil {
				t.Fatalf("NewRequirement(%q, %q) error = %v", v.Permission, v.Resource, err)
			}
			if req.Permission() != v.Permission || req.Resource() != v.Resource {
				t.Errorf("requirement = %q %q, want %q %q", req.Permission(), req.Resource(), v.Permission, v.Resource)
			}
		})
	}
}

// setOfVector parses the 'granted' document of an allows, resources or check_set vector.
func setOfVector(t testing.TB, granted []byte) permissions.Set {
	t.Helper()
	set, err := permissions.ParseSet(granted)
	if err != nil {
		t.Fatalf("ParseSet(%s) error = %v", granted, err)
	}
	return set
}

func TestVectors_Allows(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "allows") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			set := setOfVector(t, v.Granted)
			req := mustRequirement(t, v.Permission, v.Resource).Owned(v.Owned)
			if got := permissions.Allows(set, req); got != v.Allowed {
				t.Errorf("Allows(%s, %q on %q, owned %v) = %v, want %v", v.Granted, v.Permission, v.Resource, v.Owned, got, v.Allowed)
			}
			// Can is Allows for a requirement with no resource.
			if v.Resource == "" {
				if got := set.Can(v.Permission); got != v.Allowed {
					t.Errorf("Can(%q) = %v, want %v", v.Permission, got, v.Allowed)
				}
			}
		})
	}
}

// TestVectors_Denies runs the 'denies' group: whether a denial covers the requirement (Denies in Go).
// Wherever it does, Allows of the same set and requirement is false, owned or not.
func TestVectors_Denies(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "denies") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			set := setOfVector(t, v.Granted)
			req := mustRequirement(t, v.Permission, v.Resource)
			if got := permissions.Denies(set, req); got != v.Denied {
				t.Errorf("Denies(%s, %q on %q) = %v, want %v", v.Granted, v.Permission, v.Resource, got, v.Denied)
			}
			if v.Denied {
				for _, owned := range []bool{false, true} {
					if permissions.Allows(set, req.Owned(owned)) {
						t.Errorf("Denies is true but Allows(%s, %q on %q, owned %v) is too", v.Granted, v.Permission, v.Resource, owned)
					}
				}
			}
		})
	}
}

// TestVectors_Resources runs the 'resources' group as the three states of Set.Coverage: 'all' true is
// ExtentAll, a non-empty 'resources' is ExtentSome with exactly those IDs in that order, and
// otherwise the extent is none.
func TestVectors_Resources(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "resources") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			set := setOfVector(t, v.Granted)
			c := set.Coverage(v.Permission)
			want, wantResources := permissions.ExtentNone, []string(nil)
			switch {
			case v.All:
				want = permissions.ExtentAll
			case len(v.Resources) > 0:
				want, wantResources = permissions.ExtentSome, v.Resources
			}
			if c.Extent() != want {
				t.Errorf("Coverage(%q) extent = %v, want %v", v.Permission, c.Extent(), want)
			}
			if !reflect.DeepEqual(c.Resources(), wantResources) {
				t.Errorf("Coverage(%q) resources = %#v, want %#v", v.Permission, c.Resources(), wantResources)
			}
		})
	}
}

// sameIDs is reflect.DeepEqual where an empty list and nil are the same: a vector writes none as [].
func sameIDs(got, want []string) bool {
	return len(got) == len(want) && (len(got) == 0 || reflect.DeepEqual(got, want))
}

// TestVectors_Coverage runs the 'coverage' group: Set.Coverage in full, the extent by its name and both
// lists. Covers is Allows of the requirement the coverage was asked with, for the listed IDs, the
// excepted ones and a stranger, owned or not.
func TestVectors_Coverage(t *testing.T) {
	t.Parallel()
	extents := map[string]permissions.Extent{}
	for e := permissions.Extent(0); e < 8; e++ {
		extents[e.String()] = e
	}
	for i, v := range vectorGroup(t, "coverage") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			want, ok := extents[v.Extent]
			if !ok {
				t.Fatalf("vector names the extent %q, which is not one", v.Extent)
			}
			set := setOfVector(t, v.Granted)
			c := set.Coverage(v.Permission)
			if c.Extent() != want {
				t.Fatalf("Coverage(%s, %q) extent = %v, want %v", v.Granted, v.Permission, c.Extent(), want)
			}
			if got := c.Resources(); !sameIDs(got, v.Resources) {
				t.Errorf("Coverage(%s, %q) resources = %#v, want %#v", v.Granted, v.Permission, got, v.Resources)
			}
			if got := c.Except(); !sameIDs(got, v.Except) {
				t.Errorf("Coverage(%s, %q) except = %#v, want %#v", v.Granted, v.Permission, got, v.Except)
			}
			// What the coverage says of one resource is what Allows says, when the permission is one.
			if _, err := permissions.NewRequirement(v.Permission, "1"); err != nil {
				return
			}
			probes := append(append([]string{"zz-stranger"}, v.Resources...), v.Except...)
			for _, r := range probes {
				for _, owned := range []bool{false, true} {
					if got, want := c.Covers(r, owned), allowsOn(t, set, v.Permission, r, owned); got != want {
						t.Errorf("Coverage(%s, %q).Covers(%q, owned %v) = %v, Allows says %v", v.Granted, v.Permission, r, owned, got, want)
					}
				}
			}
		})
	}
}

// TestVectors_Denied runs the 'denied' group: Set.Denied, whether it is the whole permission and the IDs.
func TestVectors_Denied(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "denied") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			d := setOfVector(t, v.Granted).Denied(v.Permission)
			if d.All() != v.All {
				t.Errorf("Denied(%s, %q).All() = %v, want %v", v.Granted, v.Permission, d.All(), v.All)
			}
			if got := d.Resources(); !sameIDs(got, v.Resources) {
				t.Errorf("Denied(%s, %q).Resources() = %#v, want %#v", v.Granted, v.Permission, got, v.Resources)
			}
			for _, r := range v.Resources {
				if !d.Covers(r) {
					t.Errorf("Denied(%s, %q).Covers(%q) = false", v.Granted, v.Permission, r)
				}
			}
		})
	}
}
