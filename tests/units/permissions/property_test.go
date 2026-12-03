package permissions_test

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// The properties run over sets generated from a small vocabulary, so that grants and requirements
// collide often (the same service, the same permission, the same resource) and a wrong rule shows.
var (
	vocabServices  = []string{"atta", "godeye"}
	vocabNames     = []string{"agents.edit", "agents.read", "jobs.retry", "teams.edit"}
	vocabScopes    = []string{"", "all", "selected", "teams"}
	vocabResources = []string{"1", "2", "7", "12", "abc", "ABC"}
)

// oracleAllows is the design's table written the slowest way, from the public accessors only (it
// never looks at how Set stores anything): a walk over every grant.
func oracleAllows(set permissions.Set, required permissions.Permission, resource string) bool {
	scope := required.Scope()
	for _, g := range set.Grants() {
		have := g.Permission()
		switch {
		case scope == "" || scope == "all":
			if have.String() == required.String() {
				return true
			}
		default:
			if have.Service() == required.Service() && have.Name() == required.Name() && have.Scope() == "all" {
				return true
			}
			if have.String() == required.String() && slices.Contains(g.Resources(), resource) {
				return true
			}
		}
	}
	return false
}

func randomPermissionText(rng *rand.Rand) string {
	text := vocabServices[rng.IntN(len(vocabServices))] + ":" + vocabNames[rng.IntN(len(vocabNames))]
	if scope := vocabScopes[rng.IntN(len(vocabScopes))]; scope != "" {
		text += "." + scope
	}
	return text
}

func randomGrant(t testing.TB, rng *rand.Rand) permissions.Grant {
	t.Helper()
	text := randomPermissionText(rng)
	p, err := permissions.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var resources []string
	if scope := p.Scope(); scope != "" && scope != "all" {
		for n := 1 + rng.IntN(4); n > 0; n-- {
			resources = append(resources, vocabResources[rng.IntN(len(vocabResources))])
		}
	}
	return mustGrant(t, text, resources...)
}

func randomGrants(t testing.TB, rng *rand.Rand, max int) []permissions.Grant {
	t.Helper()
	grants := make([]permissions.Grant, rng.IntN(max+1))
	for i := range grants {
		grants[i] = randomGrant(t, rng)
	}
	return grants
}

func mustNewSet(t testing.TB, grants ...permissions.Grant) permissions.Set {
	t.Helper()
	set, err := permissions.NewSet(grants...)
	if err != nil {
		t.Fatalf("NewSet error = %v", err)
	}
	return set
}

// everyRequirement is every requirement the vocabulary can make.
func everyRequirement(t testing.TB) []permissions.Requirement {
	t.Helper()
	var out []permissions.Requirement
	for _, service := range vocabServices {
		for _, name := range vocabNames {
			for _, scope := range vocabScopes {
				text := service + ":" + name
				if scope != "" {
					text += "." + scope
				}
				if scope == "" || scope == "all" {
					out = append(out, mustRequirement(t, text, ""))
					continue
				}
				for _, resource := range vocabResources {
					out = append(out, mustRequirement(t, text, resource))
				}
			}
		}
	}
	return out
}

func requirementPermission(t testing.TB, r permissions.Requirement) permissions.Permission {
	t.Helper()
	p, err := permissions.Parse(r.Permission())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestProperty_AllowsMatchesTheTable(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		set := mustNewSet(t, randomGrants(t, rng, 8)...)
		for _, req := range reqs {
			want := oracleAllows(set, requirementPermission(t, req), req.Resource())
			if got := permissions.Allows(set, req); got != want {
				t.Fatalf("set %v: Allows(%q on %q) = %v, want %v", describe(set), req.Permission(), req.Resource(), got, want)
			}
		}
	}
}

func TestProperty_EmptyDeniesEverything(t *testing.T) {
	t.Parallel()
	var zero permissions.Set
	empty := mustNewSet(t)
	for _, req := range everyRequirement(t) {
		if permissions.Allows(zero, req) || permissions.Allows(empty, req) {
			t.Fatalf("an empty set allows %q on %q", req.Permission(), req.Resource())
		}
	}
}

func TestProperty_Monotone(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		grants := randomGrants(t, rng, 6)
		small := mustNewSet(t, grants...)
		bigger := mustNewSet(t, append(slices.Clone(grants), randomGrant(t, rng), randomGrant(t, rng))...)
		for _, req := range reqs {
			if permissions.Allows(small, req) && !permissions.Allows(bigger, req) {
				t.Fatalf("adding grants to %v took away %q on %q", describe(small), req.Permission(), req.Resource())
			}
		}
	}
}

func TestProperty_NoWidening(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(5, 6))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		// A set of limited grants only, never one with the scope all or without a scope.
		var grants []permissions.Grant
		for _, g := range randomGrants(t, rng, 8) {
			if s := g.Permission().Scope(); s != "" && s != "all" {
				grants = append(grants, g)
			}
		}
		set := mustNewSet(t, grants...)
		for _, req := range reqs {
			p := requirementPermission(t, req)
			if (p.Scope() == "" || p.Scope() == "all") && permissions.Allows(set, req) {
				t.Fatalf("limited grants %v satisfy %q", describe(set), req.Permission())
			}
		}
	}
}

func TestProperty_ServiceAndScopeIsolation(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 8))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		grants := randomGrants(t, rng, 8)
		set := mustNewSet(t, grants...)
		for _, req := range reqs {
			if !permissions.Allows(set, req) {
				continue
			}
			p := requirementPermission(t, req)
			// Whatever allowed it came from a grant of the same service and the same name.
			found := false
			for _, g := range grants {
				if g.Permission().Service() == p.Service() && g.Permission().Name() == p.Name() {
					found = true
				}
			}
			if !found {
				t.Fatalf("%v allows %q with no grant of its service and name", describe(set), req.Permission())
			}
			// A limited requirement is answered under its own scope name, or by all.
			if s := p.Scope(); s != "" && s != "all" {
				ok := false
				for _, g := range grants {
					gp := g.Permission()
					if gp.Service() == p.Service() && gp.Name() == p.Name() && (gp.Scope() == s || gp.Scope() == "all") {
						ok = true
					}
				}
				if !ok {
					t.Fatalf("%v allows %q with no grant of its scope or of all", describe(set), req.Permission())
				}
			}
		}
	}
}

func TestProperty_CanEqualsAllows(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(9, 10))
	texts := []string{"", "atta:jobs.*", "atta", "atta:jobs", "Atta:jobs.retry", "atta:all.read", "atta:agents.edit.selected.x"}
	for _, service := range vocabServices {
		for _, name := range vocabNames {
			for _, scope := range vocabScopes {
				text := service + ":" + name
				if scope != "" {
					text += "." + scope
				}
				texts = append(texts, text)
			}
		}
	}
	for round := 0; round < 200; round++ {
		set := mustNewSet(t, randomGrants(t, rng, 8)...)
		for _, text := range texts {
			want := false
			if req, err := permissions.NewRequirement(text, ""); err == nil {
				want = permissions.Allows(set, req)
			}
			if got := set.Can(text); got != want {
				t.Fatalf("set %v: Can(%q) = %v, Allows = %v", describe(set), text, got, want)
			}
		}
	}
}

func TestProperty_ResourcesAgreesWithAllows(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(11, 12))
	for round := 0; round < 300; round++ {
		set := mustNewSet(t, randomGrants(t, rng, 8)...)
		for _, service := range vocabServices {
			for _, name := range vocabNames {
				for _, scope := range []string{"selected", "teams"} {
					text := service + ":" + name + "." + scope
					all, resources := set.Resources(text)
					if all && len(resources) != 0 {
						t.Fatalf("Resources(%q) = true with resources %q", text, resources)
					}
					if !slices.IsSorted(resources) {
						t.Fatalf("Resources(%q) = %q, not sorted", text, resources)
					}
					for _, resource := range vocabResources {
						want := all || slices.Contains(resources, resource)
						if got := permissions.Allows(set, mustRequirement(t, text, resource)); got != want {
							t.Fatalf("set %v: Allows(%q on %q) = %v, Resources says %v", describe(set), text, resource, got, want)
						}
					}
				}
			}
		}
	}
}

// Coverage and Allows say the same thing: for every limited text and resource, Allows is true exactly
// when the extent is all, or some and the list holds the resource.
func TestProperty_CoverageAgreesWithAllows(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(11, 12))
	for round := 0; round < 300; round++ {
		set := mustNewSet(t, randomGrants(t, rng, 8)...)
		for _, service := range vocabServices {
			for _, name := range vocabNames {
				for _, scope := range []string{"selected", "teams"} {
					text := service + ":" + name + "." + scope
					c := set.Coverage(text)
					resources := c.Resources()
					if c.Extent() != permissions.ExtentSome && resources != nil {
						t.Fatalf("Coverage(%q) = %v with resources %q", text, c.Extent(), resources)
					}
					if c.Extent() == permissions.ExtentSome && len(resources) == 0 {
						t.Fatalf("Coverage(%q) = some with no resources", text)
					}
					if !slices.IsSorted(resources) {
						t.Fatalf("Coverage(%q) = %q, not sorted", text, resources)
					}
					for _, resource := range vocabResources {
						want := c.Extent() == permissions.ExtentAll || (c.Extent() == permissions.ExtentSome && slices.Contains(resources, resource))
						if got := permissions.Allows(set, mustRequirement(t, text, resource)); got != want {
							t.Fatalf("set %v: Allows(%q on %q) = %v, Coverage says %v %q", describe(set), text, resource, got, c.Extent(), resources)
						}
					}
				}
			}
		}
	}
}

func TestProperty_MergingIsUnion(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(13, 14))
	reqs := everyRequirement(t)
	for round := 0; round < 200; round++ {
		a, b := randomGrants(t, rng, 5), randomGrants(t, rng, 5)
		setA, setB := mustNewSet(t, a...), mustNewSet(t, b...)
		both := mustNewSet(t, append(slices.Clone(a), b...)...)
		for _, req := range reqs {
			want := permissions.Allows(setA, req) || permissions.Allows(setB, req)
			if got := permissions.Allows(both, req); got != want {
				t.Fatalf("%v + %v: Allows(%q on %q) = %v, want %v", describe(setA), describe(setB), req.Permission(), req.Resource(), got, want)
			}
		}
	}
}

func TestProperty_CanonicalJSON(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(15, 16))
	for round := 0; round < 300; round++ {
		grants := randomGrants(t, rng, 8)
		set := mustNewSet(t, grants...)
		first, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		back := mustSet(t, string(first))
		second, _ := json.Marshal(back)
		if string(first) != string(second) {
			t.Fatalf("canonical JSON is not a fixed point: %s then %s", first, second)
		}
		if !reflect.DeepEqual(describe(set), describe(back)) {
			t.Fatalf("the round trip changed the set: %v then %v", describe(set), describe(back))
		}
		// The order grants are given in changes nothing.
		shuffled := slices.Clone(grants)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		if again, _ := json.Marshal(mustNewSet(t, shuffled...)); string(again) != string(first) {
			t.Fatalf("grant order changed the canonical JSON: %s then %s", first, again)
		}
	}
}

func TestProperty_CheckSetReportsTheFirstFailureInCanonicalOrder(t *testing.T) {
	t.Parallel()
	// This catalog admits three scopes of three of the four names, and only the scoped shape.
	var defs []permissions.Definition
	for _, name := range vocabNames[:3] {
		defs = append(defs, permissions.Definition{Name: name, Description: "x", Scopes: []string{"all", "selected"}})
	}
	catalog, err := permissions.NewCatalog("atta", defs...)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(17, 18))
	failures := 0
	for round := 0; round < 300; round++ {
		set := mustNewSet(t, randomGrants(t, rng, 8)...)
		wantFirst := ""
		for _, g := range set.Grants() { // canonical order
			if g.Permission().Service() == "atta" && catalog.Check(g) != nil {
				wantFirst = g.Permission().String()
				break
			}
		}
		err := catalog.CheckSet(set)
		if wantFirst == "" {
			if err != nil {
				t.Fatalf("CheckSet(%v) error = %v, want nil", describe(set), err)
			}
			continue
		}
		failures++
		if err == nil || pairsOf(err)["permission"] != wantFirst {
			t.Fatalf("CheckSet(%v) = %v, want a failure on %s", describe(set), err, wantFirst)
		}
	}
	if failures == 0 {
		t.Fatal("no generated set failed the catalog: the property tested nothing")
	}
}

// Admit and CheckSet agree, and what Admit keeps is safe to hand to Allows: CheckSet is nil exactly
// when nothing is refused and otherwise names the first refusal; admitting twice changes nothing;
// the admitted set never allows what the original did not; and every grant of the catalog's service
// is either admitted or refused.
func TestProperty_AdmitAgreesWithCheckSet(t *testing.T) {
	t.Parallel()
	var wide []permissions.Definition
	for _, name := range vocabNames[:3] {
		wide = append(wide, permissions.Definition{Name: name, Description: "x", Scopes: []string{"all", "selected"}})
	}
	catalogs := map[string][]permissions.Definition{
		"scoped": wide,
		"mixed": {
			{Name: "agents.edit", Description: "x", Scopes: []string{"selected"}},
			{Name: "agents.read", Description: "x", Scopes: []string{"all", "teams"}},
			{Name: "jobs.retry", Description: "x"},
		},
	}
	reqs := everyRequirement(t)
	for name, defs := range catalogs {
		catalog, err := permissions.NewCatalog("atta", defs...)
		if err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewPCG(19, 20))
		refusals := 0
		for round := 0; round < 300; round++ {
			set := mustNewSet(t, randomGrants(t, rng, 8)...)
			admitted, refused, err := catalog.Admit(set)
			if err != nil {
				t.Fatalf("%s: Admit(%v) error = %v", name, describe(set), err)
			}
			checkErr := catalog.CheckSet(set)
			switch {
			case len(refused) == 0 && checkErr != nil:
				t.Fatalf("%s: %v: nothing refused but CheckSet = %v", name, describe(set), checkErr)
			case len(refused) > 0:
				refusals++
				if checkErr == nil || pairsOf(checkErr)["permission"] != refused[0].Permission || pairsOf(checkErr)["reason"] != refused[0].Reason {
					t.Fatalf("%s: %v: refused[0] = %+v but CheckSet = %v", name, describe(set), refused[0], checkErr)
				}
			}
			if err := catalog.CheckSet(admitted); err != nil {
				t.Fatalf("%s: CheckSet(admitted %v) = %v", name, describe(admitted), err)
			}
			again, againRefused, err := catalog.Admit(admitted)
			if err != nil || len(againRefused) != 0 || !reflect.DeepEqual(describe(again), describe(admitted)) {
				t.Fatalf("%s: Admit(admitted %v) = %v, %v, %v", name, describe(admitted), describe(again), againRefused, err)
			}
			if !slices.IsSortedFunc(refused, func(a, b permissions.Refused) int { return strings.Compare(a.Permission, b.Permission) }) {
				t.Fatalf("%s: refused %+v is not in canonical order", name, refused)
			}
			ours := 0
			for _, g := range set.Grants() {
				if g.Permission().Service() == "atta" {
					ours++
				}
			}
			if admitted.Len()+len(refused) != ours {
				t.Fatalf("%s: %v: %d admitted + %d refused, want %d grants of atta", name, describe(set), admitted.Len(), len(refused), ours)
			}
			for _, req := range reqs {
				if permissions.Allows(admitted, req) && !permissions.Allows(set, req) {
					t.Fatalf("%s: admitted %v allows %q on %q, the set %v does not", name, describe(admitted), req.Permission(), req.Resource(), describe(set))
				}
			}
		}
		if refusals == 0 {
			t.Fatalf("%s: no generated set had a refused grant: the property tested nothing", name)
		}
	}
}
