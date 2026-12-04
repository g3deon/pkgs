// Package permissions is the permission rule every G3deon service shares. Each service declares the
// permissions it understands (a Catalog), Com assigns them to users (a Set of Grants, read from JSON)
// and Host enforces them on every call with one pure function, Allows, that denies by default. The
// same rule, pinned by the shared vectors in vectors.json, is what GodEye runs in Rust.
//
// # Permissions
//
// A permission is the text service:domain.action, with an optional scope as a third segment:
//
//	atta:jobs.retry             an action that is not about one resource
//	atta:agents.edit.all        the action on every resource of the kind
//	atta:agents.edit.selected   the action on the resources a grant lists
//
// A segment is [a-z][a-z0-9_]{0,30}: lowercase ASCII, digits and underscore, no hyphen, capital or
// accent, and nothing is ever trimmed or case-folded, so no two implementations can disagree on a
// normalization. The word all is reserved as a service, a domain or an action, and * is not a
// character of the grammar at all, so nothing reads like a wildcard. As a scope, all is the one
// scope with a meaning of its own: every resource of the permission. Any other scope name is a
// limited scope, and a grant of it carries the IDs of the resources it covers.
//
// # Grants, sets and requirements
//
// A Grant is a permission and, for a limited scope, 1 to 1,024 resource IDs of 1 to 64 bytes of
// A-Za-z0-9_- (compared as exact text: "7" and "007" are two resources). A Set is the grants of one
// user. It only grants, never denies, so Allows is monotone: adding a grant never takes a permission
// away. Roles are not here; Com expands them into a flat set before Host sees it.
//
// A Requirement is what a call needs: a permission and, for a limited scope, the one resource the
// call acts on. It is built once, usually as a route's constant, and Allows then answers with two map
// lookups and no allocation. A limited grant never satisfies all or a requirement without a scope,
// all never satisfies a requirement without a scope, and a limited grant answers only under its own
// scope name. Every scope of one permission selects the same kind of resource, the one its domain
// names; a different kind of resource is a different permission (teams.edit.selected), never a
// scope.
//
// Set.Can fits httpserver's Principal for a permission with no resource. For a handler that lists
// what a caller may see, Set.Coverage answers in three states, none, some (with the IDs) or all, so
// that nothing can never be read as no filter.
//
// # JSON
//
// A set is ["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12"]}]; a
// catalog is {"service": "atta", "permissions": [{"name": "jobs.retry", "description": "..."}]}.
// ParseSet and ParseCatalog are strict and check the structure of the whole document first, all as
// Malformed JSON: invalid UTF-8, a byte order mark, a lone surrogate escape, trailing data, a key
// other than the documented ones (case-sensitive, compared after unescaping), a repeated key, a
// wrong type, null. encoding/json cannot do this (it folds the case of keys, keeps the last of two
// equal keys and turns a lone surrogate into U+FFFD), so the documents are read by a small reader of
// this package. A Set marshals to a canonical form, sorted and without whitespace.
//
// # Catalogs
//
// A Catalog names its permissions locally (agents.edit; the service is the catalog's), and says which
// scopes each takes. Catalog.Check tells Com whether a grant may be assigned, and Catalog.CheckSet
// whether a whole set may. Allows reads no catalog, and scope all is the one grant that reaches past
// its own text, so Host passes to Allows only the set Catalog.Admit returned: a scope all the
// catalog has dropped is refused there and the caller keeps the rest.
//
// # Printing
//
// Set, Grant, Requirement and Coverage print how many resources they hold, never which, through
// every fmt verb that reaches their Format method and through log/slog. Three things remain the
// caller's:
//   - a struct that holds one of them in an unexported field and is printed whole shows what is
//     inside, because fmt cannot call a method through an unexported field;
//   - fmt handles %p, %T and %w before it looks for a Formatter, so %p, or %w (in fmt.Sprintf, or in
//     fmt.Errorf, which wraps only an error) on a Set, Grant, Requirement or Coverage prints its raw
//     fields, resource IDs included; go vet flags %w when the format is a constant, but not %p, which
//     it accepts on any type with a Format method (%T, which prints the type, is harmless);
//   - a Set nested inside another value (a slice, a map, an exported field) given to slog's JSON
//     handler is written through MarshalJSON, as its document, IDs included.
//
// So Host's principal has a LogValue of its own, and nothing prints a Set with %p or %w.
//
// # Behind httpserver
//
// A Set's Can fits httpserver's Principal, and Host's principal is its own struct around the set
// Admit returned. Three rules are the authenticator's. Without a credential it returns nil, nil:
// httpserver takes any struct for a caller, a zero Set included, so returning one lets
// Authenticated pass a caller nobody identified. It reads each caller's set into a new value. And
// it wraps this package's faults, which are all InvalidArgument and would reach the client as a 400:
// a set that came with the credential is the caller's bad credential, so Host's own Unauthenticated;
// a set Com sent is Com's bug, so Host's own Internal; and when Com did not answer, Host's own
// Unavailable, never an empty set.
//
// One rule is the handler's. Allows and Can know no organization: a grant of scope all, or of a
// permission without a scope, names no resource, so it reaches as far as the service lets it. A
// handler loads what the call acts on within the organization the caller's set is for (a resource
// of another organization is not found) and only then asks Allows; a route guarded by Require does
// the same with whatever its action touches. A set is one user's in one organization, never across them.
//
// # Faults
//
// Every failure is a fault of module 918 (see docs/ERRORS.md): ErrInvalidPermission, ErrInvalidGrant,
// ErrInvalidSet, ErrInvalidRequirement, ErrInvalidCatalog and ErrNotInCatalog. All are the caller's
// to fix. No fault carries a refused text or a resource ID. A denial is not a fault: Allows is a
// bool, and the HTTP edge answers a false with httpserver's ErrPermissionDenied. The package has no
// logger and no configuration; the caps (Max*) are constants.
//
// # Usage
//
// Host reads the user's set, then a route or a handler asks for what the call needs, on resources it
// loaded within the caller's organization (see Behind httpserver); the first rule broken decides a
// fault.
//
//	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]`))
//	fmt.Println(granted.Len(), err)
//
//	fmt.Println(permissions.Allows(granted, permissions.MustRequire("atta:jobs.retry")))
//
//	edit := permissions.MustRequire("atta:agents.edit.selected")
//	for _, id := range []string{"12", "8"} {
//		onAgent, _ := edit.On(id) // an error only for an id that is not 1 to 64 of A-Za-z0-9_-
//		fmt.Println(id, permissions.Allows(granted, onAgent))
//	}
//
//	_, err = permissions.Parse("atta:jobs.*")
//	fmt.Println(err)
//	// Output:
//	// 2 <nil>
//	// true
//	// 12 true
//	// 8 false
//	// 91801 Invalid permission reason=Invalid character
//
// Runnable examples: tests/units/permissions/example_test.go.
package permissions
