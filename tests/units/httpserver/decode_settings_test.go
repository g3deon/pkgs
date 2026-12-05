package httpserver_test

import (
	"maps"
	"testing"
	"time"
)

type (
	stEmb struct {
		E int `json:"e"`
	}
	stNilE struct {
		*stEmb
		N int `json:"n"`
	}
	stFormat struct {
		T  time.Time `json:"t"`
		TF time.Time `json:"tf,format:'2006-01-02'"`
	}
)

// Two differences between the settings that Decode's doc lists. A nil embedded pointer to an unexported
// struct, with a body member for one of its fields: json v1 cannot set it and reports a malformed body;
// json v2 reports a wrong type, and the key is "body", as the error's Type is the root's and no reading
// of "e" ends on it.
func TestDecode_ANilEmbeddedPointerToAnUnexportedStruct(t *testing.T) {
	fields, _ := refuseInto[stNilE](t, `{"e":1}`)

	want := map[string]string{"body": "Malformed JSON"}
	if jsonV2 {
		want = map[string]string{"body": "Wrong type"}
	}
	if !maps.Equal(fields, want) {
		t.Errorf("fields = %v, want %v", fields, want)
	}
}

// A ",format:" tag option: json v1 ignores it and decodes any valid body; json v2 refuses every body for
// the type, the empty object included, and the key is "body".
func TestDecode_ATagWithAFormatOption(t *testing.T) {
	if !jsonV2 {
		t.Skip("json v1 ignores the option and accepts these bodies: there is no refusal to name")
	}
	for _, body := range []string{`{}`, `{"t":"2020-01-01T00:00:00Z"}`} {
		fields, _ := refuseInto[stFormat](t, body)

		requireKey(t, fields, "body")
	}
}
