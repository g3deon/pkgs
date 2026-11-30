package httpserver_test

import (
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/httpserver"
)

type patched struct {
	Order          order
	Paths          []string
	CoversBillCity bool
}

// unmaskable embeds a struct with no json name: encoding/json promotes its fields, so a mask path
// could not say which it means.
type unmaskable struct {
	address
	Name string `json:"name"`
}

// servePatch mounts PATCH /orders/{id}: decode, apply the mask, answer what is left.
func servePatch(t *testing.T) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Patch("/orders/{id}", func(c *httpserver.Ctx) error {
		var req order
		if err := c.Decode(&req); err != nil {
			return err
		}
		mask, err := c.UpdateMask(&req)
		if err != nil {
			return err
		}
		return c.JSON(200, patched{Order: req, Paths: mask.Paths(), CoversBillCity: mask.Covers("bill.city")})
	})
	return srv, buf
}

func patch(t *testing.T, srv *httpserver.Server, query, body string) result {
	t.Helper()
	return do(t, srv, "PATCH", "/orders/7"+query, body, "Content-Type", jsonType)
}

func TestUpdateMask_KeepsOnlyNamed(t *testing.T) {
	srv, _ := servePatch(t)

	res := patch(t, srv, "?updateMask=name,ship.city", `{"name":"","qty":3,"ship":{"city":"Lima","zip":"1"}}`)

	if res.Status != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
	var got patched
	if err := json.Unmarshal(res.Env.Data, &got); err != nil {
		t.Fatalf("data %q: %v", res.Env.Data, err)
	}
	if got.Order.Name != "" || got.Order.Qty != 0 || got.Order.Ship != (address{City: "Lima"}) {
		t.Errorf("order = %+v, want only ship.city kept", got.Order)
	}
	if want := []string{"name", "ship.city"}; !slices.Equal(got.Paths, want) {
		t.Errorf("paths = %v, want %v", got.Paths, want)
	}
}

func TestUpdateMask_Missing(t *testing.T) {
	tests := []struct{ name, giveQuery string }{
		{"no parameter", ""},
		{"empty", "?updateMask="},
		{"comma", "?updateMask=,"},
		{"blank", "?updateMask=%20"},
	}
	srv, _ := servePatch(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := patch(t, srv, tt.giveQuery, `{}`)

			wantCode(t, res, 400, 90103)
			if want := map[string]string{"updateMask": "Required"}; !maps.Equal(res.Env.Error.Fields, want) {
				t.Errorf("fields = %v, want %v", res.Env.Error.Fields, want)
			}
		})
	}
}

func TestUpdateMask_Malformed(t *testing.T) {
	srv, _ := servePatch(t)

	res := patch(t, srv, "?updateMask=a..b", `{}`)

	wantCode(t, res, 400, 91601)
	if want := map[string]string{"a..b": "Malformed path"}; !maps.Equal(res.Env.Error.Fields, want) {
		t.Errorf("fields = %v, want %v", res.Env.Error.Fields, want)
	}
}

func TestUpdateMask_Unknown(t *testing.T) {
	srv, _ := servePatch(t)

	res := patch(t, srv, "?updateMask=nmae,ship.ctiy", `{}`)

	wantCode(t, res, 400, 91601)
	want := map[string]string{"nmae": "Unknown field", "ship.ctiy": "Unknown field"}
	if !maps.Equal(res.Env.Error.Fields, want) {
		t.Errorf("fields = %v, want %v", res.Env.Error.Fields, want)
	}
}

func TestUpdateMask_TooLong_Refused(t *testing.T) {
	srv, _ := servePatch(t)
	over := strings.Repeat("a,", 512) + "a"     // 1025 bytes
	at := strings.Repeat("name,", 204) + "name" // 1024 bytes of one valid path, repeated

	overRes := patch(t, srv, "?updateMask="+url.QueryEscape(over), `{}`)
	atRes := patch(t, srv, "?updateMask="+url.QueryEscape(at), `{}`)

	wantCode(t, overRes, 400, 90103)
	if want := map[string]string{"updateMask": "Too long"}; !maps.Equal(overRes.Env.Error.Fields, want) {
		t.Errorf("fields = %v, want %v", overRes.Env.Error.Fields, want)
	}
	if len(at) != 1024 || len(over) != 1025 {
		t.Fatalf("test masks have %d and %d bytes, want 1024 and 1025", len(at), len(over))
	}
	// Exactly the cap is not too long: it reaches the mask and is applied.
	if atRes.Status != 200 {
		t.Errorf("a mask of exactly 1024 bytes: status = %d, want 200 (body %q)", atRes.Status, atRes.Body)
	}
}

func TestUpdateMask_CoveredPathUnderNilParent_NoPanic(t *testing.T) {
	srv, _ := servePatch(t)

	res := patch(t, srv, "?updateMask=bill.city", `{"name":"x"}`)

	if res.Status != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
	var got struct {
		Order          struct{ Bill *address }
		CoversBillCity bool
	}
	if err := json.Unmarshal(res.Env.Data, &got); err != nil {
		t.Fatalf("data %q: %v", res.Env.Data, err)
	}
	if got.Order.Bill != nil || !got.CoversBillCity {
		t.Errorf("bill = %v, covers bill.city = %v, want nil and true", got.Order.Bill, got.CoversBillCity)
	}
}

func TestUpdateMask_UnsupportedType_Internal(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Patch("/x", func(c *httpserver.Ctx) error {
		var req unmaskable
		if err := c.Decode(&req); err != nil {
			return err
		}
		if _, err := c.UpdateMask(&req); err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})

	res := do(t, srv, "PATCH", "/x?updateMask=name", `{"name":"a"}`, "Content-Type", jsonType)

	wantCode(t, res, 500, 12)
	if got := group(t, oneLine(t, buf), "error")["code"]; got != 91603.0 {
		t.Errorf("error.code = %v, want 91603", got)
	}
}
