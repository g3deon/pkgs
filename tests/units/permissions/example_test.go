package permissions_test

import (
	"fmt"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

func Example() {
	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", "atta:agents.edit.own",
		{"permission": "atta:agents.edit.selected", "resources": ["12", "7"]},
		{"permission": "atta:agents.edit.selected", "resources": ["7"], "deny": true}]`))
	fmt.Println(granted.Len(), err)

	fmt.Println(permissions.Allows(granted, permissions.MustRequire("atta:jobs.retry")))

	edit := permissions.MustRequire("atta:agents.edit.selected")
	for _, id := range []string{"12", "7", "8"} {
		onAgent, _ := edit.On(id) // an error only for an id that is not 1 to 64 of A-Za-z0-9_-
		fmt.Println(id, permissions.Allows(granted, onAgent))
	}

	// The service says who owns the resource it loaded; an own grant answers for the caller's own, and a
	// denial wins over it.
	onEight, _ := edit.On("8")
	onSeven, _ := edit.On("7")
	fmt.Println("8 owned", permissions.Allows(granted, onEight.Owned(true)))
	fmt.Println("7 owned", permissions.Allows(granted, onSeven.Owned(true)))

	_, err = permissions.Parse("atta:jobs.*")
	fmt.Println(err)
	// Output:
	// 4 <nil>
	// true
	// 12 true
	// 7 false
	// 8 false
	// 8 owned true
	// 7 owned false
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
		{"atta:agents.edit.all", ""},         // a list never satisfies all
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
	// after loading that resource within the caller's tenant (package doc, Behind an HTTP edge).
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
			fmt.Println(text, "all: no filter by ID, the tenant's filter stays")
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
			// jobs.retry takes no resources: the issuer builds it without any.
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
	// A set built when the catalog still declared all: CheckSet refuses it whole, which is what an issuer wants.
	granted := mustSetForExample(`["atta:agents.read.all"]`)
	fmt.Println(catalog.CheckSet(granted))
	// Output: 91806 The permission is not in the catalog permission=atta:agents.read.all reason=Scope not admitted
}

func ExampleCatalog_Admit() {
	catalog, _ := permissions.NewCatalog("atta",
		permissions.Definition{Name: "jobs.retry", Description: "Retry a failed job"},
		permissions.Definition{Name: "agents.read", Description: "Read agents", Scopes: []string{"selected"}})
	// A set built when the catalog still declared "all": an enforcer keeps the rest and logs the refusal. A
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

func ExampleNewDenial() {
	// A denial is a grant marked as one, and it always wins: here agent 7 is denied under every scope of
	// the permission, though a grant of scope all would otherwise reach it.
	denial, err := permissions.NewDenial("atta:agents.read.selected", "7")
	fmt.Println(denial.IsDenial(), err)
	all, _ := permissions.NewGrant("atta:agents.read.all")
	granted, _ := permissions.NewSet(all, denial)
	read := permissions.MustRequire("atta:agents.read.selected")
	for _, id := range []string{"6", "7"} {
		onAgent, _ := read.On(id)
		fmt.Println(id, permissions.Allows(granted, onAgent))
	}
	// own is the one scope that cannot be denied: whether the caller owns a resource is what the service
	// says at the check, so a denial of it would fail open whenever a handler forgot to say it.
	_, err = permissions.NewDenial("atta:agents.read.own")
	fmt.Println(err)
	// Output:
	// true <nil>
	// 6 true
	// 7 false
	// 91802 Invalid grant permission=atta:agents.read.own reason=Own cannot be denied
}

func ExampleRequirement_Owned() {
	granted := mustSetForExample(`["atta:agents.edit.own"]`)
	edit := permissions.MustRequire("atta:agents.edit.selected")
	onAgent, _ := edit.On("12")
	// What own means is the service's rule (created by the caller, assigned to them, anything else, as
	// long as the check of one resource and the query of a list use the same one): the service loads the
	// resource and says whether the caller owns it.
	fmt.Println("the owner", permissions.Allows(granted, onAgent.Owned(true)))
	fmt.Println("a stranger", permissions.Allows(granted, onAgent.Owned(false)))
	fmt.Println("not said", permissions.Allows(granted, onAgent))
	// Output:
	// the owner true
	// a stranger false
	// not said false
}

func ExampleDenies() {
	// A handler that accepts either of two requirements, an agent's or its team's, asks Denies of each
	// before it asks Allows of either: a denial wins inside one Allows, but || joins two answers.
	granted := mustSetForExample(`[
		{"permission": "atta:agents.read.selected", "resources": ["12"], "deny": true},
		{"permission": "atta:teams.read.selected", "resources": ["3"]}
	]`)
	onAgent, _ := permissions.MustRequire("atta:agents.read.selected").On("12")
	onTeam, _ := permissions.MustRequire("atta:teams.read.selected").On("3")
	fmt.Println("allows either:", permissions.Allows(granted, onAgent) || permissions.Allows(granted, onTeam))
	if permissions.Denies(granted, onAgent) || permissions.Denies(granted, onTeam) {
		fmt.Println("refused")
		return
	}
	fmt.Println("allowed")
	// Output:
	// allows either: true
	// refused
}
