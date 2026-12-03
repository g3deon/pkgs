package permissions_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

func TestSet_Coverage(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[
		{"permission":"atta:agents.read.selected","resources":["7","12"]},
		{"permission":"atta:users.read.selected","resources":["1"]},
		"atta:users.read.all",
		"atta:jobs.retry"
	]`)
	tests := []struct {
		name          string
		givePerm      string
		wantExtent    permissions.Extent
		wantResources []string
	}{
		{"the listed ids, sorted", "atta:agents.read.selected", permissions.ExtentSome, []string{"12", "7"}},
		{"all wins over the list", "atta:users.read.selected", permissions.ExtentAll, nil},
		{"all covers a scope nobody listed", "atta:users.read.teams", permissions.ExtentAll, nil},
		{"nothing is granted", "atta:agents.edit.selected", permissions.ExtentNone, nil},
		{"a scope with no list granted", "atta:agents.read.teams", permissions.ExtentNone, nil},
		{"an unscoped text", "atta:jobs.retry", permissions.ExtentNone, nil},
		{"a text with scope all", "atta:users.read.all", permissions.ExtentNone, nil},
		{"an invalid text", "atta:agents.read.*", permissions.ExtentNone, nil},
		{"an empty text", "", permissions.ExtentNone, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := set.Coverage(tt.givePerm)
			if c.Extent() != tt.wantExtent || !reflect.DeepEqual(c.Resources(), tt.wantResources) {
				t.Errorf("Coverage(%q) = %v, %q, want %v, %q", tt.givePerm, c.Extent(), c.Resources(), tt.wantExtent, tt.wantResources)
			}
			// Some is exactly the extent that has a list.
			if (c.Extent() == permissions.ExtentSome) != (len(c.Resources()) > 0) {
				t.Errorf("Coverage(%q): extent %v with %d resources", tt.givePerm, c.Extent(), len(c.Resources()))
			}
		})
	}
}

func TestSet_Coverage_AllHasNoResources(t *testing.T) {
	t.Parallel()
	// The set lists resources under the limited scope too, and scope all still wins: the list is nil,
	// not a list a handler could filter by.
	set := mustSet(t, `[{"permission":"atta:users.read.selected","resources":["1","2"]},"atta:users.read.all"]`)
	c := set.Coverage("atta:users.read.selected")
	if c.Extent() != permissions.ExtentAll || c.Resources() != nil {
		t.Errorf("Coverage = %v, %#v, want all, nil", c.Extent(), c.Resources())
	}
}

func TestSet_Coverage_ResourcesIsACopy(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"atta:agents.read.selected","resources":["1","2"]}]`)
	c := set.Coverage("atta:agents.read.selected")
	c.Resources()[0] = "changed"
	if again := c.Resources(); again[0] != "1" {
		t.Errorf("Resources changed the coverage: %q", again)
	}
	if again := set.Coverage("atta:agents.read.selected").Resources(); again[0] != "1" {
		t.Errorf("Resources changed the set: %q", again)
	}
}

func TestCoverage_ZeroValue(t *testing.T) {
	t.Parallel()
	var c permissions.Coverage
	if c.Extent() != permissions.ExtentNone || c.Resources() != nil {
		t.Errorf("zero Coverage = %v, %#v, want none, nil", c.Extent(), c.Resources())
	}
	var zero permissions.Set
	if got := zero.Coverage("atta:agents.read.selected"); got.Extent() != permissions.ExtentNone || got.Resources() != nil {
		t.Errorf("zero Set Coverage = %v, %#v, want none, nil", got.Extent(), got.Resources())
	}
	if permissions.Extent(0) != permissions.ExtentNone {
		t.Error("the zero Extent is not ExtentNone")
	}
}

func TestExtent_String(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		give permissions.Extent
		want string
	}{
		{permissions.ExtentNone, "none"},
		{permissions.ExtentSome, "some"},
		{permissions.ExtentAll, "all"},
		{permissions.Extent(7), "none"},
	} {
		if got := tt.give.String(); got != tt.want {
			t.Errorf("Extent(%d).String() = %q, want %q", tt.give, got, tt.want)
		}
	}
}
