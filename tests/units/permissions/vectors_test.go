package permissions_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// vectorsPath is permissions/vectors.json, the contract shared with every other implementation. The
// tests only read it; a vector changes with the design.
const vectorsPath = "../../../permissions/vectors.json"

// vector is the union of the fields the groups use. A document is either 'json' (kept as the bytes
// the file has, never decoded and re-encoded, so what the parser sees is what the file says) or
// 'raw' (a string, for text that is not valid JSON or whose bytes matter).
type vector struct {
	// permission
	Text    string `json:"text"`
	Service string `json:"service"`
	Name    string `json:"name"`
	Scope   string `json:"scope"`

	// documents
	JSON      json.RawMessage `json:"json"`
	Raw       *string         `json:"raw"`
	Canonical *string         `json:"canonical"`

	// requirement, allows, resources
	Permission string          `json:"permission"`
	Resource   string          `json:"resource"`
	Granted    json.RawMessage `json:"granted"`
	Allowed    bool            `json:"allowed"`
	All        bool            `json:"all"`
	Resources  []string        `json:"resources"`

	// round 3 (version 2): what the owning service says of the requirement's resource (allows), whether
	// a denial covers the requirement (denies), and the extent and denied IDs of a coverage.
	Owned  bool     `json:"owned"`
	Denied bool     `json:"denied"`
	Extent string   `json:"extent"`
	Except []string `json:"except"`

	// check and check_set
	Catalog json.RawMessage `json:"catalog"`
	Cases   []vectorCase    `json:"cases"`

	// outcome
	Valid       bool   `json:"valid"`
	Error       string `json:"error"`
	Reason      string `json:"reason"`
	Field       string `json:"field"`
	Index       *int   `json:"index"`
	Grant       *int   `json:"grant"`
	ResourceIdx *int   `json:"resourceIndex"`
	Kind        string `json:"kind"`
	Count       int    `json:"count"`
	Counts      []int  `json:"counts"`
	Overlap     bool   `json:"overlap"`
	Size        int    `json:"size"`
}

// vectorCase is one case of check, check_set and admit.
type vectorCase struct {
	Grant      json.RawMessage `json:"grant"`
	Granted    json.RawMessage `json:"granted"`
	Valid      bool            `json:"valid"`
	Error      string          `json:"error"`
	Reason     string          `json:"reason"`
	Permission string          `json:"permission"`

	// admit: the canonical JSON of the admitted set and the grants refused, in canonical order.
	Admitted *string         `json:"admitted"`
	Refused  []vectorRefused `json:"refused"`
}

// vectorRefused is one refused grant of an admit case: its permission text and Check's reason.
type vectorRefused struct {
	Permission string `json:"permission"`
	Reason     string `json:"reason"`
}

// loadVectors reads every group of the file as raw elements, and fails the test when the file is not
// the version this suite was written for.
func loadVectors(t testing.TB) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("read %s: %v", vectorsPath, err)
	}
	var file map[string]json.RawMessage
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("decode %s: %v", vectorsPath, err)
	}
	var version int
	if err := json.Unmarshal(file["version"], &version); err != nil || version != 2 {
		t.Fatalf("vectors version = %s, want 2", file["version"])
	}
	return file
}

// vectorGroup decodes one group, strictly: an unknown field in a vector is a typo that would
// silently skip an assertion.
func vectorGroup(t testing.TB, name string) []vector {
	t.Helper()
	file := loadVectors(t)
	raw, ok := file[name]
	if !ok {
		t.Fatalf("vectors.json has no group %q", name)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var group []vector
	if err := dec.Decode(&group); err != nil {
		t.Fatalf("decode group %q: %v", name, err)
	}
	if len(group) == 0 {
		t.Fatalf("group %q has no vectors", name)
	}
	return group
}

// document is the bytes a vector's parser reads: 'raw' as it is, or 'json' as written in the file.
func (v vector) document(t testing.TB) []byte {
	t.Helper()
	switch {
	case v.Raw != nil:
		return []byte(*v.Raw)
	case len(v.JSON) > 0:
		return v.JSON
	}
	t.Fatalf("vector %+v has neither json nor raw", v)
	return nil
}
