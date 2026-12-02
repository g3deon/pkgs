package permissions_test

import (
	"runtime"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/permissions"
)

// The readers scan a whole document (so Malformed JSON outranks every cap) but keep no more than cap
// + 1 elements of any list, so a document at the size cap never costs more than a few times its size.
// These tests read the process's total allocation, which every goroutine adds to, so none of them is
// parallel.

// allocated is how many bytes f allocates, measured as the growth of the process's total allocation.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// emptyStrings is `"","",...,""` filling about size bytes.
func emptyStrings(size int) string {
	return strings.TrimSuffix(strings.Repeat(`"",`, size/3), ",")
}

func TestParse_MemoryStaysNearTheInput(t *testing.T) {
	const size = permissions.MaxDocumentBytes - 1024
	tests := []struct {
		name       string
		giveDoc    string
		giveParse  func([]byte) error
		wantReason string
	}{
		{
			"a set of empty grants",
			`[` + emptyStrings(size) + `]`,
			func(b []byte) error { _, err := permissions.ParseSet(b); return err },
			"Too many grants",
		},
		{
			"a grant of empty resources",
			`[{"permission":"a:b.c.d","resources":[` + emptyStrings(size) + `]}]`,
			func(b []byte) error { _, err := permissions.ParseSet(b); return err },
			"Too many resources",
		},
		{
			"a definition of empty scopes",
			`{"service":"atta","permissions":[{"name":"a.b","description":"x","scopes":[` + emptyStrings(size) + `]}]}`,
			func(b []byte) error { _, err := permissions.ParseCatalog(b); return err },
			"Too many scopes",
		},
		{
			"a catalog of empty permissions",
			`{"service":"atta","permissions":[` + strings.TrimSuffix(strings.Repeat(`{"name":"","description":""},`, size/29), ",") + `]}`,
			func(b []byte) error { _, err := permissions.ParseCatalog(b); return err },
			"Too many permissions",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := []byte(tt.giveDoc)
			if len(doc) > permissions.MaxDocumentBytes {
				t.Fatalf("test document = %d bytes, over the cap", len(doc))
			}
			var err error
			got := allocated(func() { err = tt.giveParse(doc) })
			t.Logf("allocated %d bytes for a %d-byte document", got, len(doc))
			if err == nil || pairsOf(err)["reason"] != tt.wantReason {
				t.Errorf("error = %v, want reason %q", err, tt.wantReason)
			}
			if limit := uint64(4 * len(doc)); got > limit {
				t.Errorf("allocated %d bytes for a %d-byte document, want at most %d", got, len(doc), limit)
			}
		})
	}
}
