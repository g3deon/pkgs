package objectstore_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// The reasons are a closed set, documented in doc.go: a program may switch on them.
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

// secretMark stands for a key that may hold personal data: it must never reach an error or a log.
const secretMark = "SECRETMARK"

// wantRefusal checks one refused argument: the fault, its kind, the pairs, and that neither the
// error's text nor its JSON log line holds the refused text.
func wantRefusal(t *testing.T, err error, wantArgument, wantReason, refused string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil, want ErrInvalidKey reason %q", wantReason)
	}
	if !fault.Is(err, objectstore.ErrInvalidKey) {
		t.Errorf("fault.Is(err, ErrInvalidKey) = false for %v", err)
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("fault.Is(err, InvalidArgument) = false for %v", err)
	}
	text := err.Error()
	for _, pair := range []string{"argument=" + wantArgument, "reason=" + wantReason} {
		// A trailing space or the end of the text, so "Too long" does not match "Too long for ...".
		if !strings.Contains(text+" ", pair+" ") {
			t.Errorf("error %q lacks the pair %q", text, pair)
		}
	}
	if strings.Contains(refused, secretMark) {
		var line bytes.Buffer
		slog.New(slog.NewJSONHandler(&line, nil)).Error("refused", "err", err)
		if strings.Contains(text, secretMark) || strings.Contains(line.String(), secretMark) {
			t.Errorf("the refused key reached the error text %q or the log line %q", text, line.String())
		}
	}
}

func TestValidateKey_Accepted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveKey string
	}{
		{"one letter", "a"},
		{"uppercase", "A"},
		{"path", "a/b/c"},
		{"é in NFC", "é"},
		{"é in NFD", "é"},
		{"leading dot", ".hidden"},
		{"dot after a slash", "x/.y"},
		{"space", "a b"},
		{"percent", "%41"},
		{"URL punctuation", "q?#~"},
		{"trailing dot", "trail."},
		{"longest segment", strings.Repeat("k", objectstore.MaxSegmentBytes)},
		{"longest key", strings.Repeat("abc/", 255) + "abcd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := objectstore.ValidateKey(tt.giveKey); err != nil {
				t.Errorf("ValidateKey(%q) = %v, want nil", tt.giveKey, err)
			}
		})
	}
}

func TestValidateKey_Refused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveKey    string
		wantReason string
	}{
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
		// Backslash is checked before the leading slash, and the length before the UTF-8 check.
		{"backslash before leading slash", "/a\\b", reasonBackslash},
		{"too long before invalid UTF-8", strings.Repeat("\xff", objectstore.MaxKeyBytes+1), reasonTooLong},
		{"invalid UTF-8 before control", "\xff\x00", reasonInvalidUTF8},
		{"empty segment before dot", "a//./b", reasonEmptySegment},
		{"dot before segment too long", "./" + strings.Repeat("k", objectstore.MaxSegmentBytes+1), reasonDotSegment},
		{"marker with NUL", secretMark + "\x00", reasonControl},
		{"marker with leading slash", "/" + secretMark, reasonLeadingSlash},
		{"marker with empty segment", secretMark + "//x", reasonEmptySegment},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wantRefusal(t, objectstore.ValidateKey(tt.giveKey), "key", tt.wantReason, tt.giveKey)
		})
	}
}

func TestValidatePrefix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		givePrefix string
		wantReason string // "" means accepted
	}{
		{"everything", "", ""},
		{"directory", "a/", ""},
		{"partial segment", "a", ""},
		{"partial last segment", "a/b", ""},
		{"last segment a dot", "a/.", ""},
		{"last segment two dots", "a/..", ""},
		{"deep directory", "a/b/", ""},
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := objectstore.ValidatePrefix(tt.givePrefix)
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("ValidatePrefix(%q) = %v, want nil", tt.givePrefix, err)
				}
				return
			}
			wantRefusal(t, err, "prefix", tt.wantReason, tt.givePrefix)
		})
	}
}

// ValidateKey runs at the start of every method of every driver, so it must not allocate.
// Not parallel: AllocsPerRun counts every allocation of the process.
func TestValidateKey_NoAllocations(t *testing.T) {
	tests := []struct {
		name    string
		giveKey string
	}{
		{"typical", "tenants/42/avatars/9f3a.png"},
		{"256 segments", strings.Repeat("abc/", 255) + "abcd"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := objectstore.ValidateKey(tt.giveKey); err != nil {
				t.Fatalf("ValidateKey(%q) = %v, want nil", tt.giveKey, err)
			}
			if got := testing.AllocsPerRun(100, func() { _ = objectstore.ValidateKey(tt.giveKey) }); got != 0 {
				t.Errorf("ValidateKey allocated %v times, want 0", got)
			}
			if got := testing.AllocsPerRun(100, func() { _ = objectstore.ValidatePrefix(tt.giveKey) }); got != 0 {
				t.Errorf("ValidatePrefix allocated %v times, want 0", got)
			}
		})
	}
}
