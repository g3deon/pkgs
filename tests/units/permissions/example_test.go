package permissions_test

import (
	"fmt"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

func Example() {
	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]`))
	fmt.Println(granted.Len(), err)

	fmt.Println(permissions.Allows(granted, permissions.MustRequire("atta:jobs.retry")))

	edit := permissions.MustRequire("atta:agents.edit.selected")
	for _, id := range []string{"12", "8"} {
		onAgent, _ := edit.On(id) // an error only for an id that is not 1 to 64 of A-Za-z0-9_-
		fmt.Println(id, permissions.Allows(granted, onAgent))
	}

	_, err = permissions.Parse("atta:jobs.*")
	fmt.Println(err)
	// Output:
	// 2 <nil>
	// true
	// 12 true
	// 8 false
	// 91801 Invalid permission reason=Invalid character
}

func ExampleParse() {
	p, err := permissions.Parse("atta:agents.edit.selected")
	fmt.Println(p.Service(), p.Name(), p.Scope(), err)
	// Output: atta agents.edit selected <nil>
}

func ExampleParse_fault() {
	for _, text := range []string{"atta:jobs.all", "jobs.retry", "Atta:jobs.retry"} {
		_, err := permissions.Parse(text)
		if fault.Is(err, permissions.ErrInvalidPermission) {
			fmt.Println(err)
		}
	}
	// Output:
	// 91801 Invalid permission reason=Reserved word
	// 91801 Invalid permission reason=No service
	// 91801 Invalid permission reason=Invalid character
}

func ExampleParseSet() {
	set, err := permissions.ParseSet([]byte(` [ "godeye:x.y", {"resources": ["7", "12", "7"], "permission": "atta:agents.edit.selected"}, "atta:jobs.retry" ] `))
	if err != nil {
		fmt.Println(err)
		return
	}
	canonical, _ := set.MarshalJSON()
	fmt.Println(string(canonical))
	// Output: [{"permission":"atta:agents.edit.selected","resources":["12","7"]},"atta:jobs.retry","godeye:x.y"]
}

func ExampleParseSet_fault() {
	// The structure of the document comes first, so a bad permission after a bad element is not reported.
	_, err := permissions.ParseSet([]byte(`["atta:jobs.*", 5]`))
	fmt.Println(err)

	_, err = permissions.ParseSet([]byte(`["atta:jobs.retry", {"permission": "atta:agents.edit.all", "resources": ["1"]}]`))
	fmt.Println(err)
	// Output:
	// 91803 Invalid permission set reason=Malformed JSON
	// 91802 Invalid grant permission=atta:agents.edit.all reason=Resources not allowed grant=1
}

func ExampleAllows() {
	granted := mustSetForExample(`[
		"atta:jobs.retry",
		"atta:agents.read.all",
		{"permission": "atta:agents.edit.selected", "resources": ["12"]}
	]`)
	for _, c := range []struct{ permission, resource string }{
		{"atta:jobs.retry", ""},              // the exact permission
		{"atta:agents.read.selected", "999"}, // all covers any resource of its permission
		{"atta:agents.edit.selected", "12"},  // a listed resource
		{"atta:agents.edit.selected", "13"},  // an unlisted one
		{"atta:agents.edit.all", ""},         // a limited grant never satisfies all
		{"atta:agents.read", ""},             // all never satisfies a requirement without a scope
		{"godeye:jobs.retry", ""},            // another service
	} {
		required, err := permissions.NewRequirement(c.permission, c.resource)
		if err != nil {
			fmt.Println(err)
			continue
		}
		fmt.Println(c.permission, c.resource, permissions.Allows(granted, required))
	}
	// Output:
	// atta:jobs.retry  true
	// atta:agents.read.selected 999 true
	// atta:agents.edit.selected 12 true
	// atta:agents.edit.selected 13 false
	// atta:agents.edit.all  false
	// atta:agents.read  false
	// godeye:jobs.retry  false
}

func ExampleSet_Can() {
	granted := mustSetForExample(`["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12"]}]`)
	fmt.Println(granted.Can("atta:jobs.retry"))
	fmt.Println(granted.Can("atta:jobs.cancel"))
	// A limited permission needs a resource, so a route checks it inside its handler with Allows,
	// after loading that resource within the caller's organization (package doc, Behind httpserver).
	fmt.Println(granted.Can("atta:agents.edit.selected"))
	// Output:
	// true
	// false
	// false
}

func ExampleSet_Coverage() {
	granted := mustSetForExample(`[
		{"permission": "atta:agents.read.selected", "resources": ["7", "12"]},
		"atta:agents.read.own",
		{"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true},
		"atta:users.read.all",
		{"permission": "atta:users.read.selected", "resources": ["3"], "deny": true}
	]`)
	// A handler that lists what the caller may see asks for the coverage and answers each of the eight
	// extents apart; the default answers nothing, so a new extent never shows more than it should.
	for _, text := range []string{"atta:agents.read.selected", "atta:users.read.selected", "atta:jobs.read.selected"} {
		switch coverage := granted.Coverage(text); coverage.Extent() {
		case permissions.ExtentAll:
			fmt.Println(text, "all: no filter by ID, the organization's filter stays")
		case permissions.ExtentAllExcept:
			fmt.Println(text, "all except:", coverage.Except())
		case permissions.ExtentSome:
			fmt.Println(text, "some:", coverage.Resources())
		case permissions.ExtentOwn:
			fmt.Println(text, "own: only what the caller owns")
		case permissions.ExtentSomeOrOwn:
			fmt.Println(text, "some or own:", coverage.Resources())
		case permissions.ExtentOwnExcept:
			fmt.Println(text, "own except:", coverage.Except())
		case permissions.ExtentSomeOrOwnExcept:
			fmt.Println(text, "some or own except:", coverage.Resources(), coverage.Except())
		default:
			fmt.Println(text, "none: answer an empty list and run no query")
		}
	}
	// Output:
	// atta:agents.read.selected some or own except: [7] [12]
	// atta:users.read.selected all except: [3]
	// atta:jobs.read.selected none: answer an empty list and run no query
}

func ExampleSet_Denied() {
	granted := mustSetForExample(`[
		{"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true},
		{"permission": "atta:teams.read.all", "deny": true}
	]`)
	// What a set denies of a permission, under every scope: the IDs, or the whole permission.
	fmt.Println(granted.Denied("atta:agents.read.own").Resources())
	fmt.Println(granted.Denied("atta:teams.read.selected").All())
	fmt.Println(granted.Denied("atta:jobs.retry").All())
	// Output:
	// [12]
	// true
	// false
}

func ExampleCatalog_Check() {
	catalog, err := permissions.ParseCatalog([]byte(`{"service": "atta", "permissions": [
		{"name": "jobs.retry", "description": "Retry a failed job"},
		{"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "selected"]}
	]}`))
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, text := range []string{"atta:jobs.retry", "atta:jobs.cancel", "atta:agents.edit", "atta:agents.edit.teams", "godeye:jobs.retry"} {
		grant, err := permissions.NewGrant(text, "1")
		if err != nil {
			// jobs.retry takes no resources: Com builds it without any.
			grant, _ = permissions.NewGrant(text)
		}
		fmt.Println(text, catalog.Check(grant) == nil)
	}
	// Output:
	// atta:jobs.retry true
	// atta:jobs.cancel false
	// atta:agents.edit false
	// atta:agents.edit.teams false
	// godeye:jobs.retry false
}

func ExampleCatalog_CheckSet() {
	catalog, _ := permissions.NewCatalog("atta",
		permissions.Definition{Name: "agents.read", Description: "Read agents", Scopes: []string{"selected"}})
	// A set built when the catalog still declared all: CheckSet refuses it whole, which is what Com wants.
	granted := mustSetForExample(`["atta:agents.read.all"]`)
	fmt.Println(catalog.CheckSet(granted))
	// Output: 91806 The permission is not in the catalog permission=atta:agents.read.all reason=Scope not admitted
}

func ExampleCatalog_Admit() {
	catalog, _ := permissions.NewCatalog("atta",
		permissions.Definition{Name: "jobs.retry", Description: "Retry a failed job"},
		permissions.Definition{Name: "agents.read", Description: "Read agents", Scopes: []string{"selected"}})
	// A set built when the catalog still declared "all": Host keeps the rest and logs the refusal. A
	// denial of a permission the catalog no longer declares stays: it only takes access away.
	granted := mustSetForExample(`[
		"atta:agents.read.all",
		{"permission": "atta:agents.read.selected", "resources": ["12"]},
		"atta:jobs.retry",
		{"permission": "atta:agents.edit.selected", "resources": ["3"], "deny": true},
		"godeye:x.y"
	]`)
	admitted, refused, err := catalog.Admit(granted)
	canonical, _ := admitted.MarshalJSON()
	fmt.Println(string(canonical), err)
	for _, r := range refused {
		fmt.Println(r.Permission, r.Reason)
	}
	// Output:
	// [{"permission":"atta:agents.edit.selected","resources":["3"],"deny":true},{"permission":"atta:agents.read.selected","resources":["12"]},"atta:jobs.retry"] <nil>
	// atta:agents.read.all Scope not admitted
}

func mustSetForExample(doc string) permissions.Set {
	set, err := permissions.ParseSet([]byte(doc))
	if err != nil {
		panic(err)
	}
	return set
}
