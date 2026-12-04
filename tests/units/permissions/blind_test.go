package permissions_test

// Blind tests: written from the package's go doc, docs/ERRORS.md and docs/CONVENTIONS.md alone,
// without reading the package's code or its other tests. Each case names the doc sentence it rests on.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"regexp"
	"runtime"
	"slices"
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
		{"every allowed character", "atta:agents.edit.picked", []string{"AZaz09_-"}, []string{"AZaz09_-"}},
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
		{"same IDs under another scope do not merge", []permissions.Grant{big, blindGrant(t, "atta:agents.edit.picked", "new")}, fault.Code{}, nil, 2},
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
		blindGrant(t, "atta:agents.edit.picked", "1"),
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
		blindReq(t, "atta:agents.edit.picked", "1"),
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
		{"permission":"atta:agents.view.picked","resources":["5"]},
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
		{"undeclared scope", blindGrant(t, "atta:agents.edit.picked", "1"), permissions.ErrNotInCatalog, []string{"reason", "Scope not admitted", "permission", "atta:agents.edit.picked"}},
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
	err := c.Check(blindGrant(t, "atta:agents.edit.picked", blindToken))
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
		{"second in canonical order", `["atta:jobs.retry",{"permission":"atta:jobs.retry.picked","resources":["1"]},"atta:jobs.retry.all"]`, []string{"reason", "Scope not allowed", "permission", "atta:jobs.retry.all"}},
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

// =============================================================================================
// Round 2: Coverage, Catalog.Admit, merging repeated grants, printing, "Behind httpserver".
// Written from the same three files alone; every test quotes the doc sentence it checks.

const blindR2Edit = "atta:agents.edit.selected"

// blindR2IDs holds IDs that differ only in ways the doc says matter ("7", "007" and "-7" are three
// resources) and that sort differently bytewise than numerically.
var blindR2IDs = []string{"1", "12", "2", "007", "7", "-7", "a_b", "Z"}

// blindR2Plain are grant texts that take no resources; blindR2Limited take some.
var blindR2Plain = []string{
	"atta:agents.edit.all", "atta:agents.edit", "atta:agents.view.all", "atta:agents.view",
	"atta:jobs.retry", "atta:users.make", "other:agents.edit.all", "atta:jobs.retry.all",
}

var blindR2Limited = []string{
	"atta:agents.edit.selected", "atta:agents.edit.picked", "atta:agents.view.selected",
	"atta:jobs.retry.selected", "other:agents.edit.selected",
}

func blindR2Subset(r *rand.Rand) []string {
	var out []string
	for _, id := range blindR2IDs {
		if r.IntN(2) == 0 {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		out = append(out, blindR2IDs[r.IntN(len(blindR2IDs))])
	}
	return out
}

// blindR2RandomSet builds a set from random grants, some of them repeated with different resources
// so that NewSet has to merge them.
func blindR2RandomSet(t *testing.T, r *rand.Rand) permissions.Set {
	t.Helper()
	var gs []permissions.Grant
	for _, p := range blindR2Plain {
		for k := r.IntN(4) - 1; k > 0; k-- {
			gs = append(gs, blindGrant(t, p))
		}
	}
	for _, p := range blindR2Limited {
		for k := r.IntN(4) - 1; k > 0; k-- {
			gs = append(gs, blindGrant(t, p, blindR2Subset(r)...))
		}
	}
	r.Shuffle(len(gs), func(i, j int) { gs[i], gs[j] = gs[j], gs[i] })
	s, err := permissions.NewSet(gs...)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	return s
}

func blindR2Requirements(t *testing.T) []permissions.Requirement {
	t.Helper()
	var rs []permissions.Requirement
	for _, p := range blindR2Plain {
		rs = append(rs, permissions.MustRequire(p))
	}
	for _, p := range blindR2Limited {
		base := permissions.MustRequire(p)
		rs = append(rs, base)
		for _, id := range append(slices.Clone(blindR2IDs), "absent") {
			on, err := base.On(id)
			if err != nil {
				t.Fatalf("On(%q): %v", id, err)
			}
			rs = append(rs, on)
		}
	}
	return rs
}

func blindR2JSON(t *testing.T, s permissions.Set) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return string(b)
}

func blindR2Obj(permission string, ids []string) string {
	return fmt.Sprintf(`{"permission":%q,"resources":%s}`, permission, blindJSONStrings(ids))
}

// ---------------------------------------------------------------------------------------------
// Extent and Coverage

// "String is "none", "some" or "all"; any other value is "none"." and "Its zero value is
// ExtentNone, so a value nobody set covers nothing."
func TestBlindRound2ExtentString(t *testing.T) {
	var zero permissions.Extent
	if zero != permissions.ExtentNone {
		t.Errorf("zero Extent is %d, want ExtentNone", zero)
	}
	for e, want := range map[permissions.Extent]string{
		permissions.ExtentNone: "none", permissions.ExtentSome: "some", permissions.ExtentAll: "all",
		8: "none", 9: "none", 200: "none", 255: "none",
	} {
		if got := e.String(); got != want {
			t.Errorf("Extent(%d).String() = %q, want %q", uint8(e), got, want)
		}
		// fmt goes through String for an Extent; an unknown one must not print as "all".
		if got := fmt.Sprint(e); got != want {
			t.Errorf("fmt.Sprint(Extent(%d)) = %q, want %q", uint8(e), got, want)
		}
	}
}

// "Coverage ... Its zero value covers nothing." and Resources "is nil unless the extent is
// ExtentSome".
func TestBlindRound2CoverageZero(t *testing.T) {
	var c permissions.Coverage
	if c.Extent() != permissions.ExtentNone {
		t.Errorf("zero Coverage extent = %v, want none", c.Extent())
	}
	if c.Resources() != nil {
		t.Errorf("zero Coverage Resources = %#v, want nil", c.Resources())
	}
	var s permissions.Set
	c = s.Coverage(blindR2Edit)
	if c.Extent() != permissions.ExtentNone || c.Resources() != nil {
		t.Errorf("zero Set's Coverage = %v %#v, want none and nil", c.Extent(), c.Resources())
	}
}

// Set.Coverage's three states: "ExtentAll: the set holds service:domain.action.all, even if it also
// lists resources under the limited scope"; "ExtentSome: otherwise, the set holds a grant of
// exactly that text. Coverage.Resources are its IDs, sorted bytewise"; "ExtentNone: otherwise, and
// for a text that is invalid, has no scope or has the scope all."
func TestBlindRound2CoverageStates(t *testing.T) {
	sel := func(ids ...string) string { return blindR2Obj(blindR2Edit, ids) }
	own := func(ids ...string) string { return blindR2Obj("atta:agents.edit.picked", ids) }
	cases := []struct {
		name, doc, text string
		extent          permissions.Extent
		ids             []string
	}{
		{"empty set", `[]`, blindR2Edit, permissions.ExtentNone, nil},
		{"some, sorted bytewise", `[` + sel("7", "12", "007", "-7") + `]`, blindR2Edit,
			permissions.ExtentSome, []string{"-7", "007", "12", "7"}},
		{"some, case is exact", `[` + sel("b", "B", "a") + `]`, blindR2Edit,
			permissions.ExtentSome, []string{"B", "a", "b"}},
		{"some, repeated grants merged", `[` + sel("b", "a") + `,` + sel("c", "a") + `]`, blindR2Edit,
			permissions.ExtentSome, []string{"a", "b", "c"}},
		{"all only", `["atta:agents.edit.all"]`, blindR2Edit, permissions.ExtentAll, nil},
		{"all and the limited scope", `[` + sel("1") + `,"atta:agents.edit.all"]`, blindR2Edit,
			permissions.ExtentAll, nil},
		{"all covers any scope name", `["atta:agents.edit.all"]`, "atta:agents.edit.own",
			permissions.ExtentAll, nil},
		{"own scope on its own", `[` + own("1") + `]`, "atta:agents.edit.picked", permissions.ExtentSome,
			[]string{"1"}},
		{"another scope name", `[` + own("1") + `]`, blindR2Edit, permissions.ExtentNone, nil},
		{"unscoped grant of the same name", `["atta:agents.edit"]`, blindR2Edit, permissions.ExtentNone, nil},
		{"other service's all", `["other:agents.edit.all"]`, blindR2Edit, permissions.ExtentNone, nil},
		{"other service's list", `[` + blindR2Obj("other:agents.edit.selected", []string{"1"}) + `]`,
			blindR2Edit, permissions.ExtentNone, nil},
		{"other domain's all", `["atta:teams.edit.all"]`, blindR2Edit, permissions.ExtentNone, nil},
		{"other action's all", `["atta:agents.view.all"]`, blindR2Edit, permissions.ExtentNone, nil},
		{"text without scope", `["atta:agents.edit","atta:agents.edit.all"]`, "atta:agents.edit",
			permissions.ExtentNone, nil},
		{"text with scope all", `["atta:agents.edit.all"]`, "atta:agents.edit.all", permissions.ExtentNone, nil},
		{"invalid: capital", `["atta:agents.edit.all",` + sel("1") + `]`, "atta:agents.edit.Selected",
			permissions.ExtentNone, nil},
		{"invalid: trailing space", `["atta:agents.edit.all",` + sel("1") + `]`, blindR2Edit + " ",
			permissions.ExtentNone, nil},
		{"invalid: leading space", `["atta:agents.edit.all",` + sel("1") + `]`, " " + blindR2Edit,
			permissions.ExtentNone, nil},
		{"invalid: star", `["atta:agents.edit.all"]`, "atta:agents.edit.*", permissions.ExtentNone, nil},
		{"invalid: empty", `["atta:agents.edit.all"]`, "", permissions.ExtentNone, nil},
		{"invalid: reserved service", `["atta:agents.edit.all"]`, "all:agents.edit.selected",
			permissions.ExtentNone, nil},
		{"invalid: too many segments", `["atta:agents.edit.all"]`, "atta:agents.edit.selected.x",
			permissions.ExtentNone, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := blindSet(t, tc.doc)
			c := s.Coverage(tc.text)
			if c.Extent() != tc.extent {
				t.Errorf("Coverage(%q) on %s: extent %v, want %v", tc.text, tc.doc, c.Extent(), tc.extent)
			}
			got := c.Resources()
			if tc.ids == nil {
				if got != nil {
					t.Errorf("Resources = %#v, want nil", got)
				}
			} else if !slices.Equal(got, tc.ids) {
				t.Errorf("Resources = %q, want %q", got, tc.ids)
			}
		})
	}
}

// Resources returns "the IDs the set covers, sorted bytewise, as a new copy on every call the
// caller may change."
func TestBlindRound2CoverageResourcesAreCopies(t *testing.T) {
	s := blindSet(t, `[`+blindR2Obj(blindR2Edit, []string{"2", "1"})+`]`)
	c := s.Coverage(blindR2Edit)
	a := c.Resources()
	a[0], a[1] = "x", "y"
	a = append(a, "z")
	b := c.Resources()
	if !slices.Equal(b, []string{"1", "2"}) {
		t.Fatalf("after changing a copy, Resources = %q, want [1 2]", b)
	}
	b2 := c.Resources()
	if &b[0] == &b2[0] {
		t.Errorf("two calls share one backing array")
	}
	if got := s.Coverage(blindR2Edit).Resources(); !slices.Equal(got, []string{"1", "2"}) {
		t.Errorf("a fresh Coverage = %q, want [1 2]", got)
	}
	on := blindReq(t, blindR2Edit, "x")
	if permissions.Allows(s, on) {
		t.Errorf("changing a Coverage's list granted x")
	}
	if !permissions.Allows(s, blindReq(t, blindR2Edit, "1")) {
		t.Errorf("changing a Coverage's list revoked 1")
	}
	// A Coverage is a value: a copy reads the same.
	c2 := c
	if c2.Extent() != c.Extent() || !slices.Equal(c2.Resources(), c.Resources()) {
		t.Errorf("a copied Coverage differs")
	}
}

// "For every resource, Allows is true exactly when the extent is all, or some and the list holds
// it." Also: ExtentAll exactly when the set holds service:domain.action.all; Resources nil unless
// some; "the extent is ExtentSome exactly when the list is not empty".
func TestBlindRound2CoverageMatchesAllows(t *testing.T) {
	r := rand.New(rand.NewPCG(2026, 12))
	ids := append(slices.Clone(blindR2IDs), "absent", "01", "-")
	for iter := 0; iter < 600; iter++ {
		s := blindR2RandomSet(t, r)
		for _, p := range blindR2Limited {
			c := s.Coverage(p)
			list := c.Resources()
			switch c.Extent() {
			case permissions.ExtentNone, permissions.ExtentAll:
				if list != nil {
					t.Fatalf("%s: Coverage(%q) %v with list %q", blindR2JSON(t, s), p, c.Extent(), list)
				}
			case permissions.ExtentSome:
				if len(list) == 0 || !slices.IsSorted(list) || len(slices.Compact(slices.Clone(list))) != len(list) {
					t.Fatalf("%s: Coverage(%q) some with list %q (want non-empty, sorted, unique)",
						blindR2JSON(t, s), p, list)
				}
			default:
				t.Fatalf("Coverage(%q) extent %d", p, c.Extent())
			}
			allText := p[:strings.LastIndexByte(p, '.')] + ".all"
			if s.Can(allText) != (c.Extent() == permissions.ExtentAll) {
				t.Fatalf("%s: holds %s = %v but Coverage(%q) = %v", blindR2JSON(t, s), allText,
					s.Can(allText), p, c.Extent())
			}
			base := permissions.MustRequire(p)
			for _, id := range ids {
				on, err := base.On(id)
				if err != nil {
					t.Fatalf("On(%q): %v", id, err)
				}
				want := c.Extent() == permissions.ExtentAll ||
					(c.Extent() == permissions.ExtentSome && slices.Contains(list, id))
				if got := permissions.Allows(s, on); got != want {
					t.Fatalf("%s: Allows(%s on %q) = %v, Coverage says %v %q", blindR2JSON(t, s), p, id,
						got, c.Extent(), list)
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Catalog.Admit

// The catalog of blindCatalog: jobs.retry (no scopes), agents.edit (all, selected), agents.view
// (selected). Admit: "The grants are walked in canonical order. A grant of another service is in
// neither result ... A grant Check accepts is in admitted with its resources; any other is one
// Refused, so refused is in canonical order"; "CheckSet(s) is nil exactly when Admit refuses
// nothing, and otherwise names refused[0]"; Refused holds "the reason Check gives (Unknown
// permission, Scope not allowed, Scope required or Scope not admitted)".
func TestBlindRound2AdmitSorts(t *testing.T) {
	c := blindCatalog(t)
	doc := `["other:x.y",` +
		blindR2Obj("atta:jobs.retry.selected", []string{blindToken + "J"}) + `,` +
		`"atta:users.make","atta:jobs.retry","atta:agents.view","atta:agents.view.all",` +
		blindR2Obj("atta:agents.edit.selected", []string{"2", "1", "1"}) + `,` +
		blindR2Obj("other:agents.edit.selected", []string{"9"}) + `,` +
		`"atta:agents.edit.all"]`
	s := blindSet(t, doc)
	before := blindR2JSON(t, s)

	admitted, refused, err := c.Admit(s)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	wantRefused := []permissions.Refused{
		{Permission: "atta:agents.view", Reason: "Scope required"},
		{Permission: "atta:agents.view.all", Reason: "Scope not admitted"},
		{Permission: "atta:jobs.retry.selected", Reason: "Scope not allowed"},
		{Permission: "atta:users.make", Reason: "Unknown permission"},
	}
	if !slices.Equal(refused, wantRefused) {
		t.Errorf("refused = %+v\nwant      %+v", refused, wantRefused)
	}
	wantAdmitted := `["atta:agents.edit.all",{"permission":"atta:agents.edit.selected","resources":["1","2"]},"atta:jobs.retry"]`
	if got := blindR2JSON(t, admitted); got != wantAdmitted {
		t.Errorf("admitted = %s\nwant       %s", got, wantAdmitted)
	}
	if admitted.Len() != 3 {
		t.Errorf("admitted.Len() = %d, want 3", admitted.Len())
	}
	if after := blindR2JSON(t, s); after != before {
		t.Errorf("Admit changed its input: %s -> %s", before, after)
	}
	// Refused "never holds a resource, so it is safe to log."
	if out := fmt.Sprintf("%+v %#v", refused, refused); strings.Contains(out, blindToken) {
		t.Errorf("refused prints a resource: %s", out)
	}
	cerr := c.CheckSet(s)
	blindFault(t, cerr, permissions.ErrNotInCatalog, "permission", refused[0].Permission, "reason", refused[0].Reason)
}

// "CheckSet(s) is nil exactly when Admit refuses nothing" and refused is "nil when there is none";
// "A grant of another service is in neither result".
func TestBlindRound2AdmitNothingRefused(t *testing.T) {
	c := blindCatalog(t)
	for _, doc := range []string{
		`[]`,
		`["other:jobs.retry","other:agents.edit.all"]`,
		`["atta:jobs.retry",` + blindR2Obj("atta:agents.view.selected", []string{"3", "1"}) + `]`,
		`["atta:jobs.retry","atta:agents.edit.all","zeta:q.r"]`,
	} {
		s := blindSet(t, doc)
		admitted, refused, err := c.Admit(s)
		if err != nil {
			t.Fatalf("Admit(%s): %v", doc, err)
		}
		if refused != nil {
			t.Errorf("Admit(%s) refused = %#v, want nil", doc, refused)
		}
		if cerr := c.CheckSet(s); cerr != nil {
			t.Errorf("CheckSet(%s) = %v while Admit refused nothing", doc, cerr)
		}
		for _, g := range admitted.Grants() {
			if g.Permission().Service() != "atta" {
				t.Errorf("Admit(%s) admitted %s of another service", doc, g.Permission())
			}
		}
		var want []string
		for _, g := range s.Grants() {
			if g.Permission().Service() == "atta" {
				want = append(want, g.Permission().String())
			}
		}
		var got []string
		for _, g := range admitted.Grants() {
			got = append(got, g.Permission().String())
		}
		if !slices.Equal(got, want) {
			t.Errorf("Admit(%s) admitted %q, want %q", doc, got, want)
		}
	}
}

// Admit's purpose: "a catalog that dropped a scope would lock out every user who still holds it
// ... Admit drops the grant and keeps the caller", and the package doc: "a scope all the catalog
// has dropped is refused there and the caller keeps the rest"; "admitted never allows what s does
// not."
func TestBlindRound2AdmitDroppedScopeAll(t *testing.T) {
	c, err := permissions.NewCatalog("atta",
		blindDef("agents.edit", "Edit an agent", "selected"),
		blindDef("jobs.retry", "Retry a failed job"))
	if err != nil {
		t.Fatal(err)
	}
	s := blindSet(t, `["atta:agents.edit.all","atta:jobs.retry",`+blindR2Obj(blindR2Edit, []string{"5"})+`]`)
	if !permissions.Allows(s, blindReq(t, blindR2Edit, "6")) {
		t.Fatalf("the raw set should reach 6 through scope all")
	}
	admitted, refused, err := c.Admit(s)
	if err != nil {
		t.Fatalf("Admit: %v", err)
	}
	want := []permissions.Refused{{Permission: "atta:agents.edit.all", Reason: "Scope not admitted"}}
	if !slices.Equal(refused, want) {
		t.Errorf("refused = %+v, want %+v", refused, want)
	}
	if permissions.Allows(admitted, blindReq(t, blindR2Edit, "6")) {
		t.Errorf("the admitted set still reaches 6 through a dropped scope all")
	}
	if !permissions.Allows(admitted, blindReq(t, blindR2Edit, "5")) {
		t.Errorf("the admitted set lost its listed resource 5")
	}
	if !admitted.Can("atta:jobs.retry") {
		t.Errorf("the caller lost atta:jobs.retry over one stale grant")
	}
	if admitted.Can("atta:agents.edit.all") {
		t.Errorf("admitted.Can(scope all) after the catalog dropped it")
	}
	cov := admitted.Coverage(blindR2Edit)
	if cov.Extent() != permissions.ExtentSome || !slices.Equal(cov.Resources(), []string{"5"}) {
		t.Errorf("admitted Coverage = %v %q, want some [5]", cov.Extent(), cov.Resources())
	}
	if s.Coverage(blindR2Edit).Extent() != permissions.ExtentAll {
		t.Errorf("Admit changed the input set's coverage")
	}
}

// "err is only ErrInvalidCatalog with the reason Zero catalog (and no other pair), on the zero
// Catalog, and then admitted is the zero Set and refused nil." and the Catalog type: "Check,
// CheckSet and Admit return ErrInvalidCatalog with the reason Zero catalog (and no other pair)".
func TestBlindRound2AdmitZeroCatalog(t *testing.T) {
	var c permissions.Catalog
	var zero permissions.Set
	for _, s := range []permissions.Set{zero, blindSet(t, `["atta:jobs.retry",`+blindR2Obj(blindR2Edit, []string{blindToken})+`]`)} {
		admitted, refused, err := c.Admit(s)
		blindFault(t, err, permissions.ErrInvalidCatalog, "reason", "Zero catalog",
			"field", blindAbsent, "index", blindAbsent, "name", blindAbsent, "permission", blindAbsent,
			"grant", blindAbsent)
		blindNoToken(t, err, blindToken)
		if got := strings.Count(err.Error(), "="); got != 1 {
			t.Errorf("zero catalog's fault %q has %d pairs, want 1", err, got)
		}
		if !fault.Is(err, fault.InvalidArgument) {
			t.Errorf("zero catalog's fault %q is not InvalidArgument", err)
		}
		if refused != nil {
			t.Errorf("refused = %#v, want nil", refused)
		}
		if admitted.Len() != 0 || admitted.Grants() != nil || blindR2JSON(t, admitted) != "[]" {
			t.Errorf("admitted = %s (Len %d), want the zero Set", blindR2JSON(t, admitted), admitted.Len())
		}
		if admitted.Can("atta:jobs.retry") || permissions.Allows(admitted, blindReq(t, blindR2Edit, blindToken)) {
			t.Errorf("the zero catalog's admitted set allows something")
		}
	}
}

// Admit's invariants on random sets: grants of another service are in neither result; a grant
// "Check accepts is in admitted with its resources; any other is one Refused, so refused is in
// canonical order"; "CheckSet(s) is nil exactly when Admit refuses nothing, and otherwise names
// refused[0]; admitted never allows what s does not." Refused's reason is one of four.
func TestBlindRound2AdmitProperties(t *testing.T) {
	c := blindCatalog(t)
	reqs := blindR2Requirements(t)
	reasons := []string{"Unknown permission", "Scope not allowed", "Scope required", "Scope not admitted"}
	r := rand.New(rand.NewPCG(7, 11))
	for iter := 0; iter < 400; iter++ {
		s := blindR2RandomSet(t, r)
		doc := blindR2JSON(t, s)
		admitted, refused, err := c.Admit(s)
		if err != nil {
			t.Fatalf("%s: Admit: %v", doc, err)
		}
		if refused != nil && len(refused) == 0 {
			t.Fatalf("%s: refused is empty but not nil", doc)
		}
		cerr := c.CheckSet(s)
		if (cerr == nil) != (refused == nil) {
			t.Fatalf("%s: CheckSet = %v, refused = %+v", doc, cerr, refused)
		}
		if cerr != nil {
			blindFault(t, cerr, permissions.ErrNotInCatalog, "permission", refused[0].Permission,
				"reason", refused[0].Reason)
		}
		if !slices.IsSortedFunc(refused, func(a, b permissions.Refused) int { return strings.Compare(a.Permission, b.Permission) }) {
			t.Fatalf("%s: refused not in canonical order: %+v", doc, refused)
		}
		admittedByText := map[string]permissions.Grant{}
		for _, g := range admitted.Grants() {
			admittedByText[g.Permission().String()] = g
		}
		var wantRefused []permissions.Refused
		for _, g := range s.Grants() {
			text := g.Permission().String()
			ag, in := admittedByText[text]
			if g.Permission().Service() != "atta" {
				if in {
					t.Fatalf("%s: admitted another service's %s", doc, text)
				}
				continue
			}
			if cerr := c.Check(g); cerr == nil {
				if !in {
					t.Fatalf("%s: Check accepts %s but Admit dropped it", doc, text)
				}
				if !slices.Equal(ag.Resources(), g.Resources()) {
					t.Fatalf("%s: admitted %s with %q, want %q", doc, text, ag.Resources(), g.Resources())
				}
			} else {
				if in {
					t.Fatalf("%s: Check refuses %s (%v) but Admit kept it", doc, text, cerr)
				}
				reason, _ := blindPairValue(cerr, "reason")
				wantRefused = append(wantRefused, permissions.Refused{Permission: text, Reason: reason})
			}
		}
		if !slices.Equal(refused, wantRefused) {
			t.Fatalf("%s: refused = %+v, want %+v", doc, refused, wantRefused)
		}
		for _, rf := range refused {
			if !slices.Contains(reasons, rf.Reason) {
				t.Fatalf("%s: refused reason %q", doc, rf.Reason)
			}
		}
		if len(admittedByText) != admitted.Len() {
			t.Fatalf("%s: admitted.Len %d, %d grants", doc, admitted.Len(), len(admittedByText))
		}
		for _, req := range reqs {
			if permissions.Allows(admitted, req) && !permissions.Allows(s, req) {
				t.Fatalf("%s: admitted allows %v that the set does not", doc, req)
			}
		}
		// Admitting the admitted set again refuses nothing and changes nothing.
		again, refusedAgain, err := c.Admit(admitted)
		if err != nil || refusedAgain != nil || blindR2JSON(t, again) != blindR2JSON(t, admitted) {
			t.Fatalf("%s: Admit(admitted) = %s, %+v, %v", doc, blindR2JSON(t, again), refusedAgain, err)
		}
	}
}

// "Set ... is immutable and safe for concurrent use." Catalog "is immutable". Coverage, Admit and
// printing from many goroutines at once, under -race.
func TestBlindRound2ConcurrentUse(t *testing.T) {
	c := blindCatalog(t)
	s := blindSet(t, `["atta:jobs.retry","atta:users.make",`+blindR2Obj(blindR2Edit, []string{"3", "1", "2"})+`]`)
	want := blindR2JSON(t, s)
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				cov := s.Coverage(blindR2Edit)
				list := cov.Resources()
				if !slices.Equal(list, []string{"1", "2", "3"}) {
					errs <- fmt.Sprintf("Coverage = %q", list)
					return
				}
				list[0] = "changed"
				admitted, refused, err := c.Admit(s)
				if err != nil || len(refused) != 1 || admitted.Len() != 2 {
					errs <- fmt.Sprintf("Admit = %d, %+v, %v", admitted.Len(), refused, err)
					return
				}
				_ = fmt.Sprintf("%v %+v %v %v", s, admitted, cov, admitted.Grants())
				_ = s.LogValue().String()
				_ = cov.LogValue().String()
				on, _ := permissions.MustRequire(blindR2Edit).On("2")
				if !permissions.Allows(admitted, on) {
					errs <- "admitted lost 2"
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if got := blindR2JSON(t, s); got != want {
		t.Errorf("the shared set changed: %s -> %s", want, got)
	}
}

// ---------------------------------------------------------------------------------------------
// Merging repeated grants: results and caps

// NewSet "refuses ... a merge that takes one permission over MaxResources distinct resources
// (ErrInvalidGrant, Too many resources); the last two carry the pair grant, the zero-based index
// of the grant that failed, which for a merge is the later grant, the one that crossed the cap."
// MaxResources is "as written in a grant and, after merging repeated grants, distinct in a set."
func TestBlindRound2NewSetMergeCap(t *testing.T) {
	a := blindGrant(t, blindR2Edit, blindIDs(512, "a")...)
	retry := blindGrant(t, "atta:jobs.retry")
	b := blindGrant(t, blindR2Edit, blindIDs(512, "b")...)
	c0 := blindGrant(t, blindR2Edit, "c0")

	s, err := permissions.NewSet(a, retry, b)
	if err != nil {
		t.Fatalf("1,024 distinct resources by merging: %v", err)
	}
	if s.Len() != 2 {
		t.Errorf("Len = %d, want 2", s.Len())
	}
	if got := s.Coverage(blindR2Edit).Resources(); len(got) != 1024 || !slices.IsSorted(got) {
		t.Errorf("merged list has %d resources (sorted %v), want 1,024", len(got), slices.IsSorted(got))
	}
	if _, err := permissions.NewSet(a, retry, b, a, b, retry); err != nil {
		t.Errorf("repeats that add nothing at the cap: %v", err)
	}
	_, err = permissions.NewSet(a, retry, b, c0)
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "3",
		"permission", blindR2Edit)
	_, err = permissions.NewSet(a, retry, b, retry, retry, c0, a)
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "5")

	full := blindGrant(t, blindR2Edit, blindIDs(1024, "x")...)
	if _, err := permissions.NewSet(full, full, full); err != nil {
		t.Errorf("a full grant repeated: %v", err)
	}
	cross := blindGrant(t, blindR2Edit, "x0", "x1", "y")
	_, err = permissions.NewSet(full, retry, cross)
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "2")
	blindNoToken(t, err, "x0", "x1", "\"y\"")

	// The cap is per permission: two permissions full at once are fine.
	fullOwn := blindGrant(t, "atta:agents.edit.picked", blindIDs(1024, "x")...)
	if s, err := permissions.NewSet(full, fullOwn); err != nil || s.Len() != 2 {
		t.Errorf("two full permissions: Len %d, %v", s.Len(), err)
	}

	// 1,024 grants of one resource each reach the cap exactly.
	singles := make([]permissions.Grant, 1024)
	for i := range singles {
		singles[i] = blindGrant(t, blindR2Edit, fmt.Sprintf("s%d", i))
	}
	s, err = permissions.NewSet(singles...)
	if err != nil {
		t.Fatalf("1,024 single grants: %v", err)
	}
	if got := s.Coverage(blindR2Edit).Resources(); len(got) != 1024 {
		t.Errorf("1,024 single grants merged to %d resources", len(got))
	}

	// MaxGrants counts "as given": repeats of one grant count.
	if s, err := permissions.NewSet(blindRepeatGrant(retry, permissions.MaxGrants)...); err != nil || s.Len() != 1 {
		t.Errorf("MaxGrants repeats: Len %d, %v", s.Len(), err)
	}
	_, err = permissions.NewSet(blindRepeatGrant(retry, permissions.MaxGrants+1)...)
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")

	_, err = permissions.NewSet(retry, a, permissions.Grant{})
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Zero grant", "grant", "2", "permission", blindAbsent)
}

// NewSet "merges grants with the same permission text (their resources are joined)", and the
// Grants and MarshalJSON give "resources sorted and unique".
func TestBlindRound2NewSetMergeJoins(t *testing.T) {
	s, err := permissions.NewSet(
		blindGrant(t, blindR2Edit, "7", "12"),
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, blindR2Edit, "007", "7"),
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, blindR2Edit, "-7"),
	)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"permission":"atta:agents.edit.selected","resources":["-7","007","12","7"]},"atta:jobs.retry"]`
	if got := blindR2JSON(t, s); got != want {
		t.Errorf("merged = %s\nwant     %s", got, want)
	}
	if gs := s.Grants(); len(gs) != 2 || !slices.Equal(gs[0].Resources(), []string{"-7", "007", "12", "7"}) {
		t.Errorf("Grants = %v", gs)
	}
	// Merging is order-free: the same grants in any order give the same set.
	s2, err := permissions.NewSet(
		blindGrant(t, blindR2Edit, "-7"),
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, blindR2Edit, "007", "7"),
		blindGrant(t, blindR2Edit, "7", "12"),
	)
	if err != nil || blindR2JSON(t, s2) != want {
		t.Errorf("reordered = %s, %v", blindR2JSON(t, s2), err)
	}
}

// ParseSet: "Grants with the same permission text are merged, and the resource cap holds after
// merging: the grant whose merge takes a permission over MaxResources distinct resources is Too
// many resources with its own grant index (the later grant, the one that crossed), so every set
// ParseSet returns marshals to a document ParseSet accepts." Step 3, Too many grants, comes before
// step 4, the grants.
func TestBlindRound2ParseSetMergeCap(t *testing.T) {
	a := blindR2Obj(blindR2Edit, blindIDs(512, "a"))
	b := blindR2Obj(blindR2Edit, blindIDs(512, "b"))
	doc := `[` + a + `,"atta:jobs.retry",` + b + `]`
	s, err := permissions.ParseSet([]byte(doc))
	if err != nil {
		t.Fatalf("1,024 distinct resources by merging: %v", err)
	}
	canon := blindR2JSON(t, s)
	again, err := permissions.ParseSet([]byte(canon))
	if err != nil {
		t.Fatalf("the merged set's document is refused: %v", err)
	}
	if blindR2JSON(t, again) != canon {
		t.Errorf("round trip changed the set")
	}
	if len(canon) > len(doc) {
		t.Errorf("canonical form %d bytes, longer than its input %d", len(canon), len(doc))
	}

	if _, err := permissions.ParseSet([]byte(`[` + a + `,"atta:jobs.retry",` + b + `,` + a + `]`)); err != nil {
		t.Errorf("a repeat that adds nothing at the cap: %v", err)
	}
	_, err = permissions.ParseSet([]byte(`[` + a + `,"atta:jobs.retry",` + b + `,` + blindR2Obj(blindR2Edit, []string{"c0"}) + `]`))
	blindFault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "3",
		"permission", blindR2Edit)
	blindNoToken(t, err, "c0", "a1", "b1")

	// 1,024 elements of one resource each: accepted, merged to one full grant.
	items := make([]string, 1025)
	for i := range items {
		items[i] = blindR2Obj(blindR2Edit, []string{fmt.Sprintf("s%d", i)})
	}
	doc1024 := `[` + strings.Join(items[:1024], ",") + `]`
	s, err = permissions.ParseSet([]byte(doc1024))
	if err != nil {
		t.Fatalf("1,024 single elements: %v", err)
	}
	if s.Len() != 1 || len(s.Coverage(blindR2Edit).Resources()) != 1024 {
		t.Errorf("1,024 single elements: Len %d, %d resources", s.Len(), len(s.Coverage(blindR2Edit).Resources()))
	}
	canon = blindR2JSON(t, s)
	if _, err := permissions.ParseSet([]byte(canon)); err != nil {
		t.Errorf("merged canonical document refused: %v", err)
	}
	if len(canon) > len(doc1024) {
		t.Errorf("canonical form %d bytes, longer than its input %d", len(canon), len(doc1024))
	}
	// 1,025 elements would also overflow the merge, but Too many grants is checked first.
	_, err = permissions.ParseSet([]byte(`[` + strings.Join(items, ",") + `]`))
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
}

// "A Grant, and a Set that is finished, are never written to." A merge grows a list "by being
// copied once into room for twice its length", so a merged grant's list has spare room: building
// two sets from it must not let one write into the other's (checked by value and by -race).
func TestBlindRound2MergeNeverWritesSharedLists(t *testing.T) {
	var seeds []permissions.Grant
	for n := 1; n <= 40; n += 3 {
		var gs []permissions.Grant
		for i := 0; i < n; i++ {
			gs = append(gs, blindGrant(t, blindR2Edit, fmt.Sprintf("m%d", i)))
		}
		s, err := permissions.NewSet(gs...)
		if err != nil {
			t.Fatal(err)
		}
		seeds = append(seeds, s.Grants()[0])
		ps := blindSet(t, blindR2JSON(t, s))
		seeds = append(seeds, ps.Grants()[0])
	}
	// Repeated resources in one grant are "kept once", so a grant may hold room past its length.
	seeds = append(seeds, blindGrant(t, blindR2Edit, "d", "d", "d", "c", "c", "b"))
	seeds = append(seeds, blindSet(t, `[`+blindR2Obj(blindR2Edit, []string{"q", "q", "q", "p"})+`,`+
		blindR2Obj(blindR2Edit, []string{"o"})+`]`).Grants()[0])

	for si, seed := range seeds {
		before := seed.Resources()
		const workers = 6
		results := make([][]string, workers*2)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func(w int) {
				defer wg.Done()
				extra, _ := permissions.NewGrant(blindR2Edit, fmt.Sprintf("w%d", w))
				first, _ := permissions.NewSet(seed, extra)
				last, _ := permissions.NewSet(extra, seed)
				results[2*w] = first.Coverage(blindR2Edit).Resources()
				results[2*w+1] = last.Coverage(blindR2Edit).Resources()
			}(w)
		}
		wg.Wait()
		for i, got := range results {
			want := append(slices.Clone(before), fmt.Sprintf("w%d", i/2))
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("seed %d, worker %d: merged = %q, want %q", si, i/2, got, want)
			}
		}
		if after := seed.Resources(); !slices.Equal(after, before) {
			t.Errorf("seed %d was written to: %q -> %q", si, before, after)
		}
		// Sequentially: the first set must keep its resource after the second is built.
		x1, _ := permissions.NewGrant(blindR2Edit, "zz1")
		x2, _ := permissions.NewGrant(blindR2Edit, "zz2")
		s1, _ := permissions.NewSet(seed, x1)
		s2, _ := permissions.NewSet(seed, x2)
		l1 := s1.Coverage(blindR2Edit).Resources()
		l2 := s2.Coverage(blindR2Edit).Resources()
		if !slices.Contains(l1, "zz1") || slices.Contains(l1, "zz2") || !slices.Contains(l2, "zz2") || slices.Contains(l2, "zz1") {
			t.Errorf("seed %d: two sets built from it share a list: %q and %q", si, l1, l2)
		}
	}
}

// "Merging costs no more than the grants themselves: a grant that adds no resource allocates
// nothing, and a list grows by being copied once into room for twice its length." Counts move
// under -race, so only shapes are checked: many repeats cost no more than two, and 1,024
// one-resource grants cost a logarithmic, not linear, number of allocations.
func TestBlindRound2MergeAllocations(t *testing.T) {
	for _, base := range []permissions.Grant{
		blindGrant(t, blindR2Edit, "1", "2", "3"),
		blindGrant(t, "atta:jobs.retry"),
		blindGrant(t, blindR2Edit, blindIDs(1024, "f")...),
	} {
		two := blindRepeatGrant(base, 2)
		many := blindRepeatGrant(base, 1000)
		a2 := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(two...) })
		aN := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(many...) })
		b2 := blindR2AllocBytes(func() { _, _ = permissions.NewSet(two...) })
		bN := blindR2AllocBytes(func() { _, _ = permissions.NewSet(many...) })
		t.Logf("%v: 2 repeats %.1f allocs (%d B), 1,000 repeats %.1f (%d B)", base, a2, b2, aN, bN)
		if aN > a2 {
			t.Errorf("%v: 1,000 repeats allocate %.1f times (%d B), more than 2 repeats' %.1f (%d B)",
				base, aN, bN, a2, b2)
		}
	}
	single := func(n int) []permissions.Grant {
		gs := make([]permissions.Grant, n)
		for i := range gs {
			gs[i] = blindGrant(t, blindR2Edit, fmt.Sprintf("s%d", i))
		}
		return gs
	}
	g16, g1024 := single(16), single(1024)
	a16 := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(g16...) })
	a1024 := testing.AllocsPerRun(20, func() { _, _ = permissions.NewSet(g1024...) })
	t.Logf("16 single grants %.1f allocs, 1,024 single grants %.1f", a16, a1024)
	if a1024 > a16+64 {
		t.Errorf("1,024 one-resource grants allocate %.1f, 16 allocate %.1f: growth is not logarithmic", a1024, a16)
	}
}

func blindR2AllocBytes(f func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// ParseSet step 3: "a hostile document the caps cut off costs a few times its size in memory; a
// valid document of MaxDocumentBytes allocates up to about twenty times its size in all (measured:
// ... 19.0 times with one-byte resources), and repeated grants add nothing to it". A measured
// figure, so the bound here is generous and the ratio is logged.
func TestBlindRound2ParseSetMemory(t *testing.T) {
	const chars = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-"
	var b strings.Builder
	b.WriteString("[")
	for i := 0; ; i++ {
		var g strings.Builder
		if i > 0 {
			g.WriteString(",")
		}
		fmt.Fprintf(&g, `{"permission":"atta:d.a.s%d","resources":[`, i)
		for j := 0; j < permissions.MaxResources; j++ {
			if j > 0 {
				g.WriteString(",")
			}
			g.WriteString(`"` + chars[j%len(chars):j%len(chars)+1] + `"`)
		}
		g.WriteString("]}")
		if b.Len()+g.Len()+1 > permissions.MaxDocumentBytes {
			break
		}
		b.WriteString(g.String())
	}
	b.WriteString("]")
	valid := []byte(b.String())
	if _, err := permissions.ParseSet(valid); err != nil {
		t.Fatalf("the near-cap document is refused: %v", err)
	}
	n := blindR2AllocBytes(func() { _, _ = permissions.ParseSet(valid) })
	ratio := float64(n) / float64(len(valid))
	t.Logf("valid %d-byte document: %d bytes allocated, %.1f times its size", len(valid), n, ratio)
	if ratio > 40 {
		t.Errorf("a valid document allocates %.1f times its size, documented about twenty", ratio)
	}

	// "repeated grants add nothing to it": the same document with one permission on every grant,
	// so ParseSet merges them all, stays within the same bound.
	repeated := []byte(regexp.MustCompile(`atta:d\.a\.s[0-9]+`).ReplaceAllString(string(valid), "atta:d.a.s"))
	if s, err := permissions.ParseSet(repeated); err != nil || s.Len() != 1 {
		t.Fatalf("the repeated near-cap document: Len %d, %v", s.Len(), err)
	}
	n = blindR2AllocBytes(func() { _, _ = permissions.ParseSet(repeated) })
	ratio = float64(n) / float64(len(repeated))
	t.Logf("repeated %d-byte document: %d bytes allocated, %.1f times its size", len(repeated), n, ratio)
	if ratio > 40 {
		t.Errorf("a document of repeated grants allocates %.1f times its size, documented about twenty", ratio)
	}

	// Hostile: far more grants than MaxGrants, cut off by the cap.
	var h strings.Builder
	h.WriteString("[")
	for h.Len() < permissions.MaxDocumentBytes-40 {
		if h.Len() > 1 {
			h.WriteString(",")
		}
		h.WriteString(`"atta:jobs.retry"`)
	}
	h.WriteString("]")
	hostile := []byte(h.String())
	_, err := permissions.ParseSet(hostile)
	blindFault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
	n = blindR2AllocBytes(func() { _, _ = permissions.ParseSet(hostile) })
	ratio = float64(n) / float64(len(hostile))
	t.Logf("hostile %d-byte document: %d bytes allocated, %.1f times its size", len(hostile), n, ratio)
	if ratio > 10 {
		t.Errorf("a hostile document cut off by the caps allocates %.1f times its size, documented a few", ratio)
	}
}

// ---------------------------------------------------------------------------------------------
// Printing

// blindR2Printables gives a Set of 5 grants, a Grant of 7 resources, a Requirement on one
// resource and a Coverage of 6 resources, every resource ID starting with blindToken. The counts
// 5, 6 and 7 appear in no permission text used here.
func blindR2Printables(t *testing.T) (permissions.Set, permissions.Grant, permissions.Requirement, permissions.Coverage) {
	t.Helper()
	tok := func(from, n int) []string {
		ids := make([]string, n)
		for i := range ids {
			ids[i] = blindToken + string(rune('A'+from+i))
		}
		return ids
	}
	g := blindGrant(t, "atta:agents.view.selected", tok(6, 7)...)
	s, err := permissions.NewSet(
		blindGrant(t, blindR2Edit, tok(0, 6)...), g,
		blindGrant(t, "atta:jobs.retry"), blindGrant(t, "atta:teams.edit.all"), blindGrant(t, "atta:users.make"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Len() != 5 {
		t.Fatalf("Len = %d, want 5", s.Len())
	}
	r := blindReq(t, blindR2Edit, blindToken+"R")
	c := s.Coverage(blindR2Edit)
	if c.Extent() != permissions.ExtentSome || len(c.Resources()) != 6 {
		t.Fatalf("Coverage = %v %q", c.Extent(), c.Resources())
	}
	// The leak checks below must not pass vacuously: the IDs are really inside.
	if !strings.Contains(blindR2JSON(t, s), blindToken) || !strings.Contains(r.Resource(), blindToken) {
		t.Fatal("the printables hold no token")
	}
	return s, g, r, c
}

// Every verb but %p and %T, which the doc names as fmt's own, with flags, widths and precisions.
var blindR2Verbs = []string{
	"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "% x", "%#x", "% X", "%d", "%t", "%e", "%E", "%f",
	"%g", "%G", "%c", "%U", "%#U", "%b", "%o", "%O", "%8v", "%-40s", "%.3s", "%.0v", "%08d", "%+q",
	"%#q", "%10.2x", "%-+# 0v", "%[1]v", "%y", "%!", "%z",
}

// The forms of the token a leak could take: as text, in hex either case, and %q-escaped.
var blindR2Leaks = []string{blindToken, "7a7a717839", "7A7A717839", "zzqx", "7a 7a 71 78 39", "7A 7A 71 78 39"}

func blindR2NoLeak(t *testing.T, label, out string, extra ...string) {
	t.Helper()
	for _, l := range append(slices.Clone(blindR2Leaks), extra...) {
		if strings.Contains(out, l) {
			t.Errorf("%s printed %q, which holds %q", label, out, l)
			return
		}
	}
}

type blindR2Holder struct {
	S permissions.Set
	G permissions.Grant
	R permissions.Requirement
	C permissions.Coverage
}

type blindR2PtrHolder struct {
	S *permissions.Set
	G *permissions.Grant
	R *permissions.Requirement
	C *permissions.Coverage
}

// Package doc, Printing: "Set, Grant, Requirement and Coverage print how many resources they hold,
// never which, through every fmt verb that reaches their Format method and through log/slog."
// Set.Format: "how many grants it holds, never which", so a set's output names no permission either.
// Exceptions the doc names (an unexported field, %p, a Set nested in slog's JSON) are left out.
func TestBlindRound2PrintingFmtNeverShowsResources(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	setExtra := []string{"atta", "agents", "jobs", "teams", "users"}
	values := []struct {
		label string
		v     any
		extra []string
	}{
		{"Set", s, setExtra}, {"*Set", &s, setExtra}, {"[]Set", []permissions.Set{s, s}, setExtra},
		{"map[string]Set", map[string]permissions.Set{"k": s}, setExtra},
		{"[1]Set", [1]permissions.Set{s}, setExtra},
		{"Grant", g, nil}, {"*Grant", &g, nil}, {"[]Grant", s.Grants(), nil},
		{"map[string]Grant", map[string]permissions.Grant{"k": g}, nil},
		{"Requirement", r, nil}, {"*Requirement", &r, nil}, {"[]Requirement", []permissions.Requirement{r}, nil},
		{"Coverage", c, nil}, {"*Coverage", &c, nil}, {"[]Coverage", []permissions.Coverage{c}, nil},
		{"exported fields", blindR2Holder{s, g, r, c}, nil},
		{"*exported fields", &blindR2Holder{s, g, r, c}, nil},
		{"exported pointer fields", blindR2PtrHolder{&s, &g, &r, &c}, nil},
		{"[]any", []any{s, g, r, c}, nil},
		{"map[string]any", map[string]any{"s": s, "g": g, "r": r, "c": c}, nil},
	}
	for _, v := range values {
		for _, verb := range blindR2Verbs {
			blindR2NoLeak(t, v.label+" "+verb, fmt.Sprintf(verb, v.v), v.extra...)
		}
		blindR2NoLeak(t, v.label+" Sprint", fmt.Sprint(v.v), v.extra...)
		blindR2NoLeak(t, v.label+" Sprintln", fmt.Sprintln(v.v, v.v), v.extra...)
		// An extra argument fmt reports as %!(EXTRA ...) still goes through Format.
		extraFormat := "x"
		blindR2NoLeak(t, v.label+" EXTRA", fmt.Sprintf(extraFormat, v.v), v.extra...)
		var buf bytes.Buffer
		fmt.Fprintf(&buf, "%v|%+v|%#v", v.v, v.v, v.v)
		blindR2NoLeak(t, v.label+" Fprintf", buf.String(), v.extra...)
		blindR2NoLeak(t, v.label+" Errorf", fmt.Errorf("load: %v", v.v).Error(), v.extra...)
	}
}

// %w is a verb fmt also handles before it looks for a Formatter: on a value that is not an error
// it writes "%!w(" and the value printed while fmt is "erroring", which skips Format. The doc now
// names it with %p among what remains the caller's ("fmt handles %p, %T and %w before it looks for
// a Formatter"), so this test pins the other half: the forms the doc leaves to the package, %v and
// %s inside fmt.Errorf, never show a resource. (Edited by the coordinator after round 2's fixer
// documented %w; the original asserted that %w did not leak, which no Format method can ensure.)
func TestBlindRound2PrintingWrapVerb(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	for label, v := range map[string]any{"Set": s, "Grant": g, "Requirement": r, "Coverage": c} {
		blindR2NoLeak(t, label+" Errorf %v", fmt.Errorf("load: %v", v).Error())
		blindR2NoLeak(t, label+" Errorf %s", fmt.Errorf("load: %s", v).Error())
		blindR2NoLeak(t, label+" Errorf %w with %v", fmt.Errorf("load %v: %w", v, errors.New("x")).Error())
	}
}

// Format "writes the ... text for every verb and flag": a reader takes that as one text whatever
// the verb, flag, width or precision. Kept apart from the leak test because a Format that honors
// widths would read the sentence differently.
func TestBlindRound2PrintingSameTextEveryVerb(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	var zs permissions.Set
	var zg permissions.Grant
	var zr permissions.Requirement
	var zc permissions.Coverage
	for label, v := range map[string]any{"Set": s, "Grant": g, "Requirement": r, "Coverage": c,
		"zero Set": zs, "zero Grant": zg, "zero Requirement": zr, "zero Coverage": zc} {
		want := fmt.Sprintf("%v", v)
		if want == "" || strings.Contains(want, "%!") {
			t.Errorf("%s %%v = %q", label, want)
		}
		for _, verb := range blindR2Verbs {
			if verb == "%!" || verb == "%[1]v" {
				continue
			}
			if got := fmt.Sprintf(verb, v); got != want {
				t.Errorf("%s: %s gives %q, %%v gives %q", label, verb, got, want)
			}
		}
	}
}

// What each text holds. Grant.Format: "its permission and how many resources it covers";
// Requirement.Format: "its permission and whether it is on one resource"; Coverage.Format: "its
// extent and how many resources it lists"; Set.Format: "how many grants it holds".
func TestBlindRound2PrintingContent(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	if out := fmt.Sprint(s); !strings.Contains(out, "5") {
		t.Errorf("Set prints %q, without its 5 grants", out)
	}
	if out := fmt.Sprint(g); !strings.Contains(out, "atta:agents.view.selected") || !strings.Contains(out, "7") {
		t.Errorf("Grant prints %q, want its permission and 7", out)
	}
	plain := fmt.Sprint(blindGrant(t, "atta:jobs.retry"))
	if !strings.Contains(plain, "atta:jobs.retry") {
		t.Errorf("Grant prints %q, without its permission", plain)
	}
	out := fmt.Sprint(r)
	if !strings.Contains(out, blindR2Edit) {
		t.Errorf("Requirement prints %q, without its permission", out)
	}
	if bare := fmt.Sprint(permissions.MustRequire(blindR2Edit)); bare == out {
		t.Errorf("a requirement on a resource prints like one without: %q", out)
	}
	if out := strings.ToLower(fmt.Sprint(c)); !strings.Contains(out, "some") || !strings.Contains(out, "6") {
		t.Errorf("Coverage prints %q, want its extent some and 6", out)
	}
	all := blindSet(t, `["atta:agents.edit.all"]`).Coverage(blindR2Edit)
	if out := strings.ToLower(fmt.Sprint(all)); !strings.Contains(out, "all") {
		t.Errorf("an all Coverage prints %q", out)
	}
	var zc permissions.Coverage
	if out := strings.ToLower(fmt.Sprint(zc)); !strings.Contains(out, "none") {
		t.Errorf("the zero Coverage prints %q", out)
	}
	// Two sets of one grant each but different resources print the same: never which.
	a := blindSet(t, `[`+blindR2Obj(blindR2Edit, []string{"1"})+`]`)
	b := blindSet(t, `[`+blindR2Obj(blindR2Edit, []string{"2"})+`]`)
	if fmt.Sprint(a) != fmt.Sprint(b) || fmt.Sprint(a.Grants()[0]) != fmt.Sprint(b.Grants()[0]) ||
		fmt.Sprint(a.Coverage(blindR2Edit)) != fmt.Sprint(b.Coverage(blindR2Edit)) {
		t.Errorf("printing tells two resources apart: %v / %v", a.Grants()[0], b.Grants()[0])
	}
}

// LogValue "is the set's text" (and the grant's, the requirement's, the coverage's): the same text
// Format writes.
func TestBlindRound2LogValueIsTheText(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	var zs permissions.Set
	var zc permissions.Coverage
	for label, v := range map[string]interface {
		slog.LogValuer
		fmt.Formatter
	}{"Set": s, "Grant": g, "Requirement": r, "Coverage": c, "zero Set": zs, "zero Coverage": zc} {
		lv := v.LogValue().Resolve()
		if lv.Kind() != slog.KindString {
			t.Errorf("%s LogValue kind %v, want a string", label, lv.Kind())
		}
		if got, want := lv.String(), fmt.Sprint(v); got != want {
			t.Errorf("%s LogValue %q, Format %q", label, got, want)
		}
	}
}

// "... print how many resources they hold, never which, ... through log/slog." The doc's one
// slog exception is a Set nested inside another value given to the JSON handler; everything else
// here, both handlers, top level, groups, With, pointers, and the text handler's nested values,
// must hold no ID.
func TestBlindRound2PrintingSlog(t *testing.T) {
	s, g, r, c := blindR2Printables(t)
	setExtra := []string{"atta", "agents", "jobs", "teams", "users"}
	for _, kind := range []string{"text", "json"} {
		var buf bytes.Buffer
		var h slog.Handler
		if kind == "text" {
			h = slog.NewTextHandler(&buf, nil)
		} else {
			h = slog.NewJSONHandler(&buf, nil)
		}
		log := slog.New(h)
		log.Info("set", "set", s, "ptr", &s)
		log.Info("set", slog.Any("set", s), slog.Group("g", "set", s))
		log.With("set", s).Info("with")
		log.WithGroup("w").Info("set", "set", s)
		log.LogAttrs(nil, slog.LevelInfo, "attrs", slog.Any("set", s)) //nolint:staticcheck // nil context is fine for slog
		setOut := buf.String()
		blindR2NoLeak(t, kind+" Set", setOut, setExtra...)

		buf.Reset()
		log.Info("others", "grant", g, "req", r, "cov", c, "gp", &g, "rp", &r, "cp", &c)
		log.Info("grouped", slog.Group("g", "grant", g, "req", r, "cov", c))
		log.With("grant", g, "req", r, "cov", c).Info("with")
		log.Info("nested", "grants", s.Grants(), "reqs", []permissions.Requirement{r},
			"covs", []permissions.Coverage{c},
			"holder", struct {
				G permissions.Grant
				R permissions.Requirement
				C permissions.Coverage
			}{g, r, c})
		if kind == "text" {
			// The text handler prints a nested value with fmt, which reaches Format.
			log.Info("nested set", "sets", []permissions.Set{s}, "holder", blindR2Holder{s, g, r, c})
		}
		blindR2NoLeak(t, kind+" others", buf.String())
	}
}

// ---------------------------------------------------------------------------------------------
// Behind httpserver

// blindR2Principal is httpserver's Principal as the doc describes it: Set.Can "fits httpserver's
// Principal (Require("atta:jobs.retry"))". httpserver is not imported, to keep this module's
// requirements as they are.
type blindR2Principal interface{ Can(permission string) bool }

var _ blindR2Principal = permissions.Set{}

// "Its zero value is an empty set that allows nothing", which is why the authenticator "returns
// nil, nil" and never a zero Set; "It reads each caller's set into a new value": decoding one
// caller's set over another's keeps nothing of the first; and "this package's faults ... are all
// InvalidArgument and would reach the client as a 400".
func TestBlindRound2BehindHTTPServer(t *testing.T) {
	var zero permissions.Set
	var p blindR2Principal = zero
	for _, text := range append(slices.Clone(blindR2Plain), blindR2Limited...) {
		if p.Can(text) {
			t.Errorf("a zero Set Can(%q)", text)
		}
	}
	if zero.Coverage(blindR2Edit).Extent() != permissions.ExtentNone {
		t.Errorf("a zero Set covers something")
	}

	type credential struct {
		Sub   string          `json:"sub"`
		Perms permissions.Set `json:"perms"`
	}
	var into credential
	if err := json.Unmarshal([]byte(`{"sub":"a","perms":["atta:jobs.retry","atta:agents.edit.all"]}`), &into); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"sub":"b","perms":["atta:users.make"]}`), &into); err != nil {
		t.Fatal(err)
	}
	if into.Perms.Can("atta:jobs.retry") || into.Perms.Coverage(blindR2Edit).Extent() != permissions.ExtentNone {
		t.Errorf("caller b's set still holds caller a's grants: %s", blindR2JSON(t, into.Perms))
	}
	if !into.Perms.Can("atta:users.make") {
		t.Errorf("caller b's set lost its own grant")
	}

	// Every fault of the package is InvalidArgument (Expected), which the authenticator must wrap.
	c := blindCatalog(t)
	var zc permissions.Catalog
	_, _, zerr := zc.Admit(into.Perms)
	_, perr := permissions.ParseSet([]byte(`[null]`))
	_, gerr := permissions.NewGrant(blindR2Edit)
	_, rerr := permissions.NewRequirement("atta:jobs.retry", "1")
	_, xerr := permissions.Parse("atta:jobs.*")
	cerr := c.Check(blindGrant(t, "atta:users.make"))
	_, nerr := permissions.NewCatalog("all")
	for _, err := range []error{zerr, perr, gerr, rerr, xerr, cerr, nerr} {
		if err == nil || !fault.Is(err, fault.InvalidArgument) || !fault.Expected(err) {
			t.Errorf("%v is not an InvalidArgument fault", err)
		}
	}

	// Host passes Allows only the set Admit returned: a Principal built on it.
	s := blindSet(t, `["atta:jobs.retry","atta:jobs.retry.all"]`)
	admitted, refused, err := c.Admit(s)
	if err != nil || len(refused) != 1 {
		t.Fatalf("Admit = %+v, %v", refused, err)
	}
	p = admitted
	if !p.Can("atta:jobs.retry") || p.Can("atta:jobs.retry.all") {
		t.Errorf("the admitted principal: retry %v, retry.all %v", p.Can("atta:jobs.retry"), p.Can("atta:jobs.retry.all"))
	}
}

// ---- Round 3: the scope own, ownership, denials, Denies, Set.Denied, the eight extents, the catalog's
// handling of own and denials, printing of the new values and the documented costs of building a set.
// Written from the go doc alone, as the rounds before.

// blindR3Fault checks a fault's code and pairs (key, value; blindAbsent for a pair that must not be
// there), reading the pairs from the fault's text.
func blindR3Fault(t *testing.T, err error, code fault.Code, kv ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("want fault %v, got nil", code)
		return
	}
	if !fault.Is(err, code) {
		t.Errorf("want fault %v, got %v", code, err)
		return
	}
	for i := 0; i+1 < len(kv); i += 2 {
		got, ok := blindPairValue(err, kv[i])
		if kv[i+1] == blindAbsent {
			if ok {
				t.Errorf("pair %s must be absent, got %q in %v", kv[i], got, err)
			}
			continue
		}
		if !ok || got != kv[i+1] {
			t.Errorf("pair %s: want %q, got %q (present %v) in %v", kv[i], kv[i+1], got, ok, err)
		}
	}
}

func blindR3Allow(t *testing.T, permission string, resources ...string) permissions.Grant {
	t.Helper()
	g, err := permissions.NewGrant(permission, resources...)
	if err != nil {
		t.Fatalf("NewGrant(%q): %v", permission, err)
	}
	return g
}

func blindR3Deny(t *testing.T, permission string, resources ...string) permissions.Grant {
	t.Helper()
	g, err := permissions.NewDenial(permission, resources...)
	if err != nil {
		t.Fatalf("NewDenial(%q): %v", permission, err)
	}
	return g
}

func blindR3Set(t *testing.T, grants ...permissions.Grant) permissions.Set {
	t.Helper()
	s, err := permissions.NewSet(grants...)
	if err != nil {
		t.Fatalf("NewSet: %v", err)
	}
	return s
}

func blindR3Req(t *testing.T, permission, resource string, owned bool) permissions.Requirement {
	t.Helper()
	r, err := permissions.NewRequirement(permission, resource)
	if err != nil {
		t.Fatalf("NewRequirement(%q, %q): %v", permission, resource, err)
	}
	return r.Owned(owned)
}

// blindR3IDs is the universe of resources the random sets draw from; blindR3Outside is never granted.
var blindR3IDs = []string{"1", "10", "2", "7"}

const blindR3Outside = "99"

func blindR3IsList(p string) bool {
	return strings.HasSuffix(p, ".selected") || strings.HasSuffix(p, ".teams")
}

func blindR3Subset(r *rand.Rand) []string {
	var out []string
	for _, id := range blindR3IDs {
		if r.IntN(2) == 0 {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		out = append(out, blindR3IDs[r.IntN(len(blindR3IDs))])
	}
	return out
}

// blindR3Entries draws a random list of grants and denials over two permissions of atta (every shape)
// and one of another service. A denial of own is never drawn: it cannot be built.
func blindR3Entries(t *testing.T, r *rand.Rand) []permissions.Grant {
	t.Helper()
	texts := []string{
		"atta:agents.edit", "atta:agents.edit.all", "atta:agents.edit.own", "atta:agents.edit.selected",
		"atta:agents.edit.teams", "atta:agents.read.selected", "atta:agents.read.all", "atta:agents.read.own",
		"x:agents.edit.all", "x:agents.edit.selected",
	}
	n := r.IntN(8)
	out := make([]permissions.Grant, 0, n)
	for range n {
		p := texts[r.IntN(len(texts))]
		var res []string
		if blindR3IsList(p) {
			res = blindR3Subset(r)
		}
		if r.IntN(3) == 0 && !strings.HasSuffix(p, ".own") {
			out = append(out, blindR3Deny(t, p, res...))
		} else {
			out = append(out, blindR3Allow(t, p, res...))
		}
	}
	return out
}

// blindR3Requirements is every requirement the properties ask: each shape of both permissions, on
// each resource and on one never granted, owned and not, and the other service's.
func blindR3Requirements(t *testing.T) []permissions.Requirement {
	t.Helper()
	var out []permissions.Requirement
	for _, base := range []string{"atta:agents.edit", "atta:agents.read", "x:agents.edit"} {
		out = append(out, permissions.MustRequire(base), permissions.MustRequire(base+".all"))
		for _, scope := range []string{".own", ".selected", ".teams"} {
			for _, id := range append(slices.Clone(blindR3IDs), blindR3Outside) {
				out = append(out, blindR3Req(t, base+scope, id, false), blindR3Req(t, base+scope, id, true))
			}
		}
	}
	return out
}

func blindR3With(t *testing.T, s permissions.Set, extra ...permissions.Grant) permissions.Set {
	t.Helper()
	return blindR3Set(t, append(s.Grants(), extra...)...)
}

func blindR3Base(text string) string {
	parts := strings.Split(text, ".")
	return parts[0] + "." + parts[1]
}

// blindR3Filter is the filter the doc gives each extent, applied to one row.
func blindR3Filter(c permissions.Coverage, id string, owned bool) bool {
	in := func(list []string) bool { return slices.Contains(list, id) }
	switch c.Extent() {
	case permissions.ExtentNone:
		return false
	case permissions.ExtentSome:
		return in(c.Resources())
	case permissions.ExtentAll:
		return true
	case permissions.ExtentOwn:
		return owned
	case permissions.ExtentSomeOrOwn:
		return in(c.Resources()) || owned
	case permissions.ExtentOwnExcept:
		return owned && !in(c.Except())
	case permissions.ExtentSomeOrOwnExcept:
		return in(c.Resources()) || (owned && !in(c.Except()))
	case permissions.ExtentAllExcept:
		return !in(c.Except())
	default:
		return false
	}
}

// blindR3Gen gives n distinct valid resource IDs, prefix followed by 0 to n-1.
func blindR3Gen(n int, prefix string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

func blindR3JSONList(items []string) string {
	b, err := json.Marshal(items)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func blindR3Alloc(runs int, f func()) (allocs, bytes float64) {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	for range runs {
		f()
	}
	runtime.ReadMemStats(&b)
	return float64(b.Mallocs-a.Mallocs) / float64(runs), float64(b.TotalAlloc-a.TotalAlloc) / float64(runs)
}

// "atta:agents.edit.own   no resources allowed: the resources the caller owns"; "resources given on a
// permission with no scope, with scope all or with scope own: Resources not allowed"; "a resource scope
// (own or a list) with no resource, Scope needs a resource"; MustRequire "Given a text of a resource
// scope ... returns a requirement with no resource, which Allows refuses and Denies reports as denied";
// Can "A text of a resource scope such as ... atta:agents.edit.own always gives false".
func TestBlindRound3OwnShape(t *testing.T) {
	g := blindR3Allow(t, "atta:agents.edit.own")
	if g.Resources() != nil || g.IsDenial() || g.Permission().Scope() != "own" {
		t.Errorf("own grant: resources %v denial %v scope %q", g.Resources(), g.IsDenial(), g.Permission().Scope())
	}
	_, err := permissions.NewGrant("atta:agents.edit.own", "12")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed", "permission", "atta:agents.edit.own")

	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.own","resources":["12"]}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed", "grant", "0")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.own","resources":[]}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed", "grant", "0")

	_, err = permissions.NewRequirement("atta:agents.edit.own", "")
	blindR3Fault(t, err, permissions.ErrInvalidRequirement, "reason", "Scope needs a resource", "permission", "atta:agents.edit.own")
	_, err = permissions.NewRequirement("atta:agents.edit.own", "a b")
	blindR3Fault(t, err, permissions.ErrInvalidRequirement, "reason", "Invalid resource")

	r := blindR3Req(t, "atta:agents.edit.own", "12", false)
	if r.Permission() != "atta:agents.edit.own" || r.Resource() != "12" || r.IsOwned() {
		t.Errorf("own requirement: %q %q %v", r.Permission(), r.Resource(), r.IsOwned())
	}

	s := blindR3Set(t, g, blindR3Allow(t, "atta:agents.edit.all"))
	bare := permissions.MustRequire("atta:agents.edit.own")
	if bare.Resource() != "" || permissions.Allows(s, bare) || permissions.Allows(s, bare.Owned(true)) {
		t.Errorf("MustRequire of own has no resource and is refused")
	}
	if !permissions.Denies(s, bare) || !permissions.Denies(permissions.Set{}, bare) {
		t.Errorf("Denies must report a resource scope with no resource as denied")
	}
	if s.Can("atta:agents.edit.own") {
		t.Errorf("Can of an own text must be false")
	}
}

// Owned: "ownership is of one resource: On returns a requirement that is not owned, and a requirement
// with no resource is returned as it is, so a package-level constant cannot be made owned"; IsOwned "is
// what Owned was last told; false until then, and for a requirement with no resource"; "Owned returns a
// copy"; On "The copy is not owned, whatever the receiver was told".
func TestBlindRound3OwnedRules(t *testing.T) {
	r := blindR3Req(t, "atta:agents.edit.selected", "8", false)
	if r.IsOwned() {
		t.Errorf("a new requirement is not owned")
	}
	o := r.Owned(true)
	if !o.IsOwned() || r.IsOwned() {
		t.Errorf("Owned returns a copy: copy %v, receiver %v", o.IsOwned(), r.IsOwned())
	}
	if o.Owned(false).IsOwned() {
		t.Errorf("IsOwned is what Owned was last told")
	}
	if o.Resource() != "8" || o.Permission() != r.Permission() {
		t.Errorf("Owned keeps the text and resource")
	}
	next, err := o.On("9")
	if err != nil || next.IsOwned() || next.Resource() != "9" {
		t.Errorf("On must return a requirement that is not owned: %v %v", next.IsOwned(), err)
	}
	if !o.IsOwned() {
		t.Errorf("On must not change the receiver")
	}
	for _, text := range []string{"atta:jobs.retry", "atta:agents.edit.all", "atta:agents.edit.selected", "atta:agents.edit.own"} {
		c := permissions.MustRequire(text)
		if c.Owned(true).IsOwned() {
			t.Errorf("%s: a requirement with no resource cannot be made owned", text)
		}
	}
	var zero permissions.Requirement
	if zero.Owned(true).IsOwned() || zero.Owned(true).Permission() != "" {
		t.Errorf("the zero Requirement cannot be made owned")
	}
	own := blindR3Set(t, blindR3Allow(t, "atta:agents.edit.own"), blindR3Allow(t, "atta:jobs.retry"))
	if permissions.Allows(own, zero.Owned(true)) || !permissions.Denies(own, zero.Owned(true)) {
		t.Errorf("the zero Requirement, owned, is refused and denied")
	}
	if permissions.Allows(own, permissions.MustRequire("atta:agents.edit.selected").Owned(true)) {
		t.Errorf("a constant made owned must not reach an own grant")
	}
}

// Allows 3: "an own grant satisfies any resource scope when the requirement is owned"; "A list or an
// own grant never satisfies all nor a requirement without a scope, a list never answers an own
// requirement"; 2: "a grant of scope all satisfies every resource scope of its permission and itself";
// "Everything else is refused: ... another service, another list's name".
func TestBlindRound3OwnAndLists(t *testing.T) {
	own := blindR3Set(t, blindR3Allow(t, "atta:agents.edit.own"))
	list := blindR3Set(t, blindR3Allow(t, "atta:agents.edit.selected", "8"))
	all := blindR3Set(t, blindR3Allow(t, "atta:agents.edit.all"))
	cases := []struct {
		name string
		set  permissions.Set
		req  permissions.Requirement
		want bool
	}{
		{"own, selected owned", own, blindR3Req(t, "atta:agents.edit.selected", "8", true), true},
		{"own, selected not owned", own, blindR3Req(t, "atta:agents.edit.selected", "8", false), false},
		{"own, own owned", own, blindR3Req(t, "atta:agents.edit.own", "8", true), true},
		{"own, own not owned", own, blindR3Req(t, "atta:agents.edit.own", "8", false), false},
		{"own, teams owned", own, blindR3Req(t, "atta:agents.edit.teams", "3", true), true},
		{"own, all", own, permissions.MustRequire("atta:agents.edit.all"), false},
		{"own, all owned", own, permissions.MustRequire("atta:agents.edit.all").Owned(true), false},
		{"own, unscoped", own, permissions.MustRequire("atta:agents.edit"), false},
		{"own, another action", own, blindR3Req(t, "atta:agents.read.selected", "8", true), false},
		{"own, another service", own, blindR3Req(t, "x:agents.edit.selected", "8", true), false},
		{"list, own owned", list, blindR3Req(t, "atta:agents.edit.own", "8", true), false},
		{"list, own not owned", list, blindR3Req(t, "atta:agents.edit.own", "8", false), false},
		{"list, itself", list, blindR3Req(t, "atta:agents.edit.selected", "8", false), true},
		{"list, itself owned", list, blindR3Req(t, "atta:agents.edit.selected", "8", true), true},
		{"list, other id owned", list, blindR3Req(t, "atta:agents.edit.selected", "9", true), false},
		{"list, another list name", list, blindR3Req(t, "atta:agents.edit.teams", "8", true), false},
		{"all, own not owned", all, blindR3Req(t, "atta:agents.edit.own", "8", false), true},
		{"all, own owned", all, blindR3Req(t, "atta:agents.edit.own", "8", true), true},
		{"all, teams", all, blindR3Req(t, "atta:agents.edit.teams", "8", false), true},
		{"all, unscoped", all, permissions.MustRequire("atta:agents.edit"), false},
	}
	for _, c := range cases {
		if got := permissions.Allows(c.set, c.req); got != c.want {
			t.Errorf("%s: Allows = %v, want %v", c.name, got, c.want)
		}
	}
}

// The package doc's usage block: "7 owned false" (a denial wins over an own grant), "8 owned true".
func TestBlindRound3UsageBlock(t *testing.T) {
	granted, err := permissions.ParseSet([]byte(`["atta:jobs.retry", "atta:agents.edit.own",
		{"permission": "atta:agents.edit.selected", "resources": ["12", "7"]},
		{"permission": "atta:agents.edit.selected", "resources": ["7"], "deny": true}]`))
	if err != nil || granted.Len() != 4 {
		t.Fatalf("ParseSet: len %d, %v", granted.Len(), err)
	}
	want := map[string][2]bool{"12": {true, true}, "7": {false, false}, "8": {false, true}}
	for id, w := range want {
		r := blindR3Req(t, "atta:agents.edit.selected", id, false)
		if got := permissions.Allows(granted, r); got != w[0] {
			t.Errorf("%s: Allows %v, want %v", id, got, w[0])
		}
		if got := permissions.Allows(granted, r.Owned(true)); got != w[1] {
			t.Errorf("%s owned: Allows %v, want %v", id, got, w[1])
		}
	}
}

// NewDenial "checks the text, then the scope own, which cannot be denied (Own cannot be denied,
// whatever resources are given), then the resources as NewGrant does"; ERRORS.md: reason "Own cannot
// be denied" with the pair permission (absent only for Zero grant); IsDenial.
func TestBlindRound3NewDenial(t *testing.T) {
	_, err := permissions.NewDenial("atta:agents.edit.own")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied", "permission", "atta:agents.edit.own")
	_, err = permissions.NewDenial("atta:agents.edit.own", "12")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied")
	_, err = permissions.NewDenial("atta:agents.edit.own", "not valid!")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied", "resourceIndex", blindAbsent)
	_, err = permissions.NewDenial("atta:agents.edit.own", blindR3Gen(permissions.MaxResources+1, "r")...)
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied")
	_, err = permissions.NewDenial("atta:Agents.edit.own")
	blindR3Fault(t, err, permissions.ErrInvalidPermission, "reason", "Invalid character")
	_, err = permissions.NewDenial("")
	blindR3Fault(t, err, permissions.ErrInvalidPermission, "reason", "Empty")

	_, err = permissions.NewDenial("atta:agents.edit.selected")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "No resources")
	_, err = permissions.NewDenial("atta:agents.edit.all", "1")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed")
	_, err = permissions.NewDenial("atta:jobs.retry", "1")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed")
	_, err = permissions.NewDenial("atta:agents.edit.selected", "1", "x y")
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Invalid resource", "resourceIndex", "1")
	_, err = permissions.NewDenial("atta:agents.edit.selected", blindR3Gen(permissions.MaxResources+1, "r")...)
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources")

	d, err := permissions.NewDenial("atta:agents.edit.selected", blindR3Gen(permissions.MaxResources, "r")...)
	if err != nil || !d.IsDenial() || len(d.Resources()) != permissions.MaxResources {
		t.Errorf("a denial of MaxResources: %v", err)
	}
	d = blindR3Deny(t, "atta:agents.edit.selected", "7", "12", "7")
	if !slices.Equal(d.Resources(), []string{"12", "7"}) {
		t.Errorf("denial resources sorted and unique: %v", d.Resources())
	}
	d.Resources()[0] = "zz"
	if d.Resources()[0] != "12" {
		t.Errorf("a denial's Resources is a copy")
	}
	if blindR3Allow(t, "atta:jobs.retry").IsDenial() || (permissions.Grant{}).IsDenial() {
		t.Errorf("a grant and the zero Grant are not denials")
	}
	for _, p := range []string{"atta:jobs.retry", "atta:agents.edit.all"} {
		if dd := blindR3Deny(t, p); !dd.IsDenial() || dd.Resources() != nil || dd.Permission().String() != p {
			t.Errorf("%s: denial %v resources %v", p, dd.IsDenial(), dd.Resources())
		}
	}
}

// ParseSet: "an object may carry "deny": true to be a denial"; "a deny that is not the literal true or
// false (false is the same as no key)" is Malformed JSON; keys are "case-sensitive, compared after
// unescaping"; "a repeated key"; "Malformed JSON outranks every cap"; entries "as NewGrant or NewDenial
// checks it, with the pair grant".
func TestBlindRound3DenyJSON(t *testing.T) {
	s, err := permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.selected","resources":["7"],"deny":true}]`))
	if err != nil || s.Len() != 1 || !s.Grants()[0].IsDenial() {
		t.Fatalf("a deny entry: %v", err)
	}
	s, err = permissions.ParseSet([]byte(`[{"permission":"atta:jobs.retry","deny":false}]`))
	if err != nil || s.Grants()[0].IsDenial() || !permissions.Allows(s, permissions.MustRequire("atta:jobs.retry")) {
		t.Fatalf("deny false is a grant: %v", err)
	}
	if out, _ := json.Marshal(s); string(out) != `["atta:jobs.retry"]` {
		t.Errorf("deny false marshals as a plain grant: %s", out)
	}
	s, err = permissions.ParseSet([]byte(`[{"permission":"atta:jobs.retry","deny":true}]`))
	if err != nil || !s.Grants()[0].IsDenial() {
		t.Errorf("an escaped deny key is compared after unescaping: %v", err)
	}
	for _, bad := range []string{
		`[{"permission":"atta:jobs.retry","deny":"true"}]`,
		`[{"permission":"atta:jobs.retry","deny":1}]`,
		`[{"permission":"atta:jobs.retry","deny":0}]`,
		`[{"permission":"atta:jobs.retry","deny":null}]`,
		`[{"permission":"atta:jobs.retry","deny":True}]`,
		`[{"permission":"atta:jobs.retry","deny":[true]}]`,
		`[{"permission":"atta:jobs.retry","deny":{}}]`,
		`[{"permission":"atta:jobs.retry","Deny":true}]`,
		`[{"permission":"atta:jobs.retry","DENY":true}]`,
		`[{"permission":"atta:jobs.retry","deny":true,"deny":true}]`,
		`[{"permission":"atta:jobs.retry","deny":false,"deny":false}]`,
		`[{"permission":"atta:jobs.retry","denied":true}]`,
		`[{"permission":"atta:jobs.retry","deny":true}`,
		`[{"permission":"atta:jobs.retry","deny":true}] x`,
		`[{"deny":true}]`,
		`[{"permission":"atta:agents.edit.own","deny":true}, {"permission":"atta:jobs.retry","deny":1}]`,
	} {
		_, err := permissions.ParseSet([]byte(bad))
		blindR3Fault(t, err, permissions.ErrInvalidSet, "reason", "Malformed JSON")
	}
	_, err = permissions.ParseSet([]byte(`["atta:jobs.retry",{"permission":"atta:agents.edit.own","deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied", "grant", "1", "permission", "atta:agents.edit.own")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.own","resources":["1"],"deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied", "grant", "0")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.own","resources":[],"deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Own cannot be denied", "grant", "0")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.all","resources":[],"deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Resources not allowed", "grant", "0")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.selected","resources":[],"deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "No resources", "grant", "0")
	_, err = permissions.ParseSet([]byte(`[{"permission":"atta:agents.edit.selected","deny":true}]`))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "No resources", "grant", "0")

	// UnmarshalJSON "resets the receiver to the zero Set before it reads".
	var held permissions.Set
	if err := json.Unmarshal([]byte(`[{"permission":"atta:jobs.retry","deny":true}]`), &held); err != nil || held.Len() != 1 {
		t.Fatalf("UnmarshalJSON of a denial: %v", err)
	}
	if err := json.Unmarshal([]byte(`[{"permission":"atta:jobs.retry","deny":7}]`), &held); err == nil || held.Len() != 0 {
		t.Errorf("a failed decode leaves an empty set: len %d, %v", held.Len(), err)
	}
}

// NewSet "merges entries of the same kind with the same permission text ...: grants with grants and
// denials with denials, and a grant and a denial of one text are both kept"; Grants "the grant before
// the denial"; MarshalJSON "deny written only as true, so a denial is always an object", keys "in the
// order permission, resources, deny", "no whitespace"; "the canonical form is never longer than the
// ParseSet input it came from".
func TestBlindRound3MergeAndCanonicalForm(t *testing.T) {
	s := blindR3Set(t,
		blindR3Deny(t, "atta:agents.edit.selected", "9"),
		blindR3Allow(t, "atta:agents.edit.selected", "7"),
		blindR3Deny(t, "atta:agents.edit.selected", "7"),
		blindR3Allow(t, "atta:agents.edit.selected", "12"),
		blindR3Deny(t, "atta:jobs.retry"),
		blindR3Deny(t, "atta:jobs.retry"),
		blindR3Allow(t, "atta:jobs.retry"),
		blindR3Deny(t, "atta:agents.edit.all"),
	)
	if s.Len() != 5 {
		t.Errorf("Len = %d, want 5", s.Len())
	}
	gs := s.Grants()
	type e struct {
		p    string
		deny bool
		res  []string
	}
	want := []e{
		{"atta:agents.edit.all", true, nil},
		{"atta:agents.edit.selected", false, []string{"12", "7"}},
		{"atta:agents.edit.selected", true, []string{"7", "9"}},
		{"atta:jobs.retry", false, nil},
		{"atta:jobs.retry", true, nil},
	}
	if len(gs) != len(want) {
		t.Fatalf("Grants: %d entries", len(gs))
	}
	for i, w := range want {
		if gs[i].Permission().String() != w.p || gs[i].IsDenial() != w.deny || !slices.Equal(gs[i].Resources(), w.res) {
			t.Errorf("entry %d: %v %v %v, want %+v", i, gs[i].Permission(), gs[i].IsDenial(), gs[i].Resources(), w)
		}
	}
	out, err := s.MarshalJSON()
	wantJSON := `[{"permission":"atta:agents.edit.all","deny":true},` +
		`{"permission":"atta:agents.edit.selected","resources":["12","7"]},` +
		`{"permission":"atta:agents.edit.selected","resources":["7","9"],"deny":true},` +
		`"atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]`
	if err != nil || string(out) != wantJSON {
		t.Errorf("MarshalJSON:\n got %s\nwant %s", out, wantJSON)
	}
	back, err := permissions.ParseSet(out)
	if err != nil {
		t.Fatalf("ParseSet of the canonical form: %v", err)
	}
	again, _ := back.MarshalJSON()
	if !bytes.Equal(again, out) {
		t.Errorf("round trip changed the canonical form: %s", again)
	}
	in := []byte(`[{"permission":"atta:jobs.retry","deny":true},{"permission":"atta:jobs.retry","resources":[],"deny":false}]`)
	if _, err := permissions.ParseSet(in); err == nil {
		t.Errorf("resources [] on a grant that takes none is refused")
	}
	in = []byte(`[{"permission":"atta:jobs.retry","deny":true},{"deny":false,"permission":"atta:jobs.retry"}]`)
	p, err := permissions.ParseSet(in)
	if err != nil {
		t.Fatalf("ParseSet: %v", err)
	}
	if o, _ := p.MarshalJSON(); len(o) > len(in) || string(o) != `["atta:jobs.retry",{"permission":"atta:jobs.retry","deny":true}]` {
		t.Errorf("canonical form %s", o)
	}
}

// Caps: MaxGrants is "how many grants a set document may hold, counted as written, repeats included";
// "a merge that takes one entry over MaxResources distinct resources (ErrInvalidGrant, Too many
// resources)" with "the pair grant, ... the later entry, the one that crossed the cap"; grants and
// denials are merged separately, so each kind has its own list.
func TestBlindRound3DenialCaps(t *testing.T) {
	ids := blindR3Gen(permissions.MaxResources+1, "r")
	p := "atta:agents.edit.selected"
	_, err := permissions.NewSet(blindR3Deny(t, p, ids[:600]...), blindR3Deny(t, p, ids[600:]...))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "1")
	s, err := permissions.NewSet(blindR3Deny(t, p, ids[:600]...), blindR3Deny(t, p, ids[424:1024]...))
	if err != nil || len(s.Denied(p).Resources()) != permissions.MaxResources {
		t.Errorf("denials merging to exactly MaxResources: %v", err)
	}
	s, err = permissions.NewSet(blindR3Allow(t, p, ids[:1024]...), blindR3Deny(t, p, ids[1:1025]...))
	if err != nil || s.Len() != 2 {
		t.Errorf("a grant and a denial of 1024 each are not merged together: %v", err)
	}
	doc := `[{"permission":"` + p + `","resources":` + blindR3JSONList(ids[:600]) + `,"deny":true},` +
		`{"permission":"` + p + `","resources":` + blindR3JSONList(ids[:10]) + `},` +
		`{"permission":"` + p + `","resources":` + blindR3JSONList(ids[600:]) + `,"deny":true}]`
	_, err = permissions.ParseSet([]byte(doc))
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Too many resources", "grant", "2")

	mixed := make([]permissions.Grant, 0, permissions.MaxGrants+1)
	entries := make([]string, 0, permissions.MaxGrants+1)
	for i := range permissions.MaxGrants + 1 {
		if i%2 == 0 {
			mixed = append(mixed, blindR3Deny(t, "atta:jobs.retry"))
			entries = append(entries, `{"permission":"atta:jobs.retry","deny":true}`)
		} else {
			mixed = append(mixed, blindR3Allow(t, "atta:jobs.retry"))
			entries = append(entries, `"atta:jobs.retry"`)
		}
	}
	if s, err := permissions.NewSet(mixed[:permissions.MaxGrants]...); err != nil || s.Len() != 2 {
		t.Errorf("MaxGrants entries with denials: %v", err)
	}
	_, err = permissions.NewSet(mixed...)
	blindR3Fault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
	if _, err := permissions.ParseSet([]byte("[" + strings.Join(entries[:permissions.MaxGrants], ",") + "]")); err != nil {
		t.Errorf("a document of MaxGrants entries with denials: %v", err)
	}
	_, err = permissions.ParseSet([]byte("[" + strings.Join(entries, ",") + "]"))
	blindR3Fault(t, err, permissions.ErrInvalidSet, "reason", "Too many grants")
	_, err = permissions.NewSet(blindR3Deny(t, "atta:jobs.retry"), permissions.Grant{})
	blindR3Fault(t, err, permissions.ErrInvalidGrant, "reason", "Zero grant", "grant", "1")
}

// The table of denials: unscoped "the requirement atta:agents.read"; ...all "the whole permission: the
// requirement of scope all and every requirement of a resource scope, on any resource, owned or not";
// ...selected + IDs "those IDs, under every scope of the permission (listed under another list, owned,
// or reached through all), and the requirement of scope all"; "A denial always wins, over every grant,
// all and ownership included. It denies nothing else: not another action, not another service, and a
// denial of ...all does not touch the permission without a scope."
func TestBlindRound3DenialShapes(t *testing.T) {
	grants := []permissions.Grant{
		blindR3Allow(t, "atta:agents.read"),
		blindR3Allow(t, "atta:agents.read.all"),
		blindR3Allow(t, "atta:agents.read.own"),
		blindR3Allow(t, "atta:agents.read.selected", "12", "7", "8"),
		blindR3Allow(t, "atta:agents.read.teams", "12", "8"),
		blindR3Allow(t, "atta:agents.edit.all"),
		blindR3Allow(t, "x:agents.read.all"),
	}
	type q struct {
		text, id string
		owned    bool
	}
	req := func(c q) permissions.Requirement {
		if c.id == "" {
			return permissions.MustRequire(c.text)
		}
		return blindR3Req(t, c.text, c.id, c.owned)
	}
	all := []q{
		{"atta:agents.read", "", false}, {"atta:agents.read.all", "", false},
		{"atta:agents.read.selected", "12", false}, {"atta:agents.read.selected", "8", false},
		{"atta:agents.read.selected", "12", true}, {"atta:agents.read.own", "12", true},
		{"atta:agents.read.own", "8", true}, {"atta:agents.read.own", "8", false},
		{"atta:agents.read.teams", "12", false}, {"atta:agents.read.teams", "8", false},
		{"atta:agents.edit.selected", "12", false}, {"x:agents.read.selected", "12", false},
	}
	cases := []struct {
		name    string
		denial  permissions.Grant
		refused []q
	}{
		{"unscoped", blindR3Deny(t, "atta:agents.read"), []q{{"atta:agents.read", "", false}}},
		{"all", blindR3Deny(t, "atta:agents.read.all"), []q{
			{"atta:agents.read.all", "", false},
			{"atta:agents.read.selected", "12", false}, {"atta:agents.read.selected", "8", false},
			{"atta:agents.read.selected", "12", true}, {"atta:agents.read.own", "12", true},
			{"atta:agents.read.own", "8", true}, {"atta:agents.read.own", "8", false},
			{"atta:agents.read.teams", "12", false}, {"atta:agents.read.teams", "8", false},
		}},
		{"selected 12", blindR3Deny(t, "atta:agents.read.selected", "12"), []q{
			{"atta:agents.read.all", "", false},
			{"atta:agents.read.selected", "12", false}, {"atta:agents.read.selected", "12", true},
			{"atta:agents.read.own", "12", true}, {"atta:agents.read.teams", "12", false},
		}},
		{"teams 12 (another list name)", blindR3Deny(t, "atta:agents.read.teams", "12"), []q{
			{"atta:agents.read.all", "", false},
			{"atta:agents.read.selected", "12", false}, {"atta:agents.read.selected", "12", true},
			{"atta:agents.read.own", "12", true}, {"atta:agents.read.teams", "12", false},
		}},
	}
	base := blindR3Set(t, grants...)
	for _, c := range all {
		if !permissions.Allows(base, req(c)) {
			t.Fatalf("setup: %+v must be allowed without denials", c)
		}
		if permissions.Denies(base, req(c)) {
			t.Errorf("Denies on a set without denials must be false: %+v", c)
		}
	}
	for _, tc := range cases {
		s := blindR3Set(t, append(slices.Clone(grants), tc.denial)...)
		for _, c := range all {
			wantRefused := slices.Contains(tc.refused, c)
			r := req(c)
			if got := permissions.Allows(s, r); got == wantRefused {
				t.Errorf("%s: Allows(%+v) = %v, want %v", tc.name, c, got, !wantRefused)
			}
			if got := permissions.Denies(s, r); got != wantRefused {
				t.Errorf("%s: Denies(%+v) = %v, want %v", tc.name, c, got, wantRefused)
			}
		}
		// "A denial takes nothing away from the set: the grant it overrides stays in it".
		var kept []permissions.Grant
		for _, g := range s.Grants() {
			if !g.IsDenial() {
				kept = append(kept, g)
			}
		}
		k := blindR3Set(t, kept...)
		a, _ := k.MarshalJSON()
		b, _ := base.MarshalJSON()
		if !bytes.Equal(a, b) {
			t.Errorf("%s: the grants are not kept as they were:\n%s\n%s", tc.name, a, b)
		}
	}
}

// Can: "A denial is honoured as Allows honours it"; a denial of resources refuses "the requirement of
// scope all, which asks for every resource".
func TestBlindRound3CanHonoursDenials(t *testing.T) {
	cases := []struct {
		set  permissions.Set
		text string
		want bool
	}{
		{blindR3Set(t, blindR3Allow(t, "atta:jobs.retry"), blindR3Deny(t, "atta:jobs.retry")), "atta:jobs.retry", false},
		{blindR3Set(t, blindR3Allow(t, "atta:agents.edit.all"), blindR3Deny(t, "atta:agents.edit.all")), "atta:agents.edit.all", false},
		{blindR3Set(t, blindR3Allow(t, "atta:agents.edit.all"), blindR3Deny(t, "atta:agents.edit.selected", "1")), "atta:agents.edit.all", false},
		{blindR3Set(t, blindR3Allow(t, "atta:agents.edit.all"), blindR3Deny(t, "atta:agents.edit")), "atta:agents.edit.all", true},
		{blindR3Set(t, blindR3Allow(t, "atta:agents.edit"), blindR3Deny(t, "atta:agents.edit.all")), "atta:agents.edit", true},
		{blindR3Set(t, blindR3Allow(t, "atta:jobs.retry"), blindR3Deny(t, "atta:jobs.cancel")), "atta:jobs.retry", true},
		{blindR3Set(t, blindR3Allow(t, "atta:jobs.retry"), blindR3Deny(t, "x:jobs.retry")), "atta:jobs.retry", true},
		{blindR3Set(t, blindR3Allow(t, "atta:agents.edit.own"), blindR3Allow(t, "atta:agents.edit.all")), "atta:agents.edit.own", false},
	}
	for i, c := range cases {
		if got := c.set.Can(c.text); got != c.want {
			t.Errorf("case %d: Can(%q) = %v, want %v", i, c.text, got, c.want)
		}
		if c.set.Can(c.text) != permissions.Allows(c.set, permissions.MustRequire(c.text)) {
			t.Errorf("case %d: Can is Allows for a requirement with no resource", i)
		}
	}
}

// Properties over random sets: "Adding a grant never turns an allowed requirement into a refused one,
// and adding a denial never turns a refused one into an allowed one"; "removing the denial gives back
// exactly what was there"; "Owned(true) only adds: it can turn a refusal into an allowance, and only
// through an own grant"; "not saying is not owned: a handler that forgets Owned loses the own grants and
// nothing else".
func TestBlindRound3PropertiesAllows(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 99))
	reqs := blindR3Requirements(t)
	for range 400 {
		entries := blindR3Entries(t, r)
		var grantsOnly, withoutOwn []permissions.Grant
		for _, g := range entries {
			if !g.IsDenial() {
				grantsOnly = append(grantsOnly, g)
				if g.Permission().Scope() != "own" {
					withoutOwn = append(withoutOwn, g)
				}
			} else {
				withoutOwn = append(withoutOwn, g)
			}
		}
		s := blindR3Set(t, entries...)
		g := blindR3Set(t, grantsOnly...)
		noOwn := blindR3Set(t, withoutOwn...)
		extra := blindR3Entries(t, r)
		biggers := make([]permissions.Set, len(extra))
		for i, e := range extra {
			biggers[i] = blindR3With(t, s, e)
		}
		for _, q := range reqs {
			allowed := permissions.Allows(s, q)
			if allowed && !permissions.Allows(g, q) {
				t.Fatalf("a denial turned a refusal into an allowance: %s on %v", blindR2JSON(t, s), q)
			}
			for i, e := range extra {
				bigger := biggers[i]
				if e.IsDenial() && !allowed && permissions.Allows(bigger, q) {
					t.Fatalf("adding a denial allowed %v", q)
				}
				if !e.IsDenial() && allowed && !permissions.Allows(bigger, q) {
					t.Fatalf("adding a grant refused %v", q)
				}
			}
			owned := q.Owned(true)
			if permissions.Allows(s, q) && !permissions.Allows(s, owned) {
				t.Fatalf("Owned(true) took access away: %s on %v", blindR2JSON(t, s), q)
			}
			if permissions.Allows(s, owned) != permissions.Allows(s, q) {
				hasOwn := false
				for _, e := range entries {
					if !e.IsDenial() && e.Permission().Scope() == "own" &&
						e.Permission().Service()+":"+e.Permission().Name() == blindR3Base(q.Permission()) {
						hasOwn = true
					}
				}
				if !hasOwn {
					t.Fatalf("Owned(true) added access with no own grant: %s on %v", blindR2JSON(t, s), q)
				}
			}
			if permissions.Allows(s, q.Owned(false)) != permissions.Allows(noOwn, q.Owned(true)) {
				t.Fatalf("forgetting Owned must lose the own grants and nothing else: %s on %v", blindR2JSON(t, s), q)
			}
		}
	}
}

// Denies "is true exactly when no grant added to the set could make Allows true"; "Wherever Denies is
// true, Allows is false, for the same requirement owned or not"; "For every other requirement of a set
// without denials it is false"; the zero Requirement "on any set, the empty one included".
func TestBlindRound3PropertiesDenies(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 8))
	reqs := blindR3Requirements(t)
	var zero permissions.Requirement
	for range 300 {
		entries := blindR3Entries(t, r)
		s := blindR3Set(t, entries...)
		if !permissions.Denies(s, zero) {
			t.Fatalf("Denies of the zero Requirement must be true")
		}
		hasDenial := slices.ContainsFunc(entries, permissions.Grant.IsDenial)
		for _, q := range reqs {
			d := permissions.Denies(s, q)
			if d && (permissions.Allows(s, q) || permissions.Allows(s, q.Owned(true)) || permissions.Allows(s, q.Owned(false))) {
				t.Fatalf("Denies true but Allows true: %v", q)
			}
			if !hasDenial && d {
				t.Fatalf("Denies true on a set without denials: %s on %v", blindR2JSON(t, s), q)
			}
			base := blindR3Base(q.Permission())
			cands := []permissions.Grant{blindR3Allow(t, base+".all"), blindR3Allow(t, base+".own")}
			if blindR3IsList(q.Permission()) {
				cands = append(cands, blindR3Allow(t, q.Permission(), q.Resource()))
			} else if q.Resource() == "" || strings.HasSuffix(q.Permission(), ".own") {
				cands = append(cands, blindR3Allow(t, q.Permission()))
			}
			some := false
			for _, c := range cands {
				if permissions.Allows(blindR3With(t, s, c), q) {
					some = true
				}
			}
			if d && some {
				t.Fatalf("Denies true but a grant added allows: %s on %v", blindR2JSON(t, s), q)
			}
			if !d && !some {
				t.Fatalf("Denies false but no grant could allow: %s on %v", blindR2JSON(t, s), q)
			}
		}
	}
	for _, s := range []permissions.Set{{}, blindR3Set(t, blindR3Allow(t, "atta:agents.edit.all"))} {
		if !permissions.Denies(s, zero) || !permissions.Denies(s, permissions.MustRequire("atta:agents.edit.selected")) ||
			!permissions.Denies(s, permissions.MustRequire("atta:agents.edit.teams").Owned(true)) {
			t.Errorf("Denies must be true for a requirement nothing can satisfy")
		}
		if permissions.Denies(s, permissions.MustRequire("atta:jobs.retry")) {
			t.Errorf("Denies false on a set without denials")
		}
	}
}

// "Two requirements": "a || lets a grant of the second permission through a denial of the first. Such a
// handler asks Denies of each first"; "a set that denies agent 12 and grants no agent has an empty
// Coverage while the team's coverage would show agent 12. Set.Denied is what a set denies of a
// permission whatever it grants: All, or the sorted IDs."
func TestBlindRound3TwoRequirements(t *testing.T) {
	s := blindR3Set(t,
		blindR3Deny(t, "atta:agents.edit.selected", "12"),
		blindR3Allow(t, "atta:teams.edit.selected", "3"),
	)
	onAgent := blindR3Req(t, "atta:agents.edit.selected", "12", false)
	onTeam := blindR3Req(t, "atta:teams.edit.selected", "3", false)
	if permissions.Allows(s, onAgent) || !permissions.Allows(s, onTeam) {
		t.Fatalf("setup: the || would let it through")
	}
	if !(permissions.Denies(s, onAgent) || permissions.Denies(s, onTeam)) {
		t.Errorf("the documented guard must refuse")
	}
	if permissions.Denies(s, onTeam) {
		t.Errorf("Denies of the team requirement must be false")
	}
	c := s.Coverage("atta:agents.edit.selected")
	if c.Extent() != permissions.ExtentNone || c.Resources() != nil || c.Except() != nil {
		t.Errorf("a set that denies agent 12 and grants no agent has an empty Coverage: %v %v %v", c.Extent(), c.Resources(), c.Except())
	}
	d := s.Denied("atta:agents.edit.selected")
	if d.All() || !slices.Equal(d.Resources(), []string{"12"}) || !d.Covers("12") || d.Covers("3") {
		t.Errorf("Denied: all %v resources %v", d.All(), d.Resources())
	}
	if td := s.Denied("atta:teams.edit.selected"); td.All() || td.Resources() != nil || td.Covers("3") {
		t.Errorf("the team's Denied is nothing: %v %v", td.All(), td.Resources())
	}
}

// Denied: "All is true when it denies the whole permission (a denial of the text without a scope, or of
// scope all) and then Resources is empty; otherwise Resources is every ID the set denies under any list
// name of the permission. A text that is not a valid permission gives All true"; "Its zero value denies
// nothing"; Covers "always when All is true, otherwise when the IDs hold it"; Resources "sorted bytewise,
// as a new copy on every call ... nil when All is true or nothing is denied"; it answers "under any
// scope", "whatever it grants".
func TestBlindRound3Denied(t *testing.T) {
	var zero permissions.Denied
	if zero.All() || zero.Covers("1") || zero.Resources() != nil {
		t.Errorf("the zero Denied denies nothing")
	}
	// The text without a scope and the scoped texts are "different permissions" (Allows: "all never
	// satisfies a requirement without a scope, nor the other way round, since they are different
	// permissions"; "a denial of ...all does not touch the permission without a scope"), so "a denial of
	// the text without a scope" makes Denied of that text All, and a denial of scope all makes Denied of
	// every scoped text All. This is the reading that agrees with Allows; the sentence alone is ambiguous.
	texts := []string{"atta:agents.edit.all", "atta:agents.edit.own", "atta:agents.edit.selected", "atta:agents.edit.teams"}
	lists := blindR3Set(t,
		blindR3Deny(t, "atta:agents.edit.selected", "9", "10"),
		blindR3Deny(t, "atta:agents.edit.teams", "1", "9"),
		blindR3Deny(t, "atta:agents.read.all"),
		blindR3Deny(t, "x:agents.edit.selected", "5"),
		blindR3Allow(t, "atta:agents.edit.all"),
	)
	for _, text := range texts {
		d := lists.Denied(text)
		if d.All() || !slices.Equal(d.Resources(), []string{"1", "10", "9"}) {
			t.Errorf("%s: all %v resources %v", text, d.All(), d.Resources())
		}
		if !d.Covers("10") || d.Covers("5") || d.Covers("") {
			t.Errorf("%s: Covers", text)
		}
		if got := d.Resources(); len(got) > 0 {
			got[0] = "zz"
			if d.Resources()[0] != "1" {
				t.Errorf("%s: Resources is a new copy", text)
			}
		}
	}
	if d := lists.Denied("atta:agents.edit"); d.All() || d.Resources() != nil || d.Covers("9") {
		t.Errorf("the permission without a scope is not denied by list denials: %v %v", d.All(), d.Resources())
	}
	all := blindR3Set(t, blindR3Deny(t, "atta:agents.edit.all"), blindR3Deny(t, "atta:agents.edit.selected", "3"))
	for _, text := range texts {
		d := all.Denied(text)
		if !d.All() || d.Resources() != nil || !d.Covers("anything") || !d.Covers("3") {
			t.Errorf("denial of all, Denied(%s): all %v resources %v", text, d.All(), d.Resources())
		}
	}
	if d := all.Denied("atta:agents.edit"); d.All() {
		t.Errorf("a denial of all does not touch the permission without a scope")
	}
	unscoped := blindR3Set(t, blindR3Deny(t, "atta:agents.edit"), blindR3Deny(t, "atta:agents.edit.selected", "3"))
	if d := unscoped.Denied("atta:agents.edit"); !d.All() || d.Resources() != nil || !d.Covers("x") {
		t.Errorf("a denial of the text without a scope: Denied of that text is All: %v %v", d.All(), d.Resources())
	}
	if d := unscoped.Denied("atta:agents.edit.selected"); d.All() || !slices.Equal(d.Resources(), []string{"3"}) {
		t.Errorf("a denial of the text without a scope does not touch the scoped permission: %v %v", d.All(), d.Resources())
	}
	for _, bad := range []string{"", "atta", "atta:Agents.edit", "atta:agents.edit.*", "all:agents.edit"} {
		d := lists.Denied(bad)
		if !d.All() || !d.Covers("1") {
			t.Errorf("Denied(%q) of a text that is not a permission must be All", bad)
		}
		if !(permissions.Set{}).Denied(bad).All() {
			t.Errorf("Denied(%q) on the empty set must be All", bad)
		}
	}
	if d := (permissions.Set{}).Denied("atta:agents.edit.selected"); d.All() || d.Resources() != nil {
		t.Errorf("the empty set denies nothing")
	}
	if d := lists.Denied("atta:agents.view.selected"); d.All() || d.Resources() != nil {
		t.Errorf("another action is not denied")
	}
	// Whatever it grants: the same answer with and without grants.
	r := rand.New(rand.NewPCG(11, 12))
	for range 300 {
		entries := blindR3Entries(t, r)
		var denials []permissions.Grant
		for _, g := range entries {
			if g.IsDenial() {
				denials = append(denials, g)
			}
		}
		s, only := blindR3Set(t, entries...), blindR3Set(t, denials...)
		for _, text := range append(slices.Clone(texts), "atta:agents.read.selected", "x:agents.edit.own") {
			a, b := s.Denied(text), only.Denied(text)
			if a.All() != b.All() || !slices.Equal(a.Resources(), b.Resources()) {
				t.Fatalf("Denied depends on the grants: %s, %s", blindR2JSON(t, s), text)
			}
			if !slices.IsSorted(a.Resources()) {
				t.Fatalf("Denied resources not sorted")
			}
			// What Denies reports for a resource is in Denied.
			for _, id := range append(slices.Clone(blindR3IDs), blindR3Outside) {
				for _, scope := range []string{".selected", ".teams", ".own"} {
					q := blindR3Req(t, blindR3Base(text)+scope, id, true)
					if permissions.Denies(s, q) && !a.Covers(id) {
						t.Fatalf("Denies(%v) but Denied(%s) does not cover %s: %s", q, text, id, blindR2JSON(t, s))
					}
				}
			}
		}
	}
}

// Coverage's table, row by row, with the nil-ness of Resources ("not nil exactly for the three extents
// with "some" in their name") and Except ("not nil exactly for the three extents with "except""); "L the
// IDs it lists under the asked scope that are not in D (none when the scope is own)"; "D the IDs the set
// denies under any list name"; "A text that is invalid, has no scope or has the scope all covers nothing".
func TestBlindRound3CoverageTable(t *testing.T) {
	A := blindR3Allow(t, "atta:agents.edit.all")
	W := blindR3Deny(t, "atta:agents.edit.all")
	O := blindR3Allow(t, "atta:agents.edit.own")
	L := func(ids ...string) permissions.Grant { return blindR3Allow(t, "atta:agents.edit.selected", ids...) }
	D := func(ids ...string) permissions.Grant { return blindR3Deny(t, "atta:agents.edit.selected", ids...) }
	DT := func(ids ...string) permissions.Grant { return blindR3Deny(t, "atta:agents.edit.teams", ids...) }
	sel, own := "atta:agents.edit.selected", "atta:agents.edit.own"
	cases := []struct {
		name   string
		grants []permissions.Grant
		text   string
		extent permissions.Extent
		res    []string
		except []string
	}{
		{"empty", nil, sel, permissions.ExtentNone, nil, nil},
		{"W beats everything", []permissions.Grant{W, A, O, L("1")}, sel, permissions.ExtentNone, nil, nil},
		{"W asked own", []permissions.Grant{W, O}, own, permissions.ExtentNone, nil, nil},
		{"A", []permissions.Grant{A}, sel, permissions.ExtentAll, nil, nil},
		{"A with L and O", []permissions.Grant{A, O, L("1")}, sel, permissions.ExtentAll, nil, nil},
		{"A, D", []permissions.Grant{A, D("5", "10")}, sel, permissions.ExtentAllExcept, nil, []string{"10", "5"}},
		{"A, D under another list name", []permissions.Grant{A, DT("5")}, sel, permissions.ExtentAllExcept, nil, []string{"5"}},
		{"A asked own", []permissions.Grant{A}, own, permissions.ExtentAll, nil, nil},
		{"O", []permissions.Grant{O}, sel, permissions.ExtentOwn, nil, nil},
		{"O asked own", []permissions.Grant{O}, own, permissions.ExtentOwn, nil, nil},
		{"O, D", []permissions.Grant{O, D("5")}, sel, permissions.ExtentOwnExcept, nil, []string{"5"}},
		{"O, L", []permissions.Grant{O, L("2", "1")}, sel, permissions.ExtentSomeOrOwn, []string{"1", "2"}, nil},
		{"O, L, D", []permissions.Grant{O, L("1", "2"), D("2")}, sel, permissions.ExtentSomeOrOwnExcept, []string{"1"}, []string{"2"}},
		{"O, L all denied", []permissions.Grant{O, L("2"), D("2")}, sel, permissions.ExtentOwnExcept, nil, []string{"2"}},
		{"O, L, asked own", []permissions.Grant{O, L("1")}, own, permissions.ExtentOwn, nil, nil},
		{"O, L, D asked own", []permissions.Grant{O, L("1"), D("3")}, own, permissions.ExtentOwnExcept, nil, []string{"3"}},
		{"O, teams list asked selected", []permissions.Grant{O, blindR3Allow(t, "atta:agents.edit.teams", "3")}, sel, permissions.ExtentOwn, nil, nil},
		{"L", []permissions.Grant{L("10", "9", "1")}, sel, permissions.ExtentSome, []string{"1", "10", "9"}, nil},
		{"L, D", []permissions.Grant{L("1", "2"), D("2", "7")}, sel, permissions.ExtentSome, []string{"1"}, nil},
		{"L, D under teams", []permissions.Grant{L("1", "2"), DT("1")}, sel, permissions.ExtentSome, []string{"2"}, nil},
		{"L all denied", []permissions.Grant{L("2"), D("2")}, sel, permissions.ExtentNone, nil, nil},
		{"L asked own", []permissions.Grant{L("1")}, own, permissions.ExtentNone, nil, nil},
		{"L asked another list", []permissions.Grant{L("1")}, "atta:agents.edit.teams", permissions.ExtentNone, nil, nil},
		{"only D", []permissions.Grant{D("1")}, sel, permissions.ExtentNone, nil, nil},
		{"A of another action", []permissions.Grant{blindR3Allow(t, "atta:agents.read.all"), blindR3Allow(t, "atta:agents.read.own")}, sel, permissions.ExtentNone, nil, nil},
		{"A of another service", []permissions.Grant{blindR3Allow(t, "x:agents.edit.all")}, sel, permissions.ExtentNone, nil, nil},
		{"W of another service", []permissions.Grant{A, blindR3Deny(t, "x:agents.edit.all")}, sel, permissions.ExtentAll, nil, nil},
		{"asked all", []permissions.Grant{A}, "atta:agents.edit.all", permissions.ExtentNone, nil, nil},
		{"asked unscoped", []permissions.Grant{A, blindR3Allow(t, "atta:agents.edit")}, "atta:agents.edit", permissions.ExtentNone, nil, nil},
		{"asked invalid", []permissions.Grant{A}, "atta:agents.edit.Selected", permissions.ExtentNone, nil, nil},
		{"asked empty", []permissions.Grant{A}, "", permissions.ExtentNone, nil, nil},
	}
	for _, c := range cases {
		s := blindR3Set(t, c.grants...)
		cov := s.Coverage(c.text)
		if cov.Extent() != c.extent || !slices.Equal(cov.Resources(), c.res) || !slices.Equal(cov.Except(), c.except) {
			t.Errorf("%s: %v res %v except %v, want %v res %v except %v",
				c.name, cov.Extent(), cov.Resources(), cov.Except(), c.extent, c.res, c.except)
		}
		some := c.extent == permissions.ExtentSome || c.extent == permissions.ExtentSomeOrOwn || c.extent == permissions.ExtentSomeOrOwnExcept
		exc := c.extent == permissions.ExtentOwnExcept || c.extent == permissions.ExtentSomeOrOwnExcept || c.extent == permissions.ExtentAllExcept
		if (cov.Resources() != nil) != some || (cov.Except() != nil) != exc {
			t.Errorf("%s: nil-ness of Resources %v / Except %v", c.name, cov.Resources() == nil, cov.Except() == nil)
		}
		if r := cov.Resources(); r != nil {
			r[0] = "zz"
			if cov.Resources()[0] == "zz" {
				t.Errorf("%s: Resources is a new copy", c.name)
			}
		}
		if e := cov.Except(); e != nil {
			e[0] = "zz"
			if cov.Except()[0] == "zz" {
				t.Errorf("%s: Except is a new copy", c.name)
			}
		}
	}
	var zero permissions.Coverage
	if zero.Extent() != permissions.ExtentNone || zero.Covers("1", true) || zero.Resources() != nil || zero.Except() != nil {
		t.Errorf("the zero Coverage covers nothing")
	}
	if (permissions.Set{}).Coverage("atta:agents.edit.own").Covers("1", true) {
		t.Errorf("the empty set covers nothing")
	}
}

// Extent.String: "none", "some", "all", "own", "some or own", "own except", "some or own except" or "all
// except"; any other value is "none"; its zero value is ExtentNone.
func TestBlindRound3ExtentString(t *testing.T) {
	want := []string{"none", "some", "all", "own", "some or own", "own except", "some or own except", "all except"}
	exts := []permissions.Extent{
		permissions.ExtentNone, permissions.ExtentSome, permissions.ExtentAll, permissions.ExtentOwn,
		permissions.ExtentSomeOrOwn, permissions.ExtentOwnExcept, permissions.ExtentSomeOrOwnExcept, permissions.ExtentAllExcept,
	}
	for i, e := range exts {
		if e != permissions.Extent(i) || e.String() != want[i] {
			t.Errorf("extent %d: %d %q, want %q", i, e, e.String(), want[i])
		}
	}
	var zero permissions.Extent
	if zero != permissions.ExtentNone {
		t.Errorf("the zero Extent is ExtentNone")
	}
	for _, e := range []permissions.Extent{8, 9, 200, 255} {
		if e.String() != "none" {
			t.Errorf("Extent(%d).String() = %q", e, e.String())
		}
	}
}

// Over random sets: "For every resource and ownership, Coverage.Covers is Allows of the requirement of
// the same text"; each extent comes "with the filter a query needs"; "Resources is the listed IDs, never
// one the set denies, and Except the denied IDs, both sorted".
func TestBlindRound3PropertiesCoverage(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 4))
	texts := []string{"atta:agents.edit.selected", "atta:agents.edit.teams", "atta:agents.edit.own", "atta:agents.read.selected", "atta:agents.read.own", "x:agents.edit.selected"}
	seen := map[permissions.Extent]bool{}
	for range 1500 {
		s := blindR3Set(t, blindR3Entries(t, r)...)
		for _, text := range texts {
			c := s.Coverage(text)
			seen[c.Extent()] = true
			d := s.Denied(text)
			for _, id := range c.Resources() {
				if d.Covers(id) {
					t.Fatalf("Resources holds a denied ID %s: %s", id, blindR2JSON(t, s))
				}
			}
			if !slices.IsSorted(c.Resources()) || !slices.IsSorted(c.Except()) {
				t.Fatalf("not sorted")
			}
			if c.Except() != nil && !d.All() && !slices.Equal(c.Except(), d.Resources()) {
				t.Fatalf("Except %v is not the denied IDs %v: %s", c.Except(), d.Resources(), blindR2JSON(t, s))
			}
			for _, id := range append(slices.Clone(blindR3IDs), blindR3Outside) {
				for _, owned := range []bool{false, true} {
					want := permissions.Allows(s, blindR3Req(t, text, id, owned))
					if got := c.Covers(id, owned); got != want {
						t.Fatalf("Covers(%s, %v) = %v, Allows = %v; %s asked %s (%v)", id, owned, got, want, blindR2JSON(t, s), text, c.Extent())
					}
					if got := blindR3Filter(c, id, owned); got != want {
						t.Fatalf("the filter of %v on (%s, %v) = %v, Allows = %v; %s asked %s", c.Extent(), id, owned, got, want, blindR2JSON(t, s), text)
					}
				}
			}
		}
	}
	for e := permissions.ExtentNone; e <= permissions.ExtentAllExcept; e++ {
		if !seen[e] {
			t.Errorf("the random sets never reached %v", e)
		}
	}
}

// Catalog: "own is declared like any other scope"; NewCatalog "a repeat is Repeated scope"; Check's
// reasons on own grants.
func TestBlindRound3CatalogOwn(t *testing.T) {
	c, err := permissions.NewCatalog("atta",
		permissions.Definition{Name: "agents.edit", Description: "Edit", Scopes: []string{"own", "selected"}},
		permissions.Definition{Name: "agents.read", Description: "Read", Scopes: []string{"all", "selected"}},
		permissions.Definition{Name: "jobs.retry", Description: "Retry"},
	)
	if err != nil {
		t.Fatalf("NewCatalog with own: %v", err)
	}
	if !slices.Equal(c.Permissions()[0].Scopes, []string{"own", "selected"}) {
		t.Errorf("Permissions keeps own: %v", c.Permissions()[0].Scopes)
	}
	if err := c.Check(blindR3Allow(t, "atta:agents.edit.own")); err != nil {
		t.Errorf("an own grant on a permission declaring own: %v", err)
	}
	blindR3Fault(t, c.Check(blindR3Allow(t, "atta:agents.read.own")), permissions.ErrNotInCatalog,
		"reason", "Scope not admitted", "permission", "atta:agents.read.own")
	blindR3Fault(t, c.Check(blindR3Allow(t, "atta:jobs.retry.own")), permissions.ErrNotInCatalog,
		"reason", "Scope not allowed", "permission", "atta:jobs.retry.own")
	blindR3Fault(t, c.Check(blindR3Allow(t, "atta:agents.edit.all")), permissions.ErrNotInCatalog, "reason", "Scope not admitted")
	_, err = permissions.NewCatalog("atta", permissions.Definition{Name: "agents.edit", Description: "Edit", Scopes: []string{"own", "own"}})
	blindR3Fault(t, err, permissions.ErrInvalidCatalog, "reason", "Repeated scope", "field", "scopes", "index", "0")
	pc, err := permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"agents.edit","description":"Edit","scopes":["own"]}]}`))
	if err != nil || pc.Check(blindR3Allow(t, "atta:agents.edit.own")) != nil {
		t.Errorf("ParseCatalog with own: %v", err)
	}
	blindR3Fault(t, pc.Check(blindR3Allow(t, "atta:agents.edit.selected", "1")), permissions.ErrNotInCatalog, "reason", "Scope not admitted")
	_, err = permissions.ParseCatalog([]byte(`{"service":"atta","permissions":[{"name":"agents.edit","description":"Edit","scopes":["own"],"deny":true}]}`))
	blindR3Fault(t, err, permissions.ErrInvalidCatalog, "reason", "Malformed JSON")
}

// Check: "A denial is held to the rules of the grant of the same text, with one exception: the denial
// of scope all needs the permission to declare scopes, not to declare all"; the worked cases "For a
// permission declared with scopes own and selected, the denial of ...all is admitted, the denial of
// ...selected with resources is admitted, the denial of ...teams is Scope not admitted; on a permission
// declared without scopes it is Scope not allowed, as the grant is; and a denial of a name the catalog
// does not declare is Unknown permission"; the zero Catalog "refuses every grant".
func TestBlindRound3CatalogCheckDenials(t *testing.T) {
	c, err := permissions.NewCatalog("atta",
		permissions.Definition{Name: "agents.edit", Description: "Edit", Scopes: []string{"own", "selected"}},
		permissions.Definition{Name: "agents.read", Description: "Read", Scopes: []string{"all"}},
		permissions.Definition{Name: "jobs.retry", Description: "Retry"},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, ok := range []permissions.Grant{
		blindR3Deny(t, "atta:agents.edit.all"),
		blindR3Deny(t, "atta:agents.edit.selected", "1", "2"),
		blindR3Deny(t, "atta:agents.read.all"),
		blindR3Deny(t, "atta:jobs.retry"),
	} {
		if err := c.Check(ok); err != nil {
			t.Errorf("Check(%v): %v", ok, err)
		}
	}
	bad := []struct {
		g      permissions.Grant
		reason string
	}{
		{blindR3Deny(t, "atta:agents.edit.teams", "1"), "Scope not admitted"},
		{blindR3Deny(t, "atta:agents.read.selected", "1"), "Scope not admitted"},
		{blindR3Deny(t, "atta:jobs.retry.all"), "Scope not allowed"},
		{blindR3Deny(t, "atta:jobs.retry.selected", "1"), "Scope not allowed"},
		{blindR3Deny(t, "atta:agents.edit"), "Scope required"},
		{blindR3Deny(t, "atta:agnets.edit.all"), "Unknown permission"},
		{blindR3Deny(t, "atta:agents.delete"), "Unknown permission"},
		{blindR3Deny(t, "x:agents.edit.all"), "Other service"},
	}
	for _, b := range bad {
		blindR3Fault(t, c.Check(b.g), permissions.ErrNotInCatalog, "reason", b.reason, "permission", b.g.Permission().String())
	}
	// The exception is the denial's only: the grant of ...all stays refused.
	blindR3Fault(t, c.Check(blindR3Allow(t, "atta:agents.edit.all")), permissions.ErrNotInCatalog, "reason", "Scope not admitted")
	var zero permissions.Catalog
	blindR3Fault(t, zero.Check(blindR3Deny(t, "atta:jobs.retry")), permissions.ErrInvalidCatalog,
		"reason", "Zero catalog", "permission", blindAbsent, "field", blindAbsent)

	// CheckSet "checks the grants and the denials of the catalog's own service, in canonical order, and
	// returns the first failure as Check gives it (its pair permission names the entry)".
	good := blindR3Set(t, blindR3Deny(t, "atta:agents.edit.all"), blindR3Allow(t, "atta:agents.edit.own"),
		blindR3Deny(t, "x:whatever.thing.all"), blindR3Deny(t, "atta:agents.edit.selected", "4"))
	if err := c.CheckSet(good); err != nil {
		t.Errorf("CheckSet of admitted denials: %v", err)
	}
	two := blindR3Set(t, blindR3Allow(t, "atta:jobs.retry.all"), blindR3Deny(t, "atta:agents.edit.teams", "1"))
	blindR3Fault(t, c.CheckSet(two), permissions.ErrNotInCatalog, "reason", "Scope not admitted", "permission", "atta:agents.edit.teams")
	gd := blindR3Set(t, blindR3Deny(t, "atta:agents.edit"), blindR3Allow(t, "atta:agents.edit"))
	blindR3Fault(t, c.CheckSet(gd), permissions.ErrNotInCatalog, "reason", "Scope required", "permission", "atta:agents.edit")
	blindR3Fault(t, zero.CheckSet(good), permissions.ErrInvalidCatalog, "reason", "Zero catalog")
}

// Admit: "Admit keeps every denial of the catalog's service, declared or not, and never lists one as
// refused"; "An entry of another service is in neither result"; "A grant Check accepts is in admitted
// with its resources; any other grant is one Refused, so refused is in canonical order and nil when
// there is none"; "admitted never allows what s does not, and denies, for the catalog's service,
// exactly what s denies"; "when it is nil, Admit refuses nothing, and the grants Admit refuses are
// exactly the grants Check refuses"; on the zero Catalog "admitted is the zero Set and refused nil".
func TestBlindRound3Admit(t *testing.T) {
	c, err := permissions.NewCatalog("atta",
		permissions.Definition{Name: "agents.edit", Description: "Edit", Scopes: []string{"all", "own", "selected"}},
		permissions.Definition{Name: "agents.read", Description: "Read", Scopes: []string{"selected"}},
	)
	if err != nil {
		t.Fatal(err)
	}
	s := blindR3Set(t,
		blindR3Allow(t, "atta:agents.edit.own"),
		blindR3Allow(t, "atta:agents.edit.teams", "1"),
		blindR3Deny(t, "atta:agents.edit.teams", "2"),
		blindR3Deny(t, "atta:agnets.edit.all"),
		blindR3Deny(t, "x:agents.edit.all"),
		blindR3Allow(t, "x:agents.edit.all"),
		blindR3Allow(t, "atta:agents.read.own"),
	)
	adm, refused, err := c.Admit(s)
	if err != nil {
		t.Fatal(err)
	}
	want := []permissions.Refused{{Permission: "atta:agents.edit.teams", Reason: "Scope not admitted"}, {Permission: "atta:agents.read.own", Reason: "Scope not admitted"}}
	if !slices.Equal(refused, want) {
		t.Errorf("refused %v, want %v", refused, want)
	}
	out, _ := adm.MarshalJSON()
	wantJSON := `["atta:agents.edit.own",{"permission":"atta:agents.edit.teams","resources":["2"],"deny":true},` +
		`{"permission":"atta:agnets.edit.all","deny":true}]`
	if string(out) != wantJSON {
		t.Errorf("admitted:\n got %s\nwant %s", out, wantJSON)
	}
	if !permissions.Denies(adm, blindR3Req(t, "atta:agents.edit.own", "2", true)) {
		t.Errorf("an undeclared denial is kept and still denies")
	}
	if permissions.Allows(adm, blindR3Req(t, "atta:agents.read.selected", "1", true)) {
		t.Errorf("a refused own grant must not answer")
	}

	_, refused, _ = c.Admit(blindR3Set(t, blindR3Allow(t, "atta:agents.edit.own"), blindR3Deny(t, "atta:agents.read.teams", "1")))
	if refused != nil {
		t.Errorf("refused must be nil when there is none, even with a denial Check refuses: %v", refused)
	}
	var zero permissions.Catalog
	za, zr, err := zero.Admit(s)
	blindR3Fault(t, err, permissions.ErrInvalidCatalog, "reason", "Zero catalog", "field", blindAbsent)
	if za.Len() != 0 || zr != nil {
		t.Errorf("the zero Catalog's Admit: len %d refused %v", za.Len(), zr)
	}

	r := rand.New(rand.NewPCG(31, 7))
	reqs := blindR3Requirements(t)
	for range 300 {
		s := blindR3Set(t, blindR3Entries(t, r)...)
		adm, refused, err := c.Admit(s)
		if err != nil {
			t.Fatal(err)
		}
		var wantAdm []permissions.Grant
		var wantRef []permissions.Refused
		for _, g := range s.Grants() {
			if g.Permission().Service() != "atta" {
				continue
			}
			if g.IsDenial() {
				wantAdm = append(wantAdm, g)
				continue
			}
			if err := c.Check(g); err != nil {
				reason, _ := blindPairValue(err, "reason")
				wantRef = append(wantRef, permissions.Refused{Permission: g.Permission().String(), Reason: reason})
			} else {
				wantAdm = append(wantAdm, g)
			}
		}
		a, _ := adm.MarshalJSON()
		b, _ := blindR3Set(t, wantAdm...).MarshalJSON()
		if !bytes.Equal(a, b) {
			t.Fatalf("admitted %s, want %s (from %s)", a, b, blindR2JSON(t, s))
		}
		if !slices.Equal(refused, wantRef) {
			t.Fatalf("refused %v, want %v (from %s)", refused, wantRef, blindR2JSON(t, s))
		}
		if c.CheckSet(s) == nil && refused != nil {
			t.Fatalf("CheckSet nil but Admit refused")
		}
		for _, q := range reqs {
			if permissions.Allows(adm, q) && !permissions.Allows(s, q) {
				t.Fatalf("admitted allows what s does not: %v", q)
			}
			if strings.HasPrefix(q.Permission(), "atta:") && permissions.Denies(adm, q) != permissions.Denies(s, q) {
				t.Fatalf("admitted denies differently from s: %v", q)
			}
		}
	}
}

// Printing: "Set, Grant, Requirement, Coverage and Denied print how many resources they hold, never
// which, through every fmt verb that reaches their Format method and through log/slog"; Coverage
// "writes ... its extent and how many resources it lists"; Denied "all, how many IDs it holds, or none".
func TestBlindRound3Printing(t *testing.T) {
	id1, id2 := blindToken+"Alpha", blindToken+"Beta"
	sel := "atta:agents.edit.selected"
	s := blindR3Set(t,
		blindR3Allow(t, "atta:agents.edit.own"),
		blindR3Allow(t, sel, id1),
		blindR3Deny(t, sel, id2),
		blindR3Deny(t, "atta:agents.edit.teams", id1),
	)
	covers := map[string]permissions.Coverage{}
	for _, gs := range [][]permissions.Grant{
		{blindR3Allow(t, sel, id1)},
		{blindR3Allow(t, "atta:agents.edit.all")},
		{blindR3Allow(t, "atta:agents.edit.own")},
		{blindR3Allow(t, "atta:agents.edit.own"), blindR3Allow(t, sel, id1)},
		{blindR3Allow(t, "atta:agents.edit.own"), blindR3Deny(t, sel, id2)},
		{blindR3Allow(t, "atta:agents.edit.own"), blindR3Allow(t, sel, id1), blindR3Deny(t, sel, id2)},
		{blindR3Allow(t, "atta:agents.edit.all"), blindR3Deny(t, sel, id1, id2)},
	} {
		c := blindR3Set(t, gs...).Coverage(sel)
		covers[c.Extent().String()] = c
	}
	if len(covers) != 7 {
		t.Fatalf("setup: %d extents", len(covers))
	}
	denieds := map[string]permissions.Denied{
		"ids":  s.Denied(sel),
		"all":  blindR3Set(t, blindR3Deny(t, "atta:agents.edit.all")).Denied(sel),
		"none": (permissions.Set{}).Denied(sel),
	}
	values := map[string]any{
		"set":         s,
		"denial":      blindR3Deny(t, sel, id1, id2),
		"owned":       blindR3Req(t, "atta:agents.edit.own", id1, true),
		"ownedSelect": blindR3Req(t, sel, id2, true),
	}
	for k, c := range covers {
		values["coverage "+k] = c
	}
	for k, d := range denieds {
		values["denied "+k] = d
	}
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%t", "%12v", "%-30s", "%#q"}
	for name, v := range values {
		for _, verb := range verbs {
			out := fmt.Sprintf(verb, v)
			low := strings.ToLower(out)
			if strings.Contains(out, blindToken) || strings.Contains(low, fmt.Sprintf("%x", blindToken)) {
				t.Errorf("%s with %s leaks an ID: %s", name, verb, out)
			}
			if strings.TrimSpace(out) == "" {
				t.Errorf("%s with %s prints nothing", name, verb)
			}
		}
		for _, out := range []string{fmt.Sprint(v), fmt.Sprintln(v), fmt.Sprint([]any{v}), fmt.Sprintf("%v", struct{ V any }{v})} {
			if strings.Contains(out, blindToken) {
				t.Errorf("%s leaks an ID: %s", name, out)
			}
		}
		var text, js bytes.Buffer
		slog.New(slog.NewTextHandler(&text, nil)).Info("m", "v", v)
		slog.New(slog.NewJSONHandler(&js, nil)).Info("m", "v", v)
		if strings.Contains(text.String(), blindToken) || strings.Contains(js.String(), blindToken) {
			t.Errorf("%s leaks an ID through slog: %s %s", name, text.String(), js.String())
		}
	}
	for k, c := range covers {
		if out := fmt.Sprintf("%v", c); !strings.Contains(out, k) {
			t.Errorf("a coverage's text names its extent %q: %s", k, out)
		}
	}
	if out := fmt.Sprintf("%v", denieds["all"]); !strings.Contains(out, "all") {
		t.Errorf("a Denied of the whole permission prints all: %s", out)
	}
	if out := fmt.Sprintf("%v", denieds["none"]); !strings.Contains(out, "none") {
		t.Errorf("a Denied of nothing prints none: %s", out)
	}
	if a, b := fmt.Sprint(denieds["ids"]), fmt.Sprint(denieds["none"]); a == b {
		t.Errorf("a Denied of IDs prints like one of nothing: %s", a)
	}
	if fmt.Sprint(covers["own"].LogValue()) != fmt.Sprint(covers["own"]) || fmt.Sprint(denieds["ids"].LogValue()) != fmt.Sprint(denieds["ids"]) {
		t.Errorf("LogValue is the text")
	}
}

// "Allows is at most four map lookups and two binary searches, and allocates nothing"; Denies "allocates
// nothing"; Coverage.Covers and Denied.Covers allocate nothing; Can "allocates nothing".
func TestBlindRound3NoAllocations(t *testing.T) {
	s := blindR3Set(t,
		blindR3Allow(t, "atta:agents.edit.own"),
		blindR3Allow(t, "atta:agents.edit.selected", blindR3Gen(200, "r")...),
		blindR3Deny(t, "atta:agents.edit.teams", blindR3Gen(300, "r")...),
		blindR3Deny(t, "atta:agents.read.all"),
		blindR3Allow(t, "atta:jobs.retry"),
		blindR3Deny(t, "atta:jobs.retry"),
	)
	reqs := []permissions.Requirement{
		blindR3Req(t, "atta:agents.edit.selected", "r150", true),
		blindR3Req(t, "atta:agents.edit.selected", "r250", false),
		blindR3Req(t, "atta:agents.edit.own", "r9", true),
		blindR3Req(t, "atta:agents.read.selected", "r9", true),
		permissions.MustRequire("atta:agents.edit.all"),
		{},
	}
	c := s.Coverage("atta:agents.edit.selected")
	d := s.Denied("atta:agents.edit.selected")
	for i, q := range reqs {
		if n := testing.AllocsPerRun(100, func() { _ = permissions.Allows(s, q) }); n != 0 {
			t.Errorf("req %d: Allows allocates %v", i, n)
		}
		if n := testing.AllocsPerRun(100, func() { _ = permissions.Denies(s, q) }); n != 0 {
			t.Errorf("req %d: Denies allocates %v", i, n)
		}
	}
	if n := testing.AllocsPerRun(100, func() { _ = c.Covers("r150", true) }); n != 0 {
		t.Errorf("Coverage.Covers allocates %v", n)
	}
	if n := testing.AllocsPerRun(100, func() { _ = d.Covers("r150") }); n != 0 {
		t.Errorf("Denied.Covers allocates %v", n)
	}
	if n := testing.AllocsPerRun(100, func() { _ = s.Can("atta:jobs.retry") }); n != 0 {
		t.Errorf("Can allocates %v", n)
	}
}

// NewSet: "an entry that adds no resource allocates nothing, and a list grows by being copied once into
// room for twice its length"; "a thousand copies of one grant allocate what two do"; "A Grant, and a Set
// that is finished, are never written to".
func TestBlindRound3BuildCosts(t *testing.T) {
	for _, g := range []permissions.Grant{
		blindR3Allow(t, "atta:agents.edit.selected", "1", "2", "3"),
		blindR3Deny(t, "atta:agents.edit.selected", "1", "2", "3"),
		blindR3Deny(t, "atta:jobs.retry"),
	} {
		two, thousand := blindRepeatGrant(g, 2), blindRepeatGrant(g, 1000)
		a2, b2 := blindR3Alloc(50, func() { _, _ = permissions.NewSet(two...) })
		a1000, b1000 := blindR3Alloc(50, func() { _, _ = permissions.NewSet(thousand...) })
		// Allocations per call are whole numbers; a fraction is the runtime's (one stray 16-byte
		// allocation in 50 runs on CI's Linux), so the margin is under one allocation per call.
		if a1000 >= a2+1 || b1000 > b2*1.1+64 {
			t.Errorf("%v: a thousand copies allocate %v times, %v bytes; two copies %v times, %v bytes", g, a1000, b1000, a2, b2)
		}
	}
	both := make([]permissions.Grant, 0, 1000)
	for i := range 1000 {
		if i%2 == 0 {
			both = append(both, blindR3Allow(t, "atta:agents.edit.selected", "1"))
		} else {
			both = append(both, blindR3Deny(t, "atta:agents.edit.selected", "1"))
		}
	}
	a2, b2 := blindR3Alloc(50, func() { _, _ = permissions.NewSet(both[:2]...) })
	a1000, b1000 := blindR3Alloc(50, func() { _, _ = permissions.NewSet(both...) })
	if a1000 >= a2+1 || b1000 > b2*1.1+64 {
		t.Errorf("a thousand alternating copies: %v times %v bytes; two: %v times %v bytes", a1000, b1000, a2, b2)
	}
	for _, deny := range []bool{false, true} {
		singles := make([]permissions.Grant, 0, permissions.MaxResources)
		for _, id := range blindR3Gen(permissions.MaxResources, "r") {
			if deny {
				singles = append(singles, blindR3Deny(t, "atta:agents.edit.selected", id))
			} else {
				singles = append(singles, blindR3Allow(t, "atta:agents.edit.selected", id))
			}
		}
		n, _ := blindR3Alloc(20, func() { _, _ = permissions.NewSet(singles...) })
		if n > 40 {
			t.Errorf("deny %v: merging 1024 single-ID entries allocates %v times; a list that doubles needs about 11", deny, n)
		}
	}

	// Never written to: a list grown with spare room, shared through Grants, must not be appended into.
	p := "atta:agents.edit.selected"
	for _, deny := range []bool{false, true} {
		mk := func(ids ...string) permissions.Grant {
			if deny {
				return blindR3Deny(t, p, ids...)
			}
			return blindR3Allow(t, p, ids...)
		}
		g1, g2 := mk("1"), mk("2")
		s1 := blindR3Set(t, g1, g2, mk("3"))
		if !slices.Equal(g1.Resources(), []string{"1"}) || !slices.Equal(g2.Resources(), []string{"2"}) {
			t.Errorf("deny %v: NewSet wrote to the grants it merged", deny)
		}
		base := s1.Grants()[0]
		s2 := blindR3Set(t, base, mk("4"))
		s3 := blindR3Set(t, base, mk("5"))
		check := func(s permissions.Set, want []string) {
			t.Helper()
			var got []string
			for _, g := range s.Grants() {
				got = append(got, g.Resources()...)
			}
			if !slices.Equal(got, want) {
				t.Errorf("deny %v: a set changed after it was finished: %v, want %v", deny, got, want)
			}
		}
		check(s1, []string{"1", "2", "3"})
		check(s2, []string{"1", "2", "3", "4"})
		check(s3, []string{"1", "2", "3", "5"})
		if !slices.Equal(base.Resources(), []string{"1", "2", "3"}) {
			t.Errorf("deny %v: a grant from Grants was written to: %v", deny, base.Resources())
		}
	}
}

// ParseSet: "a valid document of MaxDocumentBytes allocates up to about twenty times its size in all
// ... and repeated grants add nothing to it, nor do denials".
func TestBlindRound3ParseCosts(t *testing.T) {
	build := func(entry func(i int) string) []byte {
		var b bytes.Buffer
		b.WriteByte('[')
		for i := 0; i < permissions.MaxGrants; i++ {
			e := entry(i)
			if b.Len()+len(e)+2 > permissions.MaxDocumentBytes {
				break
			}
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(e)
		}
		b.WriteByte(']')
		return b.Bytes()
	}
	decimal := make([]string, permissions.MaxResources)
	for i := range decimal {
		decimal[i] = fmt.Sprint(1_100_000_000_000_000_000 + i*7919)
	}
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"
	oneByte := make([]string, permissions.MaxResources)
	for i := range oneByte {
		oneByte[i] = string(chars[i%len(chars)])
	}
	docs := map[string][]byte{
		"denials of decimal IDs": build(func(i int) string {
			return fmt.Sprintf(`{"permission":"atta:d%d.edit.selected","resources":%s,"deny":true}`, i, blindR3JSONList(decimal))
		}),
		"denials of one-byte IDs": build(func(i int) string {
			return fmt.Sprintf(`{"permission":"atta:d%d.edit.selected","resources":%s,"deny":true}`, i, blindR3JSONList(oneByte))
		}),
		"grants and denials of one text": build(func(i int) string {
			return fmt.Sprintf(`{"permission":"atta:d.edit.selected","resources":%s,"deny":%v}`, blindR3JSONList(decimal), i%2 == 0)
		}),
		"repeated one-byte grants": build(func(int) string {
			return `{"permission":"atta:d.edit.selected","resources":` + blindR3JSONList(oneByte) + `}`
		}),
	}
	for name, doc := range docs {
		if len(doc) > permissions.MaxDocumentBytes || len(doc) < permissions.MaxDocumentBytes*9/10 {
			t.Fatalf("%s: setup size %d", name, len(doc))
		}
		if _, err := permissions.ParseSet(doc); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		_, b := blindR3Alloc(3, func() { _, _ = permissions.ParseSet(doc) })
		if ratio := b / float64(len(doc)); ratio > 21 {
			t.Errorf("%s: ParseSet allocates %.1f times the document's size", name, ratio)
		}
	}
}

// "It is immutable and safe for concurrent use": every reader of a set with denials and own, at once,
// answers as it does alone.
func TestBlindRound3Concurrency(t *testing.T) {
	c, err := permissions.NewCatalog("atta", permissions.Definition{Name: "agents.edit", Description: "Edit", Scopes: []string{"all", "own", "selected"}})
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(1, 2))
	var entries []permissions.Grant
	for len(entries) < 6 {
		entries = append(entries, blindR3Entries(t, r)...)
	}
	s := blindR3Set(t, entries...)
	reqs := blindR3Requirements(t)
	wantAllows := make([]bool, len(reqs))
	wantDenies := make([]bool, len(reqs))
	for i, q := range reqs {
		wantAllows[i], wantDenies[i] = permissions.Allows(s, q), permissions.Denies(s, q)
	}
	wantCov := fmt.Sprint(s.Coverage("atta:agents.edit.selected").Extent(), s.Coverage("atta:agents.edit.selected").Resources())
	wantDen := fmt.Sprint(s.Denied("atta:agents.edit.own").Resources())
	wantJSON, _ := s.MarshalJSON()
	adm0, _, _ := c.Admit(s)
	wantAdm, _ := adm0.MarshalJSON()
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for w := range 8 {
		wg.Go(func() {
			for n := range 200 {
				i := (n + w) % len(reqs)
				if permissions.Allows(s, reqs[i]) != wantAllows[i] || permissions.Denies(s, reqs[i]) != wantDenies[i] {
					errs <- "Allows or Denies changed"
					return
				}
				cv := s.Coverage("atta:agents.edit.selected")
				if fmt.Sprint(cv.Extent(), cv.Resources()) != wantCov || fmt.Sprint(s.Denied("atta:agents.edit.own").Resources()) != wantDen {
					errs <- "Coverage or Denied changed"
					return
				}
				if j, _ := s.MarshalJSON(); !bytes.Equal(j, wantJSON) {
					errs <- "MarshalJSON changed"
					return
				}
				adm, _, _ := c.Admit(s)
				if j, _ := adm.MarshalJSON(); !bytes.Equal(j, wantAdm) {
					errs <- "Admit changed"
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
