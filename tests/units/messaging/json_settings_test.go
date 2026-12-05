package messaging_test

import (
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

// Two differences between the settings that the package doc lists. A nil embedded pointer to an
// unexported struct, with a body member for one of its fields: json v1 cannot set it and reports a
// malformed body; json v2 reports a wrong type, and the pair is left out, as the error's Type is the
// root's and no reading of "e" ends on it.
func TestJSON_ANilEmbeddedPointerToAnUnexportedStruct(t *testing.T) {
	t.Parallel()

	err := refuse[stNilE](`{"e":1}`)

	if jsonV2 {
		requireField(t, err, "")
		return
	}
	requireRefusalNoField(t, err, "Malformed JSON")
}

// A ",format:" tag option: json v1 ignores it and decodes any valid body; json v2 refuses every body for
// the type, the empty object included, and the pair is left out.
func TestJSON_ATagWithAFormatOption(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{}`, `{"t":"2020-01-01T00:00:00Z"}`} {
		err := refuse[stFormat](body)

		if jsonV2 {
			requireField(t, err, "")
			continue
		}
		if err != nil {
			t.Errorf("body %s: error = %v, want none on json v1", body, err)
		}
	}
}
