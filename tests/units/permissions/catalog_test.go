package permissions_test

import (
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

const validCatalog = `{"service":"atta","permissions":[
	{"name":"jobs.retry","description":"Retry a failed job"},
	{"name":"agents.edit","description":"Edit an agent","scopes":["all","selected"]},
	{"name":"agents.read","description":"Read agents","scopes":["selected"]}
]}`

func mustCatalog(t testing.TB, doc string) permissions.Catalog {
	t.Helper()
	c, err := permissions.ParseCatalog([]byte(doc))
	if err != nil {
		t.Fatalf("ParseCatalog(%q) error = %v", doc, err)
	}
	return c
}

func TestNewCatalog_Valid(t *testing.T) {
	t.Parallel()
	defs := []permissions.Definition{
		{Name: "jobs.retry", Description: "Retry a failed job"},
		{Name: "agents.edit", Description: "Edit an agent", Scopes: []string{"all", "selected"}},
	}
	c, err := permissions.NewCatalog("atta", defs...)
	if err != nil {
		t.Fatalf("NewCatalog error = %v", err)
	}
	if c.Service() != "atta" {
		t.Errorf("Service() = %q, want atta", c.Service())
	}
	if got := c.Permissions(); !reflect.DeepEqual(got, defs) {
		t.Errorf("Permissions() = %+v, want %+v", got, defs)
	}
}

func TestCatalog_ClonesItsInput(t *testing.T) {
	t.Parallel()
	scopes := []string{"all", "selected"}
	defs := []permissions.Definition{{Name: "agents.edit", Description: "Edit", Scopes: scopes}}
	c, err := permissions.NewCatalog("atta", defs...)
	if err != nil {
		t.Fatal(err)
	}
	scopes[1] = "changed"
	defs[0].Name = "changed.too"
	got := c.Permissions()
	got[0].Scopes[0] = "changed again"
	if want := []permissions.Definition{{Name: "agents.edit", Description: "Edit", Scopes: []string{"all", "selected"}}}; !reflect.DeepEqual(c.Permissions(), want) {
		t.Errorf("Permissions() = %+v after the caller changed its slices, want %+v", c.Permissions(), want)
	}
}

func TestNewCatalog_Invalid(t *testing.T) {
	t.Parallel()
	ok := permissions.Definition{Name: "jobs.retry", Description: "x"}
	tests := []struct {
		name       string
		giveSvc    string
		giveDefs   []permissions.Definition
		wantReason string
		wantPairs  map[string]string
	}{
		{"an empty service", "", []permissions.Definition{ok}, "Empty segment", map[string]string{"field": "service", "index": "-", "name": "-"}},
		{"a capital in the service", "Atta", []permissions.Definition{ok}, "Invalid character", map[string]string{"field": "service"}},
		{"a dot in the service", "a.b", []permissions.Definition{ok}, "Invalid character", map[string]string{"field": "service"}},
		{"a service that starts with a digit", "1atta", []permissions.Definition{ok}, "Segment must start with a letter", map[string]string{"field": "service"}},
		{"a long service", repeat("a", 32), []permissions.Definition{ok}, "Segment too long", map[string]string{"field": "service"}},
		{"the reserved service", "all", []permissions.Definition{ok}, "Reserved word", map[string]string{"field": "service"}},
		{"the service goes before the permissions", "Atta", nil, "Invalid character", map[string]string{"field": "service"}},
		{"no permissions", "atta", nil, "No permissions", map[string]string{"field": "permissions", "index": "-"}},
		{"a name of one segment", "atta", []permissions.Definition{{Name: "jobs", Description: "x"}}, "Not domain.action",
			map[string]string{"field": "name", "index": "0", "name": "-"}},
		{"a name with a scope", "atta", []permissions.Definition{{Name: "jobs.retry.all", Description: "x"}}, "Not domain.action",
			map[string]string{"field": "name", "index": "0"}},
		{"a qualified name", "atta", []permissions.Definition{{Name: "atta:jobs.retry", Description: "x"}}, "Invalid character",
			map[string]string{"field": "name", "index": "0"}},
		{"an empty name", "atta", []permissions.Definition{{Name: "", Description: "x"}}, "Empty", map[string]string{"field": "name", "index": "0"}},
		{"a name over 63 bytes", "atta", []permissions.Definition{{Name: repeat("d", 32) + "." + repeat("a", 31), Description: "x"}}, "Too long",
			map[string]string{"field": "name", "index": "0"}},
		{"a segment over 31 bytes", "atta", []permissions.Definition{{Name: repeat("d", 32) + "." + repeat("a", 30), Description: "x"}}, "Segment too long",
			map[string]string{"field": "name", "index": "0"}},
		{"an empty domain", "atta", []permissions.Definition{{Name: ".retry", Description: "x"}}, "Empty segment", map[string]string{"field": "name", "index": "0"}},
		{"an action that starts with a digit", "atta", []permissions.Definition{{Name: "jobs.9", Description: "x"}}, "Segment must start with a letter",
			map[string]string{"field": "name", "index": "0"}},
		{"all as the action", "atta", []permissions.Definition{ok, {Name: "jobs.all", Description: "x"}}, "Reserved word",
			map[string]string{"field": "name", "index": "1", "name": "-"}},
		{"all as the domain", "atta", []permissions.Definition{{Name: "all.read", Description: "x"}}, "Reserved word",
			map[string]string{"field": "name", "index": "0"}},
		{"a name twice names the later one", "atta", []permissions.Definition{ok, {Name: "jobs.retry", Description: "y"}}, "Repeated name",
			map[string]string{"field": "name", "index": "1", "name": "jobs.retry"}},
		{"an empty description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: ""}}, "Empty",
			map[string]string{"field": "description", "index": "0", "name": "jobs.retry"}},
		{"a description over 256 bytes", "atta", []permissions.Definition{{Name: "jobs.retry", Description: repeat("x", 257)}}, "Too long",
			map[string]string{"field": "description", "index": "0", "name": "jobs.retry"}},
		{"256 bytes of two-byte runes is the cap, one more is not", "atta", []permissions.Definition{{Name: "jobs.retry", Description: repeat("é", 128) + "x"}}, "Too long",
			map[string]string{"field": "description", "index": "0"}},
		{"a newline in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "a\nb"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"a tab in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "a\tb"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"DEL in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "a\x7fb"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"NUL in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "a\x00b"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"NEL (U+0085) in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "a\u0085b"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"the last C1 control (U+009F) in the description", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "c1\u009f"}}, "Control character",
			map[string]string{"field": "description", "index": "0"}},
		{"too many scopes", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: scopes(permissions.MaxScopes + 1)}}, "Too many scopes",
			map[string]string{"field": "scopes", "index": "0", "name": "jobs.retry"}},
		{"the scope count is checked before the scopes", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: repeatedList("*", permissions.MaxScopes+1)}}, "Too many scopes",
			map[string]string{"field": "scopes", "index": "0"}},
		{"the description is checked before the scope count", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "", Scopes: scopes(permissions.MaxScopes + 1)}}, "Empty",
			map[string]string{"field": "description", "index": "0"}},
		{"the name is checked before the description", "atta", []permissions.Definition{{Name: "jobs", Description: ""}}, "Not domain.action",
			map[string]string{"field": "name", "index": "0"}},
		{"a scope that is not a segment", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: []string{"*"}}}, "Invalid character",
			map[string]string{"field": "scopes", "index": "0", "name": "jobs.retry"}},
		{"an empty scope", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: []string{""}}}, "Empty segment",
			map[string]string{"field": "scopes", "index": "0"}},
		{"a scope twice", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: []string{"all", "all"}}}, "Repeated scope",
			map[string]string{"field": "scopes", "index": "0"}},
		{"the first bad scope decides", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "x", Scopes: []string{"a", "Sel", "a"}}}, "Invalid character",
			map[string]string{"field": "scopes", "index": "0"}},
		{"the description is checked before the scopes", "atta", []permissions.Definition{{Name: "jobs.retry", Description: "", Scopes: []string{"*"}}}, "Empty",
			map[string]string{"field": "description", "index": "0"}},
		{"the first bad permission decides", "atta", []permissions.Definition{ok, {Name: "jobs.all", Description: ""}, {Name: "x", Description: "x"}}, "Reserved word",
			map[string]string{"field": "name", "index": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.NewCatalog(tt.giveSvc, tt.giveDefs...)
			wantFault(t, err, permissions.ErrInvalidCatalog, tt.wantReason, tt.wantPairs)
			if got.Service() != "" || got.Permissions() != nil {
				t.Errorf("NewCatalog returned %q with an error, want the zero Catalog", got.Service())
			}
		})
	}
}

// scopes is n distinct valid scope names.
func scopes(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = "s" + itoa(i)
	}
	return out
}

func repeatedList(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestNewCatalog_ScopesAtTheCap(t *testing.T) {
	t.Parallel()
	_, err := permissions.NewCatalog("atta", permissions.Definition{Name: "jobs.retry", Description: "x", Scopes: scopes(permissions.MaxScopes)})
	if err != nil {
		t.Errorf("NewCatalog with %d scopes error = %v", permissions.MaxScopes, err)
	}
}

func TestNewCatalog_DescriptionAcceptsWhatIsNotControl(t *testing.T) {
	t.Parallel()
	// U+00A0 and U+00A1 are the first runes after C1, U+0080 is its first; é is two bytes, one of them 0xA9.
	for _, d := range []string{"a\u00a0b", "¡", "é 😀", "a\u2028b", "a b"} {
		if _, err := permissions.NewCatalog("atta", permissions.Definition{Name: "jobs.retry", Description: d}); err != nil {
			t.Errorf("NewCatalog with description %q error = %v", d, err)
		}
	}
	err := func() error {
		_, err := permissions.NewCatalog("atta", permissions.Definition{Name: "jobs.retry", Description: "a\u0080b"})
		return err
	}()
	wantFault(t, err, permissions.ErrInvalidCatalog, "Control character", map[string]string{"field": "description"})
}

func TestNewCatalog_TooManyPermissions(t *testing.T) {
	t.Parallel()
	defs := make([]permissions.Definition, permissions.MaxCatalogPermissions+1)
	for i := range defs {
		defs[i] = permissions.Definition{Name: "d.p" + itoa(i), Description: "x"}
	}
	_, err := permissions.NewCatalog("atta", defs...)
	wantFault(t, err, permissions.ErrInvalidCatalog, "Too many permissions", map[string]string{"field": "permissions", "index": "-"})
	if _, err := permissions.NewCatalog("atta", defs[:permissions.MaxCatalogPermissions]...); err != nil {
		t.Errorf("NewCatalog at the cap error = %v", err)
	}
}

func TestParseCatalog_Valid(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	if c.Service() != "atta" || len(c.Permissions()) != 3 {
		t.Fatalf("catalog = %q with %d permissions, want atta with 3", c.Service(), len(c.Permissions()))
	}
	if got := c.Permissions()[1]; got.Name != "agents.edit" || !reflect.DeepEqual(got.Scopes, []string{"all", "selected"}) {
		t.Errorf("Permissions()[1] = %+v", got)
	}
	// An absent and an empty scopes are the same: a permission without a scope.
	for _, doc := range []string{
		`{"service":"atta","permissions":[{"name":"a.b","description":"x"}]}`,
		`{"service":"atta","permissions":[{"name":"a.b","description":"x","scopes":[]}]}`,
	} {
		got := mustCatalog(t, doc).Permissions()
		if got[0].Scopes != nil {
			t.Errorf("Scopes = %#v from %s, want nil", got[0].Scopes, doc)
		}
	}
}

func TestParseCatalog_Malformed(t *testing.T) {
	t.Parallel()
	one := func(def string) string { return `{"service":"atta","permissions":[` + def + `]}` }
	tests := []struct {
		name    string
		giveDoc string
	}{
		{"empty", ""},
		{"null", "null"},
		{"an array", "[]"},
		{"a string", `"atta"`},
		{"invalid UTF-8", one("{\"name\":\"a.b\",\"description\":\"\xff\"}")},
		{"a byte order mark", "\xef\xbb\xbf" + one(`{"name":"a.b","description":"x"}`)},
		{"trailing data", one(`{"name":"a.b","description":"x"}`) + " {}"},
		{"an unclosed document", `{"service":"atta","permissions":[`},
		{"a key in capitals", `{"Service":"atta","permissions":[]}`},
		{"an unknown key", `{"service":"atta","permissions":[],"extra":1}`},
		{"an unknown key in a permission", one(`{"name":"a.b","description":"x","extra":true}`)},
		{"a repeated service", `{"service":"atta","service":"atta","permissions":[]}`},
		{"a repeated permissions", `{"service":"atta","permissions":[],"permissions":[]}`},
		{"a repeated name", one(`{"name":"a.b","name":"a.b","description":"x"}`)},
		{"a repeated description", one(`{"name":"a.b","description":"x","description":"y"}`)},
		{"a repeated scopes", one(`{"name":"a.b","description":"x","scopes":[],"scopes":[]}`)},
		{"a repeat spelled with an escape", one(`{"name":"a.b","name":"a.b","description":"x"}`)},
		{"no service", `{"permissions":[{"name":"a.b","description":"x"}]}`},
		{"no permissions key", `{"service":"atta"}`},
		{"no name", one(`{"description":"x"}`)},
		{"no description", one(`{"name":"a.b"}`)},
		{"a number as the service", `{"service":1,"permissions":[]}`},
		{"null as the service", `{"service":null,"permissions":[]}`},
		{"permissions as an object", `{"service":"atta","permissions":{}}`},
		{"a permission that is a string", `{"service":"atta","permissions":["a.b"]}`},
		{"null scopes", one(`{"name":"a.b","description":"x","scopes":null}`)},
		{"scopes as a string", one(`{"name":"a.b","description":"x","scopes":"all"}`)},
		{"a number among the scopes", one(`{"name":"a.b","description":"x","scopes":[1]}`)},
		{"a lone high surrogate", one(`{"name":"a.b","description":"\ud800"}`)},
		{"a lone low surrogate in a scope", one(`{"name":"a.b","description":"x","scopes":["\udc00"]}`)},
		{"a trailing comma", `{"service":"atta","permissions":[],}`},
		{"a bad document hides a bad service", `{"service":"Atta","permissions":[`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.ParseCatalog([]byte(tt.giveDoc))
			wantFault(t, err, permissions.ErrInvalidCatalog, "Malformed JSON", map[string]string{"field": "-", "index": "-"})
			if got.Service() != "" {
				t.Errorf("ParseCatalog returned %q with an error, want the zero Catalog", got.Service())
			}
		})
	}
}

func TestParseCatalog_Accepts(t *testing.T) {
	t.Parallel()
	docs := []string{
		" \t\r\n" + validCatalog + "\n",
		`{"permissions":[{"description":"x","name":"a.b"}],"service":"atta"}`,
		`{"service":"atta","permissions":[{"name":"a.b","description":"é 😀"}]}`,
	}
	for _, doc := range docs {
		if _, err := permissions.ParseCatalog([]byte(doc)); err != nil {
			t.Errorf("ParseCatalog(%q) error = %v", doc, err)
		}
	}
}

func TestParseCatalog_TooLarge(t *testing.T) {
	t.Parallel()
	// The length decides, before the document is read.
	_, err := permissions.ParseCatalog([]byte(strings.Repeat("\xff", permissions.MaxDocumentBytes+1)))
	wantFault(t, err, permissions.ErrInvalidCatalog, "Too large", map[string]string{"field": "-"})
}

func TestParseCatalog_SemanticFaultsComeAfterStructure(t *testing.T) {
	t.Parallel()
	// A bad service in a document that is also malformed later is Malformed JSON.
	_, err := permissions.ParseCatalog([]byte(`{"service":"Atta","permissions":[{"name":"x"}]}`))
	wantFault(t, err, permissions.ErrInvalidCatalog, "Malformed JSON", nil)
	// And a bad name in an earlier permission does not hide a missing description in a later one.
	_, err = permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"x","description":"x"},{"name":"a.b"}]}`))
	wantFault(t, err, permissions.ErrInvalidCatalog, "Malformed JSON", nil)
}

func TestCatalog_Check(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	tests := []struct {
		name       string
		givePerm   string
		giveRes    []string
		wantReason string
	}{
		{"an unscoped permission", "atta:jobs.retry", nil, ""},
		{"scope all, declared", "atta:agents.edit.all", nil, ""},
		{"a declared limited scope", "atta:agents.edit.selected", []string{"1"}, ""},
		{"another declared limited scope", "atta:agents.read.selected", []string{"1"}, ""},
		{"another service", "godeye:jobs.retry", nil, "Other service"},
		{"another service wins over an unknown name", "godeye:jobs.cancel.all", nil, "Other service"},
		{"an undeclared name", "atta:jobs.cancel", nil, "Unknown permission"},
		{"a scope on an unscoped permission", "atta:jobs.retry.all", nil, "Scope not allowed"},
		{"a limited scope on an unscoped permission", "atta:jobs.retry.selected", []string{"1"}, "Scope not allowed"},
		{"no scope on a scoped permission", "atta:agents.edit", nil, "Scope required"},
		{"all not admitted", "atta:agents.read.all", nil, "Scope not admitted"},
		{"a limited scope not declared", "atta:agents.edit.teams", []string{"1"}, "Scope not admitted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			g := mustGrant(t, tt.givePerm, tt.giveRes...)
			err := c.Check(g)
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("Check(%q) error = %v", tt.givePerm, err)
				}
				return
			}
			wantFault(t, err, permissions.ErrNotInCatalog, tt.wantReason, map[string]string{"permission": tt.givePerm})
		})
	}
}

func TestCatalog_Check_ZeroValues(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	wantFault(t, c.Check(permissions.Grant{}), permissions.ErrInvalidGrant, "Zero grant", map[string]string{"permission": "-"})

}

func TestCatalog_ZeroCatalogRefusesEverything(t *testing.T) {
	t.Parallel()
	// A catalog that failed to load and was ignored has no service: Host must not pass a set by
	// accident, so Check and CheckSet say so instead of finding nothing to refuse.
	var zero permissions.Catalog
	want := map[string]string{"field": "-", "index": "-", "name": "-", "permission": "-"}
	wantFault(t, zero.Check(mustGrant(t, "atta:jobs.retry")), permissions.ErrInvalidCatalog, "Zero catalog", want)
	wantFault(t, zero.Check(permissions.Grant{}), permissions.ErrInvalidCatalog, "Zero catalog", want)
	wantFault(t, zero.CheckSet(mustSet(t, `["atta:jobs.retry"]`)), permissions.ErrInvalidCatalog, "Zero catalog", want)
	wantFault(t, zero.CheckSet(permissions.Set{}), permissions.ErrInvalidCatalog, "Zero catalog", want)

	// A zero Grant on a valid catalog is still a grant fault, not a catalog one.
	c := mustCatalog(t, validCatalog)
	wantFault(t, c.Check(permissions.Grant{}), permissions.ErrInvalidGrant, "Zero grant", nil)
}

func TestCatalog_Admit_ZeroCatalog(t *testing.T) {
	t.Parallel()
	// The zero catalog admits nothing and says so, whatever the set: never an empty set that Host
	// could take for "nothing granted" or the set itself that it could take for admitted.
	var zero permissions.Catalog
	want := map[string]string{"field": "-", "index": "-", "name": "-", "permission": "-"}
	for name, set := range map[string]permissions.Set{
		"an empty set":      mustSet(t, `[]`),
		"a set with grants": mustSet(t, `["atta:jobs.retry",{"permission":"atta:agents.edit.selected","resources":["1"]}]`),
		"the zero set":      {},
	} {
		admitted, refused, err := zero.Admit(set)
		wantFault(t, err, permissions.ErrInvalidCatalog, "Zero catalog", want)
		if admitted.Len() != 0 || refused != nil {
			t.Errorf("%s: Admit = %d grants, %v, want the zero Set and nil", name, admitted.Len(), refused)
		}
	}
}

func TestCatalog_Admit_KeepsResources(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	set := mustSet(t, `[
		{"permission":"atta:agents.edit.selected","resources":["7","12","1"]},
		"atta:agents.read.all",
		"godeye:anything.goes.all"
	]`)
	admitted, refused, err := c.Admit(set)
	if err != nil {
		t.Fatalf("Admit error = %v", err)
	}
	if got, want := describe(admitted), []string{"atta:agents.edit.selected|1,12,7"}; !reflect.DeepEqual(got, want) {
		t.Errorf("admitted = %q, want %q", got, want)
	}
	if want := []permissions.Refused{{Permission: "atta:agents.read.all", Reason: "Scope not admitted"}}; !reflect.DeepEqual(refused, want) {
		t.Errorf("refused = %+v, want %+v", refused, want)
	}
	// The set it was given is not changed.
	if got := describe(set); len(got) != 3 {
		t.Errorf("the set changed: %q", got)
	}
}

func TestCatalog_CheckSet(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	tests := []struct {
		name       string
		giveSet    string
		wantReason string
		wantPerm   string
	}{
		{"empty", `[]`, "", ""},
		{"valid", `["atta:jobs.retry","atta:agents.edit.all",{"permission":"atta:agents.read.selected","resources":["1"]}]`, "", ""},
		{"other services are not its business", `["godeye:anything.goes.all","other:x.y"]`, "", ""},
		{"the first failure in canonical order", `["atta:jobs.retry","atta:agents.read.all","atta:agents.edit"]`, "Scope required", "atta:agents.edit"},
		{"canonical order, not document order", `["atta:zzz.y","atta:agents.read.all"]`, "Scope not admitted", "atta:agents.read.all"},
		{"an unknown permission", `["atta:jobs.cancel"]`, "Unknown permission", "atta:jobs.cancel"},
		{"a service that merely starts like the catalog's", `["attax:jobs.cancel"]`, "", ""},
		{"all where the catalog dropped it, the case Host must catch", `["atta:agents.read.all"]`, "Scope not admitted", "atta:agents.read.all"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := c.CheckSet(mustSet(t, tt.giveSet))
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("CheckSet error = %v", err)
				}
				return
			}
			wantFault(t, err, permissions.ErrNotInCatalog, tt.wantReason, map[string]string{"permission": tt.wantPerm})
		})
	}
}

func TestCatalog_ZeroValue(t *testing.T) {
	t.Parallel()
	var c permissions.Catalog
	if c.Service() != "" || c.Permissions() != nil {
		t.Errorf("zero Catalog = %q %v, want empty", c.Service(), c.Permissions())
	}
}

// A denial is held to the rules of the grant of the same text, except that a denial of scope all is
// admitted on any permission declared with scopes, whether or not all is one of them (D5).
func TestCatalog_Check_Denials(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	tests := []struct {
		name       string
		givePerm   string
		giveRes    []string
		wantReason string
	}{
		{"an unscoped permission", "atta:jobs.retry", nil, ""},
		{"scope all, declared", "atta:agents.edit.all", nil, ""},
		{"scope all, not declared, on a permission with scopes", "atta:agents.read.all", nil, ""},
		{"a declared list", "atta:agents.read.selected", []string{"1"}, ""},
		{"another declared list", "atta:agents.edit.selected", []string{"1", "2"}, ""},
		{"a list that is not declared", "atta:agents.edit.teams", []string{"1"}, "Scope not admitted"},
		{"scope all on a permission without scopes", "atta:jobs.retry.all", nil, "Scope not allowed"},
		{"a list on a permission without scopes", "atta:jobs.retry.selected", []string{"1"}, "Scope not allowed"},
		{"no scope on a scoped permission", "atta:agents.read", nil, "Scope required"},
		{"a name that is not declared", "atta:jobs.cancel", nil, "Unknown permission"},
		{"a mistyped name, with scope all", "atta:agent.read.all", nil, "Unknown permission"},
		{"another service", "godeye:jobs.retry", nil, "Other service"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := c.Check(mustDenial(t, tt.givePerm, tt.giveRes...))
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("Check(deny %q) error = %v", tt.givePerm, err)
				}
				return
			}
			wantFault(t, err, permissions.ErrNotInCatalog, tt.wantReason, map[string]string{"permission": tt.givePerm})
		})
	}
	// The same text as a grant is refused where its denial is admitted: only the denial of all differs.
	wantFault(t, c.Check(mustGrant(t, "atta:agents.read.all")), permissions.ErrNotInCatalog, "Scope not admitted",
		map[string]string{"permission": "atta:agents.read.all"})
	// A catalog has no key for a denial.
	_, err := permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"a.b","description":"x","deny":true}]}`))
	wantFault(t, err, permissions.ErrInvalidCatalog, "Malformed JSON", nil)
}

func TestCatalog_CheckSet_Denials(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	tests := []struct {
		name       string
		giveSet    string
		wantReason string
		wantPerm   string
	}{
		{"declared denials", `["atta:jobs.retry",{"permission":"atta:agents.read.all","deny":true},{"permission":"atta:agents.edit.selected","resources":["1"],"deny":true}]`, "", ""},
		{"a refused denial that comes first", `[{"permission":"atta:agents.edit.teams","resources":["1"],"deny":true},"atta:zzz.y"]`, "Scope not admitted", "atta:agents.edit.teams"},
		{"a refused denial that comes second", `["atta:agents.edit.all",{"permission":"atta:jobs.cancel","deny":true}]`, "Unknown permission", "atta:jobs.cancel"},
		{"a refused denial before a refused grant", `["atta:jobs.zzz",{"permission":"atta:agents.edit.teams","resources":["1"],"deny":true}]`, "Scope not admitted", "atta:agents.edit.teams"},
		{"a refused grant before a refused denial", `["atta:agents.edit",{"permission":"atta:jobs.cancel","deny":true}]`, "Scope required", "atta:agents.edit"},
		{"the grant and the denial of one text, the grant first", `["atta:agents.read.all",{"permission":"atta:agents.read.all","deny":true}]`, "Scope not admitted", "atta:agents.read.all"},
		{"another service has its own denials", `[{"permission":"godeye:x.y","deny":true},{"permission":"other:x.y.z","resources":["1"],"deny":true}]`, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := c.CheckSet(mustSet(t, tt.giveSet))
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("CheckSet error = %v", err)
				}
				return
			}
			wantFault(t, err, permissions.ErrNotInCatalog, tt.wantReason, map[string]string{"permission": tt.wantPerm})
		})
	}
}

// Admit keeps every denial of its service, declared or not, and never lists one as refused: a denial
// only takes access away, so dropping one the catalog no longer declares would give it back.
func TestCatalog_Admit_KeepsEveryDenial(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	set := mustSet(t, `[
		"atta:agents.read.all",
		{"permission":"atta:agents.read.selected","resources":["7"]},
		{"permission":"atta:agents.read.all","deny":true},
		{"permission":"atta:agents.edit.teams","resources":["1"],"deny":true},
		{"permission":"atta:jobs.cancel","deny":true},
		{"permission":"atta:agents.edit.selected","resources":["2"],"deny":true},
		{"permission":"atta:jobs.retry.all","deny":true},
		{"permission":"godeye:x.y","deny":true}
	]`)
	admitted, refused, err := c.Admit(set)
	if err != nil {
		t.Fatalf("Admit error = %v", err)
	}
	want := []string{
		"atta:agents.edit.selected|2|deny",
		"atta:agents.edit.teams|1|deny",
		"atta:agents.read.all||deny",
		"atta:agents.read.selected|7",
		"atta:jobs.cancel||deny",
		"atta:jobs.retry.all||deny",
	}
	if got := describe(admitted); !reflect.DeepEqual(got, want) {
		t.Errorf("admitted = %q, want %q", got, want)
	}
	// Only the grant is refused, in Check's words.
	if want := []permissions.Refused{{Permission: "atta:agents.read.all", Reason: "Scope not admitted"}}; !reflect.DeepEqual(refused, want) {
		t.Errorf("refused = %+v, want %+v", refused, want)
	}
	// The admitted set denies, for the catalog's service, exactly what the set denies.
	for _, req := range everyRequirement(t) {
		if !strings.HasPrefix(req.Permission(), "atta:") {
			continue
		}
		for _, owned := range []bool{false, true} {
			r := req.Owned(owned)
			if got, want := permissions.Denies(admitted, r), permissions.Denies(set, r); got != want {
				t.Errorf("Denies(admitted, %q on %q) = %v, the set says %v", r.Permission(), r.Resource(), got, want)
			}
		}
	}
	// And its index is built: it was made by a set that has denials.
	if !permissions.Denies(admitted, mustRequirement(t, "atta:agents.edit.selected", "2")) ||
		!admitted.Denied("atta:agents.read.selected").All() {
		t.Error("the admitted set lost the index of its denials")
	}
	if set.Len() != 8 {
		t.Errorf("the set changed: %d entries", set.Len())
	}
}

func TestCatalog_Admit_OtherServicesDenialsAreInNeither(t *testing.T) {
	t.Parallel()
	c := mustCatalog(t, validCatalog)
	set := mustSet(t, `[
		{"permission":"godeye:x.y","deny":true},
		{"permission":"godeye:a.b.selected","resources":["1"],"deny":true},
		{"permission":"attax:a.b","deny":true},
		"atta:jobs.retry"
	]`)
	admitted, refused, err := c.Admit(set)
	if err != nil {
		t.Fatalf("Admit error = %v", err)
	}
	if got, want := describe(admitted), []string{"atta:jobs.retry|"}; !reflect.DeepEqual(got, want) {
		t.Errorf("admitted = %q, want %q", got, want)
	}
	if len(refused) != 0 {
		t.Errorf("refused = %+v, want none", refused)
	}
	if permissions.Denies(admitted, mustRequirement(t, "godeye:x.y", "")) {
		t.Error("the admitted set denies another service's permission")
	}
}

func TestCatalog_ZeroCatalogRefusesDenials(t *testing.T) {
	t.Parallel()
	var zero permissions.Catalog
	wantFault(t, zero.Check(mustDenial(t, "atta:jobs.retry")), permissions.ErrInvalidCatalog, "Zero catalog", nil)
	set := mustSet(t, `[{"permission":"atta:jobs.retry","deny":true}]`)
	wantFault(t, zero.CheckSet(set), permissions.ErrInvalidCatalog, "Zero catalog", nil)
	admitted, refused, err := zero.Admit(set)
	wantFault(t, err, permissions.ErrInvalidCatalog, "Zero catalog", nil)
	if admitted.Len() != 0 || refused != nil {
		t.Errorf("Admit = %v, %v, want the zero Set and nil", describe(admitted), refused)
	}
}
