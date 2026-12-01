//go:build cgo

// Package cgo is the best case for a lookup in C: the dense arrays of go.g3deon.com/pkgs/currency,
// held in C, with one Go to C call per lookup. It is a benchmark candidate and nothing else, and it
// holds no currency facts: Set fills it from the committed list.
package cgo

/*
#include <stddef.h>
#include <stdlib.h>

// code is not NUL-terminated: it is always three bytes, and Go reads it as a string of three.
typedef struct {
	char code[3];
	signed char minor; // -1 when ISO gives none
} info;

static info infos[1000];
static int has_info[1000];
static unsigned short by_alpha_table[26 * 26 * 26];

static void set_currency(int numeric, const char *code, int minor) {
	infos[numeric].code[0] = code[0];
	infos[numeric].code[1] = code[1];
	infos[numeric].code[2] = code[2];
	infos[numeric].minor = (signed char)minor;
	has_info[numeric] = 1;
	by_alpha_table[(code[0] - 'A') * 676 + (code[1] - 'A') * 26 + (code[2] - 'A')] = (unsigned short)numeric;
}

static size_t table_bytes(void) {
	return sizeof(infos) + sizeof(has_info) + sizeof(by_alpha_table);
}

static const info *by_numeric(int n) {
	if (n < 1 || n > 999 || !has_info[n]) {
		return NULL;
	}
	return &infos[n];
}

static int by_alpha(const char *code, int len) {
	if (len != 3) {
		return 0;
	}
	for (int i = 0; i < 3; i++) {
		if (code[i] < 'A' || code[i] > 'Z') {
			return 0;
		}
	}
	return by_alpha_table[(code[0] - 'A') * 676 + (code[1] - 'A') * 26 + (code[2] - 'A')];
}
*/
import "C"

import (
	"unsafe"
)

// Set adds a currency to the C tables. minor is -1 when ISO gives no minor units, and code is three
// uppercase ASCII letters. It runs before any timer starts.
func Set(numeric int, code string, minor int) {
	c := C.CString(code)
	defer C.free(unsafe.Pointer(c))
	C.set_currency(C.int(numeric), c, C.int(minor))
}

// ByNumeric looks a currency up by its numeric code. The returned code points into the C table,
// which is never freed or written after Set, so the lookup allocates nothing.
func ByNumeric(n int) (code string, minor int, hasMinor bool, ok bool) {
	p := C.by_numeric(C.int(n))
	if p == nil {
		return "", 0, false, false
	}
	code = unsafe.String((*byte)(unsafe.Pointer(&p.code[0])), 3)
	minor = int(p.minor)
	return code, max(minor, 0), minor >= 0, true
}

// ByAlpha looks a currency up by its alphabetic code. The string's bytes are Go memory with no Go
// pointers, and C does not keep them, which cgo's rules allow.
func ByAlpha(code string) (numeric int, ok bool) {
	n := int(C.by_alpha((*C.char)(unsafe.Pointer(unsafe.StringData(code))), C.int(len(code))))
	return n, n != 0
}

// TableBytes is the size of the C arrays, which sit outside Go's heap.
func TableBytes() int { return int(C.table_bytes()) }
