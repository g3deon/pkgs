package jcs_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"go.g3deon.com/pkgs/approvals/jcs"
)

// Audit S7: one reading per document holds, one document per value does not. The sentences in
// jcs.Decode's documentation are these tests.
func TestDecode_SeveralDocumentsGiveTheSameBytes(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{
		`{"b":"aGVsbG8="}`,
		`{"b":"aGVs\nbG8="}`, // an escaped line feed, which encoding/json's base64 decoder skips
		`{"b":"aGVsbG9="}`,   // non-zero trailing bits
		`{"b":[104,101,108,108,111]}`,
	} {
		var got struct {
			B []byte `json:"b"`
		}
		if err := jcs.Decode([]byte(u(doc)), 1<<10, &got); err != nil {
			t.Errorf("Decode(%q) error = %v", doc, err)
			continue
		}
		if !bytes.Equal(got.B, []byte("hello")) {
			t.Errorf("Decode(%q) = %q, want hello", doc, got.B)
		}
	}
	canon := map[string]bool{}
	for _, doc := range []string{`{"b":"aGVsbG8="}`, `{"b":"aGVs\nbG8="}`, `{"b":"aGVsbG9="}`, `{"b":[104,101,108,108,111]}`} {
		c, err := jcs.Canonicalize([]byte(u(doc)), 1<<10)
		if err != nil {
			t.Fatal(err)
		}
		canon[string(c)] = true
	}
	if len(canon) != 4 {
		t.Errorf("%d distinct canonical forms for the four documents, want 4: they hash differently", len(canon))
	}
}

// A json.RawMessage field holds the member's canonical bytes (see decode_canonical_input_test.go); read later with encoding/json they have
// lost what Decode closed for the document as a whole: unknown members are ignored, null is accepted.
func TestDecode_RawMessageBytesLoseTheGuaranteesWhenReadLater(t *testing.T) {
	t.Parallel()
	var got struct {
		M json.RawMessage `json:"m"`
	}
	if err := jcs.Decode([]byte(`{"m":{"a":1,"x":2}}`), 1<<10, &got); err != nil {
		t.Fatalf("Decode error = %v", err)
	}
	var strict struct {
		A int `json:"a"`
	}
	if err := jcs.Decode(got.M, 1<<10, &strict); err == nil {
		t.Error("Decode of the member's bytes accepted an unknown member")
	}
	var later struct{ A int }
	if err := json.Unmarshal(got.M, &later); err != nil || later.A != 1 {
		t.Errorf("encoding/json on the member's bytes: %+v, %v, want the unknown member ignored", later, err)
	}
}
