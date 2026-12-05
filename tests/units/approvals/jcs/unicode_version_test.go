package jcs_test

import (
	"testing"
	"unicode"
)

// jcs refuses member names that encoding/json would match ignoring case, using the Unicode tables of
// the toolchain that builds it (unicode.SimpleFold). Each Unicode release can add case pairs (17.0.0
// added U+1C89/U+1C8A), so a new Go release can change which documents are refused, and the
// TypeScript twin (g3deon/pkgs-ts) regenerates its folding table from the same version. The founder
// ruled on 2026-12-05 that both repositories build with the latest Go, go1.27.4 (Unicode 17.0.0).
// When this fails, Go moved Unicode: update this constant and tell the twin, deliberately.
func TestUnicodeVersion(t *testing.T) {
	if unicode.Version != "17.0.0" {
		t.Fatalf("unicode.Version = %s, want 17.0.0: the case-folding rule of jcs moved with the toolchain; update pkgs-ts's folding table and this test together", unicode.Version)
	}
	// The pair Unicode 17 added: matched by the folding the reader relies on.
	if unicode.SimpleFold('Ᲊ') != 'ᲊ' {
		t.Fatalf("SimpleFold(U+1C89) = %U, want U+1C8A", unicode.SimpleFold('Ᲊ'))
	}
}
