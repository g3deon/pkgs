package permissions_test

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

// The seed corpus is committed under testdata/fuzz, taken from vectors.json, so a plain `go test`
// runs every seed as a test and a fuzz run starts from the interesting inputs.

// referenceGrammar is the Grammar block of the design, written as a regexp and not as the
// numbered steps Parse follows, so the two are independent. The reserved word is checked beside it.
var referenceGrammar = regexp.MustCompile(
	`^[a-z][a-z0-9_]{0,30}:[a-z][a-z0-9_]{0,30}\.[a-z][a-z0-9_]{0,30}(\.[a-z][a-z0-9_]{0,30})?$`)

var parseReasons = map[string]bool{
	"Empty": true, "Too long": true, "Invalid character": true, "No service": true, "Too many colons": true,
	"Too few segments": true, "Too many segments": true, "Empty segment": true, "Segment too long": true,
	"Segment must start with a letter": true, "Reserved word": true,
}

// referenceSplit splits a text that matches the grammar, without Parse.
var referenceSplit = regexp.MustCompile(`^([^:]+):([^.]+)\.([^.]+)(?:\.([^.]+))?$`)

func splitReference(text string) (service, domain, action, scope string) {
	m := referenceSplit.FindStringSubmatch(text)
	return m[1], m[2], m[3], m[4]
}

func FuzzParse(f *testing.F) {
	f.Fuzz(func(t *testing.T, text string) {
		got, err := permissions.Parse(text)
		wantValid := false
		if referenceGrammar.MatchString(text) {
			service, domain, action, _ := splitReference(text)
			wantValid = service != "all" && domain != "all" && action != "all"
		}
		if (err == nil) != wantValid {
			t.Fatalf("Parse(%q) error = %v, the reference grammar says valid = %v", text, err, wantValid)
		}
		if err != nil {
			if !fault.Is(err, permissions.ErrInvalidPermission) {
				t.Fatalf("Parse(%q) error = %v, want 91801", text, err)
			}
			if reason := pairsOf(err)["reason"]; !parseReasons[reason] {
				t.Fatalf("Parse(%q) reason = %q, not one of the documented reasons", text, reason)
			}
			if got != (permissions.Permission{}) {
				t.Fatalf("Parse(%q) = %+v with an error", text, got)
			}
			return
		}
		if got.String() != text {
			t.Fatalf("Parse(%q).String() = %q", text, got.String())
		}
		service, domain, action, scope := splitReference(text)
		if got.Service() != service || got.Name() != domain+"."+action || got.Scope() != scope {
			t.Fatalf("Parse(%q) = %q %q %q, the reference split is %q %q.%q %q", text,
				got.Service(), got.Name(), got.Scope(), service, domain, action, scope)
		}
		again, err := permissions.Parse(got.String())
		if err != nil || again != got {
			t.Fatalf("Parse(String()) = %+v, %v, want %+v", again, err, got)
		}
		if len(text) > permissions.MaxPermissionBytes {
			t.Fatalf("Parse(%q) accepted %d bytes", text, len(text))
		}
	})
}

func FuzzParseSet(f *testing.F) {
	f.Fuzz(func(t *testing.T, doc string) {
		data := []byte(doc)
		set, err := permissions.ParseSet(data)
		if err != nil {
			switch {
			case fault.Is(err, permissions.ErrInvalidSet), fault.Is(err, permissions.ErrInvalidPermission), fault.Is(err, permissions.ErrInvalidGrant):
			default:
				t.Fatalf("ParseSet error = %v, want 91801, 91802 or 91803", err)
			}
			if set.Len() != 0 {
				t.Fatalf("ParseSet returned grants with an error: %v", describe(set))
			}
			if !json.Valid(data) && !fault.Is(err, permissions.ErrInvalidSet) {
				t.Fatalf("ParseSet(%q) reported a semantic fault %v for a document that is not JSON", doc, err)
			}
			return
		}
		// Whatever ParseSet reads, encoding/json would also read as JSON: the reader is stricter.
		if !json.Valid(data) {
			t.Fatalf("ParseSet accepted %q, which is not valid JSON", doc)
		}
		first, err := json.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		back, err := permissions.ParseSet(first)
		if err != nil {
			t.Fatalf("ParseSet(canonical %s) error = %v", first, err)
		}
		second, _ := json.Marshal(back)
		if string(first) != string(second) {
			t.Fatalf("canonical JSON is not a fixed point: %s then %s", first, second)
		}
		if len(first) > len(data) {
			t.Fatalf("canonical %s is longer than the input %q", first, doc)
		}
		if !reflect.DeepEqual(describe(set), describe(back)) {
			t.Fatalf("the round trip changed the set: %v then %v", describe(set), describe(back))
		}
		// A decoded set agrees with the strict reader.
		var viaJSON permissions.Set
		if err := json.Unmarshal(data, &viaJSON); err != nil || !reflect.DeepEqual(describe(viaJSON), describe(set)) {
			t.Fatalf("json.Unmarshal(%q) = %v, %v, want %v", doc, describe(viaJSON), err, describe(set))
		}
	})
}

func FuzzAllows(f *testing.F) {
	f.Fuzz(func(t *testing.T, doc, permission, resource, extra, extraResource string) {
		set, err := permissions.ParseSet([]byte(doc))
		if err != nil {
			return
		}
		req, err := permissions.NewRequirement(permission, resource)
		if err != nil {
			if set.Can(permission) {
				p, perr := permissions.Parse(permission)
				if perr != nil || (p.Scope() != "" && p.Scope() != "all") {
					t.Fatalf("Can(%q) is true for a text that is not a requirement with no resource", permission)
				}
			}
			return
		}
		p, err := permissions.Parse(permission)
		if err != nil {
			t.Fatalf("NewRequirement accepted %q but Parse did not: %v", permission, err)
		}
		got := permissions.Allows(set, req)
		if want := oracleAllows(set, p, resource); got != want {
			t.Fatalf("set %v: Allows(%q on %q) = %v, the table says %v", describe(set), permission, resource, got, want)
		}
		if resource == "" && set.Can(permission) != got {
			t.Fatalf("Can(%q) = %v, Allows = %v", permission, set.Can(permission), got)
		}
		all, resources := set.Resources(permission)
		if scope := p.Scope(); scope != "" && scope != "all" {
			if want := all || slices.Contains(resources, resource); want != got {
				t.Fatalf("Resources(%q) = %v %q but Allows(%q) = %v", permission, all, resources, resource, got)
			}
			c := set.Coverage(permission)
			covered := c.Extent() == permissions.ExtentAll || (c.Extent() == permissions.ExtentSome && slices.Contains(c.Resources(), resource))
			if covered != got {
				t.Fatalf("Coverage(%q) = %v %q but Allows(%q) = %v", permission, c.Extent(), c.Resources(), resource, got)
			}
			if (c.Extent() == permissions.ExtentSome) != (len(c.Resources()) > 0) || !slices.IsSorted(c.Resources()) {
				t.Fatalf("Coverage(%q) = %v %q", permission, c.Extent(), c.Resources())
			}
		}
		// Adding a grant never takes a permission away, a limited one (extra on extraResource) included.
		var extraResources []string
		if extraResource != "" {
			extraResources = []string{extraResource}
		}
		if g, err := permissions.NewGrant(extra, extraResources...); err == nil && got {
			bigger, err := permissions.NewSet(append(set.Grants(), g)...)
			if err == nil && !permissions.Allows(bigger, req) {
				t.Fatalf("adding %q to %v took away %q on %q", extra, describe(set), permission, resource)
			}
		}
	})
}

func FuzzParseCatalog(f *testing.F) {
	f.Fuzz(func(t *testing.T, doc string) {
		data := []byte(doc)
		catalog, err := permissions.ParseCatalog(data)
		if err != nil {
			if !fault.Is(err, permissions.ErrInvalidCatalog) {
				t.Fatalf("ParseCatalog error = %v, want 91805", err)
			}
			if catalog.Service() != "" {
				t.Fatalf("ParseCatalog returned %q with an error", catalog.Service())
			}
			if !json.Valid(data) && pairsOf(err)["reason"] != "Malformed JSON" && pairsOf(err)["reason"] != "Too large" {
				t.Fatalf("ParseCatalog(%q) reason %q for a document that is not JSON", doc, pairsOf(err)["reason"])
			}
			return
		}
		if !json.Valid(data) {
			t.Fatalf("ParseCatalog accepted %q, which is not valid JSON", doc)
		}
		// What it read builds the same catalog again.
		again, err := permissions.NewCatalog(catalog.Service(), catalog.Permissions()...)
		if err != nil || !reflect.DeepEqual(again.Permissions(), catalog.Permissions()) || again.Service() != catalog.Service() {
			t.Fatalf("NewCatalog(ParseCatalog(%q)) = %v, %v", doc, again.Permissions(), err)
		}
		// Every declared shape is admitted by its own catalog.
		for _, d := range catalog.Permissions() {
			shapes := d.Scopes
			if len(shapes) == 0 {
				shapes = []string{""}
			}
			for _, scope := range shapes {
				text := catalog.Service() + ":" + d.Name
				var resources []string
				if scope != "" {
					text += "." + scope
					if scope != "all" {
						resources = []string{"1"}
					}
				}
				g, err := permissions.NewGrant(text, resources...)
				if err != nil {
					t.Fatalf("catalog %q declares %q but NewGrant refuses it: %v", doc, text, err)
				}
				if err := catalog.Check(g); err != nil {
					t.Fatalf("catalog %q declares %q but Check refuses it: %v", doc, text, err)
				}
			}
		}
	})
}
