// Package permissions is a permission rule that programs share: a grammar for a permission's text, a
// catalog of what a service understands, a set of grants and denials for a subject, and one pure
// function, Allows, that refuses by default. Three roles use it and the package does not care who plays
// them: a service declares a Catalog and asks Allows before it acts; an issuer assigns grants and
// checks them against the catalog; an enforcer loads a subject's set and passes it to Allows. The same
// rule, pinned by the vectors in vectors.json, is what another implementation in another language must
// answer.
//
// The examples use the service name atta, which is only an example: a text needs some name.
//
// # Permissions
//
// A permission is the text service:domain.action, with an optional scope as a third segment:
//
//	atta:jobs.retry             an action that is not about one resource
//	atta:agents.edit.all        the action on every resource of the kind
//	atta:agents.edit.own        the action on the resources the caller owns
//	atta:agents.edit.selected   the action on the resources a grant lists
//
// A segment is [a-z][a-z0-9_]{0,30}: lowercase ASCII, digits and underscore, no hyphen, capital or
// accent, and nothing is ever trimmed or case-folded, so no two implementations can disagree on a
// normalization. The word all is reserved as a service, a domain or an action, and * is not a
// character of the grammar at all, so nothing reads like a wildcard. There are three kinds of scope,
// and the word of a scope decides which:
//
//	all        every resource of the permission; takes no resources
//	own        the resources the caller owns; takes no resources
//	any other  a list: the grant carries the IDs of the resources it covers (selected, pinned)
//
// A scope that needs a resource in a requirement, own or a list, is a resource scope. Every scope of
// one permission selects the same kind of resource, the one its domain names (agents.edit.selected and
// agents.edit.own both select agents), which is why all covers them all, why an own grant answers under
// any of them and why a denied ID is denied under any of them. A different kind of resource is a
// different permission (teams.edit.selected), never a scope; a catalog cannot check this, so it is the
// author's rule.
//
// # Grants, denials and sets
//
// A Grant is a permission and, for a list, 1 to 1,024 resource IDs of 1 to 64 bytes of A-Za-z0-9_-
// (compared as exact text: "7" and "007" are two resources). The scopes all and own and a permission
// without a scope take none. Exact text cuts both ways: a lost spelling loses a grant, which refuses, but
// it loses a denial too, which allows. A denial protects only if its issuer writes the ID exactly as the
// service passes it to Requirement.On ("007" does not deny the resource the service calls "7").
//
// A denial (NewDenial, in JSON "deny": true) is a grant that takes access away: the same text and the
// same resources, marked. What each shape of denial denies:
//
//	atta:agents.read             the requirement atta:agents.read
//	atta:agents.read.all         the whole permission: the requirement of scope all and every
//	                             requirement of a resource scope, on any resource, owned or not
//	atta:agents.read.selected    those IDs, under every scope of the permission (listed under another
//	  + 12, 7                    list, owned, or reached through all), and the requirement of scope all,
//	                             which asks for every resource
//	atta:agents.read.own         nothing: it is refused, Own cannot be denied
//
// A denial always wins, over every grant, all and ownership included. It denies nothing else: not
// another action, not another service, and a denial of ...all does not touch the permission without a
// scope. Own cannot be denied because whether the caller owns a resource is what the service says at the
// check, so such a denial would fail open whenever a handler forgot to say it; every other denial is
// decided from the set alone. A denial takes nothing away from the set: the grant it overrides stays in
// it, so removing the denial gives back exactly what was there.
//
// A Set holds the grants and denials of one subject, in any number of services. It merges entries with
// the same text and the same kind (grants with grants and denials with denials, their resources joined)
// and keeps both when a grant and a denial share a text. It is immutable and safe for concurrent use.
// Roles are not here: whoever assigns grants expands them into a flat set before an enforcer sees it.
//
// # Requirements and ownership
//
// A Requirement is what a call needs: a permission and, for a resource scope, the one resource the call
// acts on. It is built once, usually as a route's constant, and Allows then only looks things up. A
// permission without a scope or with scope all takes no resource; a resource scope needs one.
//
// Owned says whether the caller owns the resource the requirement is on. The package believes it: the
// service that holds the resource is the only one that knows. Three rules keep it from failing open:
// ownership is of one resource (On returns a requirement that is not owned, and a requirement with no
// resource is returned as it is, so a package-level constant cannot be made owned); not saying is not
// owned (a handler that forgets Owned loses the own grants and nothing else); and Owned(true) only adds
// (it can turn a refusal into an allowance, and only through an own grant). What own means is the
// service's rule: created by the caller, assigned to them, or anything else, as long as it is the same
// rule in the check of one resource and in the query of a list.
//
// # Allows
//
// Allows is true exactly when no denial covers the requirement and a grant satisfies it. The
// precedence is denied first (a denial wins over everything), then all (a grant of scope all satisfies
// every resource scope of its permission and itself), then listed or owned (a list satisfies a
// requirement under its own name when it holds the resource, and an own grant satisfies any resource
// scope when the requirement is owned). Everything else is refused: an empty set, the zero Requirement,
// another service, another list's name. A list or an own grant never satisfies all nor a requirement
// without a scope, a list never answers an own requirement, and a grant without a scope never satisfies
// a scoped requirement. Adding a grant that is not a denial never turns an allowed requirement into a
// refused one, and adding a denial never turns a refused one into an allowed one.
//
// Allows reads no catalog. A list, or a grant without a scope, can only satisfy a requirement with
// exactly its own text, so a grant the catalog would refuse is harmless; scope all and scope own are the
// two that reach past their text, which is why an enforcer passes a set through the catalog when it
// loads it (Catalog.Admit). Allows is at most four map lookups and two binary searches, and allocates
// nothing.
//
// # Two requirements
//
// A denial wins inside one Allows. A handler that accepts either of two requirements (an agent's own
// grant, or its team's) joins two answers, and a || lets a grant of the second permission through a
// denial of the first. Such a handler asks Denies of each first:
//
//	if permissions.Denies(set, onAgent) || permissions.Denies(set, onTeam) {
//		return refused
//	}
//	if !permissions.Allows(set, onAgent) && !permissions.Allows(set, onTeam) {
//		return refused
//	}
//
// Denies is true exactly when no grant added to the set could make Allows true: a denial covers the
// requirement, or nothing can satisfy it, as with the zero Requirement and a resource scope with no
// resource, so a handler that ignored the error of On is refused and not waved through. The package
// cannot do this for the handler: which requirements are alternatives is the service's knowledge.
//
// A list that joins two coverages has the same problem, and Coverage alone does not solve it: it says
// what a set denies only where it matters to its own extent, so a set that denies agent 12 and grants
// no agent has an empty Coverage while the team's coverage would show agent 12. Set.Denied is what a set
// denies of a permission whatever it grants: All, or the sorted IDs. The handler answers an empty list
// when either Denied is All (tested first: Resources is nil both then and when nothing is denied), and
// otherwise leaves out the IDs of both.
//
// # Lists
//
// A handler that lists what a caller may see asks Set.Coverage, with the text of the resource scope the
// route's requirement has. The answer is one of eight extents, each with the filter a query needs,
// inside the service's other bounds (the tenant first):
//
//	ExtentNone             nothing: answer an empty list and run no query
//	ExtentSome             id IN (Resources)
//	ExtentAll              no filter by resource
//	ExtentOwn              owner = caller
//	ExtentSomeOrOwn        (id IN (Resources) OR owner = caller)
//	ExtentOwnExcept        owner = caller AND id NOT IN (Except)
//	ExtentSomeOrOwnExcept  (id IN (Resources) OR (owner = caller AND id NOT IN (Except)))
//	ExtentAllExcept        id NOT IN (Except)
//
// Each filter is one term, joined to the service's other bounds (the tenant, a status, a deletion mark)
// with AND: the parentheses of the two with OR are part of the filter, and without them SQL reads
// "tenant = $1 AND id IN (...) OR owner = $2" as every row the caller owns in every tenant.
//
// Resources is the listed IDs, never one the set denies, and Except the denied IDs, both sorted. A
// handler branches on Extent with a switch whose default answers nothing: one written before an extent
// existed reaches the default on a set that has it, and shows less than it could, never more. Covers is
// the same answer for one resource, for a handler that already holds the rows and filters them in
// memory: Covers(r, owned) is Allows of the requirement of the same text on r, and false for an r that
// is no resource ID (an empty one, a URN), which no requirement can name.
//
// # JSON
//
// A set is
//
//	["atta:jobs.retry",
//	 {"permission": "atta:agents.edit.selected", "resources": ["12"]},
//	 {"permission": "atta:agents.edit.selected", "resources": ["7"], "deny": true}]
//
// and a catalog is {"service": "atta", "permissions": [{"name": "jobs.retry", "description": "..."}]}.
// ParseSet and ParseCatalog are strict and check the structure of the whole document first, all as
// Malformed JSON: invalid UTF-8, a byte order mark, a lone surrogate escape, trailing data, a key other
// than the documented ones (case-sensitive, compared after unescaping), a repeated key, a wrong type,
// null. The value of deny is the literal true or false and nothing else; false is the same as no key.
// encoding/json cannot do this (it folds the case of keys, keeps the last of two equal keys and turns a
// lone surrogate into U+FFFD), so the documents are read by a small reader of this package, and serde
// in Rust can agree with it. A Set marshals to a canonical form, sorted (a grant before the denial of
// the same text) and without whitespace.
//
// # Catalogs
//
// A Catalog names its permissions locally (agents.edit; the service is the catalog's), and says which
// scopes each takes; own is declared like any other scope. Catalog.Check tells an issuer whether a grant
// may be assigned, and Catalog.CheckSet whether a whole set may. A denial is held to the same rules,
// with one exception: the denial of scope all needs the permission to declare scopes, not to declare
// all, because it is the only way to deny a whole scoped permission; and a denial of a name the catalog
// does not have is refused, which catches a mistyped denial before it protects nothing. A catalog has no
// key for denials. Allows reads no catalog and scope all and scope own reach past their own text, so an
// enforcer passes to Allows only the set Catalog.Admit returned: a grant the catalog has dropped is
// refused there and the caller keeps the rest, and every denial of the catalog's service is kept,
// declared or not, because a denial can only take access away.
//
// # Printing
//
// Set, Grant, Requirement, Coverage and Denied print how many resources they hold, never which, through
// every fmt verb that reaches their Format method and through log/slog. Three things remain the
// caller's:
//   - a struct that holds one of them in an unexported field and is printed whole shows what is
//     inside, because fmt cannot call a method through an unexported field;
//   - fmt handles %p, %T and %w before it looks for a Formatter, so %p, or %w (in fmt.Sprintf, or in
//     fmt.Errorf, which wraps only an error) on one of them prints its raw fields, resource IDs
//     included; go vet flags %w when the format is a constant, but not %p, which it accepts on any type
//     with a Format method (%T, which prints the type, is harmless);
//   - a Set nested inside another value (a slice, a map, an exported field) given to slog's JSON
//     handler is written through MarshalJSON, as its document, IDs included.
//
// So an enforcer's principal has a LogValue of its own, and nothing prints a Set with %p or %w.
//
// # Behind an HTTP edge
//
// Set.Can fits the principal of an HTTP edge that asks a caller Can(permission), such as this
// repository's httpserver, and the enforcer's principal is its own struct around the set Admit returned
// (it needs the subject's ID and the tenant's anyway). Three rules are the authenticator's. Without a
// credential it returns nil, nil: an edge that takes any struct for a caller takes a zero Set too, so
// returning one lets an "authenticated" guard pass a caller nobody identified. It reads each caller's
// set into a new value. And it wraps this package's faults, which are all InvalidArgument and would
// reach the client as a 400: a set that came with the credential is the caller's bad credential, so the
// enforcer's own Unauthenticated; a set the issuer sent is the issuer's bug, so its own Internal; and
// when the issuer did not answer, its own Unavailable, never an empty set, which would answer a refusal
// and hide the outage.
//
// Three rules are the handler's. Allows and Can know no tenant: a grant of scope all, or of a
// permission without a scope, names no resource, so it reaches as far as the service lets it. A handler
// loads what the call acts on within the tenant the caller's set is for (a resource of another tenant
// is not found) and only then asks Allows; a route guarded by a permission check does the same with
// whatever its action touches; a list keeps its filter by tenant whatever Coverage says; and a set is
// one subject's in one tenant, never across them. Ownership is said per resource, from the resource the
// handler loaded and never from the request, and it is the same rule in the check and in the list. And a
// handler that accepts either of two requirements asks Denies of each first, and a list that joins two
// coverages subtracts what Set.Denied gives for each (see Two requirements).
//
// # Faults
//
// Every failure is a fault of module 918 (see docs/ERRORS.md): ErrInvalidPermission, ErrInvalidGrant,
// ErrInvalidSet, ErrInvalidRequirement, ErrInvalidCatalog and ErrNotInCatalog. All are the caller's to
// fix. No fault carries a refused text or a resource ID. A refusal by Allows is not a fault: Allows is
// a bool, and the HTTP edge answers a false with its own "permission denied". The package has no logger
// and no configuration; the caps (Max*) are constants.
//
// # Usage
//
// An enforcer reads the subject's set, then a route or a handler asks for what the call needs, on
// resources it loaded within the caller's tenant (see Behind an HTTP edge); the first rule broken
// decides a fault.
//
//	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", "atta:agents.edit.own",
//		{"permission": "atta:agents.edit.selected", "resources": ["12", "7"]},
//		{"permission": "atta:agents.edit.selected", "resources": ["7"], "deny": true}]`))
//	fmt.Println(granted.Len(), err)
//
//	fmt.Println(permissions.Allows(granted, permissions.MustRequire("atta:jobs.retry")))
//
//	edit := permissions.MustRequire("atta:agents.edit.selected")
//	for _, id := range []string{"12", "7", "8"} {
//		onAgent, _ := edit.On(id) // an error only for an id that is not 1 to 64 of A-Za-z0-9_-
//		fmt.Println(id, permissions.Allows(granted, onAgent))
//	}
//
//	// The service says who owns the resource it loaded; an own grant answers for the caller's own, and a
//	// denial wins over it.
//	onEight, _ := edit.On("8")
//	onSeven, _ := edit.On("7")
//	fmt.Println("8 owned", permissions.Allows(granted, onEight.Owned(true)))
//	fmt.Println("7 owned", permissions.Allows(granted, onSeven.Owned(true)))
//
//	_, err = permissions.Parse("atta:jobs.*")
//	fmt.Println(err)
//	// Output:
//	// 4 <nil>
//	// true
//	// 12 true
//	// 7 false
//	// 8 false
//	// 8 owned true
//	// 7 owned false
//	// 91801 Invalid permission reason=Invalid character
//
// Runnable examples: tests/units/permissions/example_test.go.
package permissions
