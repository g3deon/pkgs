package messaging_test

import (
	"context"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

// On json v1 the pair "field" is the decoder's own path, which holds the type's names and never a map key
// or an index (GOEXPERIMENT=nojsonv2). On json v2 (the default since Go 1.27) the decoder's path is the
// payload's own, so no field is named at all. Either way no key or index of the payload is quoted.
func TestJSON_FieldPairNeverFollowsThePayloadPath(t *testing.T) {
	t.Parallel()
	type leaf struct {
		Qty int `json:"qty"`
	}
	type shipment struct {
		Lines   []leaf            `json:"lines"`
		Grid    [2][]leaf         `json:"grid"`
		ByKey   map[string]leaf   `json:"byKey"`
		ByList  map[string][]leaf `json:"byList"`
		Ptr     *leaf             `json:"ptr"`
		PtrList []*leaf           `json:"ptrList"`
		Odd     leaf              `json:"a.b"`
		Skipped int               `json:"-"`
	}
	tests := []struct {
		name      string
		giveBody  string
		wantField string // "" is: no field pair
		secret    string
	}{
		{"slice of structs", `{"lines":[{"qty":1},{"qty":"s3cr3t"}]}`, "lines.qty", "s3cr3t"},
		{"slice of structs, other case", `{"LINES":[{"QTY":"s3cr3t"}]}`, "lines.qty", "s3cr3t"},
		{"array of slices", `{"grid":[[],[{"qty":"s3cr3t"}]]}`, "grid.qty", "s3cr3t"},
		{"map of structs", `{"byKey":{"k1":{"qty":"s3cr3t"}}}`, "byKey.qty", "k1"},
		{"map key with a dot", `{"byKey":{"a.lines.b":{"qty":"s3cr3t"}}}`, "byKey.qty", "a.lines.b"},
		{"map key with a slash and a tilde", `{"byKey":{"x/y~z":{"qty":"s3cr3t"}}}`, "byKey.qty", "x/y~z"},
		{"map key that looks like a field", `{"byKey":{"qty":{"qty":"s3cr3t"}}}`, "byKey.qty", "s3cr3t"},
		{"map of slices", `{"byList":{"k1":[{"qty":"s3cr3t"}]}}`, "byList.qty", "k1"},
		{"pointer", `{"ptr":{"qty":"s3cr3t"}}`, "ptr.qty", "s3cr3t"},
		{"slice of pointers", `{"ptrList":[null,{"qty":"s3cr3t"}]}`, "ptrList.qty", "s3cr3t"},
		{"a name with a dot", `{"a.b":{"qty":"s3cr3t"}}`, "a.b.qty", "s3cr3t"},
		{"the slice itself is wrong", `{"lines":"s3cr3t"}`, "lines", "s3cr3t"},
		{"an element is wrong", `{"lines":[{"qty":1},"s3cr3t"]}`, "lines", "s3cr3t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handler := messaging.JSON(func(context.Context, messaging.Message, shipment) error { return nil })

			err := handler(context.Background(), jsonMessage(tt.giveBody))

			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			requireField(t, err, tt.wantField)
			if strings.Contains(err.Error(), tt.secret) {
				t.Errorf("error = %q, want nothing of the payload (%q)", err, tt.secret)
			}
		})
	}
}

// A wrong value in the body itself, or at a slice's or map's own level, has no struct field to name.
func TestJSON_FieldPairIsLeftOutWithoutAStructField(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		run      func(string) error
		giveBody string
	}{
		{"slice of numbers", func(body string) error {
			return messaging.JSON(func(context.Context, messaging.Message, []int) error { return nil })(context.Background(), jsonMessage(body))
		}, `[1,2,"s3cr3t"]`},
		{"map of numbers", func(body string) error {
			return messaging.JSON(func(context.Context, messaging.Message, map[string]int) error { return nil })(context.Background(), jsonMessage(body))
		}, `{"s3cr3t":"x"}`},
		{"a number", func(body string) error {
			return messaging.JSON(func(context.Context, messaging.Message, int) error { return nil })(context.Background(), jsonMessage(body))
		}, `"s3cr3t"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.run(tt.giveBody)

			requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
			if strings.Contains(err.Error(), " field=") || strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("error = %q, want no field pair and nothing of the payload", err)
			}
		})
	}
}
