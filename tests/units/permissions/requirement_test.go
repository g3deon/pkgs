package permissions_test

import (
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

func mustRequirement(t testing.TB, permission, resource string) permissions.Requirement {
	t.Helper()
	req, err := permissions.NewRequirement(permission, resource)
	if err != nil {
		t.Fatalf("NewRequirement(%q, %q) error = %v", permission, resource, err)
	}
	return req
}

func TestNewRequirement_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		givePerm     string
		giveResource string
	}{
		{"without a scope", "atta:jobs.retry", ""},
		{"scope all", "atta:agents.edit.all", ""},
		{"a limited scope and its resource", "atta:agents.edit.selected", "12"},
		{"any limited scope name", "atta:agents.edit.teams", "A-z_0"},
		{"longest resource", "atta:agents.edit.selected", repeat("a", 64)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := permissions.NewRequirement(tt.givePerm, tt.giveResource); err != nil {
				t.Errorf("NewRequirement(%q, %q) error = %v", tt.givePerm, tt.giveResource, err)
			}
		})
	}
}

func TestNewRequirement_Invalid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		givePerm     string
		giveResource string
		wantCode     fault.Code
		wantReason   string
		wantPerm     string
	}{
		{"resource without a scope", "atta:jobs.retry", "12", permissions.ErrInvalidRequirement, "Resource without a scope", "atta:jobs.retry"},
		{"resource with scope all", "atta:agents.edit.all", "12", permissions.ErrInvalidRequirement, "Resource with scope all", "atta:agents.edit.all"},
		{"a limited scope needs a resource", "atta:agents.edit.selected", "", permissions.ErrInvalidRequirement, "Scope needs a resource", "atta:agents.edit.selected"},
		{"slash in the resource", "atta:agents.edit.selected", "1/2", permissions.ErrInvalidRequirement, "Invalid resource", "atta:agents.edit.selected"},
		{"star in the resource", "atta:agents.edit.selected", "*", permissions.ErrInvalidRequirement, "Invalid resource", "atta:agents.edit.selected"},
		{"a long resource", "atta:agents.edit.selected", repeat("a", 65), permissions.ErrInvalidRequirement, "Invalid resource", "atta:agents.edit.selected"},
		{"a bad text", "atta:jobs.*", "", permissions.ErrInvalidPermission, "Invalid character", "-"},
		{"an empty text", "", "", permissions.ErrInvalidPermission, "Empty", "-"},
		{"a bad text hides a bad resource", "jobs.retry", "*", permissions.ErrInvalidPermission, "No service", "-"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewRequirement(tt.givePerm, tt.giveResource)
			wantFault(t, err, tt.wantCode, tt.wantReason, map[string]string{"permission": tt.wantPerm})
			if got.Permission() != "" || got.Resource() != "" {
				t.Errorf("NewRequirement returned %q %q with an error, want the zero Requirement", got.Permission(), got.Resource())
			}
			if tt.giveResource != "" && strings.Contains(err.Error(), tt.giveResource) && len(tt.giveResource) > 1 {
				t.Errorf("error %q holds the resource", err)
			}
		})
	}
}

func TestRequirement_Accessors(t *testing.T) {
	t.Parallel()
	req := mustRequirement(t, "atta:agents.edit.selected", "12")
	if req.Permission() != "atta:agents.edit.selected" || req.Resource() != "12" {
		t.Errorf("requirement = %q %q, want atta:agents.edit.selected 12", req.Permission(), req.Resource())
	}
	var zero permissions.Requirement
	if zero.Permission() != "" || zero.Resource() != "" {
		t.Errorf("zero Requirement = %q %q, want empty", zero.Permission(), zero.Resource())
	}
}

func TestMustRequire(t *testing.T) {
	t.Parallel()
	if got := permissions.MustRequire("atta:jobs.retry"); got.Permission() != "atta:jobs.retry" {
		t.Errorf("MustRequire = %q", got.Permission())
	}

	t.Run("panics on an invalid text with the fault", func(t *testing.T) {
		t.Parallel()
		defer func() {
			err, _ := recover().(error)
			if !fault.Is(err, permissions.ErrInvalidPermission) {
				t.Errorf("recovered %v, want 91801", err)
			}
		}()
		permissions.MustRequire("atta:jobs.*")
		t.Error("MustRequire did not panic")
	})

	t.Run("a limited text is a requirement that is never allowed", func(t *testing.T) {
		t.Parallel()
		req := permissions.MustRequire("atta:agents.edit.selected")
		set := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["12"]},"atta:agents.edit.all"]`)
		if permissions.Allows(set, req) {
			t.Error("a limited MustRequire is allowed with no resource")
		}
	})
}

func TestRequirement_On(t *testing.T) {
	t.Parallel()
	base := permissions.MustRequire("atta:agents.edit.selected")
	set := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`)

	on12, err := base.On("12")
	if err != nil {
		t.Fatal(err)
	}
	on8, err := base.On("8")
	if err != nil {
		t.Fatal(err)
	}
	if !permissions.Allows(set, on12) || permissions.Allows(set, on8) {
		t.Errorf("Allows on 12 = %v, on 8 = %v, want true, false", permissions.Allows(set, on12), permissions.Allows(set, on8))
	}
	if base.Resource() != "" {
		t.Errorf("On changed the receiver: resource = %q", base.Resource())
	}

	tests := []struct {
		name         string
		giveBase     permissions.Requirement
		giveResource string
		wantCode     fault.Code
		wantReason   string
	}{
		{"on an unscoped requirement", permissions.MustRequire("atta:jobs.retry"), "1", permissions.ErrInvalidRequirement, "Resource without a scope"},
		{"on scope all", permissions.MustRequire("atta:agents.edit.all"), "1", permissions.ErrInvalidRequirement, "Resource with scope all"},
		{"an empty resource", base, "", permissions.ErrInvalidRequirement, "Scope needs a resource"},
		{"a bad resource", base, "a b", permissions.ErrInvalidRequirement, "Invalid resource"},
		{"the zero requirement", permissions.Requirement{}, "1", permissions.ErrInvalidPermission, "Empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tt.giveBase.On(tt.giveResource)
			wantFault(t, err, tt.wantCode, tt.wantReason, nil)
			if got.Permission() != "" {
				t.Errorf("On returned %q with an error, want the zero Requirement", got.Permission())
			}
		})
	}
}

func TestAllows_Rules(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[
		"atta:jobs.retry",
		"atta:users.read.all",
		{"permission":"atta:agents.edit.selected","resources":["12","7"]},
		{"permission":"atta:agents.read.selected","resources":["1"]},
		"atta:agents.read.all",
		{"permission":"atta:teams.edit.selected","resources":["9"]}
	]`)
	tests := []struct {
		name         string
		givePerm     string
		giveResource string
		want         bool
	}{
		{"the exact unscoped permission", "atta:jobs.retry", "", true},
		{"all satisfies a limited requirement of its permission", "atta:agents.read.selected", "999", true},
		{"all satisfies any limited scope name, declared or not", "atta:agents.read.teams", "999", true},
		{"all satisfies itself", "atta:agents.read.all", "", true},
		{"a listed resource", "atta:agents.edit.selected", "12", true},
		{"another listed resource", "atta:agents.edit.selected", "7", true},
		{"an unlisted resource", "atta:agents.edit.selected", "8", false},
		{"a prefix of a listed resource", "atta:agents.edit.selected", "1", false},
		{"a longer resource", "atta:agents.edit.selected", "127", false},
		{"a limited grant never satisfies all", "atta:agents.edit.all", "", false},
		{"a limited grant never satisfies the unscoped permission", "atta:agents.edit", "", false},
		{"a limited grant answers only under its scope name", "atta:agents.edit.teams", "12", false},
		{"a grant answers only its own permission", "atta:agents.write.selected", "12", false},
		{"another service", "godeye:agents.edit.selected", "12", false},
		{"all never satisfies a requirement without a scope", "atta:users.read", "", false},
		{"an unscoped grant never satisfies a scoped requirement", "atta:jobs.retry.selected", "1", false},
		{"an unscoped grant never satisfies all", "atta:jobs.retry.all", "", false},
		{"a requirement of a permission not granted", "atta:jobs.cancel", "", false},
		{"a different domain with the same action", "atta:teams.edit.selected", "12", false},
		{"the resource of another domain's grant", "atta:teams.edit.selected", "9", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := mustRequirement(t, tt.givePerm, tt.giveResource)
			if got := permissions.Allows(set, req); got != tt.want {
				t.Errorf("Allows(%q, %q) = %v, want %v", tt.givePerm, tt.giveResource, got, tt.want)
			}
		})
	}
}

func TestAllows_DeniesByDefault(t *testing.T) {
	t.Parallel()
	full := mustSet(t, `["atta:jobs.retry","atta:agents.edit.all",{"permission":"atta:a.b.selected","resources":["1"]}]`)
	var zeroSet permissions.Set
	var zeroReq permissions.Requirement
	if permissions.Allows(zeroSet, mustRequirement(t, "atta:jobs.retry", "")) {
		t.Error("the zero Set allows a permission")
	}
	if permissions.Allows(full, zeroReq) {
		t.Error("the zero Requirement is allowed")
	}
	if permissions.Allows(zeroSet, zeroReq) {
		t.Error("the zero Set allows the zero Requirement")
	}
	empty, _ := permissions.NewSet()
	if permissions.Allows(empty, mustRequirement(t, "atta:jobs.retry", "")) {
		t.Error("an empty Set allows a permission")
	}
}

func TestAllows_UsesTheMergedGrants(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"atta:a.b.selected","resources":["1"]},{"permission":"atta:a.b.selected","resources":["2"]}]`)
	for _, resource := range []string{"1", "2"} {
		if !permissions.Allows(set, mustRequirement(t, "atta:a.b.selected", resource)) {
			t.Errorf("merged set does not allow resource %s", resource)
		}
	}
	if permissions.Allows(set, mustRequirement(t, "atta:a.b.selected", "3")) {
		t.Error("merged set allows resource 3")
	}
}

func TestSet_Can(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `["atta:jobs.retry","atta:agents.edit.all",{"permission":"atta:agents.read.selected","resources":["1"]}]`)
	tests := []struct {
		name     string
		givePerm string
		want     bool
	}{
		{"granted", "atta:jobs.retry", true},
		{"granted with scope all", "atta:agents.edit.all", true},
		{"not granted", "atta:jobs.cancel", false},
		{"a limited text needs a resource, so false", "atta:agents.read.selected", false},
		{"a limited text, though all is granted for another scope", "atta:agents.edit.selected", false},
		{"an invalid text", "atta:jobs.*", false},
		{"an empty text", "", false},
		{"another service", "godeye:jobs.retry", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := set.Can(tt.givePerm); got != tt.want {
				t.Errorf("Can(%q) = %v, want %v", tt.givePerm, got, tt.want)
			}
		})
	}
}

func TestSet_Resources(t *testing.T) {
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
		wantAll       bool
		wantResources []string
	}{
		{"the listed ids, sorted", "atta:agents.read.selected", false, []string{"12", "7"}},
		{"all wins over the list", "atta:users.read.selected", true, nil},
		{"all covers a scope nobody listed", "atta:users.read.teams", true, nil},
		{"nothing is granted", "atta:agents.edit.selected", false, nil},
		{"a scope with no list granted", "atta:agents.read.teams", false, nil},
		{"an unscoped text", "atta:jobs.retry", false, nil},
		{"a text with scope all", "atta:users.read.all", false, nil},
		{"an invalid text", "atta:agents.read.*", false, nil},
		{"an empty text", "", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			all, resources := set.Resources(tt.givePerm)
			if all != tt.wantAll || !reflect.DeepEqual(resources, tt.wantResources) {
				t.Errorf("Resources(%q) = %v, %q, want %v, %q", tt.givePerm, all, resources, tt.wantAll, tt.wantResources)
			}
		})
	}
}

func TestSet_Resources_AllTrueHasNoList(t *testing.T) {
	t.Parallel()
	// The set lists resources under the limited scope too, and scope all still wins: the list is nil,
	// not a list a handler could filter by.
	set := mustSet(t, `[{"permission":"atta:users.read.selected","resources":["1","2"]},"atta:users.read.all"]`)
	all, resources := set.Resources("atta:users.read.selected")
	if !all || resources != nil {
		t.Errorf("Resources = %v, %#v, want true, nil", all, resources)
	}
}

func TestSet_Resources_ReturnsACopy(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"atta:agents.read.selected","resources":["1","2"]}]`)
	_, got := set.Resources("atta:agents.read.selected")
	got[0] = "changed"
	if _, again := set.Resources("atta:agents.read.selected"); again[0] != "1" {
		t.Errorf("Resources changed the set: %q", again)
	}
}

// Not parallel: testing.AllocsPerRun panics in a parallel test, and it must see its own goroutine.
func TestAllows_DoesNotAllocate(t *testing.T) {
	set := mustSet(t, `[
		"atta:jobs.retry",
		"atta:users.read.all",
		{"permission":"atta:agents.edit.selected","resources":["12","7","100","abc"]}
	]`)
	tests := []struct {
		name    string
		giveReq permissions.Requirement
	}{
		{"unscoped hit", mustRequirement(t, "atta:jobs.retry", "")},
		{"unscoped miss", mustRequirement(t, "atta:jobs.cancel", "")},
		{"all hit", mustRequirement(t, "atta:users.read.all", "")},
		{"limited hit through all", mustRequirement(t, "atta:users.read.selected", "5")},
		{"limited hit through the list", mustRequirement(t, "atta:agents.edit.selected", "100")},
		{"limited miss", mustRequirement(t, "atta:agents.edit.selected", "5")},
		{"zero requirement", permissions.Requirement{}},
	}
	for _, tt := range tests {
		if n := testing.AllocsPerRun(100, func() { permissions.Allows(set, tt.giveReq) }); n != 0 {
			t.Errorf("Allows (%s) allocates %v times per call, want 0", tt.name, n)
		}
	}
	for _, text := range []string{"atta:jobs.retry", "atta:jobs.cancel", "atta:users.read.all", "atta:agents.edit.selected", "atta:jobs.*", ""} {
		if n := testing.AllocsPerRun(100, func() { set.Can(text) }); n != 0 {
			t.Errorf("Can(%q) allocates %v times per call, want 0", text, n)
		}
	}
	var zero permissions.Set
	if n := testing.AllocsPerRun(100, func() { permissions.Allows(zero, tests[0].giveReq) }); n != 0 {
		t.Errorf("Allows on the zero Set allocates %v times per call, want 0", n)
	}
}

// httpserver.Principal is interface{ Can(permission string) bool }: the module cannot import
// httpserver (Fiber would come with it), so the method set is written here and checked at compile time.
var _ interface{ Can(permission string) bool } = permissions.Set{}
