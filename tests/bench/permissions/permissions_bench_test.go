package permissions_test

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// The results go to these, so the compiler cannot drop the work that makes them.
var (
	sinkPermission permissions.Permission
	sinkSet        permissions.Set
	sinkBool       bool
	sinkErr        error
	sinkCoverage   permissions.Coverage
	sinkStrings    []string
)

// setDocument writes a set of count grants of a typical mix: seven in ten without a scope, two in ten
// with scope all and one in ten with ten resources. The same count gives the same document.
func setDocument(count int) string {
	items := make([]string, count)
	for i := range items {
		name := "atta:d.p" + strconv.Itoa(i)
		switch {
		case i%10 == 0:
			resources := make([]string, 10)
			for r := range resources {
				resources[r] = `"` + strconv.Itoa(1_700_000_000+i*10+r) + `"`
			}
			items[i] = `{"permission":"` + name + `.selected","resources":[` + strings.Join(resources, ",") + `]}`
		case i%5 == 0:
			items[i] = `"` + name + `.all"`
		default:
			items[i] = `"` + name + `"`
		}
	}
	return "[" + strings.Join(items, ",") + "]"
}

func mustSet(b *testing.B, count int) permissions.Set {
	b.Helper()
	set, err := permissions.ParseSet([]byte(setDocument(count)))
	if err != nil {
		b.Fatal(err)
	}
	return set
}

func BenchmarkParse(b *testing.B) {
	for _, text := range []string{"atta:jobs.retry", "atta:agents.edit.selected", strings.Repeat("a", 31) + ":" + strings.Repeat("b", 31) + "." + strings.Repeat("c", 31) + "." + strings.Repeat("d", 31)} {
		b.Run(strconv.Itoa(len(text))+"B", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkPermission, sinkErr = permissions.Parse(text)
			}
		})
	}
	b.Run("refused", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			sinkPermission, sinkErr = permissions.Parse("atta:jobs.*")
		}
	})
}

func BenchmarkParseSet(b *testing.B) {
	for _, count := range []int{10, 100} {
		doc := []byte(setDocument(count))
		b.Run(fmt.Sprintf("%d_grants", count), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkSet, sinkErr = permissions.ParseSet(doc)
			}
		})
		// The cost of reading the same bytes with encoding/json into []any and nothing else: a weaker
		// reader (it folds key case, keeps duplicates and checks no rule), so it is a floor, not a
		// like-for-like.
		b.Run(fmt.Sprintf("%d_grants_encoding_json_floor", count), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				var v []any
				sinkErr = json.Unmarshal(doc, &v)
			}
		})
	}
	// 1,024 grants of one resource each for one permission, which merge into one grant of 1,024: the
	// shape that made a merge allocate a new list for every repeat.
	repeats := make([]string, 1024)
	for i := range repeats {
		repeats[i] = `{"permission":"atta:d.p.selected","resources":["` + strconv.Itoa(i) + `"]}`
	}
	doc := []byte("[" + strings.Join(repeats, ",") + "]")
	b.Run("1024_repeats", func(b *testing.B) {
		b.SetBytes(int64(len(doc)))
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			sinkSet, sinkErr = permissions.ParseSet(doc)
		}
	})
}

func BenchmarkMarshalJSON(b *testing.B) {
	set := mustSet(b, 100)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, sinkErr = set.MarshalJSON()
	}
}

func BenchmarkAllows(b *testing.B) {
	set := mustSet(b, 100) // p0 is a limited grant with ten resources, p5 has scope all, p1 has no scope
	req := func(permission, resource string) permissions.Requirement {
		r, err := permissions.NewRequirement(permission, resource)
		if err != nil {
			b.Fatal(err)
		}
		return r
	}
	for _, c := range []struct {
		name string
		req  permissions.Requirement
		want bool
	}{
		{"unscoped_hit", req("atta:d.p1", ""), true},
		{"unscoped_miss", req("atta:d.p1000", ""), false},
		{"all_hit", req("atta:d.p5.all", ""), true},
		{"limited_hit_through_all", req("atta:d.p5.selected", "42"), true},
		{"limited_hit_through_list", req("atta:d.p0.selected", "1700000005"), true},
		{"limited_miss", req("atta:d.p0.selected", "42"), false},
		{"limited_miss_no_grant", req("atta:d.p1.selected", "42"), false},
	} {
		b.Run(c.name, func(b *testing.B) {
			if permissions.Allows(set, c.req) != c.want {
				b.Fatalf("Allows = %v, want %v", !c.want, c.want)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkBool = permissions.Allows(set, c.req)
			}
		})
	}
}

func BenchmarkCan(b *testing.B) {
	set := mustSet(b, 100)
	for _, c := range []struct{ name, text string }{
		{"hit", "atta:d.p1"},
		{"miss", "atta:d.p1000"},
		{"limited", "atta:d.p0.selected"},
		{"refused", "atta:d.*"},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkBool = set.Can(c.text)
			}
		})
	}
}

func BenchmarkNewRequirement(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, sinkErr = permissions.NewRequirement("atta:agents.edit.selected", "12")
	}
}

func BenchmarkParseCatalog(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"service":"atta","permissions":[`)
	for i := 0; i < 100; i++ {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(`{"name":"d.p` + strconv.Itoa(i) + `","description":"A permission","scopes":["all","selected"]}`)
	}
	sb.WriteString(`]}`)
	doc := []byte(sb.String())
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, sinkErr = permissions.ParseCatalog(doc)
	}
}

func BenchmarkCoverage(b *testing.B) {
	set := mustSet(b, 100) // p0 is a limited grant with ten resources, p5 has scope all, p1 has no scope
	for _, c := range []struct {
		name, text string
		want       permissions.Extent
	}{
		{"none", "atta:d.p1.selected", permissions.ExtentNone},
		{"some_of_10", "atta:d.p0.selected", permissions.ExtentSome},
		{"all", "atta:d.p5.selected", permissions.ExtentAll},
	} {
		b.Run(c.name, func(b *testing.B) {
			if got := set.Coverage(c.text).Extent(); got != c.want {
				b.Fatalf("Coverage extent = %v, want %v", got, c.want)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkCoverage = set.Coverage(c.text)
				sinkStrings = sinkCoverage.Resources()
			}
		})
	}
}

// admitCatalog declares the permissions setDocument(100) grants, with the scope each one has there;
// the first skipped unscoped ones are left out, so that many of the set's grants are refused.
func admitCatalog(b *testing.B, skipped int) permissions.Catalog {
	b.Helper()
	var defs []permissions.Definition
	for i := 0; i < 100; i++ {
		def := permissions.Definition{Name: "d.p" + strconv.Itoa(i), Description: "A permission"}
		switch {
		case i%10 == 0:
			def.Scopes = []string{"selected"}
		case i%5 == 0:
			def.Scopes = []string{"all"}
		case skipped > 0:
			skipped--
			continue
		}
		defs = append(defs, def)
	}
	catalog, err := permissions.NewCatalog("atta", defs...)
	if err != nil {
		b.Fatal(err)
	}
	return catalog
}

func BenchmarkAdmit(b *testing.B) {
	set := mustSet(b, 100)
	for _, c := range []struct {
		name        string
		skipped     int
		wantRefused int
	}{
		{"100_admitted", 0, 0},
		{"10_refused", 10, 10},
	} {
		catalog := admitCatalog(b, c.skipped)
		b.Run(c.name, func(b *testing.B) {
			admitted, refused, err := catalog.Admit(set)
			if err != nil || len(refused) != c.wantRefused || admitted.Len() != 100-c.wantRefused {
				b.Fatalf("Admit = %d admitted, %d refused, %v; want %d refused", admitted.Len(), len(refused), err, c.wantRefused)
			}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkSet, _, sinkErr = catalog.Admit(set)
			}
		})
	}
}

// BenchmarkNewSet measures the three shapes of a list of grants that differ in how many distinct
// permissions they hold: 1,024 distinct, 1,024 copies of one grant (which must add nothing) and 1,024
// grants of one resource each that merge into one.
func BenchmarkNewSet(b *testing.B) {
	distinct := make([]permissions.Grant, 1024)
	same := make([]permissions.Grant, 1024)
	merged := make([]permissions.Grant, 1024)
	one, err := permissions.NewGrant("atta:d.p.selected", "1", "2", "3")
	if err != nil {
		b.Fatal(err)
	}
	for i := range distinct {
		if distinct[i], err = permissions.NewGrant("atta:d.p"+strconv.Itoa(i)+".selected", "1"); err != nil {
			b.Fatal(err)
		}
		same[i] = one
		if merged[i], err = permissions.NewGrant("atta:d.p.selected", strconv.Itoa(i)); err != nil {
			b.Fatal(err)
		}
	}
	for _, c := range []struct {
		name   string
		grants []permissions.Grant
	}{{"1024_distinct", distinct}, {"1024_same", same}, {"1024_merging", merged}} {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				sinkSet, sinkErr = permissions.NewSet(c.grants...)
			}
		})
	}
}
