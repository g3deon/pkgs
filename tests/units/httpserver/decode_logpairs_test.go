package httpserver_test

import (
	"maps"
	"slices"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

// TestDecode_WrongType_LogsNoOtherPair: the log line of a wrong type carries the fault's cause, code and
// message, and no other pair, so nothing taken from the decoder's Field (the client's path, with its map
// keys and indexes) reaches the log on either setting (no-field re-check JN-1).
func TestDecode_WrongType_LogsNoOtherPair(t *testing.T) {
	for _, body := range []string{
		`{"qty":"s"}`,
		`{"ship":{"city":1}}`,
		`{"bill":{"city":[]}}`,
	} {
		t.Run(body, func(t *testing.T) {
			srv, buf := serveDecode(t, httpserver.Config{})

			res := do(t, srv, "POST", "/x", body, "Content-Type", jsonType)

			wantCode(t, res, 400, 90102)
			got := slices.Sorted(maps.Keys(group(t, oneLine(t, buf), "error")))
			if want := []string{"cause", "code", "message"}; !slices.Equal(got, want) {
				t.Errorf("error group keys = %v, want %v", got, want)
			}
		})
	}
}

// TestDecode_UnknownField_LogsTheMemberSent: the log names the unknown member exactly as the client sent
// it, on both settings: json v2 takes it from its error's JSONPointer, json v1 from its own text (no-field
// re-check JN-2). The answer still names the whole body.
func TestDecode_UnknownField_LogsTheMemberSent(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"top level", `{"nmae":1}`, "nmae"},
		{"nested", `{"ship":{"zz":1}}`, "zz"},
		{"mixed case", `{"Qty":1,"ShipTo":1}`, "ShipTo"},
		{"escapes of a pointer", `{"a/b~c~1":1}`, "a/b~c~1"},
		{"a quote and a non-ASCII letter", `{"a/b\"cé":1}`, `a/b"cé`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, buf := serveDecode(t, httpserver.Config{})

			res := do(t, srv, "POST", "/x", tt.body, "Content-Type", jsonType)

			wantCode(t, res, 400, 90102)
			if res.Env.Error.Fields["body"] != "Unknown field" {
				t.Errorf("fields = %v, want body: Unknown field", res.Env.Error.Fields)
			}
			if got := group(t, oneLine(t, buf), "error")["field"]; got != tt.want {
				t.Errorf("error.field = %v, want %q", got, tt.want)
			}
		})
	}
}
