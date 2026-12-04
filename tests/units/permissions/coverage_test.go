package permissions_test

import (
	"reflect"
	"strings"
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
		{"all covers own", "atta:users.read.own", permissions.ExtentAll, nil},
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

// One case per row of the design's table of Coverage, plus the cases of the vectors that differ in kind.
func TestSet_Coverage_EveryExtent(t *testing.T) {
	t.Parallel()
	const (
		read = "atta:agents.read.selected"
		own  = "atta:agents.read.own"
	)
	sel := func(ids string) string {
		return `{"permission":"atta:agents.read.selected","resources":[` + ids + `]}`
	}
	denySel := func(ids string) string {
		return `{"permission":"atta:agents.read.selected","resources":[` + ids + `],"deny":true}`
	}
	denyTeams := func(ids string) string {
		return `{"permission":"atta:agents.read.teams","resources":[` + ids + `],"deny":true}`
	}
	const (
		all     = `"atta:agents.read.all"`
		ownGr   = `"atta:agents.read.own"`
		denyAll = `{"permission":"atta:agents.read.all","deny":true}`
	)
	tests := []struct {
		name       string
		giveSet    string
		givePerm   string
		wantExtent permissions.Extent
		wantListed []string
		wantExcept []string
	}{
		{"nothing", `[]`, read, permissions.ExtentNone, nil, nil},
		{"a denial of all empties everything", `[` + all + `,` + ownGr + `,` + sel(`"1"`) + `,` + denyAll + `]`, read, permissions.ExtentNone, nil, nil},
		{"W with nothing else", `[` + denyAll + `]`, read, permissions.ExtentNone, nil, nil},
		{"some", `[` + sel(`"7","12"`) + `]`, read, permissions.ExtentSome, []string{"12", "7"}, nil},
		{"all", `[` + all + `]`, read, permissions.ExtentAll, nil, nil},
		{"all beats own and a list", `[` + all + `,` + ownGr + `,` + sel(`"1"`) + `]`, read, permissions.ExtentAll, nil, nil},
		{"all except", `[` + all + `,` + denySel(`"12","7"`) + `]`, read, permissions.ExtentAllExcept, nil, []string{"12", "7"}},
		{"all except, under another list name", `[` + all + `,` + denyTeams(`"7"`) + `]`, read, permissions.ExtentAllExcept, nil, []string{"7"}},
		{"all except, the join of two list names", `[` + all + `,` + denySel(`"12"`) + `,` + denyTeams(`"7","12","1"`) + `]`, read, permissions.ExtentAllExcept, nil, []string{"1", "12", "7"}},
		{"all except, asked over own", `[` + all + `,` + denySel(`"12"`) + `]`, own, permissions.ExtentAllExcept, nil, []string{"12"}},
		{"all except holds the IDs of a grant it denies", `[` + all + `,` + ownGr + `,` + sel(`"1"`) + `,` + denySel(`"1"`) + `]`, read, permissions.ExtentAllExcept, nil, []string{"1"}},
		{"own", `[` + ownGr + `]`, read, permissions.ExtentOwn, nil, nil},
		{"own, asked over own", `[` + ownGr + `]`, own, permissions.ExtentOwn, nil, nil},
		{"own, asked over another list name", `[` + ownGr + `]`, "atta:agents.read.teams", permissions.ExtentOwn, nil, nil},
		{"own with a list of another name", `[` + ownGr + `,{"permission":"atta:agents.read.teams","resources":["1"]}]`, read, permissions.ExtentOwn, nil, nil},
		{"own with a list, asked over own", `[` + ownGr + `,` + sel(`"7","12"`) + `]`, own, permissions.ExtentOwn, nil, nil},
		{"own except", `[` + ownGr + `,` + denySel(`"2"`) + `]`, read, permissions.ExtentOwnExcept, nil, []string{"2"}},
		{"own except, asked over own", `[` + ownGr + `,` + denySel(`"2"`) + `]`, own, permissions.ExtentOwnExcept, nil, []string{"2"}},
		{"own except, the list is emptied by the denial", `[` + ownGr + `,` + sel(`"2"`) + `,` + denySel(`"2"`) + `]`, read, permissions.ExtentOwnExcept, nil, []string{"2"}},
		{"own except, a list asked over own", `[` + ownGr + `,` + sel(`"1","2"`) + `,` + denySel(`"2"`) + `]`, own, permissions.ExtentOwnExcept, nil, []string{"2"}},
		{"some or own", `[` + ownGr + `,` + sel(`"7","12"`) + `]`, read, permissions.ExtentSomeOrOwn, []string{"12", "7"}, nil},
		{"some or own except", `[` + ownGr + `,` + sel(`"1","2"`) + `,` + denySel(`"9","2"`) + `]`, read, permissions.ExtentSomeOrOwnExcept, []string{"1"}, []string{"2", "9"}},
		{"some except an ID the denial removes", `[` + sel(`"1","2","3"`) + `,` + denySel(`"2"`) + `]`, read, permissions.ExtentSome, []string{"1", "3"}, nil},
		{"some, a denial under another name removes the ID", `[` + sel(`"1","2","3"`) + `,` + denyTeams(`"2","9"`) + `]`, read, permissions.ExtentSome, []string{"1", "3"}, nil},
		{"a list the denials empty is none", `[` + sel(`"2"`) + `,` + denySel(`"2"`) + `]`, read, permissions.ExtentNone, nil, nil},
		{"a list a larger denial empties is none", `[` + sel(`"1","2"`) + `,` + denySel(`"1","2","3"`) + `]`, read, permissions.ExtentNone, nil, nil},
		{"a denial and nothing granted is none", `[` + denySel(`"2"`) + `]`, read, permissions.ExtentNone, nil, nil},
		{"own over lists alone is none", `[` + sel(`"1"`) + `]`, own, permissions.ExtentNone, nil, nil},
		{"all asked over a list that is all", `[` + all + `]`, "atta:agents.read.all", permissions.ExtentNone, nil, nil},
		{"the unscoped text", `[` + all + `]`, "atta:agents.read", permissions.ExtentNone, nil, nil},
		{"a wildcard", `[` + all + `]`, "atta:agents.read.*", permissions.ExtentNone, nil, nil},
		{"another service", `[{"permission":"godeye:agents.read.own"}]`, read, permissions.ExtentNone, nil, nil},
		{"another action", `["atta:agents.edit.own"]`, read, permissions.ExtentNone, nil, nil},
		{"a denial of another service does not touch it", `[` + all + `,{"permission":"godeye:agents.read.all","deny":true}]`, read, permissions.ExtentAll, nil, nil},
		{"a denial of the unscoped permission does not touch it", `[` + all + `,{"permission":"atta:agents.read","deny":true}]`, read, permissions.ExtentAll, nil, nil},
		{"a denial of another action does not touch it", `[` + all + `,{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true}]`, read, permissions.ExtentAll, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := mustSet(t, tt.giveSet).Coverage(tt.givePerm)
			if c.Extent() != tt.wantExtent {
				t.Fatalf("Coverage(%q).Extent() = %v, want %v", tt.givePerm, c.Extent(), tt.wantExtent)
			}
			if got := c.Resources(); !reflect.DeepEqual(got, tt.wantListed) {
				t.Errorf("Resources() = %#v, want %#v", got, tt.wantListed)
			}
			if got := c.Except(); !reflect.DeepEqual(got, tt.wantExcept) {
				t.Errorf("Except() = %#v, want %#v", got, tt.wantExcept)
			}
		})
	}
}

func TestSet_Coverage_AllHasNoResources(t *testing.T) {
	t.Parallel()
	// The set lists resources under the list scope too, and scope all still wins: the list is nil,
	// not a list a handler could filter by.
	set := mustSet(t, `[{"permission":"atta:users.read.selected","resources":["1","2"]},"atta:users.read.all"]`)
	c := set.Coverage("atta:users.read.selected")
	if c.Extent() != permissions.ExtentAll || c.Resources() != nil || c.Except() != nil {
		t.Errorf("Coverage = %v, %#v, %#v, want all, nil, nil", c.Extent(), c.Resources(), c.Except())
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

func TestCoverage_ExceptIsACopy(t *testing.T) {
	t.Parallel()
	// One denial: the index shares its list with the set, so a caller that wrote to Except would write
	// to the set's own array. Two list names: the index holds a list of its own. Both are copied.
	for name, doc := range map[string]string{
		"one list name": `["atta:agents.read.all",{"permission":"atta:agents.read.selected","resources":["1","2"],"deny":true}]`,
		"two list names": `["atta:agents.read.all",{"permission":"atta:agents.read.selected","resources":["1"],"deny":true},
			{"permission":"atta:agents.read.teams","resources":["2"],"deny":true}]`,
	} {
		set := mustSet(t, doc)
		c := set.Coverage("atta:agents.read.selected")
		c.Except()[0] = "changed"
		if again := c.Except(); again[0] != "1" {
			t.Errorf("%s: Except changed the coverage: %q", name, again)
		}
		if again := set.Coverage("atta:agents.read.selected").Except(); again[0] != "1" {
			t.Errorf("%s: Except changed the set: %q", name, again)
		}
		req := mustRequirement(t, "atta:agents.read.selected", "1")
		if !permissions.Denies(set, req) {
			t.Errorf("%s: Denies(1) = false after a caller wrote to Except", name)
		}
	}
}

func TestCoverage_Covers(t *testing.T) {
	t.Parallel()
	// Each extent, with a listed resource (1), a denied one (2), a stranger's (9) and an owned one.
	tests := []struct {
		name     string
		giveSet  string
		givePerm string
		want     map[string]bool // "resource owned" -> covered
	}{
		{"none", `[]`, "atta:a.b.selected", map[string]bool{"1 false": false, "1 true": false, "9 true": false}},
		{"some", `[{"permission":"atta:a.b.selected","resources":["1"]}]`, "atta:a.b.selected",
			map[string]bool{"1 false": true, "1 true": true, "9 false": false, "9 true": false}},
		{"all", `["atta:a.b.all"]`, "atta:a.b.selected",
			map[string]bool{"1 false": true, "9 false": true, "9 true": true}},
		{"own", `["atta:a.b.own"]`, "atta:a.b.selected",
			map[string]bool{"1 false": false, "1 true": true, "9 true": true, "9 false": false}},
		{"some or own", `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["1"]}]`, "atta:a.b.selected",
			map[string]bool{"1 false": true, "9 false": false, "9 true": true}},
		{"own except", `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`, "atta:a.b.selected",
			map[string]bool{"2 true": false, "2 false": false, "9 true": true, "9 false": false}},
		{"some or own except", `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["1","2"]},{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`, "atta:a.b.selected",
			map[string]bool{"1 false": true, "2 false": false, "2 true": false, "9 true": true, "9 false": false}},
		{"all except", `["atta:a.b.all",{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`, "atta:a.b.selected",
			map[string]bool{"1 false": true, "2 false": false, "2 true": false, "9 true": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			set := mustSet(t, tt.giveSet)
			c := set.Coverage(tt.givePerm)
			for key, want := range tt.want {
				var resource string
				var owned bool
				for i := range key {
					if key[i] == ' ' {
						resource, owned = key[:i], key[i+1:] == "true"
					}
				}
				if got := c.Covers(resource, owned); got != want {
					t.Errorf("%s: Covers(%q, owned %v) = %v, want %v", c.Extent(), resource, owned, got, want)
				}
				// Covers is Allows for the requirement the coverage was asked with.
				if allows := allowsOn(t, set, tt.givePerm, resource, owned); allows != want {
					t.Errorf("%s: Allows(%q on %q, owned %v) = %v, want %v", c.Extent(), tt.givePerm, resource, owned, allows, want)
				}
			}
		})
	}
}

// A string the resource rule refuses is no resource: there is no requirement on it (On fails and Allows
// of what it returns is false), so Covers is false whatever the extent and the ownership, and it is Allows
// for every string. Review round 3, N2.
func TestCoverage_CoversRefusesWhatIsNotAResource(t *testing.T) {
	t.Parallel()
	sets := map[string]string{
		"all":         `["atta:a.b.all"]`,
		"own":         `["atta:a.b.own"]`,
		"all except":  `["atta:a.b.all",{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`,
		"own except":  `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`,
		"some or own": `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["1"]}]`,
	}
	notResources := []string{"", "urn:x:1", "a b", "7/8", "é", "a\x00", strings.Repeat("a", 65)}
	edit := permissions.MustRequire("atta:a.b.selected")
	for name, document := range sets {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			set := mustSet(t, document)
			c := set.Coverage("atta:a.b.selected")
			for _, r := range notResources {
				onR, err := edit.On(r)
				if err == nil {
					t.Fatalf("On(%q) accepted it, the test needs a string that is not a resource", r)
				}
				for _, owned := range []bool{false, true} {
					want := permissions.Allows(set, onR.Owned(owned))
					if got := c.Covers(r, owned); got != want || got {
						t.Errorf("%s: Covers(%q, owned %v) = %v, want %v (Allows of what On returned)", c.Extent(), r, owned, got, want)
					}
				}
			}
		})
	}
}

// Not parallel: testing.AllocsPerRun panics in a parallel test.
func TestCoverage_CoversDoesNotAllocate(t *testing.T) {
	set := mustSet(t, `["atta:a.b.own",{"permission":"atta:a.b.selected","resources":["1","3"]},{"permission":"atta:a.b.selected","resources":["2"],"deny":true}]`)
	c := set.Coverage("atta:a.b.selected")
	if c.Extent() != permissions.ExtentSomeOrOwnExcept {
		t.Fatalf("extent = %v", c.Extent())
	}
	if n := testing.AllocsPerRun(100, func() {
		c.Covers("1", false)
		c.Covers("2", true)
		c.Covers("9", true)
		c.Covers("urn:x:1", true) // refused by the resource rule
		c.Covers("", true)
	}); n != 0 {
		t.Errorf("Covers allocates %v times per call, want 0", n)
	}
}

func TestCoverage_ZeroValue(t *testing.T) {
	t.Parallel()
	var c permissions.Coverage
	if c.Extent() != permissions.ExtentNone || c.Resources() != nil || c.Except() != nil || c.Covers("1", true) {
		t.Errorf("zero Coverage = %v, %#v, %#v, covers 1: %v, want none, nil, nil, false", c.Extent(), c.Resources(), c.Except(), c.Covers("1", true))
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
		{permissions.ExtentOwn, "own"},
		{permissions.ExtentSomeOrOwn, "some or own"},
		{permissions.ExtentOwnExcept, "own except"},
		{permissions.ExtentSomeOrOwnExcept, "some or own except"},
		{permissions.ExtentAllExcept, "all except"},
		{permissions.Extent(8), "none"},
		{permissions.Extent(255), "none"},
	} {
		if got := tt.give.String(); got != tt.want {
			t.Errorf("Extent(%d).String() = %q, want %q", tt.give, got, tt.want)
		}
	}
	// The three values of round 2 keep their numbers.
	if permissions.ExtentNone != 0 || permissions.ExtentSome != 1 || permissions.ExtentAll != 2 {
		t.Errorf("round 2's extents moved: %d %d %d", permissions.ExtentNone, permissions.ExtentSome, permissions.ExtentAll)
	}
}

func TestSet_Denied(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		giveSet       string
		givePerm      string
		wantAll       bool
		wantResources []string
	}{
		{"a set that denies an ID and grants nothing", `[{"permission":"atta:agents.read.selected","resources":["12"],"deny":true}]`, "atta:agents.read.selected", false, []string{"12"}},
		{"the same asked under another list name", `[{"permission":"atta:agents.read.selected","resources":["12"],"deny":true}]`, "atta:agents.read.teams", false, []string{"12"}},
		{"the same asked under own", `[{"permission":"atta:agents.read.selected","resources":["12"],"deny":true}]`, "atta:agents.read.own", false, []string{"12"}},
		{"the same asked under all", `[{"permission":"atta:agents.read.selected","resources":["12"],"deny":true}]`, "atta:agents.read.all", false, []string{"12"}},
		{"the join over two list names", `[{"permission":"atta:agents.read.selected","resources":["12"],"deny":true},{"permission":"atta:agents.read.teams","resources":["7","12","1"],"deny":true}]`, "atta:agents.read.selected", false, []string{"1", "12", "7"}},
		{"three list names", `[{"permission":"atta:a.b.x","resources":["3"],"deny":true},{"permission":"atta:a.b.y","resources":["1"],"deny":true},{"permission":"atta:a.b.z","resources":["2","3"],"deny":true}]`, "atta:a.b.own", false, []string{"1", "2", "3"}},
		{"the whole permission", `[{"permission":"atta:agents.read.all","deny":true}]`, "atta:agents.read.selected", true, nil},
		{"the whole permission beside a denial of resources", `[{"permission":"atta:agents.read.all","deny":true},{"permission":"atta:agents.read.selected","resources":["1"],"deny":true}]`, "atta:agents.read.selected", true, nil},
		{"the whole permission, asked as all", `[{"permission":"atta:agents.read.all","deny":true}]`, "atta:agents.read.all", true, nil},
		{"a permission without a scope", `[{"permission":"atta:agents.read","deny":true}]`, "atta:agents.read", true, nil},
		{"a permission without a scope, not denied", `[{"permission":"atta:agents.read.all","deny":true}]`, "atta:agents.read", false, nil},
		{"a denial without a scope does not touch the scopes", `[{"permission":"atta:agents.read","deny":true}]`, "atta:agents.read.selected", false, nil},
		{"another service", `[{"permission":"godeye:agents.read.selected","resources":["1"],"deny":true}]`, "atta:agents.read.selected", false, nil},
		{"another action", `[{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true}]`, "atta:agents.read.selected", false, nil},
		{"grants only", `["atta:agents.read.all","atta:agents.read.own",{"permission":"atta:agents.read.selected","resources":["1"]}]`, "atta:agents.read.selected", false, nil},
		{"an invalid text", `["atta:agents.read.all"]`, "atta:agents.read.*", true, nil},
		{"the empty text", `[]`, "", true, nil},
		{"a text with too many segments", `[]`, "atta:a.b.c.d", true, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := mustSet(t, tt.giveSet).Denied(tt.givePerm)
			if d.All() != tt.wantAll {
				t.Errorf("Denied(%q).All() = %v, want %v", tt.givePerm, d.All(), tt.wantAll)
			}
			if got := d.Resources(); !reflect.DeepEqual(got, tt.wantResources) {
				t.Errorf("Denied(%q).Resources() = %#v, want %#v", tt.givePerm, got, tt.wantResources)
			}
			for _, r := range tt.wantResources {
				if !d.Covers(r) {
					t.Errorf("Denied(%q).Covers(%q) = false", tt.givePerm, r)
				}
			}
			if d.Covers("zz-not-denied") != tt.wantAll {
				t.Errorf("Denied(%q).Covers(a stranger) = %v, want %v", tt.givePerm, d.Covers("zz-not-denied"), tt.wantAll)
			}
		})
	}
}

func TestDenied_ZeroValue(t *testing.T) {
	t.Parallel()
	var d permissions.Denied
	if d.All() || d.Resources() != nil || d.Covers("1") {
		t.Errorf("zero Denied = all %v, %#v, covers 1: %v, want it to deny nothing", d.All(), d.Resources(), d.Covers("1"))
	}
	var zero permissions.Set
	if got := zero.Denied("atta:agents.read.selected"); got.All() || got.Resources() != nil {
		t.Errorf("zero Set Denied = all %v, %#v, want nothing", got.All(), got.Resources())
	}
}

func TestDenied_ResourcesIsACopy(t *testing.T) {
	t.Parallel()
	for name, doc := range map[string]string{
		"one list name": `[{"permission":"atta:agents.read.selected","resources":["1","2"],"deny":true}]`,
		"two list names": `[{"permission":"atta:agents.read.selected","resources":["1"],"deny":true},
			{"permission":"atta:agents.read.teams","resources":["2"],"deny":true}]`,
	} {
		set := mustSet(t, doc)
		d := set.Denied("atta:agents.read.selected")
		d.Resources()[0] = "changed"
		if again := d.Resources(); again[0] != "1" {
			t.Errorf("%s: Resources changed the Denied: %q", name, again)
		}
		if again := set.Denied("atta:agents.read.selected").Resources(); again[0] != "1" {
			t.Errorf("%s: Resources changed the set: %q", name, again)
		}
	}
}

// Not parallel: testing.AllocsPerRun panics in a parallel test.
func TestDenied_CoversDoesNotAllocate(t *testing.T) {
	set := mustSet(t, `[{"permission":"atta:a.b.selected","resources":["1","3"],"deny":true},{"permission":"atta:a.b.teams","resources":["2"],"deny":true}]`)
	d := set.Denied("atta:a.b.selected")
	if n := testing.AllocsPerRun(100, func() { d.Covers("1"); d.Covers("2"); d.Covers("9") }); n != 0 {
		t.Errorf("Denied.Covers allocates %v times per call, want 0", n)
	}
}
