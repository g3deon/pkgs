package httpserver_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/httpserver"
)

type address struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

type order struct {
	Name string   `json:"name"`
	Qty  int      `json:"qty"`
	Ship address  `json:"ship"`
	Bill *address `json:"bill"`
}

// checkedName validates itself, as a domain type may: its fault must reach the client unchanged.
type checkedName string

func (n *checkedName) UnmarshalJSON([]byte) error { return fault.New(errInvalidOrder) }

// serveDecode mounts POST /x, whose handler decodes the body into an order and returns it.
func serveDecode(t *testing.T, cfg httpserver.Config) (*httpserver.Server, *syncBuffer) {
	t.Helper()
	srv, buf := newServer(t, cfg)
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var o order
		if err := c.Decode(&o); err != nil {
			return err
		}
		return c.JSON(200, o)
	})
	return srv, buf
}

const jsonType = "application/json"

func TestDecode_Valid(t *testing.T) {
	srv, _ := serveDecode(t, httpserver.Config{})

	res := do(t, srv, "POST", "/x", `{"name":"a","qty":2,"ship":{"city":"Lima"}}`,
		"Content-Type", "application/json; charset=utf-8")

	if res.Status != 200 {
		t.Fatalf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
	var got order
	if err := json.Unmarshal(res.Env.Data, &got); err != nil {
		t.Fatalf("data %q: %v", res.Env.Data, err)
	}
	if got.Name != "a" || got.Qty != 2 || got.Ship.City != "Lima" || got.Bill != nil {
		t.Errorf("order = %+v, want name a, qty 2, ship.city Lima, no bill", got)
	}
}

func TestDecode_TrailingWhitespace_Valid(t *testing.T) {
	srv, _ := serveDecode(t, httpserver.Config{})

	res := do(t, srv, "POST", "/x", "{\"name\":\"a\"}   \n", "Content-Type", jsonType)

	if res.Status != 200 {
		t.Errorf("status = %d, want 200 (body %q)", res.Status, res.Body)
	}
}

func TestDecode_Refused(t *testing.T) {
	tests := []struct {
		name            string
		giveContentType string
		giveBody        string
		wantFields      map[string]string
	}{
		{"text", "text/plain", `{}`, map[string]string{"body": "Expected application/json"}},
		{"no content type", "", `{}`, map[string]string{"body": "Expected application/json"}},
		{"empty", jsonType, "", map[string]string{"body": "Required"}},
		{"blank", jsonType, " \n", map[string]string{"body": "Required"}},
		{"cut short", jsonType, `{"name":`, map[string]string{"body": "Malformed JSON"}},
		{"not json", jsonType, `nope`, map[string]string{"body": "Malformed JSON"}},
		{"unknown field", jsonType, `{"nmae":"a"}`, map[string]string{"body": "Unknown field"}},
		{"wrong type", jsonType, `{"qty":"two"}`, map[string]string{"qty": "Wrong type"}},
		{"nested wrong type", jsonType, `{"ship":{"city":5}}`, map[string]string{"ship.city": "Wrong type"}},
		{"whole value wrong type", jsonType, `[1]`, map[string]string{"body": "Wrong type"}},
		{"second value", jsonType, `{"name":"a"} {"name":"b"}`, map[string]string{"body": "Trailing data"}},
		{"garbage after", jsonType, `{"name":"a"} x`, map[string]string{"body": "Trailing data"}},
	}
	srv, _ := serveDecode(t, httpserver.Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var headers []string
			if tt.giveContentType != "" {
				headers = []string{"Content-Type", tt.giveContentType}
			}

			res := do(t, srv, "POST", "/x", tt.giveBody, headers...)

			wantCode(t, res, 400, 90102)
			if !maps.Equal(res.Env.Error.Fields, tt.wantFields) {
				t.Errorf("fields = %v, want %v", res.Env.Error.Fields, tt.wantFields)
			}
			if res.Env.Error.Metadata != nil {
				t.Errorf("metadata = %v, want none", res.Env.Error.Metadata)
			}
		})
	}
}

func TestDecode_NilRequestBody_Required(t *testing.T) {
	srv, _ := serveDecode(t, httpserver.Config{})
	// Unlike httptest.NewRequest, http.NewRequest leaves Body nil when given no reader.
	req, err := http.NewRequest("POST", "/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", jsonType)

	res, err := srv.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	var env envelope
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		t.Fatalf("answer is not an envelope (status %d): %v", res.StatusCode, err)
	}
	if res.StatusCode != 400 || env.Error == nil || env.Error.Fields["body"] != "Required" {
		t.Errorf("answer = %d %+v, want 400 with body: Required", res.StatusCode, env.Error)
	}
}

func TestDecode_TooLarge(t *testing.T) {
	srv, _ := serveDecode(t, httpserver.Config{BodyLimit: 64})
	// A valid order of exactly n bytes: the name is padded.
	sized := func(n int) string {
		const frame = `{"name":""}`
		return `{"name":"` + strings.Repeat("a", n-len(frame)) + `"}`
	}

	res := do(t, srv, "POST", "/x", sized(65), "Content-Type", jsonType)

	wantCode(t, res, 400, 90102)
	if !maps.Equal(res.Env.Error.Fields, map[string]string{"body": "Too large"}) {
		t.Errorf("fields = %v, want body: Too large", res.Env.Error.Fields)
	}
	if !maps.Equal(res.Env.Error.Metadata, map[string]string{"maxBytes": "64"}) {
		t.Errorf("metadata = %v, want maxBytes: 64", res.Env.Error.Metadata)
	}
	if res := do(t, srv, "POST", "/x", sized(64), "Content-Type", jsonType); res.Status != 200 {
		t.Errorf("a body of exactly the limit: status = %d, want 200 (body %q)", res.Status, res.Body)
	}
}

func TestDecode_TooLarge_ValueThenWhitespace(t *testing.T) {
	srv, _ := serveDecode(t, httpserver.Config{BodyLimit: 16})
	// The value ends inside the limit and only blanks pass it: the limit still holds.
	body := `{"name":"a"}` + strings.Repeat(" ", 10)

	res := do(t, srv, "POST", "/x", body, "Content-Type", jsonType)

	wantCode(t, res, 400, 90102)
	if res.Env.Error.Fields["body"] != "Too large" {
		t.Errorf("fields = %v, want body: Too large", res.Env.Error.Fields)
	}
}

func TestDecode_LongUnknownField_CutInLog(t *testing.T) {
	srv, buf := serveDecode(t, httpserver.Config{})
	body := `{"` + strings.Repeat("x", 10000) + `":1}`

	res := do(t, srv, "POST", "/x", body, "Content-Type", jsonType)

	wantCode(t, res, 400, 90102)
	if res.Env.Error.Fields["body"] != "Unknown field" {
		t.Errorf("fields = %v, want body: Unknown field", res.Env.Error.Fields)
	}
	if strings.Contains(res.Body, "xxxx") {
		t.Errorf("the answer repeats the client's field name: %q", res.Body)
	}
	field, _ := group(t, oneLine(t, buf), "error")["field"].(string)
	if len(field) != 64 {
		t.Errorf("error.field has %d bytes, want 64", len(field))
	}
}

func TestDecode_Refused_NeverLogsValues(t *testing.T) {
	srv, buf := serveDecode(t, httpserver.Config{})

	do(t, srv, "POST", "/x", `{"name":"secret-value" "qty":1}`, "Content-Type", jsonType)

	if raw := buf.b.String(); strings.Contains(raw, "secret-value") {
		t.Errorf("the log repeats a value of the body: %s", raw)
	}
}

func TestDecode_FaultFromUnmarshal_Unchanged(t *testing.T) {
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		var v struct {
			Name checkedName `json:"name"`
		}
		if err := c.Decode(&v); err != nil {
			return err
		}
		return c.JSON(200, v)
	})

	res := do(t, srv, "POST", "/x", `{"name":"a"}`, "Content-Type", jsonType)

	wantCode(t, res, 400, 30104)
}

func TestDecode_NotPointer_Internal(t *testing.T) {
	srv, buf := newServer(t, httpserver.Config{})
	srv.Group("").Post("/x", func(c *httpserver.Ctx) error {
		if err := c.Decode(order{}); err != nil {
			return err
		}
		return c.JSON(200, "ok")
	})

	res := do(t, srv, "POST", "/x", `{}`, "Content-Type", jsonType)

	wantCode(t, res, 500, 12)
	if got := group(t, oneLine(t, buf), "error")["code"]; got != 90109.0 {
		t.Errorf("error.code = %v, want 90109", got)
	}
}

func TestQueryInt(t *testing.T) {
	tests := []struct {
		giveQuery  string
		want       int
		wantFields map[string]string
	}{
		{"", 10, nil},
		{"?n=", 10, nil},
		{"?n=5", 5, nil},
		{"?n=-3", -3, nil},
		{"?n=five", 0, map[string]string{"n": "Not an integer"}},
		{"?n=99999999999999999999", 0, map[string]string{"n": "Not an integer"}},
	}
	srv, _ := newServer(t, httpserver.Config{})
	srv.Group("").Get("/x", func(c *httpserver.Ctx) error {
		n, err := c.QueryInt("n", 10)
		if err != nil {
			return err
		}
		return c.JSON(200, n)
	})
	for _, tt := range tests {
		t.Run(tt.giveQuery, func(t *testing.T) {
			res := do(t, srv, "GET", "/x"+tt.giveQuery, "")

			if tt.wantFields != nil {
				wantCode(t, res, 400, 90103)
				if !maps.Equal(res.Env.Error.Fields, tt.wantFields) {
					t.Errorf("fields = %v, want %v", res.Env.Error.Fields, tt.wantFields)
				}
				return
			}
			var got int
			if err := json.Unmarshal(res.Env.Data, &got); err != nil || res.Status != 200 {
				t.Fatalf("answer = %d %q, want 200 with a number", res.Status, res.Body)
			}
			if got != tt.want {
				t.Errorf("n = %d, want %d", got, tt.want)
			}
		})
	}
}
