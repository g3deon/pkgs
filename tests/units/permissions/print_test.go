package permissions_test

import (
	"bytes"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// mark is the resource ID every value below is built with: if it shows up in any output, a value
// printed an ID.
const mark = "zzmark77"

// printed is a value of the package with the text it must print, whatever the verb or the flag.
type printed struct {
	name  string
	value any
	want  string
}

func printedValues(t *testing.T) []printed {
	t.Helper()
	set, err := permissions.NewSet(
		mustGrant(t, "atta:jobs.retry"),
		mustGrant(t, "atta:agents.edit.selected", mark, "other"),
		mustGrant(t, "godeye:x.y"),
	)
	if err != nil {
		t.Fatal(err)
	}
	onMark, err := permissions.MustRequire("atta:agents.edit.selected").On(mark)
	if err != nil {
		t.Fatal(err)
	}
	allSet := mustSet(t, `["atta:agents.edit.all"]`)
	withDenial := mustSet(t, `["atta:jobs.retry",{"permission":"atta:agents.edit.selected","resources":["zzmark77","other"]},
		"godeye:x.y",{"permission":"atta:agents.read.selected","resources":["zzmark77"],"deny":true}]`)
	ownOnly := mustSet(t, `["atta:agents.edit.own"]`)
	someOrOwn := mustSet(t, `["atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["zzmark77","other"]}]`)
	ownExcept := mustSet(t, `["atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["zzmark77"],"deny":true}]`)
	someOrOwnExcept := mustSet(t, `["atta:agents.edit.own",{"permission":"atta:agents.edit.selected","resources":["zzmark77","other","third"]},
		{"permission":"atta:agents.edit.selected","resources":["zzmark77"],"deny":true}]`)
	allExcept := mustSet(t, `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["zzmark77","d2","d3"],"deny":true}]`)
	deniedSome := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["zzmark77","other"],"deny":true}]`)
	deniedAll := mustSet(t, `[{"permission":"atta:agents.edit.all","deny":true}]`)
	return []printed{
		{"a set of three grants", set, "permissions.Set{grants: 3}"},
		{"the zero set", permissions.Set{}, "permissions.Set{grants: 0}"},
		{"a grant without resources", mustGrant(t, "atta:jobs.retry"), "permissions.Grant{atta:jobs.retry}"},
		{"a grant of a limited scope", mustGrant(t, "atta:agents.edit.selected", mark, "other"), "permissions.Grant{atta:agents.edit.selected, resources: 2}"},
		{"the zero grant", permissions.Grant{}, "permissions.Grant{}"},
		{"a requirement with a resource", onMark, "permissions.Requirement{atta:agents.edit.selected, on one resource}"},
		{"a requirement without one", permissions.MustRequire("atta:jobs.retry"), "permissions.Requirement{atta:jobs.retry}"},
		{"the zero requirement", permissions.Requirement{}, "permissions.Requirement{}"},
		{"a coverage of none", set.Coverage("atta:agents.read.selected"), "permissions.Coverage{none}"},
		{"a coverage of some", set.Coverage("atta:agents.edit.selected"), "permissions.Coverage{some, resources: 2}"},
		{"a coverage of all", allSet.Coverage("atta:agents.edit.selected"), "permissions.Coverage{all}"},
		{"the zero coverage", permissions.Coverage{}, "permissions.Coverage{none}"},
		{"a set with a denial", withDenial, "permissions.Set{grants: 3, denials: 1}"},
		{"a set of denials only", deniedSome, "permissions.Set{grants: 0, denials: 1}"},
		{"a denial without resources", mustDenial(t, "atta:jobs.retry"), "permissions.Grant{deny atta:jobs.retry}"},
		{"a denial of a limited scope", mustDenial(t, "atta:agents.edit.selected", mark, "other"), "permissions.Grant{deny atta:agents.edit.selected, resources: 2}"},
		{"an owned requirement", onMark.Owned(true), "permissions.Requirement{atta:agents.edit.selected, on one resource, owned}"},
		{"an owned requirement without a resource", permissions.MustRequire("atta:agents.edit.selected").Owned(true), "permissions.Requirement{atta:agents.edit.selected}"},
		{"a coverage of own", ownOnly.Coverage("atta:agents.edit.selected"), "permissions.Coverage{own}"},
		{"a coverage of some or own", someOrOwn.Coverage("atta:agents.edit.selected"), "permissions.Coverage{some or own, resources: 2}"},
		{"a coverage of own except", ownExcept.Coverage("atta:agents.edit.selected"), "permissions.Coverage{own except, except: 1}"},
		{"a coverage of some or own except", someOrOwnExcept.Coverage("atta:agents.edit.selected"), "permissions.Coverage{some or own except, resources: 2, except: 1}"},
		{"a coverage of all except", allExcept.Coverage("atta:agents.edit.selected"), "permissions.Coverage{all except, except: 3}"},
		{"a denied of nothing", set.Denied("atta:agents.edit.selected"), "permissions.Denied{none}"},
		{"a denied of resources", deniedSome.Denied("atta:agents.edit.own"), "permissions.Denied{resources: 2}"},
		{"a denied of all", deniedAll.Denied("atta:agents.edit.selected"), "permissions.Denied{all}"},
		{"the zero denied", permissions.Denied{}, "permissions.Denied{none}"},
	}
}

// %T and %p are the two verbs fmt handles before it looks for a Formatter, so no method can answer
// them: %T prints a type name, and %p on a value (not a pointer) prints it as a bad verb, fields
// included. They are not in this list for that reason.
func TestPrint_EveryVerbAndFlagGivesTheSameText(t *testing.T) {
	t.Parallel()
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%t", "%10v", "%-30s", "%+q", "%#x", "%08d", "%.3v"}
	for _, tt := range printedValues(t) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for _, verb := range verbs {
				if got := fmt.Sprintf(verb, tt.value); got != tt.want {
					t.Errorf("Sprintf(%q) = %q, want %q", verb, got, tt.want)
				}
			}
			if got := fmt.Sprint(tt.value); got != tt.want {
				t.Errorf("Sprint = %q, want %q", got, tt.want)
			}
			if got := fmt.Sprintln(tt.value); got != tt.want+"\n" {
				t.Errorf("Sprintln = %q, want %q", got, tt.want+"\n")
			}
		})
	}
}

func TestPrint_LogValueIsTheSameText(t *testing.T) {
	t.Parallel()
	for _, tt := range printedValues(t) {
		lv, ok := tt.value.(slog.LogValuer)
		if !ok {
			t.Errorf("%s: %T has no LogValue", tt.name, tt.value)
			continue
		}
		if got := lv.LogValue(); got.Kind() != slog.KindString || got.String() != tt.want {
			t.Errorf("%s: LogValue = %v (%v), want the string %q", tt.name, got, got.Kind(), tt.want)
		}
	}
}

func TestPrint_SlogHandlersShowTheTextNeverAnID(t *testing.T) {
	t.Parallel()
	for _, tt := range printedValues(t) {
		for name, newHandler := range map[string]func(*bytes.Buffer) slog.Handler{
			"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
			"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
		} {
			var out bytes.Buffer
			logger := slog.New(newHandler(&out))
			logger.Info("loaded", "value", tt.value)
			logger.Info("loaded", slog.Group("caller", slog.Any("value", tt.value)))
			if strings.Contains(out.String(), mark) {
				t.Errorf("%s, %s handler: the output shows an ID: %s", tt.name, name, out.String())
			}
			if !strings.Contains(out.String(), tt.want) && !strings.Contains(out.String(), fmt.Sprintf("%q", tt.want)) {
				t.Errorf("%s, %s handler: the output lacks %q: %s", tt.name, name, tt.want, out.String())
			}
		}
	}
}

func TestPrint_ContainersPointersAndExportedFieldsNeverShowAnID(t *testing.T) {
	t.Parallel()
	for _, tt := range printedValues(t) {
		holders := map[string]any{
			"a slice":         []any{tt.value, tt.value},
			"a map":           map[string]any{"k": tt.value},
			"an array":        [1]any{tt.value},
			"a pointer":       &tt.value,
			"a struct":        struct{ Value any }{tt.value},
			"a nested struct": struct{ Inner struct{ Value any } }{struct{ Value any }{tt.value}},
		}
		for name, holder := range holders {
			for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
				if got := fmt.Sprintf(verb, holder); strings.Contains(got, mark) {
					t.Errorf("%s in %s through %s: %s", tt.name, name, verb, got)
				}
			}
		}
	}
}

func TestPrint_PointersToTheValuesPrintLikeTheValues(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["`+mark+`"]}]`)
	grant := mustGrant(t, "atta:agents.edit.selected", mark)
	required, _ := permissions.MustRequire("atta:agents.edit.selected").On(mark)
	coverage := set.Coverage("atta:agents.edit.selected")
	denial := mustDenial(t, "atta:agents.edit.selected", mark)
	denied := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["`+mark+`"],"deny":true}]`).Denied("atta:agents.edit.selected")
	owned := required.Owned(true)
	for name, tt := range map[string]struct {
		give any
		want string
	}{
		"set":         {&set, "permissions.Set{grants: 1}"},
		"grant":       {&grant, "permissions.Grant{atta:agents.edit.selected, resources: 1}"},
		"requirement": {&required, "permissions.Requirement{atta:agents.edit.selected, on one resource}"},
		"coverage":    {&coverage, "permissions.Coverage{some, resources: 1}"},
		"denial":      {&denial, "permissions.Grant{deny atta:agents.edit.selected, resources: 1}"},
		"owned":       {&owned, "permissions.Requirement{atta:agents.edit.selected, on one resource, owned}"},
		"denied":      {&denied, "permissions.Denied{resources: 1}"},
	} {
		if got := fmt.Sprintf("%+v", tt.give); got != tt.want {
			t.Errorf("%s: %%+v of a pointer = %q, want %q", name, got, tt.want)
		}
		var out bytes.Buffer
		slog.New(slog.NewJSONHandler(&out, nil)).Info("loaded", "value", tt.give)
		if strings.Contains(out.String(), mark) || !strings.Contains(out.String(), tt.want) {
			t.Errorf("%s: slog of a pointer = %s", name, out.String())
		}
	}
}

// MarshalJSON is the document and still writes the IDs: printing hides them, the wire does not.
func TestPrint_MarshalJSONStillWritesTheDocument(t *testing.T) {
	t.Parallel()
	set := mustSet(t, `[{"permission":"atta:agents.edit.selected","resources":["`+mark+`"]}]`)
	got, err := set.MarshalJSON()
	if err != nil || !strings.Contains(string(got), mark) {
		t.Errorf("MarshalJSON = %s, %v, want the document with %s", got, err, mark)
	}
}

// Printing a Coverage counts its lists and does not copy them: Resources and Except clone, and a
// coverage of 1,047,552 excepted IDs (1,022 denials under as many list names, 1,024 IDs each) printed
// 16 MiB per call. Review round 3, N6. Not parallel: it reads the allocator's totals.
func TestPrint_HugeCoverageAllocatesNextToNothing(t *testing.T) {
	grants := []permissions.Grant{
		mustGrant(t, "atta:a.b.own"),
		mustGrant(t, "atta:a.b.selected", numberedIDs("g", permissions.MaxResources)...),
	}
	for i := range permissions.MaxGrants - 2 {
		grants = append(grants, mustDenial(t, fmt.Sprintf("atta:a.b.l%d", i), numberedIDs(fmt.Sprintf("d%d_", i), permissions.MaxResources)...))
	}
	set, err := permissions.NewSet(grants...)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	c := set.Coverage("atta:a.b.selected")
	if c.Extent() != permissions.ExtentSomeOrOwnExcept {
		t.Fatalf("extent = %v, want some or own except", c.Extent())
	}
	const want = "permissions.Coverage{some or own except, resources: 1024, except: 1046528}"
	if got := fmt.Sprint(c); got != want {
		t.Fatalf("Sprint = %q, want %q", got, want)
	}

	const calls = 20
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range calls {
		_ = fmt.Sprint(c)
		_ = c.LogValue()
	}
	runtime.ReadMemStats(&after)
	if perCall := (after.TotalAlloc - before.TotalAlloc) / (2 * calls); perCall > 512 {
		t.Errorf("printing a coverage of %d IDs allocates %d bytes per call, want at most 512", 1046528+1024, perCall)
	}
	if n := testing.AllocsPerRun(20, func() { _ = fmt.Sprint(c) }); n > 8 {
		t.Errorf("printing a coverage allocates %v times per call, want a small constant (at most 8)", n)
	}
}

func numberedIDs(prefix string, n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = prefix + strconv.Itoa(i)
	}
	return ids
}
