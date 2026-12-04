package permissions_test

import (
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
		{"permission":"atta:teams.edit.selected","resources":["9"]},
		"atta:users.edit.own"
	]`)
	tests := []struct {
		name         string
		givePerm     string
		giveResource string
		giveOwned    bool
		want         bool
	}{
		{"the exact unscoped permission", "atta:jobs.retry", "", false, true},
		{"all satisfies a limited requirement of its permission", "atta:agents.read.selected", "999", false, true},
		{"all satisfies any limited scope name, declared or not", "atta:agents.read.teams", "999", false, true},
		{"all satisfies itself", "atta:agents.read.all", "", false, true},
		{"a listed resource", "atta:agents.edit.selected", "12", false, true},
		{"another listed resource", "atta:agents.edit.selected", "7", false, true},
		{"an unlisted resource", "atta:agents.edit.selected", "8", false, false},
		{"a prefix of a listed resource", "atta:agents.edit.selected", "1", false, false},
		{"a longer resource", "atta:agents.edit.selected", "127", false, false},
		{"a limited grant never satisfies all", "atta:agents.edit.all", "", false, false},
		{"a limited grant never satisfies the unscoped permission", "atta:agents.edit", "", false, false},
		{"a limited grant answers only under its scope name", "atta:agents.edit.teams", "12", false, false},
		{"a grant answers only its own permission", "atta:agents.write.selected", "12", false, false},
		{"another service", "godeye:agents.edit.selected", "12", false, false},
		{"all never satisfies a requirement without a scope", "atta:users.read", "", false, false},
		{"an unscoped grant never satisfies a scoped requirement", "atta:jobs.retry.selected", "1", false, false},
		{"an unscoped grant never satisfies all", "atta:jobs.retry.all", "", false, false},
		{"a requirement of a permission not granted", "atta:jobs.cancel", "", false, false},
		{"a different domain with the same action", "atta:teams.edit.selected", "12", false, false},
		{"the resource of another domain's grant", "atta:teams.edit.selected", "9", false, true},
		// own: the resources the caller owns, said by the service at the check, never by the grant.
		{"own answers a list scope when the caller owns the resource", "atta:users.edit.selected", "5", true, true},
		{"own answers any list name", "atta:users.edit.teams", "5", true, true},
		{"own answers its own scope", "atta:users.edit.own", "5", true, true},
		{"not owned is refused", "atta:users.edit.selected", "5", false, false},
		{"not owned is refused under any name", "atta:users.edit.teams", "5", false, false},
		{"not owned is refused under own", "atta:users.edit.own", "5", false, false},
		{"own never satisfies all", "atta:users.edit.all", "", true, false},
		{"own never satisfies the unscoped permission", "atta:users.edit", "", true, false},
		{"own of another action", "atta:users.write.selected", "5", true, false},
		{"owned changes nothing for a list grant", "atta:agents.edit.selected", "8", true, false},
		{"owned changes nothing for an unscoped grant", "atta:jobs.retry", "", true, true},
		{"all satisfies own whether owned or not", "atta:agents.read.own", "5", false, true},
		{"a list never answers an own requirement", "atta:agents.edit.own", "12", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := mustRequirement(t, tt.givePerm, tt.giveResource).Owned(tt.giveOwned)
			if got := permissions.Allows(set, req); got != tt.want {
				t.Errorf("Allows(%q, %q, owned %v) = %v, want %v", tt.givePerm, tt.giveResource, tt.giveOwned, got, tt.want)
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

// allowsOn is Allows on a requirement of one resource, owned or not.
func allowsOn(t testing.TB, set permissions.Set, permission, resource string, owned bool) bool {
	t.Helper()
	return permissions.Allows(set, mustRequirement(t, permission, resource).Owned(owned))
}

func deniesOn(t testing.TB, set permissions.Set, permission, resource string, owned bool) bool {
	t.Helper()
	return permissions.Denies(set, mustRequirement(t, permission, resource).Owned(owned))
}

// A denial always wins: for each shape of denial, a set that holds every grant that could satisfy the
// requirement still refuses it, owned or not.
func TestAllows_DenialWins(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveSet  string
		givePerm string
		giveRes  string
	}{
		{"a denial without a scope", `["atta:agents.edit",{"permission":"atta:agents.edit","deny":true}]`, "atta:agents.edit", ""},
		{"a denial of all against the grant of all", `["atta:agents.edit.all",{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.all", ""},
		{"a denial of all against all, a list and own", `["atta:agents.edit.all","atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["12"]},{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.selected", "12"},
		{"a denial of all, every list name", `["atta:agents.edit.all",{"permission":"atta:agents.edit.teams","resources":["12"]},{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.teams", "12"},
		{"a denial of all, own requirement", `["atta:agents.edit.all","atta:agents.edit.own",{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.own", "12"},
		{"a denial of the resource against all", `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12"},
		{"a denial of the resource against the list that holds it", `[{"permission":"atta:agents.edit.selected","resources":["12","7"]},{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12"},
		{"a denial of the resource against own", `["atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12"},
		{"a denial of the resource under another name", `["atta:agents.edit.all",{"permission":"atta:agents.edit.teams","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12"},
		{"a denial of the resource under another name, own requirement", `["atta:agents.edit.own",{"permission":"atta:agents.edit.teams","resources":["12"],"deny":true}]`, "atta:agents.edit.own", "12"},
		{"every grant and every denial at once", `["atta:agents.edit.all","atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["12"]},{"permission":"atta:agents.edit.all","deny":true},{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set := mustSet(t, tt.giveSet)
			for _, owned := range []bool{false, true} {
				if allowsOn(t, set, tt.givePerm, tt.giveRes, owned) {
					t.Errorf("Allows(%q on %q, owned %v) = true despite the denial", tt.givePerm, tt.giveRes, owned)
				}
				if !deniesOn(t, set, tt.givePerm, tt.giveRes, owned) {
					t.Errorf("Denies(%q on %q, owned %v) = false, want true", tt.givePerm, tt.giveRes, owned)
				}
			}
		})
	}
}

// A denial of resources refuses the requirement of scope all, which asks for every resource, even
// where nothing denies the others: "all except these" is not all.
func TestAllows_ADenialOfResourcesRefusesScopeAll(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`)
	if allowsOn(t, set, "atta:agents.edit.all", "", false) {
		t.Error("Allows(all) = true with a denial of resources of the permission")
	}
	if !deniesOn(t, set, "atta:agents.edit.all", "", false) {
		t.Error("Denies(all) = false with a denial of resources of the permission")
	}
	// The other resources are still allowed: the denial takes only what it names.
	if !allowsOn(t, set, "atta:agents.edit.selected", "7", false) || !allowsOn(t, set, "atta:agents.edit.teams", "7", false) {
		t.Error("a denial of resource 12 refuses resource 7")
	}
}

func TestAllows_ADenialTouchesNothingElse(t *testing.T) {
	t.Parallel()
	grants := `"atta:agents.edit","atta:agents.edit.all","atta:agents.read.all","godeye:agents.edit.all","atta:jobs.retry"`
	tests := []struct {
		name     string
		giveDeny string
		stay     []string // requirements, "permission resource", that the denial does not touch
	}{
		{"all of one action", `{"permission":"atta:agents.edit.all","deny":true}`,
			[]string{"atta:agents.edit ", "atta:agents.read.selected 12", "godeye:agents.edit.selected 12", "atta:jobs.retry "}},
		{"resources of one action", `{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}`,
			[]string{"atta:agents.edit ", "atta:agents.edit.selected 7", "atta:agents.read.selected 12", "godeye:agents.edit.selected 12", "atta:jobs.retry "}},
		{"the permission without a scope", `{"permission":"atta:agents.edit","deny":true}`,
			[]string{"atta:agents.edit.all ", "atta:agents.edit.selected 12", "atta:agents.read.selected 12", "godeye:agents.edit.selected 12"}},
		{"another service", `{"permission":"godeye:agents.edit.all","deny":true}`,
			[]string{"atta:agents.edit ", "atta:agents.edit.all ", "atta:agents.edit.selected 12", "atta:agents.edit.own 12"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set := mustSet(t, `[`+grants+`,`+tt.giveDeny+`]`)
			for _, want := range tt.stay {
				perm, resource, _ := strings.Cut(want, " ")
				for _, owned := range []bool{false, true} {
					req := mustRequirement(t, perm, resource).Owned(owned)
					if permissions.Denies(set, req) {
						t.Errorf("Denies(%q on %q, owned %v) = true, the denial touches nothing of it", perm, resource, owned)
					}
					// The all grant answers every one of them, so a requirement that is not denied is allowed.
					if !permissions.Allows(set, req) {
						t.Errorf("Allows(%q on %q, owned %v) = false, nothing denies it and a grant satisfies it", perm, resource, owned)
					}
				}
			}
		})
	}
}

// TestDenies is the first column of the design table: what a set denies, said alone.
func TestDenies(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveSet  string
		givePerm string
		giveRes  string
		want     bool
	}{
		{"an empty set", `[]`, "atta:jobs.retry", "", false},
		{"grants only", `["atta:jobs.retry","atta:agents.edit.all"]`, "atta:agents.edit.selected", "12", false},
		{"a denial of the exact text", `[{"permission":"atta:jobs.retry","deny":true}]`, "atta:jobs.retry", "", true},
		{"a denial and a grant of one text", `["atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]`, "atta:jobs.retry", "", true},
		{"another action", `[{"permission":"atta:jobs.retry","deny":true}]`, "atta:jobs.cancel", "", false},
		{"another service", `[{"permission":"atta:jobs.retry","deny":true}]`, "godeye:jobs.retry", "", false},
		{"the unscoped denial is not the all permission", `[{"permission":"atta:jobs.retry","deny":true}]`, "atta:jobs.retry.all", "", false},
		{"all denies all", `[{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.all", "", true},
		{"all denies a list", `[{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.selected", "12", true},
		{"all denies own", `[{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit.own", "12", true},
		{"all does not deny the unscoped permission", `[{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.edit", "", false},
		{"all does not deny another action", `[{"permission":"atta:agents.edit.all","deny":true}]`, "atta:agents.read.selected", "12", false},
		{"unscoped does not deny a list", `[{"permission":"atta:agents.edit","deny":true}]`, "atta:agents.edit.selected", "12", false},
		{"resources deny the listed one", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "12", true},
		{"resources do not deny another", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.selected", "7", false},
		{"resources deny under another list name", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.teams", "12", true},
		{"resources deny under own", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.own", "12", true},
		{"resources deny scope all", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit.all", "", true},
		{"resources do not deny the unscoped permission", `[{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true}]`, "atta:agents.edit", "", false},
		{"IDs are compared as exact text", `[{"permission":"atta:agents.edit.selected","resources":["abc"],"deny":true}]`, "atta:agents.edit.selected", "ABC", false},
		{"a grant of resources is no denial", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit.selected", "12", false},
		{"the join of two list names", `[{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true},{"permission":"atta:agents.edit.teams","resources":["7"],"deny":true}]`, "atta:agents.edit.own", "7", true},
		{"the join of two list names, the first one", `[{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true},{"permission":"atta:agents.edit.teams","resources":["7"],"deny":true}]`, "atta:agents.edit.own", "1", true},
		{"the join of two list names, another ID", `[{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true},{"permission":"atta:agents.edit.teams","resources":["7"],"deny":true}]`, "atta:agents.edit.own", "3", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set := mustSet(t, tt.giveSet)
			for _, owned := range []bool{false, true} {
				if got := deniesOn(t, set, tt.givePerm, tt.giveRes, owned); got != tt.want {
					t.Errorf("Denies(%q on %q, owned %v) = %v, want %v", tt.givePerm, tt.giveRes, owned, got, tt.want)
				}
				if tt.want && allowsOn(t, set, tt.givePerm, tt.giveRes, owned) {
					t.Errorf("Denies is true but Allows(%q on %q, owned %v) is too", tt.givePerm, tt.giveRes, owned)
				}
			}
		})
	}

	t.Run("a requirement nothing can satisfy is denied, on any set", func(t *testing.T) {
		t.Parallel()
		sets := []permissions.Set{{}, mustSet(t, `[]`), mustSet(t, `["atta:agents.edit.all","atta:agents.edit.own"]`)}
		for _, set := range sets {
			if !permissions.Denies(set, permissions.Requirement{}) {
				t.Error("Denies(zero Requirement) = false")
			}
			for _, text := range []string{"atta:agents.edit.selected", "atta:agents.edit.own"} {
				if !permissions.Denies(set, permissions.MustRequire(text)) {
					t.Errorf("Denies(MustRequire(%q), no resource) = false", text)
				}
			}
			// One that something can satisfy is not denied by a set without denials.
			if permissions.Denies(set, permissions.MustRequire("atta:agents.edit.all")) || permissions.Denies(set, permissions.MustRequire("atta:jobs.retry")) {
				t.Error("Denies is true for a requirement of a set without denials")
			}
		}
	})
}

func TestRequirement_Owned(t *testing.T) {
	t.Parallel()
	base := permissions.MustRequire("atta:agents.edit.selected")
	on12, err := base.On("12")
	if err != nil {
		t.Fatal(err)
	}
	if on12.IsOwned() {
		t.Error("a requirement is owned before Owned is called")
	}
	owned := on12.Owned(true)
	if !owned.IsOwned() || on12.IsOwned() {
		t.Errorf("Owned(true): IsOwned = %v, the receiver is %v, want true, false", owned.IsOwned(), on12.IsOwned())
	}
	if owned.Owned(false).IsOwned() {
		t.Error("Owned(false) after Owned(true) is still owned")
	}
	if owned.Resource() != "12" || owned.Permission() != "atta:agents.edit.selected" {
		t.Errorf("Owned changed the requirement: %q on %q", owned.Permission(), owned.Resource())
	}

	// Without a resource there is nothing to own: the requirement is returned as it is, so a constant
	// cannot be made owned.
	for _, r := range []permissions.Requirement{base, permissions.MustRequire("atta:jobs.retry"), permissions.MustRequire("atta:agents.edit.all"), {}} {
		if r.Owned(true).IsOwned() {
			t.Errorf("Owned(true) on %q without a resource made it owned", r.Permission())
		}
	}

	// On returns a requirement that is not owned, whatever the receiver was.
	set := mustSet(t, `["atta:agents.edit.own"]`)
	r, _ := base.On("1")
	r = r.Owned(true)
	if !permissions.Allows(set, r) {
		t.Fatal("the owned requirement is refused by an own grant")
	}
	r, err = r.On("2")
	if err != nil {
		t.Fatal(err)
	}
	if r.IsOwned() || permissions.Allows(set, r) {
		t.Errorf("r.On(2) after Owned(true): IsOwned = %v, Allows = %v, want false, false", r.IsOwned(), permissions.Allows(set, r))
	}
	// Owned(true) only adds: with no own grant it changes nothing.
	listed := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`)
	for _, resource := range []string{"12", "8"} {
		req, _ := base.On(resource)
		if permissions.Allows(listed, req) != permissions.Allows(listed, req.Owned(true)) {
			t.Errorf("Owned(true) changed the answer on resource %s of a set with no own grant", resource)
		}
	}
}

func TestRequirement_OwnNeedsAResource(t *testing.T) {
	t.Parallel()
	// own is a resource scope: it needs the resource the call acts on, as a list does.
	_, err := permissions.NewRequirement("atta:agents.edit.own", "")
	wantFault(t, err, permissions.ErrInvalidRequirement, "Scope needs a resource", map[string]string{"permission": "atta:agents.edit.own"})
	_, err = permissions.NewRequirement("atta:agents.edit.own", "*")
	wantFault(t, err, permissions.ErrInvalidRequirement, "Invalid resource", nil)
	if _, err := permissions.NewRequirement("atta:agents.edit.own", "12"); err != nil {
		t.Errorf("NewRequirement(own, 12) error = %v", err)
	}
	set := mustSet(t, `["atta:agents.edit.own","atta:agents.edit.all"]`)
	if permissions.Allows(set, permissions.MustRequire("atta:agents.edit.own")) {
		t.Error("MustRequire of an own text, with no resource, is allowed")
	}
}

func TestSet_CanHonoursDenials(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[
		"atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true},
		"atta:jobs.cancel",
		"atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["12"],"deny":true},
		"atta:users.read.all",{"permission":"atta:users.read.all","deny":true},
		"atta:teams.edit",{"permission":"atta:teams.edit.all","deny":true}
	]`)
	for text, want := range map[string]bool{
		"atta:jobs.retry":           false, // denied
		"atta:jobs.cancel":          true,
		"atta:agents.edit.all":      false, // a denial of resources refuses scope all
		"atta:users.read.all":       false,
		"atta:teams.edit":           true,  // the denial of the all permission is another permission
		"atta:agents.edit.own":      false, // a text of a resource scope never has a resource
		"atta:agents.edit.selected": false,
	} {
		if got := set.Can(text); got != want {
			t.Errorf("Can(%q) = %v, want %v", text, got, want)
		}
	}
}

// Not parallel: testing.AllocsPerRun panics in a parallel test.
func TestAllows_WithDenialsAndOwnDoesNotAllocate(t *testing.T) {
	set := mustSet(t, `[
		"atta:jobs.retry",
		{"permission":"atta:jobs.cancel","deny":true},
		"atta:users.read.all",
		"atta:agents.edit.own",
		{"permission":"atta:agents.edit.selected","resources":["12","7","100"]},
		{"permission":"atta:agents.edit.selected","resources":["7"],"deny":true},
		{"permission":"atta:agents.edit.teams","resources":["8","9"],"deny":true},
		{"permission":"atta:users.read.selected","resources":["66"],"deny":true},
		{"permission":"atta:teams.edit.all","deny":true}
	]`)
	base := permissions.MustRequire("atta:agents.edit.selected")
	on := func(r permissions.Requirement, resource string) permissions.Requirement {
		got, err := r.On(resource)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	tests := []struct {
		name    string
		giveReq permissions.Requirement
	}{
		{"unscoped hit", mustRequirement(t, "atta:jobs.retry", "")},
		{"unscoped denied", mustRequirement(t, "atta:jobs.cancel", "")},
		{"all refused by a denial of resources", mustRequirement(t, "atta:users.read.all", "")},
		{"listed hit", mustRequirement(t, "atta:agents.edit.selected", "12")},
		{"listed and denied", mustRequirement(t, "atta:agents.edit.selected", "7")},
		{"denied under another name", mustRequirement(t, "atta:agents.edit.selected", "8")},
		{"own owned", mustRequirement(t, "atta:agents.edit.selected", "5").Owned(true)},
		{"own not owned", mustRequirement(t, "atta:agents.edit.selected", "5")},
		{"own owned and denied", mustRequirement(t, "atta:agents.edit.selected", "9").Owned(true)},
		{"own requirement owned", mustRequirement(t, "atta:agents.edit.own", "5").Owned(true)},
		{"all denied wholly", mustRequirement(t, "atta:teams.edit.all", "")},
		{"On then Owned", on(base, "5").Owned(true)},
		{"zero requirement", permissions.Requirement{}},
	}
	for _, tt := range tests {
		if n := testing.AllocsPerRun(100, func() { permissions.Allows(set, tt.giveReq) }); n != 0 {
			t.Errorf("Allows (%s) allocates %v times per call, want 0", tt.name, n)
		}
		if n := testing.AllocsPerRun(100, func() { permissions.Denies(set, tt.giveReq) }); n != 0 {
			t.Errorf("Denies (%s) allocates %v times per call, want 0", tt.name, n)
		}
	}
	if n := testing.AllocsPerRun(100, func() { _ = on(base, "5").Owned(true) }); n != 0 {
		t.Errorf("On followed by Owned allocates %v times per call, want 0", n)
	}
	for _, text := range []string{"atta:jobs.retry", "atta:jobs.cancel", "atta:users.read.all", "atta:agents.edit.own", "atta:teams.edit.all"} {
		if n := testing.AllocsPerRun(100, func() { set.Can(text) }); n != 0 {
			t.Errorf("Can(%q) allocates %v times per call, want 0", text, n)
		}
	}
	var zero permissions.Set
	if n := testing.AllocsPerRun(100, func() { permissions.Denies(zero, tests[0].giveReq) }); n != 0 {
		t.Errorf("Denies on the zero Set allocates %v times per call, want 0", n)
	}
}

// NewRequirement allocates once, as it did before the all and own texts were kept: the two are built in
// one string.
func TestNewRequirement_AllocatesOnce(t *testing.T) {
	for _, text := range []string{"atta:agents.edit.selected", "atta:agents.edit.own"} {
		if n := testing.AllocsPerRun(100, func() { _, _ = permissions.NewRequirement(text, "12") }); n > 1 {
			t.Errorf("NewRequirement(%q) allocates %v times, want at most 1", text, n)
		}
	}
	if n := testing.AllocsPerRun(100, func() { permissions.MustRequire("atta:agents.edit.selected") }); n > 1 {
		t.Errorf("MustRequire allocates %v times, want at most 1", n)
	}
}
