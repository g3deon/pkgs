package permissions_test

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// wantPairs is the exact set of locating pairs a vector names: the pair is there with its value, or
// it is absent, because the design says when each one appears.
func (v vector) wantPairs() map[string]string {
	pairs := map[string]string{"grant": "-", "resourceIndex": "-", "field": "-", "index": "-"}
	if v.Grant != nil {
		pairs["grant"] = strconv.Itoa(*v.Grant)
	}
	if v.ResourceIdx != nil {
		pairs["resourceIndex"] = strconv.Itoa(*v.ResourceIdx)
	}
	if v.Field != "" {
		pairs["field"] = v.Field
	}
	if v.Index != nil {
		pairs["index"] = strconv.Itoa(*v.Index)
	}
	return pairs
}

// checkSetOutcome runs ParseSet on doc and compares it with the vector's outcome.
func checkSetOutcome(t *testing.T, v vector, doc []byte) {
	t.Helper()
	set, err := permissions.ParseSet(doc)
	if !v.Valid {
		wantFault(t, err, codeNamed(t, v.Error), v.Reason, v.wantPairs())
		if set.Len() != 0 {
			t.Errorf("ParseSet returned %d grants with an error, want the zero Set", set.Len())
		}
		return
	}
	if err != nil {
		t.Fatalf("ParseSet error = %v", err)
	}
	if v.Canonical == nil {
		return
	}
	got, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != *v.Canonical {
		t.Errorf("canonical = %s, want %s", got, *v.Canonical)
	}
	// The canonical form is read back to itself.
	again, err := permissions.ParseSet(got)
	if err != nil {
		t.Fatalf("ParseSet(canonical) error = %v", err)
	}
	if second, _ := json.Marshal(again); string(second) != string(got) {
		t.Errorf("canonical is not a fixed point: %s then %s", got, second)
	}
}

func TestVectors_Grant(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "grant") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			// A grant vector is a one-element set, and a failure is that element's: grant 0.
			doc := append(append([]byte("["), v.JSON...), ']')
			if !v.Valid {
				zero := 0
				v.Grant = &zero
			}
			checkSetOutcome(t, v, doc)
		})
	}
}

func TestVectors_Set(t *testing.T) {
	t.Parallel()
	for i, v := range vectorGroup(t, "set") {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			checkSetOutcome(t, v, v.document(t))
		})
	}
}

// capsDocument writes the document a generated vector of 'caps' describes (vectors.json 'notes').
func capsDocument(t testing.TB, v vector) []byte {
	t.Helper()
	var b strings.Builder
	switch v.Kind {
	case "grants":
		b.WriteByte('[')
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"atta:d.p` + strconv.Itoa(n) + `"`)
		}
		b.WriteByte(']')
	case "resources":
		b.WriteString(`[` + selectedGrant(0, v.Count) + `]`)
	case "merged_resources":
		b.WriteByte('[')
		offset := 0
		for k, count := range v.Counts {
			if k > 0 {
				b.WriteByte(',')
			}
			b.WriteString(selectedGrant(offset, count))
			if !v.Overlap {
				offset += count
			}
		}
		b.WriteByte(']')
	case "bytes":
		b.WriteString("[" + strings.Repeat(" ", v.Size-2) + "]")
	case "bytes_unclosed":
		b.WriteString("[" + strings.Repeat(" ", v.Size-1))
	case "repeated_grants":
		b.WriteByte('[')
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"atta:d.p"`)
		}
		b.WriteByte(']')
	case "repeated_resources":
		b.WriteString(`[{"permission":"atta:d.p.selected","resources":[`)
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"7"`)
		}
		b.WriteString(`]}]`)
	case "grants_after_bad":
		b.WriteByte('[')
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			if n == 0 {
				b.WriteString(`"atta:d.*"`)
				continue
			}
			b.WriteString(`"atta:d.p` + strconv.Itoa(n) + `"`)
		}
		b.WriteByte(']')
	case "resources_after_bad":
		b.WriteString(`[{"permission":"atta:d.p.selected","resources":[`)
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			if n == 0 {
				b.WriteString(`"*"`)
				continue
			}
			b.WriteString(`"` + strconv.Itoa(n) + `"`)
		}
		b.WriteString(`]}]`)
	case "resources_bad_text", "resources_scope_all":
		// One grant whose text is refused (a wildcard) or has no resources (scope all), holding the
		// decimal resources 0..count-1: the text's checks come before the count of resources.
		permission := "atta:d.*"
		if v.Kind == "resources_scope_all" {
			permission = "atta:d.p.all"
		}
		b.WriteString(`[{"permission":"` + permission + `","resources":[`)
		for n := 0; n < v.Count; n++ {
			if n > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + strconv.Itoa(n) + `"`)
		}
		b.WriteString(`]}]`)
	case "grants_then_number":
		b.WriteByte('[')
		for n := 0; n < v.Count; n++ {
			b.WriteString(`"atta:d.p` + strconv.Itoa(n) + `",`)
		}
		b.WriteString(`5]`)
	default:
		t.Fatalf("caps kind %q has no generator here", v.Kind)
	}
	return []byte(b.String())
}

// selectedGrant is {"permission":"atta:d.p.selected","resources":[offset..offset+count-1]}.
func selectedGrant(offset, count int) string {
	var b strings.Builder
	b.WriteString(`{"permission":"atta:d.p.selected","resources":[`)
	for n := 0; n < count; n++ {
		if n > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + strconv.Itoa(offset+n) + `"`)
	}
	b.WriteString(`]}`)
	return b.String()
}

func TestVectors_CapsSet(t *testing.T) {
	t.Parallel()
	ran := 0
	for i, v := range vectorGroup(t, "caps") {
		if v.Kind == "catalog_permissions" {
			continue // run with the catalog vectors
		}
		ran++
		t.Run(strconv.Itoa(i)+"_"+v.Kind, func(t *testing.T) {
			t.Parallel()
			doc := capsDocument(t, v)
			if (v.Kind == "bytes" || v.Kind == "bytes_unclosed") && len(doc) != v.Size {
				t.Fatalf("generated %d bytes, want %d", len(doc), v.Size)
			}
			checkSetOutcome(t, v, doc)
		})
	}
	if ran == 0 {
		t.Fatal("no caps vector ran")
	}
}
