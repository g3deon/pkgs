package jcs_test

import (
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Gaps the round-3 validation of security review I-1 found: no test pinned the name check through
// more than one pointer, nor the refusal of a map key type with only UnmarshalJSON.

type baseID struct {
	ID string `json:"id"`
}

func TestDecodeNames_CaseVariantBehindSeveralPointersIsRefused(t *testing.T) {
	t.Parallel()
	doc := `{"bb":{"ID":"b"}}`
	t.Run("**T", func(t *testing.T) {
		t.Parallel()
		var v struct {
			BB **baseID `json:"bb"`
		}
		wantRefused(t, jcs.Decode([]byte(doc), maxBytes, &v), notExact, doc)
	})
	t.Run("[]**T", func(t *testing.T) {
		t.Parallel()
		d := `{"bb":[{"ID":"b"}]}`
		var v struct {
			BB []**baseID `json:"bb"`
		}
		wantRefused(t, jcs.Decode([]byte(d), maxBytes, &v), notExact, d)
	})
	t.Run("map[string]**T", func(t *testing.T) {
		t.Parallel()
		d := `{"bb":{"k":{"ID":"b"}}}`
		var v struct {
			BB map[string]**baseID `json:"bb"`
		}
		wantRefused(t, jcs.Decode([]byte(d), maxBytes, &v), notExact, d)
	})
	t.Run("the exact name behind **T is accepted", func(t *testing.T) {
		t.Parallel()
		var v struct {
			BB **baseID `json:"bb"`
		}
		if err := jcs.Decode([]byte(`{"bb":{"id":"b"}}`), maxBytes, &v); err != nil {
			t.Fatalf("Decode error = %v", err)
		}
		if v.BB == nil || *v.BB == nil || (*v.BB).ID != "b" {
			t.Fatalf("BB not filled with id b")
		}
	})
}

// jsonOnlyKey has UnmarshalJSON and no UnmarshalText. encoding/json never calls UnmarshalJSON on a map
// key, so this refusal is conservative; it is documented as such and pinned here.
type jsonOnlyKey string

func (k *jsonOnlyKey) UnmarshalJSON(b []byte) error { *k = jsonOnlyKey(b); return nil }

func TestDecode_MapKeyTypeWithOnlyUnmarshalJSONIsRefused(t *testing.T) {
	t.Parallel()
	var v struct {
		M map[jsonOnlyKey]int `json:"m"`
	}
	wantTargetFault(t, jcs.Decode([]byte(`{"m":{"a":1}}`), maxBytes, &v), "Map key decoder")
}
