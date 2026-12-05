package messaging_test

import (
	"context"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

// The pair "field" is built from the Go type, not copied from the decoder's error: encoding/json on
// json v2 (the default since Go 1.27) reports the payload's own path, spelling, slice indexes and map
// keys included, while on json v1 (GOEXPERIMENT=nojsonv2) it reports the type's names. The same
// payload must give the same pair on both, and never a map key or an index.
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

			requireRefusal(t, err, messaging.ErrDecode, "field", tt.wantField, "Wrong type")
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

// A payload key full of dots is many ways to split a path across nested maps; the pair must still come
// quickly, and never hold the key.
func TestJSON_FieldPairSurvivesAKeyOfDots(t *testing.T) {
	t.Parallel()
	type deep struct {
		M map[string]map[string]map[string]struct {
			N int `json:"n"`
		} `json:"m"`
	}
	handler := messaging.JSON(func(context.Context, messaging.Message, deep) error { return nil })
	key := strings.Repeat("a.", 150)
	body := `{"m":{"` + key + `":{"` + key + `":{"` + key + `":{"n":"x"}}}}}`

	err := handler(context.Background(), jsonMessage(body))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
	if strings.Contains(err.Error(), "a.a.a") {
		t.Errorf("error = %q, want no key of the payload", err)
	}
}
