package permissions_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// mustGrant builds a grant the test knows is valid.
func mustGrant(t testing.TB, permission string, resources ...string) permissions.Grant {
	t.Helper()
	g, err := permissions.NewGrant(permission, resources...)
	if err != nil {
		t.Fatalf("NewGrant(%q, %q) error = %v", permission, resources, err)
	}
	return g
}

// mustDenial builds a denial the test knows is valid.
func mustDenial(t testing.TB, permission string, resources ...string) permissions.Grant {
	t.Helper()
	g, err := permissions.NewDenial(permission, resources...)
	if err != nil {
		t.Fatalf("NewDenial(%q, %q) error = %v", permission, resources, err)
	}
	return g
}

// mustSet parses a set document that the test knows is valid.
func mustSet(t testing.TB, doc string) permissions.Set {
	t.Helper()
	set, err := permissions.ParseSet([]byte(doc))
	if err != nil {
		t.Fatalf("ParseSet(%q) error = %v", doc, err)
	}
	return set
}

// describe lists the grants of a set as text, in the order Grants gives them.
func describe(set permissions.Set) []string {
	var out []string
	for _, g := range set.Grants() {
		text := g.Permission().String() + "|" + strings.Join(g.Resources(), ",")
		if g.IsDenial() {
			text += "|deny"
		}
		out = append(out, text)
	}
	return out
}

func TestNewSet_Merges(t *testing.T) {
	t.Parallel()
	got, err := permissions.NewSet(
		mustGrant(t, "godeye:x.y"),
		mustGrant(t, "atta:a.b.selected", "2"),
		mustGrant(t, "atta:a.b.selected", "1", "2"),
		mustGrant(t, "atta:a.b.all"),
		mustGrant(t, "atta:a.b.all"),
		mustGrant(t, "godeye:x.y"),
	)
	if err != nil {
		t.Fatalf("NewSet error = %v", err)
	}
	want := []string{"atta:a.b.all|", "atta:a.b.selected|1,2", "godeye:x.y|"}
	if got := describe(got); !reflect.DeepEqual(got, want) {
		t.Errorf("Grants() = %q, want %q", got, want)
	}
	if got.Len() != 3 {
		t.Errorf("Len() = %d, want 3", got.Len())
	}
}

func TestNewSet_Empty(t *testing.T) {
	t.Parallel()
	got, err := permissions.NewSet()
	if err != nil {
		t.Fatalf("NewSet() error = %v", err)
	}
	if got.Len() != 0 || len(got.Grants()) != 0 {
		t.Errorf("NewSet() = %q, want no grants", describe(got))
	}
}

func TestNewSet_Invalid(t *testing.T) {
	t.Parallel()
	tooMany := make([]permissions.Grant, permissions.MaxGrants+1)
	for i := range tooMany {
		tooMany[i] = mustGrant(t, "atta:d.p"+itoa(i))
	}
	big := make([]string, permissions.MaxResources)
	for i := range big {
		big[i] = itoa(i)
	}
	tests := []struct {
		name       string
		giveGrants []permissions.Grant
		wantReason string
		wantPairs  map[string]string
	}{
		{"zero grant", []permissions.Grant{mustGrant(t, "atta:a.b"), {}}, "Zero grant",
			map[string]string{"grant": "1", "permission": "-"}},
		{"over the cap", tooMany, "Too many grants", map[string]string{"grant": "-"}},
		{"a merge over the resource cap", []permissions.Grant{
			mustGrant(t, "atta:a.b.selected", big...),
			mustGrant(t, "atta:a.c.selected", "1"),
			mustGrant(t, "atta:a.b.selected", "x"),
		}, "Too many resources", map[string]string{"grant": "2", "permission": "atta:a.b.selected"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewSet(tt.giveGrants...)
			code := permissions.ErrInvalidGrant
			if tt.wantReason == "Too many grants" {
				code = permissions.ErrInvalidSet
			}
			wantFault(t, err, code, tt.wantReason, tt.wantPairs)
			if got.Len() != 0 {
				t.Errorf("NewSet returned %q with an error, want the zero Set", describe(got))
			}
		})
	}
}

func TestNewSet_MergeInterleavesSortedLists(t *testing.T) {
	t.Parallel()
	// Odd and even IDs, text-sorted ("10" before "2"), with an overlap, merged in both orders and from
	// three grants: the result is sorted, has no repeats, and the grants' own lists are left alone.
	odd := mustGrant(t, "atta:a.b.selected", "1", "3", "5", "10", "7")
	even := mustGrant(t, "atta:a.b.selected", "2", "4", "5", "6", "10")
	tail := mustGrant(t, "atta:a.b.selected", "z", "0")
	want := []string{"atta:a.b.selected|0,1,10,2,3,4,5,6,7,z"}
	for _, order := range [][]permissions.Grant{{odd, even, tail}, {tail, even, odd}, {even, tail, odd}} {
		set, err := permissions.NewSet(order...)
		if err != nil {
			t.Fatal(err)
		}
		if got := describe(set); !reflect.DeepEqual(got, want) {
			t.Errorf("merged = %q, want %q", got, want)
		}
	}
	if got := odd.Resources(); !reflect.DeepEqual(got, []string{"1", "10", "3", "5", "7"}) {
		t.Errorf("a grant's resources changed by a merge: %q", got)
	}
}

func TestNewSet_MergeOneOverTheCapNamesTheLaterGrant(t *testing.T) {
	t.Parallel()
	first := make([]string, permissions.MaxResources)
	second := make([]string, permissions.MaxResources)
	for i := range first {
		first[i] = "a" + itoa(i)
		second[i] = "b" + itoa(i)
	}
	// Disjoint lists: 2,048 distinct.
	_, err := permissions.NewSet(mustGrant(t, "atta:a.b.selected", first...), mustGrant(t, "atta:a.b.selected", second...))
	wantFault(t, err, permissions.ErrInvalidGrant, "Too many resources", map[string]string{"grant": "1", "permission": "atta:a.b.selected"})

	// A full list plus one new ID is over by exactly one.
	_, err = permissions.NewSet(mustGrant(t, "atta:a.b.selected", first...), mustGrant(t, "atta:a.b.selected", "new"))
	wantFault(t, err, permissions.ErrInvalidGrant, "Too many resources", map[string]string{"grant": "1"})
	// And a new ID that is already there leaves it at the cap.
	if _, err := permissions.NewSet(mustGrant(t, "atta:a.b.selected", first...), mustGrant(t, "atta:a.b.selected", first[0])); err != nil {
		t.Errorf("NewSet with a repeated ID at the cap error = %v", err)
	}
}

func TestNewSet_OverlapMergeStaysAtTheCap(t *testing.T) {
	t.Parallel()
	big := make([]string, permissions.MaxResources)
	for i := range big {
		big[i] = itoa(i)
	}
	set, err := permissions.NewSet(mustGrant(t, "atta:a.b.selected", big...), mustGrant(t, "atta:a.b.selected", big...))
	if err != nil {
		t.Fatalf("NewSet error = %v", err)
	}
	if got := len(set.Grants()[0].Resources()); got != permissions.MaxResources {
		t.Errorf("resources = %d, want %d", got, permissions.MaxResources)
	}
}

func TestSet_ZeroValue(t *testing.T) {
	t.Parallel()
	var s permissions.Set
	if s.Len() != 0 || s.Grants() != nil {
		t.Errorf("zero Set = %q, want no grants", describe(s))
	}
}

// Merging never writes to a Grant or to a finished Set: a list a build did not allocate is copied
// before it grows. Run under -race, a write from one of the goroutines would be reported.
func TestNewSet_MergingNeverWritesToAGrant(t *testing.T) {
	t.Parallel()
	const permission = "atta:a.b.selected"
	g1, g2 := mustGrant(t, permission, "1", "3"), mustGrant(t, permission, "2")
	d1, d2 := mustDenial(t, permission, "5"), mustDenial(t, permission, "6")
	s1, err := permissions.NewSet(g1, g2, d1, d2)
	if err != nil {
		t.Fatalf("NewSet error = %v", err)
	}
	before, _ := json.Marshal(s1)
	extra := mustGrant(t, permission, "0")
	extraDenial := mustDenial(t, permission, "7")
	grants := append(s1.Grants(), extra, extraDenial)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s2, err := permissions.NewSet(grants...)
			if err != nil {
				t.Errorf("NewSet error = %v", err)
				return
			}
			if got := describe(s2); !reflect.DeepEqual(got, []string{permission + "|0,1,2,3", permission + "|5,6,7|deny"}) {
				t.Errorf("Grants() = %q", got)
			}
		}()
	}
	wg.Wait()

	if after, _ := json.Marshal(s1); string(after) != string(before) {
		t.Errorf("s1 = %s after merging, was %s", after, before)
	}
	on0, _ := permissions.MustRequire(permission).On("0")
	if permissions.Allows(s1, on0) {
		t.Error("s1 allows resource 0, which only the merged set holds")
	}
	for name, tt := range map[string]struct {
		grant permissions.Grant
		want  string
	}{"g1": {g1, "[1 3]"}, "g2": {g2, "[2]"}, "extra": {extra, "[0]"}, "d1": {d1, "[5]"}, "d2": {d2, "[6]"}, "extraDenial": {extraDenial, "[7]"}} {
		if got := fmt.Sprint(tt.grant.Resources()); got != tt.want {
			t.Errorf("%s resources = %s, want %s", name, got, tt.want)
		}
	}
}

// A merge, whichever path it takes (nothing to add, a copy, an in-place merge from the back), gives
// the sorted union without repeats of every grant given.
func TestNewSet_MergeEqualsTheSortedUnion(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(7, 11))
	for round := 0; round < 200; round++ {
		var grants []permissions.Grant
		union := map[string]bool{}
		for n := rng.IntN(30) + 1; n > 0; n-- {
			var ids []string
			for k := rng.IntN(6) + 1; k > 0; k-- {
				id := itoa(rng.IntN(40))
				ids = append(ids, id)
				union[id] = true
			}
			grants = append(grants, mustGrant(t, "atta:a.b.selected", ids...))
		}
		set, err := permissions.NewSet(grants...)
		if err != nil {
			t.Fatalf("round %d: NewSet error = %v", round, err)
		}
		want := slices.Sorted(maps.Keys(union))
		got := set.Grants()
		if len(got) != 1 || !slices.Equal(got[0].Resources(), want) {
			t.Fatalf("round %d: resources = %v, want %v", round, got, want)
		}
	}
}

func TestNewSet_KeepsAGrantAndADenialOfOneText(t *testing.T) {
	t.Parallel()
	for name, entries := range map[string][]permissions.Grant{
		"grant first":  {mustGrant(t, "atta:agents.edit.all"), mustDenial(t, "atta:agents.edit.all")},
		"denial first": {mustDenial(t, "atta:agents.edit.all"), mustGrant(t, "atta:agents.edit.all")},
	} {
		set, err := permissions.NewSet(entries...)
		if err != nil {
			t.Fatalf("%s: NewSet error = %v", name, err)
		}
		if set.Len() != 2 {
			t.Errorf("%s: Len() = %d, want 2", name, set.Len())
		}
		// Canonical order: for one text, the grant before the denial.
		if got, want := describe(set), []string{"atta:agents.edit.all|", "atta:agents.edit.all||deny"}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Grants() = %q, want %q", name, got, want)
		}
	}
}

func TestNewSet_MergesDenialsWithDenialsOnly(t *testing.T) {
	t.Parallel()
	const permission = "atta:a.b.selected"
	set, err := permissions.NewSet(
		mustGrant(t, permission, "1"),
		mustDenial(t, permission, "2"),
		mustDenial(t, permission, "3", "2"),
		mustGrant(t, permission, "4"),
	)
	if err != nil {
		t.Fatalf("NewSet error = %v", err)
	}
	want := []string{permission + "|1,4", permission + "|2,3|deny"}
	if got := describe(set); !reflect.DeepEqual(got, want) {
		t.Errorf("Grants() = %q, want %q", got, want)
	}
}

func TestNewSet_DenialsCountAsGrants(t *testing.T) {
	t.Parallel()
	entries := make([]permissions.Grant, 0, permissions.MaxGrants+1)
	for i := 0; i < permissions.MaxGrants; i++ {
		if i%2 == 0 {
			entries = append(entries, mustGrant(t, "atta:d.p"+itoa(i)))
		} else {
			entries = append(entries, mustDenial(t, "atta:d.p"+itoa(i)))
		}
	}
	set, err := permissions.NewSet(entries...)
	if err != nil {
		t.Fatalf("NewSet(1,024 entries, half denials) error = %v", err)
	}
	if set.Len() != permissions.MaxGrants {
		t.Errorf("Len() = %d, want %d", set.Len(), permissions.MaxGrants)
	}
	entries = append(entries, mustDenial(t, "atta:d.extra"))
	_, err = permissions.NewSet(entries...)
	wantFault(t, err, permissions.ErrInvalidSet, "Too many grants", map[string]string{"grant": "-"})
}

func TestNewSet_DenialMergeOverTheCapNamesTheLaterEntry(t *testing.T) {
	t.Parallel()
	first := make([]string, permissions.MaxResources)
	for i := range first {
		first[i] = "a" + itoa(i)
	}
	const permission = "atta:a.b.selected"
	_, err := permissions.NewSet(mustDenial(t, permission, first...), mustDenial(t, permission, "new"))
	wantFault(t, err, permissions.ErrInvalidGrant, "Too many resources", map[string]string{"grant": "1", "permission": permission})

	// A grant of the same text and a full list does not count against the denial: they are kept apart.
	set, err := permissions.NewSet(mustGrant(t, permission, first...), mustDenial(t, permission, first...), mustDenial(t, permission, first[0]))
	if err != nil {
		t.Fatalf("a grant and a denial of 1,024 resources each error = %v", err)
	}
	if set.Len() != 2 {
		t.Errorf("Len() = %d, want 2", set.Len())
	}
	// And a grant over the cap after a denial of the same text names its own index.
	_, err = permissions.NewSet(mustDenial(t, permission, "x"), mustGrant(t, permission, first...), mustGrant(t, permission, "new"))
	wantFault(t, err, permissions.ErrInvalidGrant, "Too many resources", map[string]string{"grant": "2"})
}

func TestNewSet_OrderDoesNotMatter(t *testing.T) {
	t.Parallel()
	entries := []permissions.Grant{
		mustGrant(t, "atta:jobs.retry"),
		mustDenial(t, "atta:jobs.retry"),
		mustGrant(t, "atta:agents.edit.own"),
		mustGrant(t, "atta:agents.edit.all"),
		mustDenial(t, "atta:agents.edit.all"),
		mustGrant(t, "atta:agents.edit.selected", "1", "2"),
		mustDenial(t, "atta:agents.edit.selected", "2", "3"),
		mustGrant(t, "atta:agents.edit.selected", "9"),
		mustDenial(t, "atta:agents.edit.teams", "7"),
		mustDenial(t, "godeye:x.y"),
	}
	want, err := json.Marshal(mustNewSet(t, entries...))
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewPCG(21, 22))
	for range 20 {
		shuffled := slices.Clone(entries)
		rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
		got, err := json.Marshal(mustNewSet(t, shuffled...))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Fatalf("shuffled entries marshal to %s, want %s", got, want)
		}
	}
}
