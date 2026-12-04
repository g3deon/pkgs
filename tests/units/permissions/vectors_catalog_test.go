package permissions_test

import (
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

func TestVectors_Catalog(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "catalog") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			got, err := permissions.ParseCatalog(v.document(t))
			if !v.Valid {
				wantFault(t, err, codeNamed(t, v.Error), v.Reason, v.wantPairs())
				return
			}
			if err != nil {
				t.Fatalf("ParseCatalog error = %v", err)
			}
			if got.Service() == "" || len(got.Permissions()) == 0 {
				t.Errorf("catalog = %q with %d permissions, want a service and permissions", got.Service(), len(got.Permissions()))
			}
		})
	}
}

func TestVectors_Check(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "check") {
		c, err := permissions.ParseCatalog(v.Catalog)
		if err != nil {
			t.Fatalf("vector %d: ParseCatalog error = %v", i, err)
		}
		if len(v.Cases) == 0 {
			t.Fatalf("vector %d has no cases", i)
		}
		for j, tc := range v.Cases {
			t.Run(strconv.Itoa(i)+"_"+strconv.Itoa(j), func(t *testing.T) {
				t.Parallel()
				set := setOfVector(t, append(append([]byte("["), tc.Grant...), ']'))
				grants := set.Grants()
				if len(grants) != 1 {
					t.Fatalf("grant vector gave %d grants", len(grants))
				}
				err := c.Check(grants[0])
				if tc.Valid {
					if err != nil {
						t.Errorf("Check(%s) error = %v", tc.Grant, err)
					}
					return
				}
				// The fault names the grant's permission, and has no locating pair of a set or catalog.
				pairs := map[string]string{"permission": grants[0].Permission().String(), "grant": "-", "field": "-", "index": "-"}
				wantFault(t, err, codeNamed(t, tc.Error), tc.Reason, pairs)
			})
		}
	}
}

func TestVectors_CheckSet(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "check_set") {
		c, err := permissions.ParseCatalog(v.Catalog)
		if err != nil {
			t.Fatalf("vector %d: ParseCatalog error = %v", i, err)
		}
		if len(v.Cases) == 0 {
			t.Fatalf("vector %d has no cases", i)
		}
		for j, tc := range v.Cases {
			t.Run(strconv.Itoa(i)+"_"+strconv.Itoa(j), func(t *testing.T) {
				t.Parallel()
				err := c.CheckSet(setOfVector(t, tc.Granted))
				if tc.Valid {
					if err != nil {
						t.Errorf("CheckSet(%s) error = %v", tc.Granted, err)
					}
					return
				}
				wantFault(t, err, codeNamed(t, tc.Error), tc.Reason,
					map[string]string{"permission": tc.Permission, "grant": "-", "field": "-", "index": "-"})
			})
		}
	}
}

// TestVectors_Admit runs the 'admit' group: the canonical JSON of what Catalog.Admit admits and the
// grants it refuses, in canonical order, each with Check's reason. An empty 'refused' means nil.
func TestVectors_Admit(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "admit") {
		c, err := permissions.ParseCatalog(v.Catalog)
		if err != nil {
			t.Fatalf("vector %d: ParseCatalog error = %v", i, err)
		}
		if len(v.Cases) == 0 {
			t.Fatalf("vector %d has no cases", i)
		}
		for j, tc := range v.Cases {
			t.Run(strconv.Itoa(i)+"_"+strconv.Itoa(j), func(t *testing.T) {
				t.Parallel()
				if tc.Admitted == nil {
					t.Fatal("the case has no 'admitted'")
				}
				admitted, refused, err := c.Admit(setOfVector(t, tc.Granted))
				if err != nil {
					t.Fatalf("Admit error = %v", err)
				}
				got, err := json.Marshal(admitted)
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != *tc.Admitted {
					t.Errorf("admitted = %s, want %s", got, *tc.Admitted)
				}
				var want []permissions.Refused
				for _, r := range tc.Refused {
					want = append(want, permissions.Refused{Permission: r.Permission, Reason: r.Reason})
				}
				if !reflect.DeepEqual(refused, want) {
					t.Errorf("refused = %+v, want %+v", refused, want)
				}
			})
		}
	}
}

func TestVectors_CapsCatalog(t *testing.T) {
	t.Parallel()
	ran := 0
	for i, v := range vectorGroup(t, "caps") {
		if v.Kind != "catalog_permissions" {
			continue
		}
		ran++
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			var b strings.Builder
			b.WriteString(`{"service":"atta","permissions":[`)
			for n := 0; n < v.Count; n++ {
				if n > 0 {
					b.WriteByte(',')
				}
				b.WriteString(`{"name":"d.p` + strconv.Itoa(n) + `","description":"x"}`)
			}
			b.WriteString(`]}`)
			_, err := permissions.ParseCatalog([]byte(b.String()))
			if v.Valid {
				if err != nil {
					t.Fatalf("ParseCatalog error = %v", err)
				}
				return
			}
			wantFault(t, err, codeNamed(t, v.Error), v.Reason, v.wantPairs())
		})
	}
	if ran == 0 {
		t.Fatal("no catalog_permissions vector ran")
	}
}

// TestVectors_EveryGroupHasARunner fails when vectors.json gains a group this suite does not run, so
// a new group cannot be silently skipped.
func TestVectors_EveryGroupHasARunner(t *testing.T) {
	t.Parallel()
	covered := map[string]bool{
		"version": true, "notes": true,
		"permission": true, "grant": true, "set": true, "requirement": true, "allows": true,
		"resources": true, "catalog": true, "check": true, "check_set": true, "caps": true,
		"admit": true, "denies": true, "coverage": true, "denied": true,
	}
	var missing []string
	for name := range loadVectors(t) {
		if !covered[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("vectors.json groups with no runner: %v", missing)
	}
	// Every kind of caps vector has a generator.
	kinds := map[string]bool{
		"grants": true, "resources": true, "merged_resources": true, "bytes": true, "catalog_permissions": true,
		"repeated_grants": true, "repeated_resources": true, "grants_after_bad": true,
		"resources_after_bad": true, "grants_then_number": true, "bytes_unclosed": true,
		"resources_bad_text": true, "resources_scope_all": true,
		"denied_resources": true, "merged_denied_resources": true, "grant_and_denial": true,
		"grants_and_denials": true, "repeated_denials": true, "denied_scopes": true,
		"own_denied_resources": true, "resources_scope_own": true, "denied_resources_bad_deny": true,
	}
	var caps []vector
	var raw json.RawMessage = loadVectors(t)["caps"]
	if err := json.Unmarshal(raw, &caps); err != nil {
		t.Fatal(err)
	}
	for _, v := range caps {
		if !kinds[v.Kind] {
			t.Errorf("caps kind %q has no generator", v.Kind)
		}
	}
}
