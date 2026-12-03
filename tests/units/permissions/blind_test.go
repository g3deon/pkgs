package permissions_test

// Blind tests: written from the package's go doc, docs/ERRORS.md and docs/CONVENTIONS.md alone,
// without reading the package's code or its other tests. Each case names the doc sentence it rests on.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

// blindAbsent as a pair's expected value means the pair must not be there.
const blindAbsent = "\x00absent"

// blindToken is a distinctive text no message or reason holds, so finding it in a fault means the
// fault repeated refused input.
const blindToken = "zzqx9"

var blindOther = fault.Define(39901, fault.InvalidArgument, "Blind other")

// blindPairValue reads one pair from a fault's text, "<code> <message> k1=v1 k2=v2": a value runs
// to the next " key=" or the end, since values are written unquoted and may hold spaces.
func blindPairValue(err error, key string) (string, bool) {
	if err == nil {
		return "", false
	}
	re := regexp.MustCompile(` ` + regexp.QuoteMeta(key) + `=(.*?)(?: [A-Za-z][A-Za-z0-9]*=|$)`)
	m := re.FindStringSubmatch(err.Error())
	if m == nil {
		return "", false
	}
	return m[1], true
}

// blindFault checks the code (with fault.Is and fault.CodeOf) and the pairs kv, given as key, value;
// a value of blindAbsent requires the pair to be missing.
func blindFault(t *testing.T, err error, code fault.Code, kv ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got no error, want %v", code)
	}
	if !fault.Is(err, code) || fault.CodeOf(err) != code {
		t.Fatalf("got %q (code %v), want code %v", err, fault.CodeOf(err), code)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		got, ok := blindPairValue(err, kv[i])
		if kv[i+1] == blindAbsent {
			if ok {
				t.Errorf("got pair %s=%q in %q, want no such pair", kv[i], got, err)
			}
			continue
		}
		if !ok || got != kv[i+1] {
			t.Errorf("got %q, want pair %s=%s", err, kv[i], kv[i+1])
		}
	}
}

func blindNoToken(t *testing.T, err error, tokens ...string) {
	t.Helper()
	if err == nil {
		return
	}
	for _, tok := range tokens {
		if strings.Contains(err.Error(), tok) {
			t.Errorf("fault %q holds refused input %q", err, tok)
		}
	}
}

func blindGrant(t *testing.T, permission string, resources ...string) permissions.Grant {
	t.Helper()
	g, err := permissions.NewGrant(permission, resources...)
	if err != nil {
		t.Fatalf("NewGrant(%q, %v): %v", permission, resources, err)
	}
	return g
}

func blindSet(t *testing.T, doc string) permissions.Set {
	t.Helper()
	s, err := permissions.ParseSet([]byte(doc))
	if err != nil {
		t.Fatalf("ParseSet(%s): %v", doc, err)
	}
	return s
}

func blindReq(t *testing.T, permission, resource string) permissions.Requirement {
	t.Helper()
	r, err := permissions.NewRequirement(permission, resource)
	if err != nil {
		t.Fatalf("NewRequirement(%q, %q): %v", permission, resource, err)
	}
	return r
}

func blindIDs(n int, prefix string) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return ids
}

func blindJSONStrings(items []string) string {
	b, _ := json.Marshal(items)
	return string(b)
}

func blindSeg(n int) string { return strings.Repeat("a", n) }

// ---------------------------------------------------------------------------------------------
// Doc example and constants

// The package doc's Usage block, with its Output.
func TestBlindDocUsageExample(t *testing.T) {
	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]`))
	if err != nil || granted.Len() != 2 {
		t.Fatalf("ParseSet: Len %d, err %v; want 2, nil", granted.Len(), err)
	}
	if !permissions.Allows(granted, permissions.MustRequire("atta:jobs.retry")) {
		t.Error("atta:jobs.retry: got false, want true")
	}
	edit := permissions.MustRequire("atta:agents.edit.selected")
	for id, want := range map[string]bool{"12": true, "8": false} {
		onAgent, err := edit.On(id)
		if err != nil {
			t.Fatalf("On(%q): %v", id, err)
		}
		if got := permissions.Allows(granted, onAgent); got != want {
			t.Errorf("agent %s: got %v, want %v", id, got, want)
		}
	}
	_, err = permissions.Parse("atta:jobs.*")
	if got, want := fmt.Sprint(err), "91801 Invalid permission reason=Invalid character"; got != want {
		t.Errorf("Parse(atta:jobs.*): got %q, want %q", got, want)
	}
}

// "MaxPermissionBytes ... four segments of 31 bytes, a colon and two dots", and the codes' table.
func TestBlindConstantsAndCodes(t *testing.T) {
	if permissions.MaxPermissionBytes != 127 || permissions.MaxSegmentBytes != 31 {
		t.Errorf("MaxPermissionBytes %d, MaxSegmentBytes %d; want 127, 31", permissions.MaxPermissionBytes, permissions.MaxSegmentBytes)
	}
	codes := []struct {
		code    fault.Code
		number  int
		message string
	}{
		{permissions.ErrInvalidPermission, 91801, "Invalid permission"},
		{permissions.ErrInvalidGrant, 91802, "Invalid grant"},
		{permissions.ErrInvalidSet, 91803, "Invalid permission set"},
		{permissions.ErrInvalidRequirement, 91804, "Invalid permission requirement"},
		{permissions.ErrInvalidCatalog, 91805, "Invalid permission catalog"},
		{permissions.ErrNotInCatalog, 91806, "The permission is not in the catalog"},
	}
	for _, c := range codes {
		if c.code.Number() != c.number || c.code.Message() != c.message {
			t.Errorf("code %v: want %d %s", c.code, c.number, c.message)
		}
		// "All are the caller's to fix."
		if c.code.Kind() != fault.InvalidArgument || !c.code.Expected() {
			t.Errorf("code %v: kind %v expected %v; want InvalidArgument, true", c.code, c.code.Kind(), c.code.Expected())
		}
		if fault.Is(fault.New(c.code), blindOther) {
			t.Errorf("code %v matches a fault of module 399", c.code)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Parse: the grammar

func TestBlindParseValid(t *testing.T) {
	long := blindSeg(31) + ":" + blindSeg(31) + "." + blindSeg(31) + "." + blindSeg(31)
	tests := []struct {
		name, give, service, permName, scope string
	}{
		{"unscoped", "atta:jobs.retry", "atta", "jobs.retry", ""},
		{"scope all", "atta:agents.edit.all", "atta", "agents.edit", "all"},
		{"limited scope", "atta:agents.edit.selected", "atta", "agents.edit", "selected"},
		{"one-letter segments", "a:b.c", "a", "b.c", ""},
		{"digits and underscores", "a1_:b_2.c3.d_", "a1_", "b_2.c3", "d_"},
		{"word containing all", "alls:all_x.xall.all", "alls", "all_x.xall", "all"},
		{"127 bytes, four segments of 31", long, blindSeg(31), blindSeg(31) + "." + blindSeg(31), blindSeg(31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := permissions.Parse(tt.give)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.give, err)
			}
			if p.String() != tt.give || p.Service() != tt.service || p.Name() != tt.permName || p.Scope() != tt.scope {
				t.Errorf("got %q %q %q %q", p.String(), p.Service(), p.Name(), p.Scope())
			}
			// "a valid text has one spelling, so parsing it again gives the same Permission."
			again, err := permissions.Parse(p.String())
			if err != nil || again != p {
				t.Errorf("Parse(String()) = %v, %v; want the same Permission", again, err)
			}
		})
	}
	if len(long) != permissions.MaxPermissionBytes {
		t.Fatalf("the longest text is %d bytes", len(long))
	}
}

// "The first rule broken, in the order of the design, decides the fault's reason: Empty, Too long,
// Invalid character, No service, Too many colons, the service segment, Too few segments, Too many
// segments, each segment from the left (Empty segment, Segment too long, Segment must start with a
// letter) and last Reserved word."
func TestBlindParseReasons(t *testing.T) {
	tests := []struct {
		name, give, want string
	}{
		{"empty", "", "Empty"},
		{"128 bytes", blindSeg(31) + ":" + blindSeg(31) + "." + blindSeg(31) + "." + blindSeg(32), "Too long"},
		{"too long beats a capital", "A" + blindSeg(127), "Too long"},
		{"too long beats no colon", blindSeg(200), "Too long"},
		{"capital", "Atta:jobs.retry", "Invalid character"},
		{"star", "atta:jobs.*", "Invalid character"},
		{"lone star", "*", "Invalid character"},
		{"trailing space is not trimmed", "atta:jobs.retry ", "Invalid character"},
		{"leading space is not trimmed", " atta:jobs.retry", "Invalid character"},
		{"newline", "atta:jobs.retry\n", "Invalid character"},
		{"hyphen", "atta:jobs-x.retry", "Invalid character"},
		{"accent", "atta:jobs.rétry", "Invalid character"},
		{"NUL byte", "atta:jobs.re\x00try", "Invalid character"},
		{"invalid UTF-8", "atta:jobs.\xff", "Invalid character"},
		{"slash", "atta:jobs/retry", "Invalid character"},
		{"invalid character beats no service", "ATTA", "Invalid character"},
		{"invalid character beats too many colons", "a:b:C.d", "Invalid character"},
		{"invalid character in a late segment beats an early one", "1atta:jobs.Retry", "Invalid character"},
		{"dotted service", "a.b:c.d", "Invalid character"},
		{"dotted service with a valid tail", "atta.x:jobs.retry", "Invalid character"},
		{"no colon", "atta.jobs.retry", "No service"},
		{"no colon, one word", "atta", "No service"},
		{"two colons", "atta:jobs:retry", "Too many colons"},
		{"too many colons beats the service", "1x:a:b.c", "Too many colons"},
		{"service starts with a digit", "1atta:jobs.retry", "Segment must start with a letter"},
		{"service starts with an underscore", "_atta:jobs.retry", "Segment must start with a letter"},
		{"service too long", blindSeg(32) + ":jobs.retry", "Segment too long"},
		{"service checked before the count", "1atta:jobs", "Segment must start with a letter"},
		{"service too long before the count", blindSeg(32) + ":jobs", "Segment too long"},
		{"one piece", "atta:jobs", "Too few segments"},
		{"empty after colon", "atta:", "Too few segments"},
		{"five pieces", "atta:a.b.c.d", "Too many segments"},
		{"too many segments beats a bad segment", "atta:1a.b.c.d", "Too many segments"},
		{"too few segments beats a bad segment", "atta:1a", "Too few segments"},
		{"empty domain", "atta:.retry", "Empty segment"},
		{"empty action", "atta:jobs.", "Empty segment"},
		{"empty scope", "atta:jobs.retry.", "Empty segment"},
		{"double dot", "atta:jobs..retry", "Empty segment"},
		{"three empty pieces", "atta:..", "Empty segment"},
		{"domain too long", "atta:" + blindSeg(32) + ".retry", "Segment too long"},
		{"scope too long", "atta:jobs.retry." + blindSeg(32), "Segment too long"},
		{"too long beats must start with a letter", "atta:1" + blindSeg(31) + ".retry", "Segment too long"},
		{"domain starts with a digit", "atta:1jobs.retry", "Segment must start with a letter"},
		{"scope starts with an underscore", "atta:jobs.retry._x", "Segment must start with a letter"},
		{"left segment decides", "atta:1jobs." + blindSeg(32), "Segment must start with a letter"},
		{"empty segment from the left", "atta:.1retry", "Empty segment"},
		{"reserved service", "all:jobs.retry", "Reserved word"},
		{"reserved domain", "atta:all.retry", "Reserved word"},
		{"reserved action", "atta:jobs.all", "Reserved word"},
		{"reserved action with a scope", "atta:jobs.all.selected", "Reserved word"},
		{"reserved comes after the segment rules", "atta:all.1retry", "Segment must start with a letter"},
		{"reserved comes after a later too-long segment", "atta:all.retry." + blindSeg(32), "Segment too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.Parse(tt.give)
			blindFault(t, err, permissions.ErrInvalidPermission, "reason", tt.want, "permission", blindAbsent)
		})
	}
}

// Ambiguous: "the service segment" is checked right after Too many colons, but Reserved word comes
// "last"; whether a reserved service beats a later rule is not said, so either reason passes.
func TestBlindParseReservedServiceOrder(t *testing.T) {
	tests := []struct{ give, later string }{
		{"all:jobs.1x", "Segment must start with a letter"},
		{"all:jobs", "Too few segments"},
	}
	for _, tt := range tests {
		_, err := permissions.Parse(tt.give)
		got, _ := blindPairValue(err, "reason")
		t.Logf("Parse(%q): reason=%s", tt.give, got)
		if !fault.Is(err, permissions.ErrInvalidPermission) || (got != "Reserved word" && got != tt.later) {
			t.Errorf("Parse(%q): got %v, want Reserved word or %s", tt.give, err, tt.later)
		}
	}
}

// ":jobs.retry" has a colon and an empty service: "No service" or the service segment's "Empty
// segment"; the docs do not say which.
func TestBlindParseEmptyService(t *testing.T) {
	_, err := permissions.Parse(":jobs.retry")
	got, _ := blindPairValue(err, "reason")
	t.Logf("Parse(\":jobs.retry\"): reason=%s", got)
	if !fault.Is(err, permissions.ErrInvalidPermission) || (got != "No service" && got != "Empty segment") {
		t.Errorf("got %v, want ErrInvalidPermission with No service or Empty segment", err)
	}
}

// "The fault never holds the text given."
func TestBlindParseFaultNeverHoldsText(t *testing.T) {
	for _, give := range []string{
		blindToken + "Q:jobs.retry",
		blindToken + ":jobs",
		blindToken + ":a.b.c.d",
		"atta:" + blindToken + "..x",
		"all:" + blindToken + ".x",
		blindToken,
		blindToken + ":" + blindToken + ":x.y",
		strings.Repeat(blindToken, 30),
		"atta:jobs." + blindToken + strings.Repeat("x", 30),
	} {
		_, err := permissions.Parse(give)
		if !fault.Is(err, permissions.ErrInvalidPermission) {
			t.Errorf("Parse(%q): got %v, want ErrInvalidPermission", give, err)
		}
		blindNoToken(t, err, blindToken)
	}
}

// "Its zero value is the empty text, which is not a permission."
func TestBlindPermissionZero(t *testing.T) {
	var p permissions.Permission
	if p.String() != "" || p.Scope() != "" || p.Service() != "" {
		t.Errorf("zero Permission: %q %q %q", p.String(), p.Service(), p.Scope())
	}
	if _, err := permissions.Parse(p.String()); !fault.Is(err, permissions.ErrInvalidPermission) {
		t.Errorf("Parse of the zero text: %v", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Grants

func TestBlindNewGrantValid(t *testing.T) {
	tests := []struct {
		name       string
		permission string
		resources  []string
		want       []string
	}{
		{"unscoped", "atta:jobs.retry", nil, nil},
		{"scope all", "atta:agents.edit.all", nil, nil},
		{"empty variadic is no resources", "atta:jobs.retry", []string{}, nil},
		{"sorted and unique", "atta:agents.edit.selected", []string{"7", "12", "7"}, []string{"12", "7"}},
		{"exact text: 7, 007 and -7 are three", "atta:agents.edit.selected", []string{"7", "007", "-7"}, []string{"-7", "007", "7"}},
		{"case is kept", "atta:agents.edit.selected", []string{"b", "B", "a"}, []string{"B", "a", "b"}},
		{"every allowed character", "atta:agents.edit.own", []string{"AZaz09_-"}, []string{"AZaz09_-"}},
		{"64 bytes", "atta:agents.edit.selected", []string{strings.Repeat("x", 64)}, []string{strings.Repeat("x", 64)}},
		{"1024 repeats are one", "atta:agents.edit.selected", strings.Split(strings.Repeat("1,", 1024)[:2047], ","), []string{"1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := blindGrant(t, tt.permission, tt.resources...)
			if g.Permission().String() != tt.permission {
				t.Errorf("Permission: %q", g.Permission())
			}
			got := g.Resources()
			if fmt.Sprint(got) != fmt.Sprint(tt.want) || (tt.want == nil) != (got == nil) {
				t.Errorf("Resources: got %#v, want %#v", got, tt.want)
			}
		})
	}
	g := blindGrant(t, "atta:agents.edit.selected", blindIDs(permissions.MaxResources, "r")...)
	if len(g.Resources()) != permissions.MaxResources {
		t.Errorf("MaxResources distinct: got %d", len(g.Resources()))
	}
}

// NewGrant: "checks the permission's text (as Parse does) and then the resources", in the listed order.
func TestBlindNewGrantReasons(t *testing.T) {
	tooMany := append(blindIDs(permissions.MaxResources, "r"), "r0")
	tests := []struct {
		name       string
		permission string
		resources  []string
		code       fault.Code
		kv         []string
	}{
		{"bad text", "Atta:jobs.retry", nil, permissions.ErrInvalidPermission, []string{"reason", "Invalid character"}},
		{"bad text beats bad resources", "atta:jobs", []string{"x y"}, permissions.ErrInvalidPermission, []string{"reason", "Too few segments"}},
		{"resource on unscoped", "atta:jobs.retry", []string{"1"}, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "permission", "atta:jobs.retry"}},
		{"resource on scope all", "atta:agents.edit.all", []string{"1"}, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "permission", "atta:agents.edit.all"}},
		{"not allowed beats an invalid resource", "atta:jobs.retry", []string{"x y"}, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "resourceIndex", blindAbsent}},
		{"limited with none", "atta:agents.edit.selected", nil, permissions.ErrInvalidGrant, []string{"reason", "No resources", "permission", "atta:agents.edit.selected"}},
		{"limited with an empty slice", "atta:agents.edit.selected", []string{}, permissions.ErrInvalidGrant, []string{"reason", "No resources"}},
		{"1025 with a repeat", "atta:agents.edit.selected", tooMany, permissions.ErrInvalidGrant, []string{"reason", "Too many resources"}},
		{"1025 repeats of one", "atta:agents.edit.selected", strings.Split(strings.Repeat("1,", 1025)[:2049], ","), permissions.ErrInvalidGrant, []string{"reason", "Too many resources"}},
		{"too many beats an invalid one", "atta:agents.edit.selected", append([]string{"x y"}, blindIDs(1024, "r")...), permissions.ErrInvalidGrant, []string{"reason", "Too many resources"}},
		{"empty resource", "atta:agents.edit.selected", []string{""}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "0"}},
		{"65 bytes", "atta:agents.edit.selected", []string{"1", strings.Repeat("x", 65)}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "1"}},
		{"space", "atta:agents.edit.selected", []string{"1", "2", "a b"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "2"}},
		{"dot", "atta:agents.edit.selected", []string{"a.b"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "0"}},
		{"slash", "atta:agents.edit.selected", []string{"a/b"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource"}},
		{"plus", "atta:agents.edit.selected", []string{"a+b"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource"}},
		{"non-ASCII", "atta:agents.edit.selected", []string{"é"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource"}},
		{"first from the left", "atta:agents.edit.selected", []string{"ok", "b@d", ""}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "1"}},
		{"repeats count in the index", "atta:agents.edit.selected", []string{"1", "1", "1", "!"}, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "resourceIndex", "3"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.NewGrant(tt.permission, tt.resources...)
			blindFault(t, err, tt.code, append(tt.kv, "grant", blindAbsent)...)
		})
	}
}

// "No fault carries a refused text or a resource ID": valid and invalid resources alike.
func TestBlindNewGrantFaultNeverHoldsResource(t *testing.T) {
	tests := []struct {
		permission string
		resources  []string
	}{
		{"atta:jobs.retry", []string{blindToken}},
		{"atta:agents.edit.all", []string{blindToken}},
		{"atta:agents.edit.selected", []string{blindToken, blindToken + " x"}},
		{"atta:agents.edit.selected", []string{blindToken + strings.Repeat("x", 64)}},
		{"atta:agents.edit.selected", blindIDs(1025, blindToken)},
		{blindToken + "X:a.b", []string{blindToken}},
	}
	for _, tt := range tests {
		_, err := permissions.NewGrant(tt.permission, tt.resources...)
		if err == nil {
			t.Errorf("NewGrant(%q, ...): no error", tt.permission)
		}
		blindNoToken(t, err, blindToken)
	}
}

// "A Grant is immutable" and Resources returns "a copy the caller may change".
func TestBlindGrantIsImmutable(t *testing.T) {
	given := []string{"b", "a"}
	g := blindGrant(t, "atta:agents.edit.selected", given...)
	given[0] = "z"
	got := g.Resources()
	got[0] = "y"
	if again := g.Resources(); fmt.Sprint(again) != "[a b]" {
		t.Errorf("Resources after changes: %v, want [a b]", again)
	}
}

// "Its zero value holds no permission, so NewSet refuses it and nothing it is part of allows anything."
func TestBlindGrantZero(t *testing.T) {
	var g permissions.Grant
	if g.Permission().String() != "" || g.Resources() != nil {
		t.Errorf("zero Grant: %q %v", g.Permission(), g.Resources())
	}
	_, err := permissions.NewSet(g)
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Zero grant", "grant", "0", "permission", blindAbsent)
}

// ---------------------------------------------------------------------------------------------
// Sets

func TestBlindNewSet(t *testing.T) {
	retry := blindGrant(t, "atta:jobs.retry")
	big := blindGrant(t, "atta:agents.edit.selected", blindIDs(permissions.MaxResources, "r")...)
	tests := []struct {
		name   string
		grants []permissions.Grant
		code   fault.Code
		kv     []string
		len    int
	}{
		{"none", nil, fault.Code{}, nil, 0},
		{"merged repeats", []permissions.Grant{retry, retry, retry}, fault.Code{}, nil, 1},
		{"zero grant at its index", []permissions.Grant{retry, retry, {}}, permissions.ErrInvalidGrant, []string{"reason", "Zero grant", "grant", "2", "permission", blindAbsent}, 0},
		{"1024 grants as given", blindRepeatGrant(retry, permissions.MaxGrants), fault.Code{}, nil, 1},
		{"1025 grants as given, repeats included", blindRepeatGrant(retry, permissions.MaxGrants+1), permissions.ErrInvalidSet, []string{"reason", "Too many grants"}, 0},
		{"merge at the cap", []permissions.Grant{big, blindGrant(t, "atta:agents.edit.selected", "r0", "r1023")}, fault.Code{}, nil, 1},
		{"merge over the cap", []permissions.Grant{big, retry, blindGrant(t, "atta:agents.edit.selected", "r0", "new")}, permissions.ErrInvalidGrant, []string{"reason", "Too many resources", "grant", "2", "permission", "atta:agents.edit.selected"}, 0},
		{"same IDs under another scope do not merge", []permissions.Grant{big, blindGrant(t, "atta:agents.edit.own", "new")}, fault.Code{}, nil, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := permissions.NewSet(tt.grants...)
			if tt.code == (fault.Code{}) {
				if err != nil || s.Len() != tt.len {
					t.Fatalf("got Len %d, err %v; want %d, nil", s.Len(), err, tt.len)
				}
				return
			}
			blindFault(t, err, tt.code, tt.kv...)
		})
	}
}

func blindRepeatGrant(g permissions.Grant, n int) []permissions.Grant {
	out := make([]permissions.Grant, n)
	for i := range out {
		out[i] = g
	}
	return out
}

// "NewSet merges grants with the same permission text (their resources are joined)" and Grants
// "returns the grants in canonical order, sorted by permission text bytewise".
func TestBlindSetGrantsCanonical(t *testing.T) {
	s, err := permissions.NewSet(
		blindGrant(t, "b:x.y"),
		blindGrant(t, "atta:jobs.retry_x"),
		blindGrant(t, "atta:agents.edit.selected", "7"),
		blindGrant(t, "atta:jobs.retry.all"),
		blindGrant(t, "a_b:x.y"),
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, "ab:x.y"),
		blindGrant(t, "atta:agents.edit.selected", "12", "7"),
	)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, g := range s.Grants() {
		got = append(got, g.Permission().String()+fmt.Sprint(g.Resources()))
	}
	want := []string{
		"a_b:x.y[]", "ab:x.y[]", "atta:agents.edit.selected[12 7]", "atta:jobs.retry[]",
		"atta:jobs.retry.all[]", "atta:jobs.retry_x[]", "b:x.y[]",
	}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("Grants:\n got %v\nwant %v", got, want)
	}
	if s.Len() != 7 {
		t.Errorf("Len: %d, want 7", s.Len())
	}
	// The returned grants are values; changing a copy of resources changes nothing.
	s.Grants()[2].Resources()[0] = "x"
	if r := s.Grants()[2].Resources(); r[0] != "12" {
		t.Errorf("set changed through a copy: %v", r)
	}
}

// "its zero value is an empty set that allows nothing"; Grants: "An empty set gives nil."
func TestBlindZeroSet(t *testing.T) {
	var s permissions.Set
	empty, err := permissions.NewSet()
	if err != nil {
		t.Fatal(err)
	}
	for name, set := range map[string]permissions.Set{"zero": s, "NewSet()": empty, "ParseSet([])": blindSet(t, `[]`)} {
		if set.Len() != 0 || set.Grants() != nil {
			t.Errorf("%s: Len %d Grants %v", name, set.Len(), set.Grants())
		}
		if set.Can("atta:jobs.retry") || permissions.Allows(set, permissions.MustRequire("atta:jobs.retry")) {
			t.Errorf("%s allows", name)
		}
		if c := set.Coverage("atta:agents.edit.selected"); c.Extent() != permissions.ExtentNone || c.Resources() != nil {
			t.Errorf("%s Coverage: %v %v", name, c.Extent(), c.Resources())
		}
	}
}

// Inferred: the canonical form of no grants is the empty array (a grant list "sorted and without
// whitespace").
func TestBlindZeroSetMarshalsEmptyArray(t *testing.T) {
	var s permissions.Set
	b, err := s.MarshalJSON()
	if err != nil || string(b) != "[]" {
		t.Errorf("got %s, %v; want [], nil", b, err)
	}
}

// ---------------------------------------------------------------------------------------------
// ParseSet

func TestBlindParseSetValid(t *testing.T) {
	tests := []struct {
		name, give, want string
	}{
		{"doc example", `["atta:jobs.retry", {"permission": "atta:agents.edit.selected", "resources": ["12", "7"]}]`,
			`[{"permission":"atta:agents.edit.selected","resources":["12","7"]},"atta:jobs.retry"]`},
		{"empty", `[]`, `[]`},
		{"object without resources", `[{"permission":"atta:jobs.retry"}]`, `["atta:jobs.retry"]`},
		{"keys in any order", `[{"resources":["7"],"permission":"atta:a.b.c"}]`, `[{"permission":"atta:a.b.c","resources":["7"]}]`},
		{"key compared after unescaping", `[{"permission":"atta:jobs.retry"}]`, `["atta:jobs.retry"]`},
		{"string and object merge", `["atta:jobs.retry",{"permission":"atta:jobs.retry"}]`, `["atta:jobs.retry"]`},
		{"resources of repeated grants join", `[{"permission":"atta:a.b.c","resources":["9","1"]},{"permission":"atta:a.b.c","resources":["1","10"]}]`,
			`[{"permission":"atta:a.b.c","resources":["1","10","9"]}]`},
		{"whitespace everywhere", " \t\n[ \r\n\"atta:jobs.retry\" ,\n{ \"permission\" :\"atta:x.y\" } ]\n ", `["atta:jobs.retry","atta:x.y"]`},
		{"several services", `["com:users.read","atta:jobs.retry"]`, `["atta:jobs.retry","com:users.read"]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := blindSet(t, tt.give)
			b, err := s.MarshalJSON()
			if err != nil || string(b) != tt.want {
				t.Errorf("MarshalJSON: got %s, %v; want %s", b, err, tt.want)
			}
			// "The canonical form is never longer than the ParseSet input it came from."
			if len(b) > len(tt.give) {
				t.Errorf("canonical form %d bytes, longer than the input's %d", len(b), len(tt.give))
			}
			again := blindSet(t, string(b))
			b2, _ := again.MarshalJSON()
			if string(b2) != string(b) {
				t.Errorf("round trip: %s then %s", b, b2)
			}
		})
	}
}

// Inferred from "a small reader ... that accepts only this grammar" (JSON's): a \u escape in a
// string value is read as the character it names.
func TestBlindParseSetEscapedValue(t *testing.T) {
	s := blindSet(t, `["atta:jobs.retry",{"permission":"atta:a.b.c","resources":["12"]}]`)
	b, _ := s.MarshalJSON()
	if want := `[{"permission":"atta:a.b.c","resources":["12"]},"atta:jobs.retry"]`; string(b) != want {
		t.Errorf("got %s, want %s", b, want)
	}
}

// Step 2 of ParseSet: "the structure of the whole document, all of it as Malformed JSON".
func TestBlindParseSetMalformed(t *testing.T) {
	tests := []struct{ name, give string }{
		{"empty document", ``},
		{"only whitespace", "  "},
		{"top-level object", `{}`},
		{"top-level string", `"atta:jobs.retry"`},
		{"top-level null", `null`},
		{"top-level number", `1`},
		{"null element", `[null]`},
		{"number element", `[1]`},
		{"bool element", `[true]`},
		{"nested array", `[["atta:jobs.retry"]]`},
		{"unknown key", `[{"permission":"atta:jobs.retry","extra":1}]`},
		{"capital key", `[{"Permission":"atta:jobs.retry"}]`},
		{"capital resources key", `[{"permission":"atta:a.b.c","Resources":["1"]}]`},
		{"repeated key", `[{"permission":"atta:jobs.retry","permission":"atta:jobs.retry"}]`},
		{"repeated key through an escape", `[{"permission":"atta:jobs.retry","permission":"atta:jobs.retry"}]`},
		{"repeated resources key", `[{"permission":"atta:a.b.c","resources":["1"],"resources":["2"]}]`},
		{"missing permission", `[{"resources":["1"]}]`},
		{"empty object", `[{}]`},
		{"null permission", `[{"permission":null}]`},
		{"number permission", `[{"permission":1}]`},
		{"resources a string", `[{"permission":"atta:a.b.c","resources":"1"}]`},
		{"resources null", `[{"permission":"atta:a.b.c","resources":null}]`},
		{"resource a number", `[{"permission":"atta:a.b.c","resources":[1]}]`},
		{"resource null", `[{"permission":"atta:a.b.c","resources":[null]}]`},
		{"trailing data", `["atta:jobs.retry"] x`},
		{"second document", `["atta:jobs.retry"][]`},
		{"trailing comma", `["atta:jobs.retry",]`},
		{"missing comma", `["atta:jobs.retry" "atta:x.y"]`},
		{"unterminated array", `["atta:jobs.retry"`},
		{"unterminated string", `["atta:jobs.retry]`},
		{"single quotes", `['atta:jobs.retry']`},
		{"byte order mark", "\xef\xbb\xbf[]"},
		{"invalid UTF-8", "[\"atta:\xff\"]"},
		{"lone high surrogate", `["\ud800"]`},
		{"lone low surrogate", `["\udc00"]`},
		{"high surrogate then a letter", `["\ud800x"]`},
		{"raw control character", "[\"a\x01\"]"},
		{"bad escape", `["\x41"]`},
		{"malformed after an invalid grant", `["Bad", 1]`},
		{"malformed after a grant with bad resources", `[{"permission":"atta:jobs.retry","resources":["1"]}, {"permission":"x","y":1}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.ParseSet([]byte(tt.give))
			blindFault(t, err, permissions.ErrInvalidSet, "reason", "Malformed JSON", "grant", blindAbsent)
		})
	}
}

// Step 1: "more than MaxDocumentBytes: Too large", before the structure; exactly the cap is read.
func TestBlindParseSetSize(t *testing.T) {
	doc := `["atta:jobs.retry"]`
	exact := doc[:len(doc)-1] + strings.Repeat(" ", permissions.MaxDocumentBytes-len(doc)) + "]"
	if len(exact) != permissions.MaxDocumentBytes {
		t.Fatal("bad fixture")
	}
	if s, err := permissions.ParseSet([]byte(exact)); err != nil || s.Len() != 1 {
		t.Errorf("exactly MaxDocumentBytes: %v", err)
	}
	_, err := permissions.ParseSet([]byte(exact + " "))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too large")
	_, err = permissions.ParseSet([]byte(strings.Repeat("{", permissions.MaxDocumentBytes+1)))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too large")
}

// Step 3: "more than MaxGrants elements: Too many grants", after the structure, before the grants.
func TestBlindParseSetTooManyGrants(t *testing.T) {
	elems := func(n int, first string) string {
		items := make([]string, n)
		for i := range items {
			items[i] = `"atta:jobs.retry"`
		}
		items[0] = first
		return "[" + strings.Join(items, ",") + "]"
	}
	if s, err := permissions.ParseSet([]byte(elems(permissions.MaxGrants, `"atta:jobs.retry"`))); err != nil || s.Len() != 1 {
		t.Errorf("MaxGrants repeats: Len %d, %v", s.Len(), err)
	}
	_, err := permissions.ParseSet([]byte(elems(permissions.MaxGrants+1, `"atta:jobs.retry"`)))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
	_, err = permissions.ParseSet([]byte(elems(permissions.MaxGrants+1, `"Bad"`)))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
	_, err = permissions.ParseSet([]byte(elems(permissions.MaxGrants+1, `"atta:jobs.retry"`)[:20] + "x"))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Malformed JSON")
}

// Step 4: "each grant from the left, as NewGrant checks it, with the pair grant (its zero-based index)".
func TestBlindParseSetGrantFaults(t *testing.T) {
	tests := []struct {
		name, give string
		code       fault.Code
		kv         []string
	}{
		{"bad text", `["atta:jobs.retry","Bad"]`, permissions.ErrInvalidPermission, []string{"reason", "Invalid character", "grant", "1"}},
		{"bad text in an object", `["atta:x.y",{"permission":"atta:jobs"}]`, permissions.ErrInvalidPermission, []string{"reason", "Too few segments", "grant", "1"}},
		{"leftmost decides", `["all:x.y",{"permission":"atta:jobs.retry","resources":["1"]}]`, permissions.ErrInvalidPermission, []string{"reason", "Reserved word", "grant", "0"}},
		{"string form of a limited scope", `["atta:agents.edit.selected"]`, permissions.ErrInvalidGrant, []string{"reason", "No resources", "grant", "0", "permission", "atta:agents.edit.selected"}},
		{"empty list on a limited scope", `["atta:x.y",{"permission":"atta:a.b.c","resources":[]}]`, permissions.ErrInvalidGrant, []string{"reason", "No resources", "grant", "1"}},
		{"empty list on unscoped", `[{"permission":"atta:jobs.retry","resources":[]}]`, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "grant", "0"}},
		{"empty list on scope all", `[{"permission":"atta:a.b.all","resources":[]}]`, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "grant", "0"}},
		{"resources on unscoped", `[{"permission":"atta:jobs.retry","resources":["1"]}]`, permissions.ErrInvalidGrant, []string{"reason", "Resources not allowed", "grant", "0", "permission", "atta:jobs.retry"}},
		{"invalid resource", `["a:b.c",{"permission":"atta:a.b.c","resources":["1","x y"]}]`, permissions.ErrInvalidGrant, []string{"reason", "Invalid resource", "grant", "1", "resourceIndex", "1"}},
		{"too many resources", `[{"permission":"atta:a.b.c","resources":` + blindJSONStrings(append(blindIDs(1024, "r"), "r0")) + `}]`, permissions.ErrInvalidGrant, []string{"reason", "Too many resources", "grant", "0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.ParseSet([]byte(tt.give))
			blindFault(t, err, tt.code, tt.kv...)
		})
	}
}

// "MaxResources ... after merging repeated grants, distinct in a set." Which grant index a merge
// overflow inside ParseSet names is not said, so only the code and reason are checked.
func TestBlindParseSetMergeOverflow(t *testing.T) {
	a := `{"permission":"atta:a.b.c","resources":` + blindJSONStrings(blindIDs(1024, "a")) + `}`
	b := `{"permission":"atta:a.b.c","resources":["b0"]}`
	same := `{"permission":"atta:a.b.c","resources":["a5","a7"]}`
	if s, err := permissions.ParseSet([]byte("[" + a + "," + same + "]")); err != nil || s.Len() != 1 {
		t.Errorf("merge within the cap: %v", err)
	}
	_, err := permissions.ParseSet([]byte("[" + a + "," + b + "]"))
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "permission", "atta:a.b.c")
	t.Logf("merge overflow in ParseSet: %v", err)
}

// NewSet: "A Set from NewSet may marshal to more than MaxDocumentBytes; MarshalJSON writes it anyway."
// ParseSet then refuses that output as Too large.
func TestBlindMarshalBeyondDocumentCap(t *testing.T) {
	var grants []permissions.Grant
	for i := range 17 {
		ids := make([]string, permissions.MaxResources)
		for j := range ids {
			ids[j] = fmt.Sprintf("%064d", j)
		}
		grants = append(grants, blindGrant(t, fmt.Sprintf("atta:d%d.a.selected", i), ids...))
	}
	s, err := permissions.NewSet(grants...)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.MarshalJSON()
	if err != nil || len(b) <= permissions.MaxDocumentBytes {
		t.Fatalf("MarshalJSON: %d bytes, %v; want more than MaxDocumentBytes and no error", len(b), err)
	}
	_, err = permissions.ParseSet(b)
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too large")
}

// "No fault carries a refused text or a resource ID": nothing of the document leaks.
func TestBlindParseSetFaultNeverHoldsInput(t *testing.T) {
	for _, give := range []string{
		`["` + blindToken + `Q:a.b"]`,
		`["atta:jobs.retry",{"permission":"atta:a.b.c","resources":["` + blindToken + `","` + blindToken + ` x"]}]`,
		`[{"permission":"atta:jobs.retry","resources":["` + blindToken + `"]}]`,
		`[{"permission":"atta:a.b.c","` + blindToken + `":1}]`,
		`["` + blindToken + `"] ` + blindToken,
		`[{"permission":"atta:a.b.c","resources":` + blindJSONStrings(blindIDs(1025, blindToken)) + `}]`,
		`["atta:` + blindToken + `.x"`,
	} {
		_, err := permissions.ParseSet([]byte(give))
		if err == nil {
			t.Errorf("ParseSet(%s): no error", give)
		}
		blindNoToken(t, err, blindToken)
	}
}

// MarshalJSON: "grants sorted by permission text, resources sorted and unique, a grant without
// resources as a plain string, an object's keys in the order permission, resources, no whitespace
// and no escapes".
func TestBlindMarshalCanonical(t *testing.T) {
	s, err := permissions.NewSet(
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, "atta:agents.edit.selected", "7", "12", "-1", "A_b"),
		blindGrant(t, "atta:agents.edit.all"),
		blindGrant(t, "atta:agents.edit.selected", "12", "007"),
		blindGrant(t, "com:users.read"),
	)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.MarshalJSON()
	want := `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["-1","007","12","7","A_b"]},"atta:jobs.retry","com:users.read"]`
	if err != nil || string(b) != want {
		t.Errorf("got %s, %v\nwant %s", b, err, want)
	}
	// encoding/json uses MarshalJSON for a Set field.
	wrapped, err := json.Marshal(struct {
		Grants permissions.Set `json:"grants"`
	}{s})
	if err != nil || string(wrapped) != `{"grants":`+want+`}` {
		t.Errorf("json.Marshal: %s, %v", wrapped, err)
	}
}

// UnmarshalJSON "is ParseSet ... and a null is refused like any other element that is not a set".
func TestBlindUnmarshalJSON(t *testing.T) {
	var s permissions.Set
	blindFault(t, s.UnmarshalJSON([]byte(`null`)), permissions.ErrInvalidSet, "reason", "Malformed JSON")
	blindFault(t, s.UnmarshalJSON([]byte(`[{"PERMISSION":"atta:jobs.retry"}]`)), permissions.ErrInvalidSet, "reason", "Malformed JSON")
	blindFault(t, s.UnmarshalJSON([]byte(`["atta:x"]`)), permissions.ErrInvalidPermission, "reason", "Too few segments", "grant", "0")
	if err := s.UnmarshalJSON([]byte(`["atta:jobs.retry"]`)); err != nil || !s.Can("atta:jobs.retry") {
		t.Errorf("UnmarshalJSON: %v", err)
	}

	var token struct {
		Sub    string          `json:"sub"`
		Grants permissions.Set `json:"grants"`
	}
	if err := json.Unmarshal([]byte(`{"sub":"u1","grants":["atta:jobs.retry",{"permission":"atta:a.b.c","resources":["9"]}]}`), &token); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if !token.Grants.Can("atta:jobs.retry") || !permissions.Allows(token.Grants, blindReq(t, "atta:a.b.c", "9")) {
		t.Error("the token's set does not allow its grants")
	}
	// encoding/json folds keys' case; the set's own reader must not.
	err := json.Unmarshal([]byte(`{"grants":[{"Permission":"atta:jobs.retry"}]}`), &token)
	if !fault.Is(err, permissions.ErrInvalidSet) {
		t.Errorf("json.Unmarshal with a capital key: %v, want ErrInvalidSet", err)
	}
	err = json.Unmarshal([]byte(`{"grants":null}`), &token)
	if !fault.Is(err, permissions.ErrInvalidSet) {
		t.Errorf("json.Unmarshal with a null set: %v, want ErrInvalidSet", err)
	}
}

// ---------------------------------------------------------------------------------------------
// Requirements

func TestBlindNewRequirement(t *testing.T) {
	tests := []struct {
		name, permission, resource string
		code                       fault.Code
		kv                         []string
	}{
		{"unscoped", "atta:jobs.retry", "", fault.Code{}, nil},
		{"scope all", "atta:agents.edit.all", "", fault.Code{}, nil},
		{"limited", "atta:agents.edit.selected", "12", fault.Code{}, nil},
		{"limited, 64 bytes", "atta:agents.edit.selected", strings.Repeat("Z", 64), fault.Code{}, nil},
		{"bad text", "atta:jobs.*", "", permissions.ErrInvalidPermission, []string{"reason", "Invalid character"}},
		{"bad text beats a bad resource", "atta", "x y", permissions.ErrInvalidPermission, []string{"reason", "No service"}},
		{"resource on unscoped", "atta:jobs.retry", "1", permissions.ErrInvalidRequirement, []string{"reason", "Resource without a scope", "permission", "atta:jobs.retry"}},
		{"bad resource on unscoped", "atta:jobs.retry", "x y", permissions.ErrInvalidRequirement, []string{"reason", "Resource without a scope"}},
		{"resource on scope all", "atta:agents.edit.all", "1", permissions.ErrInvalidRequirement, []string{"reason", "Resource with scope all", "permission", "atta:agents.edit.all"}},
		{"limited without resource", "atta:agents.edit.selected", "", permissions.ErrInvalidRequirement, []string{"reason", "Scope needs a resource", "permission", "atta:agents.edit.selected"}},
		{"limited, bad resource", "atta:agents.edit.selected", "x y", permissions.ErrInvalidRequirement, []string{"reason", "Invalid resource", "permission", "atta:agents.edit.selected"}},
		{"limited, 65 bytes", "atta:agents.edit.selected", strings.Repeat("Z", 65), permissions.ErrInvalidRequirement, []string{"reason", "Invalid resource"}},
		{"limited, non-ASCII", "atta:agents.edit.selected", "ñ", permissions.ErrInvalidRequirement, []string{"reason", "Invalid resource"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := permissions.NewRequirement(tt.permission, tt.resource)
			if tt.code == (fault.Code{}) {
				if err != nil || r.Permission() != tt.permission || r.Resource() != tt.resource {
					t.Errorf("got %q %q %v", r.Permission(), r.Resource(), err)
				}
				return
			}
			blindFault(t, err, tt.code, tt.kv...)
		})
	}
}

func TestBlindRequirementFaultNeverHoldsInput(t *testing.T) {
	for _, give := range [][2]string{
		{"atta:jobs.retry", blindToken},
		{"atta:a.b.all", blindToken},
		{"atta:a.b.c", blindToken + "!"},
		{blindToken + "Q:a.b", blindToken},
	} {
		_, err := permissions.NewRequirement(give[0], give[1])
		if err == nil {
			t.Errorf("NewRequirement(%q, %q): no error", give[0], give[1])
		}
		blindNoToken(t, err, blindToken)
	}
	_, err := permissions.MustRequire("atta:a.b.c").On(blindToken + "/")
	blindNoToken(t, err, blindToken)
}

// MustRequire "panics with the fault on an invalid text only" and gives a limited text no resource.
func TestBlindMustRequire(t *testing.T) {
	r := permissions.MustRequire("atta:agents.edit.selected")
	if r.Permission() != "atta:agents.edit.selected" || r.Resource() != "" {
		t.Errorf("got %q %q", r.Permission(), r.Resource())
	}
	full := blindSet(t, `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["12"]}]`)
	if permissions.Allows(full, r) {
		t.Error("a limited requirement with no resource was allowed")
	}
	func() {
		defer func() {
			v := recover()
			err, ok := v.(error)
			if !ok {
				t.Fatalf("panic value %v (%T), want an error", v, v)
			}
			blindFault(t, err, permissions.ErrInvalidPermission, "reason", "Reserved word")
			blindNoToken(t, err, "all:")
		}()
		permissions.MustRequire("all:jobs.retry")
		t.Error("MustRequire did not panic")
	}()
}

func TestBlindRequirementOn(t *testing.T) {
	sel := permissions.MustRequire("atta:agents.edit.selected")
	on12, err := sel.On("12")
	if err != nil || on12.Resource() != "12" || on12.Permission() != "atta:agents.edit.selected" {
		t.Fatalf("On(12): %q %q %v", on12.Permission(), on12.Resource(), err)
	}
	if sel.Resource() != "" {
		t.Error("On changed the requirement it was called on")
	}
	on8, err := on12.On("8")
	if err != nil || on8.Resource() != "8" || on12.Resource() != "12" {
		t.Errorf("On over a resource: %q, %v (and the first is %q)", on8.Resource(), err, on12.Resource())
	}
	tests := []struct {
		name     string
		req      permissions.Requirement
		resource string
		code     fault.Code
		reason   string
	}{
		{"unscoped", permissions.MustRequire("atta:jobs.retry"), "1", permissions.ErrInvalidRequirement, "Resource without a scope"},
		{"scope all", permissions.MustRequire("atta:agents.edit.all"), "1", permissions.ErrInvalidRequirement, "Resource with scope all"},
		{"limited, empty", sel, "", permissions.ErrInvalidRequirement, "Scope needs a resource"},
		{"limited, invalid", sel, "a.b", permissions.ErrInvalidRequirement, "Invalid resource"},
		{"zero requirement", permissions.Requirement{}, "1", permissions.ErrInvalidPermission, "Empty"},
		{"zero requirement, empty resource", permissions.Requirement{}, "", permissions.ErrInvalidPermission, "Empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.req.On(tt.resource)
			blindFault(t, err, tt.code, "reason", tt.reason)
		})
	}
}

// "The zero value is never allowed."
func TestBlindZeroRequirement(t *testing.T) {
	var r permissions.Requirement
	if r.Permission() != "" || r.Resource() != "" {
		t.Errorf("zero Requirement: %q %q", r.Permission(), r.Resource())
	}
	s := blindSet(t, `["atta:jobs.retry","atta:a.b.all",{"permission":"atta:a.b.c","resources":["1"]}]`)
	if permissions.Allows(s, r) || permissions.Allows(permissions.Set{}, r) {
		t.Error("the zero Requirement was allowed")
	}
}

// ---------------------------------------------------------------------------------------------
// Allows

func TestBlindAllows(t *testing.T) {
	tests := []struct {
		name, set, permission, resource string
		want                            bool
	}{
		{"empty set", `[]`, "atta:jobs.retry", "", false},
		{"exact unscoped", `["atta:jobs.retry"]`, "atta:jobs.retry", "", true},
		{"another action", `["atta:jobs.retry"]`, "atta:jobs.cancel", "", false},
		{"another service", `["atta:jobs.retry"]`, "com:jobs.retry", "", false},
		{"another service, scope all", `["atta:agents.edit.all"]`, "com:agents.edit.selected", "1", false},
		{"another service, same IDs", `[{"permission":"atta:agents.edit.selected","resources":["1"]}]`, "com:agents.edit.selected", "1", false},
		{"text prefix is not a grant", `["atta:jobs.retry"]`, "atta:jobs.retry_x", "", false},
		{"longer text is not a grant", `["atta:jobs.retry_x"]`, "atta:jobs.retry", "", false},
		{"all never satisfies unscoped", `["atta:jobs.retry.all"]`, "atta:jobs.retry", "", false},
		{"unscoped never satisfies all", `["atta:jobs.retry"]`, "atta:jobs.retry.all", "", false},
		{"unscoped never satisfies a limited scope", `["atta:jobs.retry"]`, "atta:jobs.retry.selected", "1", false},
		{"exact all", `["atta:agents.edit.all"]`, "atta:agents.edit.all", "", true},
		{"all covers selected", `["atta:agents.edit.all"]`, "atta:agents.edit.selected", "12", true},
		{"all covers an undeclared scope", `["atta:agents.edit.all"]`, "atta:agents.edit.own", "anything", true},
		{"all covers a scope named allx", `["atta:agents.edit.all"]`, "atta:agents.edit.allx", "1", true},
		{"all of another action", `["atta:agents.view.all"]`, "atta:agents.edit.selected", "12", false},
		{"all of another domain", `["atta:teams.edit.all"]`, "atta:agents.edit.selected", "12", false},
		{"selected holds it", `[{"permission":"atta:agents.edit.selected","resources":["12","7"]}]`, "atta:agents.edit.selected", "7", true},
		{"selected lacks it", `[{"permission":"atta:agents.edit.selected","resources":["12","7"]}]`, "atta:agents.edit.selected", "8", false},
		{"exact text: 007 is not 7", `[{"permission":"atta:agents.edit.selected","resources":["7"]}]`, "atta:agents.edit.selected", "007", false},
		{"exact text: case", `[{"permission":"atta:agents.edit.selected","resources":["abc"]}]`, "atta:agents.edit.selected", "ABC", false},
		{"resource prefix", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit.selected", "1", false},
		{"selected never satisfies all", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit.all", "", false},
		{"selected never satisfies unscoped", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit", "", false},
		{"selected never answers another scope", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit.own", "12", false},
		{"selected never answers a longer scope name", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:agents.edit.selected_x", "12", false},
		{"selected never answers teams", `[{"permission":"atta:agents.edit.selected","resources":["12"]}]`, "atta:teams.edit.selected", "12", false},
		{"merged grants", `[{"permission":"atta:a.b.c","resources":["1"]},{"permission":"atta:a.b.c","resources":["2"]}]`, "atta:a.b.c", "2", true},
		{"many services", `["com:users.read",{"permission":"atta:a.b.c","resources":["1"]},"godeye:x.y.all"]`, "godeye:x.y.z", "1", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := blindSet(t, tt.set)
			r := blindReq(t, tt.permission, tt.resource)
			if got := permissions.Allows(s, r); got != tt.want {
				t.Errorf("Allows(%s, %s+%q) = %v, want %v", tt.set, tt.permission, tt.resource, got, tt.want)
			}
		})
	}
}

// "adding a grant never turns an allowed requirement into a denied one", over every subset of a pool.
func TestBlindAllowsMonotone(t *testing.T) {
	pool := []permissions.Grant{
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, "atta:agents.edit.all"),
		blindGrant(t, "atta:agents.edit.selected", "1", "2"),
		blindGrant(t, "atta:agents.edit.selected", "3"),
		blindGrant(t, "atta:agents.edit.own", "1"),
		blindGrant(t, "atta:jobs.retry.all"),
		blindGrant(t, "com:agents.edit.all"),
		blindGrant(t, "atta:teams.edit.selected", "1"),
	}
	reqs := []permissions.Requirement{
		blindReq(t, "atta:jobs.retry", ""),
		blindReq(t, "atta:jobs.retry.all", ""),
		blindReq(t, "atta:jobs.retry.selected", "1"),
		blindReq(t, "atta:agents.edit.all", ""),
		blindReq(t, "atta:agents.edit.selected", "1"),
		blindReq(t, "atta:agents.edit.selected", "3"),
		blindReq(t, "atta:agents.edit.selected", "4"),
		blindReq(t, "atta:agents.edit.own", "1"),
		blindReq(t, "atta:teams.edit.selected", "1"),
		blindReq(t, "com:agents.edit.selected", "1"),
		permissions.MustRequire("atta:agents.edit.selected"),
		{},
	}
	subset := func(mask int) permissions.Set {
		var gs []permissions.Grant
		for i, g := range pool {
			if mask&(1<<i) != 0 {
				gs = append(gs, g)
			}
		}
		s, err := permissions.NewSet(gs...)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	sets := make([]permissions.Set, 1<<len(pool))
	for m := range sets {
		sets[m] = subset(m)
	}
	for m := range sets {
		for i := range pool {
			bigger := m | 1<<i
			for _, r := range reqs {
				if permissions.Allows(sets[m], r) && !permissions.Allows(sets[bigger], r) {
					t.Fatalf("adding grant %d to set %b denied %q %q", i, m, r.Permission(), r.Resource())
				}
			}
		}
	}
	// The full pool still allows nothing it should not.
	if permissions.Allows(sets[len(sets)-1], blindReq(t, "atta:agents.edit.selected", "4")) != true {
		t.Error("scope all in the pool should cover agent 4")
	}
	if permissions.Allows(sets[len(sets)-1], blindReq(t, "atta:teams.edit.selected", "2")) {
		t.Error("nothing in the pool grants team 2")
	}
}

// "Allows is two map lookups and allocates nothing"; Can "allocates nothing".
func TestBlindNoAllocation(t *testing.T) {
	s := blindSet(t, `["atta:jobs.retry","atta:a.b.all",{"permission":"atta:agents.edit.selected","resources":["12","7"]}]`)
	reqs := []permissions.Requirement{
		permissions.MustRequire("atta:jobs.retry"),
		blindReq(t, "atta:agents.edit.selected", "7"),
		blindReq(t, "atta:agents.edit.selected", "8"),
		blindReq(t, "atta:a.b.own", "8"),
		{},
	}
	for _, r := range reqs {
		if n := testing.AllocsPerRun(100, func() { permissions.Allows(s, r) }); n != 0 {
			t.Errorf("Allows(%q, %q) allocates %v", r.Permission(), r.Resource(), n)
		}
	}
	for _, text := range []string{"atta:jobs.retry", "atta:jobs.cancel", "Bad", "atta:agents.edit.selected"} {
		if n := testing.AllocsPerRun(100, func() { s.Can(text) }); n != 0 {
			t.Errorf("Can(%q) allocates %v", text, n)
		}
	}
}

// "It is immutable and safe for concurrent use."
func TestBlindSetConcurrentUse(t *testing.T) {
	s := blindSet(t, `["atta:jobs.retry",{"permission":"atta:agents.edit.selected","resources":["12","7"]}]`)
	r := blindReq(t, "atta:agents.edit.selected", "7")
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				if !permissions.Allows(s, r) || !s.Can("atta:jobs.retry") {
					t.Error("concurrent read denied")
					return
				}
				ids := s.Coverage("atta:agents.edit.selected").Resources()
				ids[0] = "x"
				s.Grants()
				if _, err := s.MarshalJSON(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// ---------------------------------------------------------------------------------------------
// Can and Resources

func TestBlindCan(t *testing.T) {
	s := blindSet(t, `["atta:jobs.retry","atta:agents.edit.all",{"permission":"atta:agents.view.selected","resources":["1"]}]`)
	tests := []struct {
		text string
		want bool
	}{
		{"atta:jobs.retry", true},
		{"atta:jobs.cancel", false},
		{"com:jobs.retry", false},
		{"atta:agents.edit.all", true},
		{"atta:agents.edit.selected", false},
		{"atta:agents.view.selected", false},
		{"atta:agents.edit", false},
		{"atta:jobs.retry.all", false},
		{"", false},
		{"ATTA:jobs.retry", false},
		{" atta:jobs.retry", false},
		{"atta:jobs.retry ", false},
		{"atta:jobs.*", false},
		{"atta:jobs", false},
	}
	for _, tt := range tests {
		if got := s.Can(tt.text); got != tt.want {
			t.Errorf("Can(%q) = %v, want %v", tt.text, got, tt.want)
		}
	}
}

func TestBlindSetCoverage(t *testing.T) {
	s := blindSet(t, `[
		{"permission":"atta:agents.edit.selected","resources":["7","12"]},
		{"permission":"atta:agents.edit.selected","resources":["12","3"]},
		"atta:teams.edit.all",
		{"permission":"atta:teams.edit.selected","resources":["1"]},
		{"permission":"atta:agents.view.own","resources":["5"]},
		"atta:jobs.retry"
	]`)
	tests := []struct {
		name, text string
		extent     permissions.Extent
		ids        []string
	}{
		{"selected, merged and sorted", "atta:agents.edit.selected", permissions.ExtentSome, []string{"12", "3", "7"}},
		{"another scope of the same permission", "atta:agents.edit.own", permissions.ExtentNone, nil},
		{"another action", "atta:agents.view.selected", permissions.ExtentNone, nil},
		{"another service", "com:agents.edit.selected", permissions.ExtentNone, nil},
		{"unscoped text", "atta:jobs.retry", permissions.ExtentNone, nil},
		{"scope-all text", "atta:teams.edit.all", permissions.ExtentNone, nil},
		{"invalid text", "atta:agents.edit.*", permissions.ExtentNone, nil},
		{"empty text", "", permissions.ExtentNone, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := s.Coverage(tt.text)
			if c.Extent() != tt.extent || fmt.Sprint(c.Resources()) != fmt.Sprint(tt.ids) {
				t.Errorf("got %v %v, want %v %v", c.Extent(), c.Resources(), tt.extent, tt.ids)
			}
		})
	}
	// "ExtentNone: otherwise, and for a text that is invalid, has no scope or has the scope all."
	// Resources "is nil unless the extent is ExtentSome".
	for _, text := range []string{"atta:jobs.retry", "atta:teams.edit.all", "atta:x", ""} {
		if c := s.Coverage(text); c.Resources() != nil {
			t.Errorf("Coverage(%q): ids %#v, want nil", text, c.Resources())
		}
	}
	// Scope all wins for any limited scope of the permission, declared or not.
	for _, text := range []string{"atta:teams.edit.selected", "atta:teams.edit.own"} {
		if c := s.Coverage(text); c.Extent() != permissions.ExtentAll {
			t.Errorf("Coverage(%q): extent %v, want ExtentAll", text, c.Extent())
		}
	}
	// "A new copy on every call the caller may change."
	c := s.Coverage("atta:agents.edit.selected")
	c.Resources()[0] = "changed"
	if again := c.Resources(); again[0] != "12" {
		t.Errorf("Resources changed through a copy: %v", again)
	}
}

// ---------------------------------------------------------------------------------------------
// Catalogs

func blindDef(name, description string, scopes ...string) permissions.Definition {
	return permissions.Definition{Name: name, Description: description, Scopes: scopes}
}

func blindCatalog(t *testing.T) permissions.Catalog {
	t.Helper()
	c, err := permissions.NewCatalog("atta",
		blindDef("jobs.retry", "Retry a failed job"),
		blindDef("agents.edit", "Edit an agent", "all", "selected"),
		blindDef("agents.view", "View an agent", "selected"),
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestBlindNewCatalogValid(t *testing.T) {
	scopes := []string{"all", "selected"}
	given := []permissions.Definition{
		blindDef("jobs.retry", "Retry a failed job, ñ and all"),
		{Name: "agents.edit", Description: "Edit an agent", Scopes: scopes},
		blindDef(blindSeg(31)+"."+blindSeg(31), strings.Repeat("d", permissions.MaxDescriptionBytes)),
		blindDef("all_x.xall", "Words that hold all", blindSeg(31)),
	}
	c, err := permissions.NewCatalog("atta", given...)
	if err != nil {
		t.Fatal(err)
	}
	if c.Service() != "atta" {
		t.Errorf("Service: %q", c.Service())
	}
	got := c.Permissions()
	if len(got) != 4 || got[0].Name != "jobs.retry" || got[1].Name != "agents.edit" || got[3].Name != "all_x.xall" {
		t.Fatalf("Permissions: %+v", got)
	}
	if fmt.Sprint(got[1].Scopes) != "[all selected]" || len(got[0].Scopes) != 0 {
		t.Errorf("Scopes: %v %v", got[0].Scopes, got[1].Scopes)
	}
	// "The catalog keeps its own copies of what it was given" and Permissions returns copies.
	scopes[0] = "own"
	given[0].Name = "x.y"
	got[1].Scopes[1] = "own"
	got[0].Description = "changed"
	again := c.Permissions()
	if again[0].Name != "jobs.retry" || again[0].Description != "Retry a failed job, ñ and all" || fmt.Sprint(again[1].Scopes) != "[all selected]" {
		t.Errorf("the catalog changed: %+v", again)
	}
	if err := c.Check(blindGrant(t, "atta:agents.edit.all")); err != nil {
		t.Errorf("Check after the caller's changes: %v", err)
	}
	// A catalog of exactly MaxCatalogPermissions.
	defs := make([]permissions.Definition, permissions.MaxCatalogPermissions)
	for i := range defs {
		defs[i] = blindDef(fmt.Sprintf("d%d.a", i), "x")
	}
	if _, err := permissions.NewCatalog("atta", defs...); err != nil {
		t.Errorf("MaxCatalogPermissions definitions: %v", err)
	}
}

// NewCatalog "checks the service and the definitions, in this order, and the first failure decides".
func TestBlindNewCatalogReasons(t *testing.T) {
	ok := blindDef("jobs.retry", "Retry")
	tooMany := make([]permissions.Definition, permissions.MaxCatalogPermissions+1)
	for i := range tooMany {
		tooMany[i] = blindDef(fmt.Sprintf("d%d.a", i), "x")
	}
	tests := []struct {
		name    string
		service string
		defs    []permissions.Definition
		kv      []string
	}{
		{"empty service", "", []permissions.Definition{ok}, []string{"field", "service", "reason", "Empty segment", "index", blindAbsent, "name", blindAbsent}},
		{"capital service", "Atta", []permissions.Definition{ok}, []string{"field", "service", "reason", "Invalid character"}},
		{"hyphen service", "at-ta", []permissions.Definition{ok}, []string{"field", "service", "reason", "Invalid character"}},
		{"dotted service", "a.b", []permissions.Definition{ok}, []string{"field", "service", "reason", "Invalid character"}},
		{"colon in service", "a:b", []permissions.Definition{ok}, []string{"field", "service", "reason", "Invalid character"}},
		{"long service", blindSeg(32), []permissions.Definition{ok}, []string{"field", "service", "reason", "Segment too long"}},
		{"invalid character beats too long", "A" + blindSeg(31), []permissions.Definition{ok}, []string{"field", "service", "reason", "Invalid character"}},
		{"too long beats must start with a letter", "1" + blindSeg(31), []permissions.Definition{ok}, []string{"field", "service", "reason", "Segment too long"}},
		{"digit first", "1atta", []permissions.Definition{ok}, []string{"field", "service", "reason", "Segment must start with a letter"}},
		{"reserved service", "all", []permissions.Definition{ok}, []string{"field", "service", "reason", "Reserved word"}},
		{"service beats no definitions", "all", nil, []string{"field", "service", "reason", "Reserved word"}},
		{"no definitions", "atta", nil, []string{"field", "permissions", "reason", "No permissions", "index", blindAbsent}},
		{"too many definitions", "atta", tooMany, []string{"field", "permissions", "reason", "Too many permissions", "index", blindAbsent}},
		{"empty name", "atta", []permissions.Definition{ok, blindDef("", "x")}, []string{"field", "name", "index", "1", "reason", "Empty", "name", blindAbsent}},
		{"64-byte name", "atta", []permissions.Definition{blindDef(blindSeg(31)+"."+blindSeg(32), "x")}, []string{"field", "name", "index", "0", "reason", "Too long"}},
		{"too long beats invalid character", "atta", []permissions.Definition{blindDef("A"+blindSeg(70), "x")}, []string{"field", "name", "reason", "Too long"}},
		{"capital", "atta", []permissions.Definition{blindDef("Jobs.retry", "x")}, []string{"field", "name", "reason", "Invalid character", "name", blindAbsent}},
		{"service in the name", "atta", []permissions.Definition{blindDef("atta:jobs.retry", "x")}, []string{"field", "name", "reason", "Invalid character"}},
		{"star", "atta", []permissions.Definition{blindDef("jobs.*", "x")}, []string{"field", "name", "reason", "Invalid character"}},
		{"one piece", "atta", []permissions.Definition{blindDef("jobs", "x")}, []string{"field", "name", "reason", "Not domain.action"}},
		{"three pieces", "atta", []permissions.Definition{blindDef("agents.edit.all", "x")}, []string{"field", "name", "reason", "Not domain.action"}},
		{"double dot", "atta", []permissions.Definition{blindDef("jobs..retry", "x")}, []string{"field", "name", "reason", "Not domain.action"}},
		{"empty domain", "atta", []permissions.Definition{blindDef(".retry", "x")}, []string{"field", "name", "reason", "Empty segment"}},
		{"long action", "atta", []permissions.Definition{blindDef("jobs."+blindSeg(32), "x")}, []string{"field", "name", "reason", "Segment too long"}},
		{"digit first", "atta", []permissions.Definition{blindDef("jobs.1retry", "x")}, []string{"field", "name", "reason", "Segment must start with a letter"}},
		{"reserved domain", "atta", []permissions.Definition{blindDef("all.retry", "x")}, []string{"field", "name", "reason", "Reserved word"}},
		{"reserved action", "atta", []permissions.Definition{blindDef("jobs.all", "x")}, []string{"field", "name", "reason", "Reserved word"}},
		{"repeated name", "atta", []permissions.Definition{ok, blindDef("x.y", "x"), blindDef("jobs.retry", "again")}, []string{"field", "name", "index", "2", "reason", "Repeated name", "name", "jobs.retry"}},
		{"empty description", "atta", []permissions.Definition{ok, blindDef("x.y", "")}, []string{"field", "description", "index", "1", "reason", "Empty", "name", "x.y"}},
		{"257-byte description", "atta", []permissions.Definition{blindDef("x.y", strings.Repeat("d", 257))}, []string{"field", "description", "reason", "Too long", "name", "x.y"}},
		{"newline", "atta", []permissions.Definition{blindDef("x.y", "a\nb")}, []string{"field", "description", "reason", "Control character"}},
		{"tab", "atta", []permissions.Definition{blindDef("x.y", "a\tb")}, []string{"field", "description", "reason", "Control character"}},
		{"NUL", "atta", []permissions.Definition{blindDef("x.y", "\x00")}, []string{"field", "description", "reason", "Control character"}},
		{"DEL", "atta", []permissions.Definition{blindDef("x.y", "a\x7f")}, []string{"field", "description", "reason", "Control character"}},
		{"unit separator", "atta", []permissions.Definition{blindDef("x.y", "a\x1f")}, []string{"field", "description", "reason", "Control character"}},
		{"empty scope", "atta", []permissions.Definition{blindDef("x.y", "d", "")}, []string{"field", "scopes", "index", "0", "reason", "Empty segment", "name", "x.y"}},
		{"capital scope", "atta", []permissions.Definition{blindDef("x.y", "d", "all", "Selected")}, []string{"field", "scopes", "reason", "Invalid character"}},
		{"long scope", "atta", []permissions.Definition{blindDef("x.y", "d", blindSeg(32))}, []string{"field", "scopes", "reason", "Segment too long"}},
		{"digit-first scope", "atta", []permissions.Definition{blindDef("x.y", "d", "1st")}, []string{"field", "scopes", "reason", "Segment must start with a letter"}},
		{"repeated scope", "atta", []permissions.Definition{ok, blindDef("x.y", "d", "selected", "all", "selected")}, []string{"field", "scopes", "index", "1", "reason", "Repeated scope", "name", "x.y"}},
		{"scopes from the left", "atta", []permissions.Definition{blindDef("x.y", "d", "1a", "B")}, []string{"field", "scopes", "reason", "Segment must start with a letter"}},
		{"name before description", "atta", []permissions.Definition{blindDef("X.y", "", "B")}, []string{"field", "name", "reason", "Invalid character"}},
		{"description before scopes", "atta", []permissions.Definition{blindDef("x.y", "", "B")}, []string{"field", "description", "reason", "Empty"}},
		{"definitions from the left", "atta", []permissions.Definition{blindDef("x.y", "d", "B"), blindDef("X.y", "d")}, []string{"field", "scopes", "index", "0"}},
		{"too many beats a bad definition", "atta", append([]permissions.Definition{blindDef("", "")}, tooMany...), []string{"field", "permissions", "reason", "Too many permissions"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.NewCatalog(tt.service, tt.defs...)
			blindFault(t, err, permissions.ErrInvalidCatalog, tt.kv...)
		})
	}
}

// "No fault carries a refused text": a refused service, name, description or scope never appears.
func TestBlindNewCatalogFaultNeverHoldsInput(t *testing.T) {
	tests := []struct {
		service string
		defs    []permissions.Definition
	}{
		{blindToken + "Q", []permissions.Definition{blindDef("x.y", "d")}},
		{"atta", []permissions.Definition{blindDef(blindToken+"X.y", "d")}},
		{"atta", []permissions.Definition{blindDef(blindToken, "d")}},
		{"atta", []permissions.Definition{blindDef("x.y", blindToken+"\n")}},
		{"atta", []permissions.Definition{blindDef("x.y", strings.Repeat(blindToken, 60))}},
		{"atta", []permissions.Definition{blindDef("x.y", "d", blindToken+"Q")}},
		{"atta", []permissions.Definition{blindDef("x.y", "d", blindToken, blindToken)}},
	}
	for _, tt := range tests {
		_, err := permissions.NewCatalog(tt.service, tt.defs...)
		if err == nil {
			t.Errorf("NewCatalog(%q, %+v): no error", tt.service, tt.defs)
		}
		blindNoToken(t, err, blindToken)
	}
}

// "Absent and empty Scopes are the same."
func TestBlindCatalogAbsentAndEmptyScopes(t *testing.T) {
	absent, err1 := permissions.NewCatalog("atta", permissions.Definition{Name: "jobs.retry", Description: "d"})
	empty, err2 := permissions.NewCatalog("atta", permissions.Definition{Name: "jobs.retry", Description: "d", Scopes: []string{}})
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	for _, g := range []permissions.Grant{blindGrant(t, "atta:jobs.retry"), blindGrant(t, "atta:jobs.retry.all"), blindGrant(t, "atta:jobs.retry.selected", "1")} {
		a, e := absent.Check(g), empty.Check(g)
		if fmt.Sprint(a) != fmt.Sprint(e) {
			t.Errorf("%s: absent %v, empty %v", g.Permission(), a, e)
		}
	}
	if len(empty.Permissions()[0].Scopes) != 0 {
		t.Errorf("Scopes: %v", empty.Permissions()[0].Scopes)
	}
}

func TestBlindParseCatalog(t *testing.T) {
	doc := `{"service": "atta", "permissions": [
	  {"name": "jobs.retry", "description": "Retry a failed job"},
	  {"name": "agents.edit", "description": "Edit an agent", "scopes": ["all", "selected"]}
	]}`
	c, err := permissions.ParseCatalog([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	ps := c.Permissions()
	if c.Service() != "atta" || len(ps) != 2 || ps[0].Description != "Retry a failed job" || len(ps[0].Scopes) != 0 || fmt.Sprint(ps[1].Scopes) != "[all selected]" {
		t.Errorf("got %q %+v", c.Service(), ps)
	}
	for name, give := range map[string]string{
		"empty scopes":                  `{"service":"atta","permissions":[{"name":"a.b","description":"d","scopes":[]}]}`,
		"keys in any order":             `{"permissions":[{"scopes":["x"],"description":"d","name":"a.b"}],"service":"atta"}`,
		"key compared after unescaping": `{"service":"atta","permissions":[{"name":"a.b","description":"d"}]}`,
		"escaped non-ASCII":             `{"service":"atta","permissions":[{"name":"a.b","description":"ñand😀"}]}`,
	} {
		if _, err := permissions.ParseCatalog([]byte(give)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBlindParseCatalogFaults(t *testing.T) {
	def := `{"name":"a.b","description":"d"}`
	tests := []struct {
		name, give string
		kv         []string
	}{
		{"too large", `{"service":"atta","permissions":[` + def + `]}` + strings.Repeat(" ", permissions.MaxDocumentBytes), []string{"reason", "Too large", "field", blindAbsent}},
		{"too large beats malformed", strings.Repeat("[", permissions.MaxDocumentBytes+1), []string{"reason", "Too large"}},
		{"empty", ``, []string{"reason", "Malformed JSON", "field", blindAbsent}},
		{"null", `null`, []string{"reason", "Malformed JSON", "field", blindAbsent}},
		{"array", `[]`, []string{"reason", "Malformed JSON"}},
		{"unknown top key", `{"service":"atta","permissions":[` + def + `],"version":1}`, []string{"reason", "Malformed JSON", "field", blindAbsent}},
		{"capital top key", `{"Service":"atta","permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"repeated service", `{"service":"atta","service":"atta","permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"repeated through an escape", `{"service":"atta","service":"atta","permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"missing service", `{"permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"missing permissions", `{"service":"atta"}`, []string{"reason", "Malformed JSON"}},
		{"null permissions", `{"service":"atta","permissions":null}`, []string{"reason", "Malformed JSON"}},
		{"service a number", `{"service":1,"permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"unknown definition key", `{"service":"atta","permissions":[{"name":"a.b","description":"d","scope":["x"]}]}`, []string{"reason", "Malformed JSON", "field", blindAbsent}},
		{"capital definition key", `{"service":"atta","permissions":[{"Name":"a.b","description":"d"}]}`, []string{"reason", "Malformed JSON"}},
		{"missing name", `{"service":"atta","permissions":[{"description":"d"}]}`, []string{"reason", "Malformed JSON"}},
		{"missing description", `{"service":"atta","permissions":[{"name":"a.b"}]}`, []string{"reason", "Malformed JSON"}},
		{"null scopes", `{"service":"atta","permissions":[{"name":"a.b","description":"d","scopes":null}]}`, []string{"reason", "Malformed JSON"}},
		{"scope a number", `{"service":"atta","permissions":[{"name":"a.b","description":"d","scopes":[1]}]}`, []string{"reason", "Malformed JSON"}},
		{"definition a string", `{"service":"atta","permissions":["a.b"]}`, []string{"reason", "Malformed JSON"}},
		{"trailing data", `{"service":"atta","permissions":[` + def + `]}{}`, []string{"reason", "Malformed JSON"}},
		{"byte order mark", "\xef\xbb\xbf" + `{"service":"atta","permissions":[` + def + `]}`, []string{"reason", "Malformed JSON"}},
		{"lone surrogate", `{"service":"atta","permissions":[{"name":"a.b","description":"\udfff"}]}`, []string{"reason", "Malformed JSON"}},
		{"invalid UTF-8", "{\"service\":\"atta\",\"permissions\":[{\"name\":\"a.b\",\"description\":\"\xc3\"}]}", []string{"reason", "Malformed JSON"}},
		{"malformed beats a bad service", `{"service":"all","permissions":[` + def + `],"x":1}`, []string{"reason", "Malformed JSON"}},
		{"reserved service", `{"service":"all","permissions":[` + def + `]}`, []string{"reason", "Reserved word", "field", "service"}},
		{"no permissions", `{"service":"atta","permissions":[]}`, []string{"reason", "No permissions", "field", "permissions"}},
		{"escaped control character", `{"service":"atta","permissions":[{"name":"a.b","description":"a\nb"}]}`, []string{"reason", "Control character", "field", "description", "index", "0", "name", "a.b"}},
		{"repeated name", `{"service":"atta","permissions":[` + def + `,` + def + `]}`, []string{"reason", "Repeated name", "field", "name", "index", "1", "name", "a.b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := permissions.ParseCatalog([]byte(tt.give))
			blindFault(t, err, permissions.ErrInvalidCatalog, tt.kv...)
		})
	}
}

// Check: "The first rule broken decides: Other service, Unknown permission, Scope not allowed,
// Scope required, Scope not admitted."
func TestBlindCatalogCheck(t *testing.T) {
	c := blindCatalog(t)
	tests := []struct {
		name  string
		grant permissions.Grant
		code  fault.Code
		kv    []string
	}{
		{"unscoped", blindGrant(t, "atta:jobs.retry"), fault.Code{}, nil},
		{"scope all", blindGrant(t, "atta:agents.edit.all"), fault.Code{}, nil},
		{"selected, resources not looked up", blindGrant(t, "atta:agents.edit.selected", "anything", "x"), fault.Code{}, nil},
		{"other service", blindGrant(t, "com:jobs.retry"), permissions.ErrNotInCatalog, []string{"reason", "Other service", "permission", "com:jobs.retry"}},
		{"other service beats unknown", blindGrant(t, "com:no.such"), permissions.ErrNotInCatalog, []string{"reason", "Other service"}},
		{"unknown", blindGrant(t, "atta:jobs.cancel"), permissions.ErrNotInCatalog, []string{"reason", "Unknown permission", "permission", "atta:jobs.cancel"}},
		{"unknown beats scope", blindGrant(t, "atta:no.such.all"), permissions.ErrNotInCatalog, []string{"reason", "Unknown permission"}},
		{"scope on unscoped", blindGrant(t, "atta:jobs.retry.all"), permissions.ErrNotInCatalog, []string{"reason", "Scope not allowed", "permission", "atta:jobs.retry.all"}},
		{"limited scope on unscoped", blindGrant(t, "atta:jobs.retry.selected", "1"), permissions.ErrNotInCatalog, []string{"reason", "Scope not allowed"}},
		{"no scope on scoped", blindGrant(t, "atta:agents.edit"), permissions.ErrNotInCatalog, []string{"reason", "Scope required", "permission", "atta:agents.edit"}},
		{"undeclared scope", blindGrant(t, "atta:agents.edit.own", "1"), permissions.ErrNotInCatalog, []string{"reason", "Scope not admitted", "permission", "atta:agents.edit.own"}},
		{"all not declared", blindGrant(t, "atta:agents.view.all"), permissions.ErrNotInCatalog, []string{"reason", "Scope not admitted"}},
		{"zero grant", permissions.Grant{}, permissions.ErrInvalidGrant, []string{"reason", "Zero grant", "permission", blindAbsent}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := c.Check(tt.grant)
			if tt.code == (fault.Code{}) {
				if err != nil {
					t.Errorf("Check: %v", err)
				}
				return
			}
			blindFault(t, err, tt.code, tt.kv...)
			blindNoToken(t, err, "anything")
		})
	}
	// "No fault carries ... a resource ID."
	err := c.Check(blindGrant(t, "atta:agents.edit.own", blindToken))
	blindNoToken(t, err, blindToken)
}

// The zero Catalog refuses everything. Edited after the blind round (2026-12-02): the design changed
// so that a catalog whose load failed cannot silently pass every set; the original test pinned the
// old documented behaviour (Other service, and CheckSet returning nil).
func TestBlindZeroCatalog(t *testing.T) {
	var c permissions.Catalog
	if c.Service() != "" || len(c.Permissions()) != 0 {
		t.Errorf("zero Catalog: %q %v", c.Service(), c.Permissions())
	}
	blindFault(t, c.Check(blindGrant(t, "atta:jobs.retry")), permissions.ErrInvalidCatalog, "reason", "Zero catalog")
	blindFault(t, c.Check(permissions.Grant{}), permissions.ErrInvalidCatalog, "reason", "Zero catalog")
	s := blindSet(t, `["atta:jobs.retry","atta:a.b.all",{"permission":"z:a.b.c","resources":["1"]}]`)
	blindFault(t, c.CheckSet(s), permissions.ErrInvalidCatalog, "reason", "Zero catalog")
	blindFault(t, c.CheckSet(permissions.Set{}), permissions.ErrInvalidCatalog, "reason", "Zero catalog")
}

// CheckSet "checks the grants of the catalog's own service, in canonical order, and returns the
// first failure as Check gives it"; "Grants of other services are not its business".
func TestBlindCatalogCheckSet(t *testing.T) {
	c := blindCatalog(t)
	tests := []struct {
		name, set string
		kv        []string
	}{
		{"all declared", `["atta:jobs.retry","atta:agents.edit.all",{"permission":"atta:agents.view.selected","resources":["1"]}]`, nil},
		{"empty", `[]`, nil},
		{"other services ignored", `["com:anything.here","com:agents.edit.all","atta:jobs.retry","zz:x.y.all"]`, nil},
		{"canonical order decides", `["atta:zz.top","atta:jobs.retry.all","atta:agents.edit"]`, []string{"reason", "Scope required", "permission", "atta:agents.edit"}},
		{"second in canonical order", `["atta:jobs.retry",{"permission":"atta:jobs.retry.own","resources":["1"]},"atta:jobs.retry.all"]`, []string{"reason", "Scope not allowed", "permission", "atta:jobs.retry.all"}},
		{"a dropped all is refused at load", `["atta:agents.view.all"]`, []string{"reason", "Scope not admitted", "permission", "atta:agents.view.all"}},
		{"unknown after other services", `["a:b.c","atta:x.y","b:c.d"]`, []string{"reason", "Unknown permission", "permission", "atta:x.y"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := c.CheckSet(blindSet(t, tt.set))
			if tt.kv == nil {
				if err != nil {
					t.Errorf("CheckSet: %v", err)
				}
				return
			}
			blindFault(t, err, permissions.ErrNotInCatalog, tt.kv...)
		})
	}
	// Allows reads no catalog: the set it refuses still answers Allows by its text.
	s := blindSet(t, `["atta:agents.view.all"]`)
	if !permissions.Allows(s, blindReq(t, "atta:agents.view.selected", "1")) {
		t.Error("Allows consulted something beyond the set")
	}
}

// "the first rule broken decides a fault": every failure of the package is one of its six codes,
// never a plain error, and Expected.
func TestBlindEveryFailureIsAnExpectedFault(t *testing.T) {
	_, e1 := permissions.Parse("x")
	_, e2 := permissions.NewGrant("a:b.c.d")
	_, e3 := permissions.ParseSet([]byte("x"))
	_, e4 := permissions.NewRequirement("a:b.c.d", "")
	_, e5 := permissions.NewCatalog("")
	e6 := blindCatalog(t).Check(blindGrant(t, "b:c.d"))
	_, e7 := permissions.ParseCatalog([]byte("x"))
	var s permissions.Set
	e8 := s.UnmarshalJSON([]byte("x"))
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8} {
		if err == nil || !fault.Expected(err) || !fault.Is(err, fault.InvalidArgument) {
			t.Errorf("failure %d: %v is not an expected InvalidArgument fault", i+1, err)
		}
	}
}
