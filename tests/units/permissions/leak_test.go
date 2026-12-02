package permissions_test

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// A refused permission text, a resource ID and a description are never part of a fault: neither in
// its text nor in a pair (design, "Faults"). Each input carries a marker no fixed message contains.
func TestFaults_NeverHoldRefusedInput(t *testing.T) {
	t.Parallel()
	const marker = "zzmark"
	var errs []error
	add := func(err error) { errs = append(errs, err) }

	_, err := permissions.Parse(marker + ":jobs.*")
	add(err)
	_, err = permissions.NewGrant("atta:jobs.retry", marker+"1")
	add(err)
	_, err = permissions.NewGrant("atta:agents.edit.selected", marker+"!")
	add(err)
	_, err = permissions.ParseSet([]byte(`["` + marker + `:x.*"]`))
	add(err)
	_, err = permissions.ParseSet([]byte(`[{"permission":"a:b.c.d","resources":["` + marker + ` "]}]`))
	add(err)
	_, err = permissions.ParseSet([]byte(`[{"permission":"a:b.c","resources":["` + marker + `"]}]`))
	add(err)
	_, err = permissions.ParseSet([]byte(`["a:b.c", "` + marker))
	add(err)
	_, err = permissions.NewRequirement("atta:agents.edit.selected", marker+"/")
	add(err)
	_, err = permissions.NewRequirement("atta:jobs.retry", marker)
	add(err)
	_, err = permissions.NewRequirement(marker+".x", "")
	add(err)
	_, err = permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"` + marker + `","description":"x"}]}`))
	add(err)
	_, err = permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"a.b","description":"` + marker + `\n"}]}`))
	add(err)
	_, err = permissions.ParseCatalog([]byte(`{"service":"Atta` + marker + `","permissions":[]}`))
	add(err)
	_, err = permissions.NewCatalog("atta", permissions.Definition{Name: "a.b", Description: "x", Scopes: []string{marker + "!"}})
	add(err)

	for i, err := range errs {
		if err == nil {
			t.Errorf("case %d: error = nil", i)
			continue
		}
		if strings.Contains(err.Error(), marker) {
			t.Errorf("case %d: %q holds refused input", i, err)
		}
		// The log value is what a log line carries, so it is checked too.
		if lv, ok := err.(slog.LogValuer); ok && strings.Contains(fmt.Sprint(lv.LogValue()), marker) {
			t.Errorf("case %d: the log value of %q holds refused input", i, err)
		}
	}
}
