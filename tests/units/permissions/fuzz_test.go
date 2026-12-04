package permissions_test

import (
	"encoding/json"
	"reflect"
	"regexp"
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
	f.Fuzz(func(t *testing.T, doc, permission, resource, extra, extraResource string, owned, deny bool) {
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
		req = req.Owned(owned)
		got := permissions.Allows(set, req)
		if want := oracleAllows(set, p, resource, req.IsOwned()); got != want {
			t.Fatalf("set %v: Allows(%q on %q, owned %v) = %v, the table says %v", describe(set), permission, resource, owned, got, want)
		}
		denies := permissions.Denies(set, req)
		if want := oracleDenies(set, p, resource); denies != want {
			t.Fatalf("set %v: Denies(%q on %q) = %v, the table says %v", describe(set), permission, resource, denies, want)
		}
		if denies && got {
			t.Fatalf("set %v: %q on %q is denied and allowed", describe(set), permission, resource)
		}
		if resource == "" && set.Can(permission) != got {
			t.Fatalf("Can(%q) = %v, Allows = %v", permission, set.Can(permission), got)
		}
		// Property 7: for a resource scope, Coverage's Covers is Allows, and Denied's Covers is Denies.
		if resource != "" {
			if c := set.Coverage(permission); c.Covers(resource, req.IsOwned()) != got {
				t.Fatalf("set %v: Coverage(%q) = %v, Covers(%q, owned %v) = %v, Allows = %v", describe(set), permission, c.Extent(), resource, owned, c.Covers(resource, req.IsOwned()), got)
			}
			if d := set.Denied(permission); d.Covers(resource) != denies {
				t.Fatalf("set %v: Denied(%q).Covers(%q) = %v, Denies = %v", describe(set), permission, resource, d.Covers(resource), denies)
			}
		}
		// Ownership only adds, and a set with no own grant ignores it.
		if notOwned := permissions.Allows(set, req.Owned(false)); notOwned && !permissions.Allows(set, req.Owned(true)) {
			t.Fatalf("set %v: Owned(true) took away %q on %q", describe(set), permission, resource)
		}

		// Properties 1 to 3, with one more entry (extra on extraResource, a denial when deny): grants only
		// add, denials only take, and a denial wins.
		var extraResources []string
		if extraResource != "" {
			extraResources = []string{extraResource}
		}
		build := permissions.NewGrant
		if deny {
			build = permissions.NewDenial
		}
		entry, err := build(extra, extraResources...)
		if err != nil {
			return
		}
		bigger, err := permissions.NewSet(append(set.Grants(), entry)...)
		if err != nil {
			return
		}
		after := permissions.Allows(bigger, req)
		switch {
		case !deny && got && !after:
			t.Fatalf("adding the grant %q to %v took away %q on %q", extra, describe(set), permission, resource)
		case deny && !got && after:
			t.Fatalf("adding the denial %q to %v gave %q on %q", extra, describe(set), permission, resource)
		case denies && after:
			t.Fatalf("%q on %q is denied by %v and allowed after adding %q", permission, resource, describe(set), extra)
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
