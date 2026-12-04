package permissions_test

import (
	"runtime"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// The readers scan a whole document (so Malformed JSON outranks every cap) but keep no more than cap
// + 1 elements of any list, so a document at the size cap never costs more than a few times its size.
// These tests read the process's total allocation, which every goroutine adds to, so none of them is
// parallel.

// allocated is how many bytes f allocates, measured as the growth of the process's total allocation.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// emptyStrings is `"","",...,""` filling about size bytes.
func emptyStrings(size int) string {
	return strings.TrimSuffix(strings.Repeat(`"",`, size/3), ",")
}

func TestParse_MemoryStaysNearTheInput(t *testing.T) {
	const size = permissions.MaxDocumentBytes - 1024
	tests := []struct {
		name       string
		giveDoc    string
		giveParse  func([]byte) error
		wantReason string
	}{
		{
			"a set of empty grants",
			`[` + emptyStrings(size) + `]`,
			func(b []byte) error { _, err := permissions.ParseSet(b); return err },
			"Too many grants",
		},
		{
			"a grant of empty resources",
			`[{"permission":"a:b.c.d","resources":[` + emptyStrings(size) + `]}]`,
			func(b []byte) error { _, err := permissions.ParseSet(b); return err },
			"Too many resources",
		},
		{
			"a definition of empty scopes",
			`{"service":"atta","permissions":[{"name":"a.b","description":"x","scopes":[` + emptyStrings(size) + `]}]}`,
			func(b []byte) error { _, err := permissions.ParseCatalog(b); return err },
			"Too many scopes",
		},
		{
			"a catalog of empty permissions",
			`{"service":"atta","permissions":[` + strings.TrimSuffix(strings.Repeat(`{"name":"","description":""},`, size/29), ",") + `]}`,
			func(b []byte) error { _, err := permissions.ParseCatalog(b); return err },
			"Too many permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := []byte(tt.giveDoc)
			if len(doc) > permissions.MaxDocumentBytes {
				t.Fatalf("test document = %d bytes, over the cap", len(doc))
			}
			var err error
			got := allocated(func() { err = tt.giveParse(doc) })
			t.Logf("allocated %d bytes for a %d-byte document", got, len(doc))
			if err == nil || pairsOf(err)["reason"] != tt.wantReason {
				t.Errorf("error = %v, want reason %q", err, tt.wantReason)
			}
			if limit := uint64(4 * len(doc)); got > limit {
				t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
			}
		})
	}
}

// Merging repeated grants must cost no more than the grants themselves: a repeat that adds nothing
// allocates nothing, and a list grows by copying once. The documents below are the shapes the review
// measured. Every grant of them is {"permission":"atta:d.p.selected","resources":[...]}.

// resourceList is `"first"`, `"first+1"`... for count resources, as JSON.
func resourceList(first, count int) string {
	var b strings.Builder
	for n := 0; n < count; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + itoa(first+n) + `"`)
	}
	return b.String()
}

// repeatsDocA is one grant of resources 0..1023, then 1,023 grants of the resource 0.
func repeatsDocA() string {
	var b strings.Builder
	b.WriteString(`[{"permission":"atta:d.p.selected","resources":[` + resourceList(0, 1024) + `]}`)
	for n := 1; n < 1024; n++ {
		b.WriteString(`,{"permission":"atta:d.p.selected","resources":["0"]}`)
	}
	b.WriteByte(']')
	return b.String()
}

// repeatsDocB is 1,024 grants of one resource each, 0..1023.
func repeatsDocB() string {
	var b strings.Builder
	b.WriteByte('[')
	for n := 0; n < 1024; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"permission":"atta:d.p.selected","resources":["` + itoa(n) + `"]}`)
	}
	b.WriteByte(']')
	return b.String()
}

// denied makes every entry of a document of repeatsDocA's shape a denial.
func denied(doc string) string { return strings.ReplaceAll(doc, `]}`, `],"deny":true}`) }

func TestParseSet_RepeatsCostNoMoreThanTheirGrants(t *testing.T) {
	for _, tt := range []struct{ name, doc string }{
		{"one full grant then 1,023 repeats of one resource", repeatsDocA()},
		{"1,024 grants of one resource each", repeatsDocB()},
		{"the same document with every entry a denial", denied(repeatsDocA())},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := []byte(tt.doc)
			var set permissions.Set
			var err error
			got := allocated(func() { set, err = permissions.ParseSet(doc) })
			t.Logf("allocated %d bytes for a %d-byte document (%.1f times)", got, len(doc), float64(got)/float64(len(doc)))
			if err != nil {
				t.Fatalf("ParseSet error = %v", err)
			}
			grants := set.Grants()
			if len(grants) != 1 || len(grants[0].Resources()) != 1024 {
				t.Fatalf("set = %d grants, want one grant of 1,024 resources", len(grants))
			}
			if limit := uint64(10 * len(doc)); got > limit {
				t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
			}
		})
	}
}

func TestNewSet_RepeatsCostNoMoreThanTheirGrants(t *testing.T) {
	const permission = "atta:d.p.selected"
	all := make([]string, 1024)
	for n := range all {
		all[n] = itoa(n)
	}
	shapeA := []permissions.Grant{mustGrant(t, permission, all...)}
	for n := 1; n < 1024; n++ {
		shapeA = append(shapeA, mustGrant(t, permission, "0"))
	}
	shapeB := make([]permissions.Grant, 0, 1024)
	for n := 0; n < 1024; n++ {
		shapeB = append(shapeB, mustGrant(t, permission, itoa(n)))
	}
	deniedA := []permissions.Grant{mustDenial(t, permission, all...)}
	for n := 1; n < 1024; n++ {
		deniedA = append(deniedA, mustDenial(t, permission, "0"))
	}
	for _, tt := range []struct {
		name   string
		grants []permissions.Grant
	}{
		{"one full grant then 1,023 repeats of one resource", shapeA},
		{"1,024 grants of one resource each", shapeB},
		{"the same one full denial then 1,023 repeats", deniedA},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var set permissions.Set
			var err error
			got := allocated(func() { set, err = permissions.NewSet(tt.grants...) })
			t.Logf("allocated %d bytes", got)
			if err != nil {
				t.Fatalf("NewSet error = %v", err)
			}
			if grants := set.Grants(); len(grants) != 1 || len(grants[0].Resources()) != 1024 {
				t.Fatalf("set = %d grants, want one grant of 1,024 resources", len(grants))
			}
			if limit := uint64(262144); got > limit {
				t.Errorf("NewSet allocated %d bytes, want at most %d", got, limit)
			}
		})
	}
}

// A grant that adds no resource allocates nothing, so what NewSet allocates follows the distinct
// grants and not the number given: a thousand copies cost what two do.
func TestNewSet_RepeatsOfAGrantAllocateNothing(t *testing.T) {
	for _, tt := range []struct {
		name       string
		permission string
		resources  []string
	}{
		{"limited", "atta:d.p.selected", []string{"1", "2", "3"}},
		{"without resources", "atta:jobs.retry", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := mustGrant(t, tt.permission, tt.resources...)
			repeat := func(n int) []permissions.Grant {
				gs := make([]permissions.Grant, n)
				for i := range gs {
					gs[i] = g
				}
				return gs
			}
			two, many := repeat(2), repeat(1000)
			a2 := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(two...) })
			aN := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(many...) })
			// Bytes get a margin: TotalAlloc also counts a stray runtime block now and then (16 bytes,
			// never more in 8,760 measurements); 256 B still catches one byte per grant given.
			b2 := allocated(func() { _, _ = permissions.NewSet(two...) })
			bN := allocated(func() { _, _ = permissions.NewSet(many...) })
			if aN > a2 || bN > b2+256 {
				t.Errorf("1,000 repeats allocate %.0f times (%d B), 2 repeats %.0f (%d B): want no more", aN, bN, a2, b2)
			}
		})
	}
}

// fullDocument is count grants {"permission":"a:b.cN.d","resources":[...]}, N = 0..count-1, each
// with the resources list.
func fullDocument(count int, resources string) string {
	var b strings.Builder
	b.WriteByte('[')
	for n := 0; n < count; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"permission":"a:b.c` + itoa(n) + `.d","resources":[` + resources + `]}`)
	}
	b.WriteByte(']')
	return b.String()
}

func TestParseSet_AValidDocumentCostsAtMostTwentyFourTimesItsSize(t *testing.T) {
	for _, tt := range []struct {
		name      string
		doc       string
		wantBytes int
	}{
		{"171 grants of 1,024 decimal IDs", fullDocument(171, resourceList(0, 1024)), 1042991},
		{"253 grants of 1,024 copies of one resource", fullDocument(253, strings.TrimSuffix(strings.Repeat(`"7",`, 1024), ",")), 1046805},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := []byte(tt.doc)
			if len(doc) != tt.wantBytes || len(doc) > permissions.MaxDocumentBytes {
				t.Fatalf("document = %d bytes, want %d, under %d", len(doc), tt.wantBytes, permissions.MaxDocumentBytes)
			}
			var err error
			got := allocated(func() { _, err = permissions.ParseSet(doc) })
			t.Logf("allocated %d bytes for a %d-byte document (%.1f times)", got, len(doc), float64(got)/float64(len(doc)))
			if err != nil {
				t.Fatalf("ParseSet error = %v", err)
			}
			if limit := uint64(24 * len(doc)); got > limit {
				t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
			}
		})
	}
}

// The index of denials is built once, when the set is, and its cost follows the document: 1,024 denials
// of one permission under 1,024 list names, 100 resources each, is a document that makes it large
// (every list name is another list to copy into the permission's one), though not the largest: see
// TestParseSet_DenialsStayUnderTwentyFourTimesTheDocument.
func TestParseSet_TheIndexOfDenialsFollowsTheDocument(t *testing.T) {
	var b strings.Builder
	b.WriteByte('[')
	for n := 0; n < 1024; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"permission":"a:b.c.s` + itoa(n) + `","resources":[`)
		for r := 0; r < 100; r++ {
			if r > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + itoa(r*1024+n) + `"`)
		}
		b.WriteString(`],"deny":true}`)
	}
	b.WriteByte(']')
	doc := []byte(b.String())
	if len(doc) != 865701 {
		t.Fatalf("document = %d bytes, want 865701", len(doc))
	}
	var set permissions.Set
	var err error
	got := allocated(func() { set, err = permissions.ParseSet(doc) })
	t.Logf("allocated %d bytes for a %d-byte document (%.1f times)", got, len(doc), float64(got)/float64(len(doc)))
	if err != nil {
		t.Fatalf("ParseSet error = %v", err)
	}
	if limit := uint64(24 * len(doc)); got > limit {
		t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
	}
	// The index holds every ID under every name: any of them denies the requirement of any scope.
	for _, probe := range []struct {
		scope, resource string
		want            bool
	}{{"s0", "0", true}, {"s0", "1023", true}, {"zz", "102399", true}, {"own", "5", true}, {"s7", "999999999", false}} {
		req := mustRequirement(t, "a:b.c."+probe.scope, probe.resource)
		if got := permissions.Denies(set, req); got != probe.want {
			t.Errorf("Denies(%s on %s) = %v, want %v", probe.scope, probe.resource, got, probe.want)
		}
	}
}

// distinctGrants is n grants without resources, atta:d.pN for N = 0..n-1.
func distinctGrants(t *testing.T, n int) []permissions.Grant {
	t.Helper()
	gs := make([]permissions.Grant, n)
	for i := range gs {
		gs[i] = mustGrant(t, "atta:d.p"+itoa(i))
	}
	return gs
}

// An ordinary set, up to 128 entries, gets the map of its grants at once: NewSet allocates what making
// that map allocates, and a few bytes more. Each size measures its own baseline, so no figure depends on
// the Go version.
func TestNewSet_AnOrdinarySetGetsItsMapAtOnce(t *testing.T) {
	for _, n := range []int{10, 100, 128} {
		t.Run(itoa(n), func(t *testing.T) {
			gs := distinctGrants(t, n)
			var sink map[string][]string
			baseAllocs := testing.AllocsPerRun(20, func() { sink = make(map[string][]string, n) })
			baseBytes := allocated(func() { sink = make(map[string][]string, n) })
			_ = sink
			gotAllocs := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(gs...) })
			gotBytes := allocated(func() { _, _ = permissions.NewSet(gs...) })
			if gotAllocs > baseAllocs || gotBytes > baseBytes+64 {
				t.Errorf("NewSet of %d distinct grants allocates %.0f times (%d B), make(map, %d) %.0f (%d B): want no more than the same count and 64 B more",
					n, gotAllocs, gotBytes, n, baseAllocs, baseBytes)
			}
		})
	}
}

// A long list is not given room for what it holds but for the distinct permissions it meets: copies of
// one grant allocate what two do, however many there are.
func TestNewSet_ALongListFollowsItsDistinctPermissions(t *testing.T) {
	g := mustGrant(t, "atta:d.p")
	repeat := func(n int) []permissions.Grant {
		gs := make([]permissions.Grant, n)
		for i := range gs {
			gs[i] = g
		}
		return gs
	}
	two := repeat(2)
	a2 := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(two...) })
	b2 := allocated(func() { _, _ = permissions.NewSet(two...) })
	for _, n := range []int{129, 1000} {
		many := repeat(n)
		aN := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(many...) })
		bN := allocated(func() { _, _ = permissions.NewSet(many...) })
		if aN > a2 || bN > b2+256 {
			t.Errorf("%d copies allocate %.0f times (%d B), 2 copies %.0f (%d B): want no more than the same count and 256 B more", n, aN, bN, a2, b2)
		}
	}
}

// A short list of repeats is given room for all its entries, and no more: 128 copies of one grant
// allocate at most what making a map for 128 does, and 64 bytes.
func TestNewSet_AShortListOfRepeatsWastesAtMostItsOwnRoom(t *testing.T) {
	g := mustGrant(t, "atta:d.p")
	gs := make([]permissions.Grant, 128)
	for i := range gs {
		gs[i] = g
	}
	var sink map[string][]string
	baseBytes := allocated(func() { sink = make(map[string][]string, 128) })
	_ = sink
	gotBytes := allocated(func() { _, _ = permissions.NewSet(gs...) })
	if gotBytes > baseBytes+64 {
		t.Errorf("128 copies allocate %d B, make(map, 128) %d B: want at most 64 B more", gotBytes, baseBytes)
	}
}

// denialsDocument is names denials of one permission, each under its own list name, each with the same
// resources list.
func denialsDocument(names int, resources string) string {
	var b strings.Builder
	b.WriteByte('[')
	for n := 0; n < names; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"permission":"a:b.c.s` + itoa(n) + `","resources":[` + resources + `],"deny":true}`)
	}
	b.WriteByte(']')
	return b.String()
}

// The two shapes the round 3 review measured highest (20.2 and 20.9 times on its machine, 19.0 and 19.8
// here: the figure moves a little with the allocator): denials make the index of the permission one list
// that holds every name's IDs, so the ratio is about twenty-one at most, under the 24 the tests allow.
func TestParseSet_DenialsStayUnderTwentyFourTimesTheDocument(t *testing.T) {
	shared := make([]string, 36)
	for i := range shared {
		shared[i] = `"` + string("0123456789abcdefghijklmnopqrstuvwxyz"[i]) + `"`
	}
	for _, tt := range []struct {
		name string
		doc  string
	}{
		{"248 denials of 1,024 one-byte IDs, about 1 MiB", denialsDocument(248, strings.TrimSuffix(strings.Repeat(`"7",`, 1024), ","))},
		{"512 list names of 36 shared IDs", denialsDocument(512, strings.Join(shared, ","))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := []byte(tt.doc)
			if len(doc) > permissions.MaxDocumentBytes {
				t.Fatalf("document = %d bytes, over %d", len(doc), permissions.MaxDocumentBytes)
			}
			var err error
			got := allocated(func() { _, err = permissions.ParseSet(doc) })
			t.Logf("allocated %d bytes for a %d-byte document (%.1f times)", got, len(doc), float64(got)/float64(len(doc)))
			if err != nil {
				t.Fatalf("ParseSet error = %v", err)
			}
			if limit := uint64(24 * len(doc)); got > limit {
				t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
			}
		})
	}
}
