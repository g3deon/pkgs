package httpserver_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/httpserver"
)

// refuseInto decodes body into a T through Ctx.Decode and returns the refusal's Fields and the answer.
func refuseInto[T any](t *testing.T, body string) (map[string]string, string) {
	t.Helper()
	srv, _ := newServer(t, httpserver.Config{BodyLimit: 4 << 20})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var v T
		if err := c.Decode(&v); err != nil {
			return err
		}
		return c.JSON(200, v)
	})
	res := do(t, srv, "POST", "/x", body, "Content-Type", jsonType)
	wantCode(t, res, 400, 90102)
	return res.Env.Error.Fields, res.Body
}

// The key of Fields for a wrong type is the path of the type's own names, on json v1 and on json v2:
// json v2's own path is the payload's (its spelling, every slice index, every map key), which the
// client may have sent to make a key of its own.
type (
	jfLeaf struct {
		Qty int `json:"qty"`
	}
	jfShipment struct {
		Lines   []jfLeaf            `json:"lines"`
		ByKey   map[string]jfLeaf   `json:"byKey"`
		ByList  map[string][]jfLeaf `json:"byList"`
		Values  map[string]int      `json:"mv"`
		Ptr     *jfLeaf             `json:"ptr"`
		OrderID int                 `json:"orderID"`
	}
	jfTwins struct {
		A int    `json:"name"`
		B string `json:"NAME"`
	}
	jfAmbLeaf struct {
		N int `json:"n"`
	}
	jfAmbInner struct {
		A jfAmbLeaf `json:"a"`
		N int       `json:"n"`
	}
	jfAmb struct {
		M map[string]jfAmbInner `json:"m"`
	}
	jfBase struct {
		ID int `json:"id"`
	}
	jfEmbedded struct {
		jfBase
	}
	// Base is exported so that json v1 reports it.
	Base struct {
		ID int `json:"id"`
	}
	jfEmbeddedNamed struct {
		Base
	}
	jfPayment struct {
		Currency string          `json:"currency"`
		Total    currency.Amount `json:"total"`
	}
	jfLine struct {
		ID  int `json:"id"`
		Qty int `json:"qty"`
	}
	jfOrder struct {
		ID    string   `json:"id"`
		Lines []jfLine `json:"lines"`
	}
)

func (l *jfLine) UnmarshalJSON(b []byte) error {
	type alias jfLine
	a := alias{Qty: 1}
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = jfLine(a)
	return nil
}

func TestDecode_WrongTypeKeyIsBuiltFromTheType(t *testing.T) {
	longKey := strings.Repeat("k", 1100)
	tests := []struct {
		name     string
		run      func(*testing.T, string) (map[string]string, string)
		giveBody string
		wantKey  string // "" is: not a path, "body"
		// wantKeyV, when set, is what json v2 gives. "body" there: a type that decodes itself makes the path
		// unprovable (the alias idiom, an Amount), a Field over 1024 bytes is not read, and a Field that reads
		// two ways (a key with a dot) names no field.
		wantKeyV string
		secret   string
	}{
		{"a slice", refuseInto[jfShipment], `{"lines":[{"qty":1},{"qty":"s3cr3t"}]}`, "lines.qty", "", "s3cr3t"},
		{"a slice, other case", refuseInto[jfShipment], `{"LINES":[{"QTY":"s3cr3t"}]}`, "lines.qty", "", "LINES"},
		{"a name in another case", refuseInto[jfShipment], `{"ORDERID":"s3cr3t"}`, "orderID", "", "ORDERID"},
		{"an exact name wins over a folded one", refuseInto[jfTwins], `{"NAME":5}`, "NAME", "", "s3cr3t"},
		{"the other twin", refuseInto[jfTwins], `{"name":"x"}`, "name", "", "s3cr3t"},
		{"a map", refuseInto[jfShipment], `{"byKey":{"k1":{"qty":"s3cr3t"}}}`, "byKey.qty", "", "k1"},
		{"a map key with a dot", refuseInto[jfShipment], `{"byKey":{"a.lines.b":{"qty":"s3cr3t"}}}`, "byKey.qty", "", "a.lines"},
		{"a map key that looks like a member", refuseInto[jfShipment], `{"byKey":{"qty":{"qty":"s3cr3t"}}}`, "byKey.qty", "", "s3cr3t"},
		{"a map of slices", refuseInto[jfShipment], `{"byList":{"k1":[{"qty":"s3cr3t"}]}}`, "byList.qty", "", "k1"},
		{"a map value", refuseInto[jfShipment], `{"mv":{"k1":"s3cr3t"}}`, "mv", "", "k1"},
		{"a pointer", refuseInto[jfShipment], `{"ptr":{"qty":"s3cr3t"}}`, "ptr.qty", "", "s3cr3t"},
		{"a map key of 1100 bytes", refuseInto[jfShipment], `{"byKey":{"` + longKey + `":{"qty":"s3cr3t"}}}`, "byKey.qty", "body", "kkkk"},
		{"a dotted key does not pick the field", refuseInto[jfAmb], `{"m":{"x.a":{"n":"s3cr3t"}}}`, "m.n", "body", "x.a"},
		{"an alias idiom, a member of the root's name", refuseInto[jfOrder], `{"id":"o1","lines":[{"id":"s3cr3t"}]}`, "lines.id", "body", "s3cr3t"},
		{"an alias idiom, an element that is not an object", refuseInto[jfOrder], `{"lines":[5]}`, "lines", "body", "s3cr3t"},
		{"an Amount, a member of the root's name", refuseInto[jfPayment], `{"total":{"amountMinor":5,"currency":214}}`, "total.currency", "body", "s3cr3t"},
		{"an Amount, the other member", refuseInto[jfPayment], `{"total":{"amountMinor":"5","currency":"USD"}}`, "total.amountMinor", "body", "s3cr3t"},
		{"an Amount that is not an object", refuseInto[jfPayment], `{"total":"x"}`, "total", "body", "s3cr3t"},
		{"an embedded struct", refuseInto[jfEmbedded], `{"id":"s3cr3t"}`, "jfBase.id", "id", "s3cr3t"},
		{"an exported embedded struct", refuseInto[jfEmbeddedNamed], `{"id":"s3cr3t"}`, "Base.id", "id", "s3cr3t"},
		{"the body itself", refuseInto[jfShipment], `[1]`, "body", "", "s3cr3t"},
		{"a slice at the root", refuseInto[[]int], `[1,"s3cr3t"]`, "body", "", "s3cr3t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.wantKey
			if jsonV2 && tt.wantKeyV != "" {
				want = tt.wantKeyV // json v2: a type that decodes itself makes the path unprovable; no pair (the exact rule)
			}

			fields, answer := tt.run(t, tt.giveBody)

			if wantFields := map[string]string{want: "Wrong type"}; !maps.Equal(fields, wantFields) {
				t.Errorf("fields = %v, want %v", fields, wantFields)
			}
			if tt.secret != "" && strings.Contains(answer, tt.secret) && tt.secret != "s3cr3t" {
				t.Errorf("answer = %q, want nothing of the payload (%q)", answer, tt.secret)
			}
			if strings.Contains(answer, "s3cr3t") {
				t.Errorf("answer = %q, want no value of the payload", answer)
			}
		})
	}
}
