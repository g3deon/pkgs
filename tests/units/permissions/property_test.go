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
	vocabScopes    = []string{"", "all", "own", "selected", "teams"}
	vocabResources = []string{"1", "2", "7", "12", "abc", "ABC"}
)

// isList says whether a scope is a list: any word but none, all and own.
func isList(scope string) bool { return scope != "" && scope != "all" && scope != "own" }

// sameName says whether two permissions are the same service and the same domain.action, whatever
// their scopes.
func sameName(a, b permissions.Permission) bool {
	return a.Service() == b.Service() && a.Name() == b.Name()
}

// oracleDenied is the "denied by" column of the design's table written the slowest way, from the
// public accessors only (it never looks at how Set stores anything): a walk over every denial.
func oracleDenied(set permissions.Set, required permissions.Permission, resource string) bool {
	scope := required.Scope()
	for _, g := range set.Grants() {
		if !g.IsDenial() {
			continue
		}
		have := g.Permission()
		switch {
		case scope == "": // a denial of the exact text
			if have.String() == required.String() {
				return true
			}
		case scope == "all": // a denial of all, or any denial of resources of the permission
			if sameName(have, required) && (have.Scope() == "all" || (isList(have.Scope()) && len(g.Resources()) > 0)) {
				return true
			}
		default: // all, or resources that hold the one asked, under any list name
			if sameName(have, required) && (have.Scope() == "all" || (isList(have.Scope()) && slices.Contains(g.Resources(), resource))) {
				return true
			}
		}
	}
	return false
}

// oracleDenies is oracleDenied, and true as well for the requirements nothing can satisfy: a resource
// scope with no resource. (The zero Requirement has no Permission to give the oracle.)
func oracleDenies(set permissions.Set, required permissions.Permission, resource string) bool {
	if scope := required.Scope(); (scope == "own" || isList(scope)) && resource == "" {
		return true
	}
	return oracleDenied(set, required, resource)
}

// oracleAllows is the design's table written the slowest way, from the public accessors only: not
// denied, and a grant satisfies it.
func oracleAllows(set permissions.Set, required permissions.Permission, resource string, owned bool) bool {
	if oracleDenies(set, required, resource) {
		return false
	}
	scope := required.Scope()
	for _, g := range set.Grants() {
		if g.IsDenial() {
			continue
		}
		have := g.Permission()
		switch {
		case scope == "" || scope == "all":
			if have.String() == required.String() {
				return true
			}
		default:
			if !sameName(have, required) {
				continue
			}
			switch {
			case have.Scope() == "all", owned && have.Scope() == "own":
				return true
			case isList(scope) && have.String() == required.String() && slices.Contains(g.Resources(), resource):
				return true
			}
		}
	}
	return false
}

// round2Allows is round 2's rule, kept as it was: grants only, scope all, the exact text, and a list
// under its own name. Property 6 compares the code with it for the sets and requirements where the new
// words do not appear.
func round2Allows(set permissions.Set, required permissions.Permission, resource string) bool {
	scope := required.Scope()
	for _, g := range set.Grants() {
		have := g.Permission()
		switch {
		case scope == "" || scope == "all":
			if have.String() == required.String() {
				return true
			}
		default:
			if sameName(have, required) && have.Scope() == "all" {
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
	if isList(p.Scope()) {
		for n := 1 + rng.IntN(4); n > 0; n-- {
			resources = append(resources, vocabResources[rng.IntN(len(vocabResources))])
		}
	}
	return mustGrant(t, text, resources...)
}

// randomEntry is randomGrant, or one time in three a denial of the same text and resources, never of own
// (a denial of own is refused).
func randomEntry(t testing.TB, rng *rand.Rand) permissions.Grant {
	t.Helper()
	g := randomGrant(t, rng)
	if rng.IntN(3) != 0 || g.Permission().Scope() == "own" {
		return g
	}
	return mustDenial(t, g.Permission().String(), g.Resources()...)
}

func randomEntries(t testing.TB, rng *rand.Rand, max int) []permissions.Grant {
	t.Helper()
	entries := make([]permissions.Grant, rng.IntN(max+1))
	for i := range entries {
		entries[i] = randomEntry(t, rng)
	}
	return entries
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

// ownedBoth is the requirement as asked by a service that says the caller does not own the resource,
// and as asked by one that says it does. A requirement without a resource has one form.
func ownedBoth(r permissions.Requirement) []permissions.Requirement {
	return []permissions.Requirement{r.Owned(false), r.Owned(true)}
}

func TestProperty_AllowsMatchesTheTable(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	reqs := everyRequirement(t)
	denied := 0
	for round := 0; round < 400; round++ {
		set := mustNewSet(t, randomEntries(t, rng, 8)...)
		for _, req := range reqs {
			p := requirementPermission(t, req)
			for _, r := range ownedBoth(req) {
				wantAllows := oracleAllows(set, p, req.Resource(), r.IsOwned())
				if got := permissions.Allows(set, r); got != wantAllows {
					t.Fatalf("set %v: Allows(%q on %q, owned %v) = %v, want %v", describe(set), req.Permission(), req.Resource(), r.IsOwned(), got, wantAllows)
				}
				wantDenies := oracleDenies(set, p, req.Resource())
				if got := permissions.Denies(set, r); got != wantDenies {
					t.Fatalf("set %v: Denies(%q on %q) = %v, want %v", describe(set), req.Permission(), req.Resource(), got, wantDenies)
				}
				if wantDenies {
					denied++
				}
			}
		}
	}
	if denied == 0 {
		t.Fatal("no generated requirement was denied: the property tested nothing")
	}
}

func TestProperty_EmptyDeniesEverything(t *testing.T) {
	t.Parallel()
	var zero permissions.Set
	empty := mustNewSet(t)
	for _, req := range everyRequirement(t) {
		for _, r := range ownedBoth(req) {
			if permissions.Allows(zero, r) || permissions.Allows(empty, r) {
				t.Fatalf("an empty set allows %q on %q", req.Permission(), req.Resource())
			}
		}
	}
}

// grantsOf is the set of the grants of s alone, as Set.Grants tells them.
func grantsOf(t testing.TB, s permissions.Set) permissions.Set {
	t.Helper()
	var grants []permissions.Grant
	for _, g := range s.Grants() {
		if !g.IsDenial() {
			grants = append(grants, g)
		}
	}
	return mustNewSet(t, grants...)
}

// satisfiable says whether some grant could satisfy the requirement: not the zero one, and not a
// resource scope without a resource.
func satisfiable(r permissions.Requirement) bool {
	if r.Permission() == "" {
		return false
	}
	p, err := permissions.Parse(r.Permission())
	if err != nil {
		return false
	}
	return !(p.Scope() == "own" || isList(p.Scope())) || r.Resource() != ""
}

// The properties of the design's "Properties" that need no Coverage: 1 to 5 and 9.
func TestProperty_GrantsAndDenials(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		entries := randomEntries(t, rng, 6)
		s := mustNewSet(t, entries...)
		extra := randomEntry(t, rng)
		bigger := mustNewSet(t, append(slices.Clone(entries), extra)...)
		grants := grantsOf(t, s)
		shuffled := slices.Clone(entries)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		reordered := mustNewSet(t, shuffled...)
		for _, req := range reqs {
			for _, r := range ownedBoth(req) {
				before, after := permissions.Allows(s, r), permissions.Allows(bigger, r)
				where := func() string {
					return "set " + strings.Join(describe(s), " ") + ", entry " + strings.Join(describe(mustNewSet(t, extra)), " ") + ", " + r.Permission() + " on " + r.Resource()
				}
				// 1. Grants only add.
				if !extra.IsDenial() && before && !after {
					t.Fatalf("property 1: adding a grant took away %s", where())
				}
				// 2. Denials only take.
				if extra.IsDenial() && !before && after {
					t.Fatalf("property 2: adding a denial gave %s", where())
				}
				// 3. A denial wins.
				if permissions.Denies(s, r) && after {
					t.Fatalf("property 3: a denied requirement is allowed after adding an entry: %s", where())
				}
				// 4. A set is its grants minus its denials.
				if before != (permissions.Allows(grants, r) && !permissions.Denies(s, r)) {
					t.Fatalf("property 4: Allows(%s) = %v is not its grants minus its denials", where(), before)
				}
				if satisfiable(r) && permissions.Denies(grants, r) {
					t.Fatalf("property 4: a set of grants only denies %s", where())
				}
				// 9. Order does not matter.
				if permissions.Allows(reordered, r) != before || permissions.Denies(reordered, r) != permissions.Denies(s, r) {
					t.Fatalf("property 9: the order of the entries changed the answer on %s", where())
				}
			}
			// 5. Ownership only adds, and a set with no own grant ignores it.
			notOwned, owned := permissions.Allows(s, req.Owned(false)), permissions.Allows(s, req.Owned(true))
			if notOwned && !owned {
				t.Fatalf("property 5: Owned(true) took away %q on %q from %v", req.Permission(), req.Resource(), describe(s))
			}
			hasOwn := false
			for _, g := range s.Grants() {
				hasOwn = hasOwn || (!g.IsDenial() && g.Permission().Scope() == "own")
			}
			if !hasOwn && notOwned != owned {
				t.Fatalf("property 5: ownership changed %q on %q for a set with no own grant: %v", req.Permission(), req.Resource(), describe(s))
			}
		}
	}
}

// Property 6: round 2 is the rule without the new words. For a set with no denial and no own grant and
// a requirement that is not owned and not of scope own, Allows answers as round 2 did.
func TestProperty_Round2IsTheRuleWithoutTheNewWords(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(31, 32))
	reqs := everyRequirement(t)
	for round := 0; round < 300; round++ {
		var grants []permissions.Grant
		for _, g := range randomGrants(t, rng, 8) {
			if g.Permission().Scope() != "own" {
				grants = append(grants, g)
			}
		}
		set := mustNewSet(t, grants...)
		for _, req := range reqs {
			p := requirementPermission(t, req)
			if p.Scope() == "own" {
				continue
			}
			want := round2Allows(set, p, req.Resource())
			if got := permissions.Allows(set, req); got != want {
				t.Fatalf("set %v: Allows(%q on %q) = %v, round 2 says %v", describe(set), req.Permission(), req.Resource(), got, want)
			}
			if permissions.Denies(set, req) != !satisfiable(req) {
				t.Fatalf("set %v: Denies(%q on %q) is true for a set without denials", describe(set), req.Permission(), req.Resource())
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

// Property 7: Coverage and Allows say the same thing. For every limited text, resource and ownership,
// Covers is Allows of the requirement; the lists are sorted, hold no repeat, and never meet; Resources is
// nil when the extent has no list and Except when it has no denied IDs.
func TestProperty_CoverageAgreesWithAllows(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(11, 12))
	resources := append([]string{"zz-stranger"}, vocabResources...)
	for round := 0; round < 400; round++ {
		set := mustNewSet(t, randomEntries(t, rng, 10)...)
		for _, service := range vocabServices {
			for _, name := range vocabNames {
				for _, scope := range []string{"selected", "teams", "own"} {
					text := service + ":" + name + "." + scope
					c := set.Coverage(text)
					listed, except := c.Resources(), c.Except()
					for _, ids := range [][]string{listed, except} {
						if !slices.IsSorted(ids) || len(slices.Compact(slices.Clone(ids))) != len(ids) {
							t.Fatalf("set %v: Coverage(%q) lists %q, not sorted without repeats", describe(set), text, ids)
						}
					}
					for _, id := range listed {
						if slices.Contains(except, id) {
							t.Fatalf("set %v: Coverage(%q) lists %q and excepts it", describe(set), text, id)
						}
					}
					hasList := c.Extent() == permissions.ExtentSome || c.Extent() == permissions.ExtentSomeOrOwn || c.Extent() == permissions.ExtentSomeOrOwnExcept
					hasExcept := c.Extent() == permissions.ExtentOwnExcept || c.Extent() == permissions.ExtentSomeOrOwnExcept || c.Extent() == permissions.ExtentAllExcept
					if hasList != (len(listed) > 0) || hasExcept != (len(except) > 0) || (!hasList && listed != nil) || (!hasExcept && except != nil) {
						t.Fatalf("set %v: Coverage(%q) = %v, %q, %q", describe(set), text, c.Extent(), listed, except)
					}
					for _, resource := range resources {
						for _, owned := range []bool{false, true} {
							if got, want := c.Covers(resource, owned), allowsOn(t, set, text, resource, owned); got != want {
								t.Fatalf("set %v: Coverage(%q) = %v %q %q, Covers(%q, owned %v) = %v, Allows = %v", describe(set), text, c.Extent(), listed, except, resource, owned, got, want)
							}
						}
					}
				}
			}
		}
	}
}

// Property 8: Denied says what Denies says. For every resource scope and resource, Denied.Covers is
// Denies (for a string that is no resource ID it is true only when All is true, since no denial can
// name it); All is true exactly for a denial of the whole permission (and for a text that is no
// permission); Resources is sorted without repeats and empty when All is true.
func TestProperty_DeniedAgreesWithDenies(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(15, 16))
	resources := append([]string{"zz-stranger"}, vocabResources...)
	for round := 0; round < 400; round++ {
		set := mustNewSet(t, randomEntries(t, rng, 10)...)
		for _, service := range vocabServices {
			for _, name := range vocabNames {
				for _, scope := range []string{"selected", "teams", "own"} {
					text := service + ":" + name + "." + scope
					d := set.Denied(text)
					ids := d.Resources()
					if !slices.IsSorted(ids) || len(slices.Compact(slices.Clone(ids))) != len(ids) || (d.All() && ids != nil) {
						t.Fatalf("set %v: Denied(%q) = all %v, %q", describe(set), text, d.All(), ids)
					}
					for _, resource := range resources {
						if got, want := d.Covers(resource), deniesOn(t, set, text, resource, false); got != want {
							t.Fatalf("set %v: Denied(%q).Covers(%q) = %v, Denies = %v", describe(set), text, resource, got, want)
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
		grants := randomEntries(t, rng, 8)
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
		set := mustNewSet(t, randomEntries(t, rng, 8)...)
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

// Property 10: Admit and CheckSet agree, and what Admit keeps is safe to hand to Allows. CheckSet is the
// first entry (grant or denial) of the catalog's service that Check refuses, in canonical order; refused
// is exactly the grants Check refuses, in that order; every entry of the service is admitted or
// refused, and only grants are refused; the admitted set allows nothing the original did not and
// denies, for the service, exactly what the original denies; admitting twice changes nothing.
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
		refusals, deniedRefusals := 0, 0
		for round := 0; round < 400; round++ {
			set := mustNewSet(t, randomEntries(t, rng, 10)...)
			admitted, refused, err := catalog.Admit(set)
			if err != nil {
				t.Fatalf("%s: Admit(%v) error = %v", name, describe(set), err)
			}
			// What Check says of each entry of the service, in canonical order.
			var wantRefused []permissions.Refused
			var firstFault error
			ours := 0
			for _, g := range set.Grants() {
				if g.Permission().Service() != "atta" {
					continue
				}
				ours++
				checkErr := catalog.Check(g)
				if checkErr == nil {
					continue
				}
				if firstFault == nil {
					firstFault = checkErr
				}
				if g.IsDenial() {
					deniedRefusals++
					continue
				}
				wantRefused = append(wantRefused, permissions.Refused{Permission: g.Permission().String(), Reason: pairsOf(checkErr)["reason"]})
			}
			if len(refused) != len(wantRefused) || (len(refused) > 0 && !reflect.DeepEqual(refused, wantRefused)) {
				t.Fatalf("%s: %v: refused = %+v, the grants Check refuses are %+v", name, describe(set), refused, wantRefused)
			}
			refusals += len(refused)
			checkSetErr := catalog.CheckSet(set)
			switch {
			case firstFault == nil && checkSetErr != nil:
				t.Fatalf("%s: %v: Check accepts every entry but CheckSet = %v", name, describe(set), checkSetErr)
			case firstFault != nil && (checkSetErr == nil ||
				pairsOf(checkSetErr)["permission"] != pairsOf(firstFault)["permission"] ||
				pairsOf(checkSetErr)["reason"] != pairsOf(firstFault)["reason"]):
				t.Fatalf("%s: %v: CheckSet = %v, the first entry Check refuses gives %v", name, describe(set), checkSetErr, firstFault)
			}
			if checkSetErr == nil && len(refused) != 0 {
				t.Fatalf("%s: %v: CheckSet is nil but Admit refused %+v", name, describe(set), refused)
			}
			// Admit(admitted) is admitted.
			again, againRefused, err := catalog.Admit(admitted)
			if err != nil || len(againRefused) != 0 || !reflect.DeepEqual(describe(again), describe(admitted)) {
				t.Fatalf("%s: Admit(admitted %v) = %v, %v, %v", name, describe(admitted), describe(again), againRefused, err)
			}
			for _, g := range admitted.Grants() {
				if !g.IsDenial() {
					if err := catalog.Check(g); err != nil {
						t.Fatalf("%s: admitted %v holds the grant %s that Check refuses: %v", name, describe(admitted), g.Permission(), err)
					}
				}
			}
			if !slices.IsSortedFunc(refused, func(a, b permissions.Refused) int { return strings.Compare(a.Permission, b.Permission) }) {
				t.Fatalf("%s: refused %+v is not in canonical order", name, refused)
			}
			if admitted.Len()+len(refused) != ours {
				t.Fatalf("%s: %v: %d admitted + %d refused, want %d entries of atta", name, describe(set), admitted.Len(), len(refused), ours)
			}
			for _, req := range reqs {
				for _, owned := range []bool{false, true} {
					r := req.Owned(owned)
					if permissions.Allows(admitted, r) && !permissions.Allows(set, r) {
						t.Fatalf("%s: admitted %v allows %q on %q, the set %v does not", name, describe(admitted), r.Permission(), r.Resource(), describe(set))
					}
					if strings.HasPrefix(r.Permission(), "atta:") && permissions.Denies(admitted, r) != permissions.Denies(set, r) {
						t.Fatalf("%s: Denies(%q on %q) differs between admitted %v and the set %v", name, r.Permission(), r.Resource(), describe(admitted), describe(set))
					}
				}
			}
		}
		if refusals == 0 || deniedRefusals == 0 {
			t.Fatalf("%s: %d refused grants and %d refused denials: the property tested too little", name, refusals, deniedRefusals)
		}
	}
}
