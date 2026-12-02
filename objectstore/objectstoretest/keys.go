package objectstoretest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

func (s *suite) keys(t *testing.T) {
	s.run(t, "Accepted", keysAccepted)
	s.run(t, "CaseAndNormalizationAreDistinct", keysCaseAndNormalization)
	s.run(t, "Refused", keysRefused)
	if s.opts.KeyConflicts {
		s.run(t, "Conflict", keysConflict)
	} else {
		t.Run("Conflict", func(t *testing.T) {
			t.Skip("the store does not refuse parent and child keys (Options.KeyConflicts is false)")
		})
	}
}

// keysAccepted holds only the keys every driver accepts, and none is a parent of another: "a" is
// left out because "a/b/c" is in.
func keysAccepted(t *testing.T, store objectstore.Store) {
	keys := []string{
		"z",
		"A",
		"a/b/c",
		"é",  // é in NFC
		"é", // é in NFD
		".hidden",
		"x/.y",
		"a b",
		"%41",
		"q?#~",
		"trail.",
		strings.Repeat("k", objectstore.MaxSegmentBytes),
		strings.Repeat("abc/", 255) + "abcd", // MaxKeyBytes long
	}
	for i, key := range keys {
		put(t, store, key, content(i, i+1), "")
	}
	for i, key := range keys {
		if got, _ := get(t, store, key); string(got) != string(content(i, i+1)) {
			t.Errorf("Get(%.40q) returned other bytes than were stored", key)
		}
	}
	want := slices.Sorted(slices.Values(keys))
	if got := listKeys(t, store, ""); !slices.Equal(got, want) {
		t.Errorf("List yielded %d keys, want the %d stored, in byte order\n got %.60q\nwant %.60q", len(got), len(want), got, want)
	}
}

func keysCaseAndNormalization(t *testing.T, store objectstore.Store) {
	tests := []struct {
		name    string
		giveKey string
	}{
		{"lowercase", "a"},
		{"uppercase", "A"},
		{"é in NFC", "é"},
		{"é in NFD", "é"},
	}
	for i, tt := range tests {
		put(t, store, tt.giveKey, content(i, 10+i), "")
	}
	for i, tt := range tests {
		if got, _ := get(t, store, tt.giveKey); string(got) != string(content(i, 10+i)) {
			t.Errorf("%s: Get returned another key's bytes", tt.name)
		}
	}
	want := []string{"A", "a", "é", "é"} // byte order
	if got := listKeys(t, store, ""); !slices.Equal(got, want) {
		t.Errorf("List = %q, want the four keys %q", got, want)
	}
}

// The reasons are a closed set, documented in the objectstore package: a program may switch on them.
const (
	reasonEmpty          = "Empty"
	reasonTooLong        = "Too long"
	reasonInvalidUTF8    = "Invalid UTF-8"
	reasonControl        = "Control character"
	reasonBackslash      = "Backslash"
	reasonLeadingSlash   = "Leading slash"
	reasonTrailingSlash  = "Trailing slash"
	reasonEmptySegment   = "Empty segment"
	reasonDotSegment     = "Dot segment"
	reasonSegmentTooLong = "Segment too long"
)

type refusal struct {
	name       string
	giveKey    string
	wantReason string
}

var refusedKeys = []refusal{
	{"empty", "", reasonEmpty},
	{"one byte over the key limit", strings.Repeat("a", objectstore.MaxKeyBytes+1), reasonTooLong},
	{"invalid UTF-8", "\xff", reasonInvalidUTF8},
	{"NUL", "a\x00b", reasonControl},
	{"newline", "a\nb", reasonControl},
	{"DEL", "a\x7f", reasonControl},
	{"C1 control", "a\u0085", reasonControl},
	{"backslash", "a\\b", reasonBackslash},
	{"leading slash", "/a", reasonLeadingSlash},
	{"only a slash", "/", reasonLeadingSlash},
	{"trailing slash", "a/", reasonTrailingSlash},
	{"empty segment", "a//b", reasonEmptySegment},
	{"dot", ".", reasonDotSegment},
	{"dot dot", "..", reasonDotSegment},
	{"dot in the middle", "a/./b", reasonDotSegment},
	{"dot dot in the middle", "a/../b", reasonDotSegment},
	{"dot dot at the start", "../a", reasonDotSegment},
	{"segment one byte over", strings.Repeat("k", objectstore.MaxSegmentBytes+1), reasonSegmentTooLong},
	{"second segment one byte over", "d/" + strings.Repeat("k", objectstore.MaxSegmentBytes+1), reasonSegmentTooLong},
	{"backslash before leading slash", "/a\\b", reasonBackslash},
	{"too long before invalid UTF-8", strings.Repeat("\xff", objectstore.MaxKeyBytes+1), reasonTooLong},
	{"invalid UTF-8 before control", "\xff\x00", reasonInvalidUTF8},
	{"empty segment before dot", "a//./b", reasonEmptySegment},
	{"dot before segment too long", "./" + strings.Repeat("k", objectstore.MaxSegmentBytes+1), reasonDotSegment},
	{"marker with NUL", secretMark + "\x00", reasonControl},
	{"marker with leading slash", "/" + secretMark, reasonLeadingSlash},
	{"marker with empty segment", secretMark + "//x", reasonEmptySegment},
	{"marker with dot dot", secretMark + "/../x", reasonDotSegment},
}

// refusedPrefixes are refused as a List prefix; the last segment of a prefix may be partial, so
// "a/." and "a/" are not among them.
var refusedPrefixes = []refusal{
	{"leading slash", "/a", reasonLeadingSlash},
	{"empty segment at the end", "a//", reasonEmptySegment},
	{"dot at the start", "./a", reasonDotSegment},
	{"dot dot before a slash", "a/../", reasonDotSegment},
	{"invalid UTF-8", "\xff", reasonInvalidUTF8},
	{"control", "a\x00", reasonControl},
	{"backslash", "a\\", reasonBackslash},
	{"too long", strings.Repeat("a", objectstore.MaxKeyBytes+1), reasonTooLong},
	{"last segment too long", "a/" + strings.Repeat("k", objectstore.MaxSegmentBytes+1), reasonSegmentTooLong},
	{"marker with leading slash", "/" + secretMark, reasonLeadingSlash},
	{"marker with NUL", secretMark + "\x00", reasonControl},
}

func keysRefused(t *testing.T, store objectstore.Store) {
	for _, tt := range refusedKeys {
		t.Run(tt.name, func(t *testing.T) {
			pairs := " argument=key reason=" + tt.wantReason
			check := func(what string, err error) {
				t.Helper()
				if err == nil {
					t.Errorf("%s: got nil, want ErrInvalidKey reason %q", what, tt.wantReason)
					return
				}
				wantFault(t, err, objectstore.ErrInvalidKey, pairs)
				wantNoLeak(t, err)
			}

			info, err := store.Put(bg, tt.giveKey, strings.NewReader("x"), objectstore.PutOptions{})
			check("Put", err)
			if info != (objectstore.Info{}) {
				t.Errorf("Put returned %+v with an error, want the zero Info", info)
			}
			rc, info, err := store.Get(bg, tt.giveKey)
			if rc != nil {
				rc.Close()
				t.Error("Get returned a reader with an error, want nil")
			}
			if info != (objectstore.Info{}) {
				t.Errorf("Get returned %+v with an error, want the zero Info", info)
			}
			check("Get", err)
			_, err = store.Stat(bg, tt.giveKey)
			check("Stat", err)
			check("Delete", store.Delete(bg, tt.giveKey))
		})
	}
	if keys := listKeys(t, store, ""); len(keys) != 0 {
		t.Errorf("a refused Put stored %d objects, want none: %.60q", len(keys), keys)
	}

	for _, tt := range refusedPrefixes {
		t.Run("prefix "+tt.name, func(t *testing.T) {
			var yielded int
			var errs []error
			for _, err := range store.List(bg, tt.giveKey) {
				yielded++
				if err != nil {
					errs = append(errs, err)
				}
			}
			if yielded != 1 || len(errs) != 1 {
				t.Fatalf("List yielded %d values with %d errors, want exactly one error and nothing else", yielded, len(errs))
			}
			wantFault(t, errs[0], objectstore.ErrInvalidKey, " argument=prefix reason="+tt.wantReason)
			wantNoLeak(t, errs[0])
		})
	}
}

func keysConflict(t *testing.T, store objectstore.Store) {
	tests := []struct {
		name      string
		giveFirst string
		giveNext  string
	}{
		{"a child of a key", "a", "a/b"},
		{"a parent of a key", "a/b", "a"},
		{"a parent of a deep key", "a/b/c", "a"},
		{"a deep child of a key", "a", "a/b/c"},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A directory per case keeps the cases apart in one store.
			dir := fmt.Sprintf("case%d/", i)
			first, next := dir+tt.giveFirst, dir+tt.giveNext
			put(t, store, first, []byte("first"), "")

			_, err := store.Put(bg, next, strings.NewReader("next"), objectstore.PutOptions{})
			wantFault(t, err, objectstore.ErrKeyConflict, " key="+next)
			if _, err := store.Stat(bg, next); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("Stat of the refused key %q = %v, want ErrNotFound (it was not stored)", next, err)
			}
			if got, _ := get(t, store, first); string(got) != "first" {
				t.Errorf("the first key holds %q after the refusal, want first", got)
			}
		})
	}

	t.Run("names that only share bytes", func(t *testing.T) {
		put(t, store, "s/a", []byte("a"), "")
		for _, key := range []string{"s/ab", "s/a-b", "s/a.b"} {
			put(t, store, key, []byte("x"), "")
		}
	})

	t.Run("after the child is deleted", func(t *testing.T) {
		put(t, store, "d/c/d", []byte("child"), "")
		if err := store.Delete(bg, "d/c/d"); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		put(t, store, "d/c", []byte("parent"), "")
	})
}
