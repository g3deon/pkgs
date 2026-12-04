package permissions_test

import (
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

func TestNewGrant_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		givePerm      string
		giveResources []string
		wantResources []string
	}{
		{"without a scope", "atta:jobs.retry", nil, nil},
		{"without a scope, an empty list", "atta:jobs.retry", []string{}, nil},
		{"scope all", "atta:agents.edit.all", nil, nil},
		{"one resource", "atta:agents.edit.selected", []string{"12"}, []string{"12"}},
		{"resources come back sorted", "atta:agents.edit.selected", []string{"7", "12", "100"}, []string{"100", "12", "7"}},
		{"repeats are kept once", "atta:agents.edit.selected", []string{"12", "7", "12"}, []string{"12", "7"}},
		{"every character of a resource", "atta:agents.edit.selected", []string{"A-z_09", "0"}, []string{"0", "A-z_09"}},
		{"longest resource", "atta:agents.edit.selected", []string{repeat("a", 64)}, []string{repeat("a", 64)}},
		{"upper and lower case are different resources", "atta:agents.edit.selected", []string{"abc", "ABC"}, []string{"ABC", "abc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewGrant(tt.givePerm, tt.giveResources...)
			if err != nil {
				t.Fatalf("NewGrant(%q, %q) error = %v", tt.givePerm, tt.giveResources, err)
			}
			if got.Permission().String() != tt.givePerm {
				t.Errorf("Permission() = %q, want %q", got.Permission(), tt.givePerm)
			}
			if !reflect.DeepEqual(got.Resources(), tt.wantResources) {
				t.Errorf("Resources() = %q, want %q", got.Resources(), tt.wantResources)
			}
			if got.IsDenial() {
				t.Error("a grant from NewGrant is a denial")
			}
		})
	}
}

func TestNewGrant_Invalid(t *testing.T) {
	t.Parallel()
	many := make([]string, permissions.MaxResources+1)
	for i := range many {
		many[i] = "res" + itoa(i)
	}
	manyWithBadFirst := append([]string{"*"}, many...)
	tests := []struct {
		name          string
		givePerm      string
		giveResources []string
		wantReason    string
		wantIndex     string
	}{
		{"resources on an unscoped permission", "atta:jobs.retry", []string{"1"}, "Resources not allowed", "-"},
		{"resources on scope all", "atta:agents.edit.all", []string{"1"}, "Resources not allowed", "-"},
		{"a limited scope without resources", "atta:agents.edit.selected", nil, "No resources", "-"},
		{"a limited scope with an empty list", "atta:agents.edit.selected", []string{}, "No resources", "-"},
		{"over the cap", "atta:agents.edit.selected", many, "Too many resources", "-"},
		{"the cap is checked before the resources", "atta:agents.edit.selected", manyWithBadFirst, "Too many resources", "-"},
		{"empty resource", "atta:agents.edit.selected", []string{"12", ""}, "Invalid resource", "1"},
		{"space in a resource", "atta:agents.edit.selected", []string{"1 2"}, "Invalid resource", "0"},
		{"slash", "atta:agents.edit.selected", []string{"ok", "a/b", "*"}, "Invalid resource", "1"},
		{"star", "atta:agents.edit.selected", []string{"*"}, "Invalid resource", "0"},
		{"65 bytes", "atta:agents.edit.selected", []string{repeat("a", 65)}, "Invalid resource", "0"},
		{"non-ASCII", "atta:agents.edit.selected", []string{"é"}, "Invalid resource", "0"},
		{"the index counts repeats as given", "atta:agents.edit.selected", []string{"1", "1", "1", "a b"}, "Invalid resource", "3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewGrant(tt.givePerm, tt.giveResources...)
			wantFault(t, err, permissions.ErrInvalidGrant, tt.wantReason, map[string]string{
				"permission":    tt.givePerm,
				"resourceIndex": tt.wantIndex,
				"grant":         "-",
			})
			if got.Permission() != (permissions.Permission{}) || got.Resources() != nil {
				t.Errorf("NewGrant returned %+v with an error, want the zero Grant", got)
			}
			for _, r := range tt.giveResources {
				if len(r) > 1 && strings.Contains(err.Error(), r) {
					t.Errorf("error %q holds the resource %q", err, r)
				}
			}
		})
	}
}

func TestNewGrant_InvalidPermission(t *testing.T) {
	t.Parallel()
	// The permission text is checked first, so a bad text hides the problems of the resources.
	_, err := permissions.NewGrant("atta:jobs.*", "*")
	wantFault(t, err, permissions.ErrInvalidPermission, "Invalid character", map[string]string{"grant": "-"})
}

func TestGrant_ResourcesIsACopy(t *testing.T) {
	t.Parallel()
	given := []string{"b", "a"}
	g, err := permissions.NewGrant("atta:agents.edit.selected", given...)
	if err != nil {
		t.Fatal(err)
	}
	given[0] = "changed"
	got := g.Resources()
	got[0] = "changed too"
	if want := []string{"a", "b"}; !reflect.DeepEqual(g.Resources(), want) {
		t.Errorf("Resources() = %q after the caller changed its slices, want %q", g.Resources(), want)
	}
}

func TestGrant_ZeroValue(t *testing.T) {
	t.Parallel()
	var g permissions.Grant
	if g.Permission() != (permissions.Permission{}) || g.Resources() != nil {
		t.Errorf("zero Grant = %q %q, want empty", g.Permission(), g.Resources())
	}
	if g.IsDenial() {
		t.Error("the zero Grant is a denial")
	}
}

func TestNewGrant_Own(t *testing.T) {
	t.Parallel()
	g, err := permissions.NewGrant("atta:agents.edit.own")
	if err != nil {
		t.Fatalf("NewGrant(own) error = %v", err)
	}
	if g.Resources() != nil || g.IsDenial() {
		t.Errorf("own grant = %q, denial %v, want no resources and no denial", g.Resources(), g.IsDenial())
	}
	// own takes no resources, like all: round 2 read it as the name of a list.
	for _, resources := range [][]string{{"1"}, {"1", "2"}} {
		_, err := permissions.NewGrant("atta:agents.edit.own", resources...)
		wantFault(t, err, permissions.ErrInvalidGrant, "Resources not allowed", map[string]string{
			"permission": "atta:agents.edit.own", "resourceIndex": "-", "grant": "-"})
	}
	// owned is only a word that starts like it: a list, which needs resources.
	_, err = permissions.NewGrant("atta:agents.edit.owned")
	wantFault(t, err, permissions.ErrInvalidGrant, "No resources", map[string]string{"permission": "atta:agents.edit.owned"})
	if _, err := permissions.NewGrant("atta:agents.edit.owned", "1"); err != nil {
		t.Errorf("NewGrant(owned, 1) error = %v", err)
	}
	// As a segment elsewhere it is an ordinary word.
	if _, err := permissions.NewGrant("own:own.own"); err != nil {
		t.Errorf("NewGrant(own:own.own) error = %v", err)
	}
	if _, err := permissions.NewGrant("own:own.own.own"); err != nil {
		t.Errorf("NewGrant(own:own.own.own) error = %v", err)
	}
}

func TestNewDenial_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		givePerm      string
		giveResources []string
		wantResources []string
	}{
		{"without a scope", "atta:jobs.retry", nil, nil},
		{"scope all", "atta:agents.edit.all", nil, nil},
		{"a list with resources", "atta:agents.edit.selected", []string{"7", "12", "7"}, []string{"12", "7"}},
		{"another list name", "atta:agents.edit.teams", []string{"1"}, []string{"1"}},
		{"owned is a list name", "atta:agents.edit.owned", []string{"1"}, []string{"1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewDenial(tt.givePerm, tt.giveResources...)
			if err != nil {
				t.Fatalf("NewDenial(%q, %q) error = %v", tt.givePerm, tt.giveResources, err)
			}
			if !got.IsDenial() {
				t.Error("IsDenial() = false for a denial")
			}
			if got.Permission().String() != tt.givePerm {
				t.Errorf("Permission() = %q, want %q", got.Permission(), tt.givePerm)
			}
			if !reflect.DeepEqual(got.Resources(), tt.wantResources) {
				t.Errorf("Resources() = %q, want %q", got.Resources(), tt.wantResources)
			}
			// The same text and resources as a grant are a grant.
			grant, err := permissions.NewGrant(tt.givePerm, tt.giveResources...)
			if err != nil {
				t.Fatal(err)
			}
			if grant.IsDenial() {
				t.Error("IsDenial() = true for a grant")
			}
		})
	}
}

func TestNewDenial_Invalid(t *testing.T) {
	t.Parallel()
	many := make([]string, permissions.MaxResources+1)
	for i := range many {
		many[i] = "res" + itoa(i)
	}
	tests := []struct {
		name          string
		givePerm      string
		giveResources []string
		wantCode      fault.Code
		wantReason    string
		wantIndex     string
	}{
		{"a bad text", "atta:jobs.*", []string{"1"}, permissions.ErrInvalidPermission, "Invalid character", "-"},
		{"a bad text outranks own", "atta:own.*.own", nil, permissions.ErrInvalidPermission, "Invalid character", "-"},
		{"own cannot be denied", "atta:agents.edit.own", nil, permissions.ErrInvalidGrant, "Own cannot be denied", "-"},
		{"own with resources is still own", "atta:agents.edit.own", []string{"1"}, permissions.ErrInvalidGrant, "Own cannot be denied", "-"},
		{"own outranks a bad resource", "atta:agents.edit.own", []string{"*"}, permissions.ErrInvalidGrant, "Own cannot be denied", "-"},
		{"a list needs resources", "atta:agents.edit.selected", nil, permissions.ErrInvalidGrant, "No resources", "-"},
		{"resources on no scope", "atta:jobs.retry", []string{"1"}, permissions.ErrInvalidGrant, "Resources not allowed", "-"},
		{"resources on scope all", "atta:agents.edit.all", []string{"1"}, permissions.ErrInvalidGrant, "Resources not allowed", "-"},
		{"a bad resource", "atta:agents.edit.selected", []string{"1", "*"}, permissions.ErrInvalidGrant, "Invalid resource", "1"},
		{"over the cap", "atta:agents.edit.selected", many, permissions.ErrInvalidGrant, "Too many resources", "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewDenial(tt.givePerm, tt.giveResources...)
			pairs := map[string]string{"resourceIndex": tt.wantIndex, "grant": "-"}
			if tt.wantCode == permissions.ErrInvalidGrant {
				pairs["permission"] = tt.givePerm
			}
			wantFault(t, err, tt.wantCode, tt.wantReason, pairs)
			if got.Permission() != (permissions.Permission{}) || got.IsDenial() {
				t.Errorf("NewDenial returned %+v with an error, want the zero Grant", got)
			}
		})
	}
}
