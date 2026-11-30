package snowflake_test

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/snowflake"
)

const epochMillis = 1288834974657
const exampleID snowflake.ID = 2127372066616274945 // 2026-11-30T12:00:00Z, node 7, sequence 1

func TestParse_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveText string
		wantID   snowflake.ID
	}{
		{"one", "1", 1},
		{"example", "2127372066616274945", exampleID},
		{"largest", "9223372036854775807", 9223372036854775807},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := snowflake.Parse(tt.giveText)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.giveText, err)
			}
			if got != tt.wantID {
				t.Errorf("Parse(%q) = %d, want %d", tt.giveText, got, tt.wantID)
			}
		})
	}
}

func TestParse_Invalid(t *testing.T) {
	t.Parallel()
	const (
		wantEmpty = "90501 Invalid ID reason=Empty"
		wantShape = "90501 Invalid ID reason=Not a decimal number"
		wantRange = "90501 Invalid ID reason=Out of range"
	)
	tests := []struct {
		name     string
		giveText string
		wantText string
	}{
		{"empty", "", wantEmpty},
		{"letters", "abc", wantShape},
		{"plus sign", "+1", wantShape},
		{"minus sign", "-1", wantShape},
		{"leading zero", "01", wantShape},
		{"leading space", " 1", wantShape},
		{"trailing space", "1 ", wantShape},
		{"decimal point", "1.0", wantShape},
		{"hexadecimal", "0x1f", wantShape},
		{"full-width digit", "１", wantShape},
		{"underscore", "1_000", wantShape},
		{"long with a letter", strings.Repeat("1", 40) + "a", wantShape},
		{"zero", "0", wantRange},
		{"one past the largest", "9223372036854775808", wantRange},
		{"twenty digits", "99999999999999999999", wantRange},
		{"one MiB of digits", "1" + strings.Repeat("0", 1<<20), wantRange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := snowflake.Parse(tt.giveText)
			if err == nil {
				t.Fatalf("Parse(%.20q) = %d, want an error", tt.giveText, got)
			}
			if got != 0 {
				t.Errorf("ID = %d, want 0 with an error", got)
			}
			if !fault.Is(err, snowflake.ErrInvalidID) {
				t.Errorf("fault.Is(err, ErrInvalidID) = false, err = %v", err)
			}
			if text := err.Error(); text != tt.wantText {
				t.Errorf("err = %q, want %q", text, tt.wantText)
			}
		})
	}
}

func TestParse_TextNeverInError(t *testing.T) {
	t.Parallel()
	const give = "s3cr3t-token"
	_, err := snowflake.Parse(give)
	if err == nil {
		t.Fatalf("Parse(%q) error = nil, want an error", give)
	}
	if strings.Contains(err.Error(), give) {
		t.Errorf("err = %q, holds the text given", err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
	if strings.Contains(buf.String(), give) {
		t.Errorf("log line = %s, holds the text given", buf.String())
	}
}

func TestID_String(t *testing.T) {
	t.Parallel()
	const want = "2127372066616274945"
	if got := exampleID.String(); got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got := fmt.Sprint(exampleID); got != want {
		t.Errorf("fmt.Sprint = %q, want %q", got, want)
	}
}

func TestID_TimeAndNode(t *testing.T) {
	t.Parallel()
	got := exampleID.Time()
	if want := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("Time() = %v, want %v", got, want)
	}
	if got.Location() != time.UTC {
		t.Errorf("Time().Location() = %v, want UTC", got.Location())
	}
	if got := exampleID.Node(); got != 7 {
		t.Errorf("Node() = %d, want 7", got)
	}
	if got, want := snowflake.ID(0).Time(), time.UnixMilli(epochMillis); !got.Equal(want) {
		t.Errorf("ID(0).Time() = %v, want the epoch %v", got, want)
	}
	if got := snowflake.ID(1023 << 12).Node(); got != 1023 {
		t.Errorf("ID(1023<<12).Node() = %d, want 1023", got)
	}
}

type payload struct {
	ID     snowflake.ID         `json:"id"`
	IDs    []snowflake.ID       `json:"ids"`
	Counts map[snowflake.ID]int `json:"counts"`
}

func TestID_JSON_RoundTrip(t *testing.T) {
	t.Parallel()
	const wantJSON = `{"id":"2127372066616274945","ids":["1","2"],"counts":{"7":1}}`
	give := payload{ID: exampleID, IDs: []snowflake.ID{1, 2}, Counts: map[snowflake.ID]int{7: 1}}

	got, err := json.Marshal(give)
	if err != nil {
		t.Fatalf("Marshal error = %v", err)
	}
	if string(got) != wantJSON {
		t.Errorf("Marshal = %s, want %s", got, wantJSON)
	}

	var back payload
	if err := json.Unmarshal(got, &back); err != nil {
		t.Fatalf("Unmarshal error = %v", err)
	}
	if !reflect.DeepEqual(back, give) {
		t.Errorf("Unmarshal = %+v, want %+v", back, give)
	}
}

func TestID_UnmarshalJSON_Refusals(t *testing.T) {
	t.Parallel()
	type body struct {
		ID snowflake.ID `json:"id"`
	}

	t.Run("a number", func(t *testing.T) {
		t.Parallel()
		var got body
		err := json.Unmarshal([]byte(`{"id":2127372066616274945}`), &got)
		if !errors.As(err, new(*json.UnmarshalTypeError)) {
			t.Errorf("err = %v, want a *json.UnmarshalTypeError", err)
		}
	})

	for _, tt := range []struct{ name, giveJSON string }{
		{"leading zero", `{"id":"01"}`},
		{"letters", `{"id":"abc"}`},
		{"empty string", `{"id":""}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got body
			err := json.Unmarshal([]byte(tt.giveJSON), &got)
			if !fault.Is(err, snowflake.ErrInvalidID) {
				t.Errorf("fault.Is(err, ErrInvalidID) = false, err = %v", err)
			}
			if got.ID != 0 {
				t.Errorf("ID = %d, want it unchanged (0) after a refusal", got.ID)
			}
		})
	}

	t.Run("null", func(t *testing.T) {
		t.Parallel()
		var got body
		if err := json.Unmarshal([]byte(`{"id":null}`), &got); err != nil {
			t.Fatalf("Unmarshal error = %v, want nil (the caller refuses zero)", err)
		}
		if got.ID != 0 {
			t.Errorf("ID = %d, want 0", got.ID)
		}
	})
}

func TestID_Database(t *testing.T) {
	t.Parallel()
	v, err := driver.DefaultParameterConverter.ConvertValue(exampleID)
	if err != nil {
		t.Fatalf("ConvertValue error = %v", err)
	}
	if n, ok := v.(int64); !ok || n != 2127372066616274945 {
		t.Errorf("ConvertValue = %#v, want int64(2127372066616274945)", v)
	}

	var fromInt sql.Null[snowflake.ID]
	if err := fromInt.Scan(int64(5)); err != nil {
		t.Fatalf("Scan(int64) error = %v", err)
	}
	if fromInt.V != 5 || !fromInt.Valid {
		t.Errorf("Scan(int64(5)) = %+v, want V 5 and Valid", fromInt)
	}

	var fromBytes sql.Null[snowflake.ID]
	if err := fromBytes.Scan([]byte("6")); err != nil {
		t.Fatalf("Scan([]byte) error = %v", err)
	}
	if fromBytes.V != 6 || !fromBytes.Valid {
		t.Errorf("Scan([]byte(\"6\")) = %+v, want V 6 and Valid", fromBytes)
	}
}
