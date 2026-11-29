package fault_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// Codes of this file; module 301 belongs to it.
var (
	errLogOrderNotFound = fault.Define(30101, fault.NotFound, "Order not found")
	errLogPublish       = fault.Define(30102, fault.Internal, "Cannot publish an order event")
	errLogStore         = fault.Define(30103, fault.Internal, "Cannot store an order")
	errLogInvalid       = fault.Define(30104, fault.InvalidArgument, "The order is invalid")
)

// logLine logs err the way a program does, as slog.Any("err", err) through the JSON handler, and
// returns the raw line.
func logLine(t *testing.T, err error) string {
	t.Helper()
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", slog.Any("err", err))
	return buf.String()
}

// loggedErr is what a log pipeline sees under "err": the line decoded, so the test checks the
// structure and not the spelling.
func loggedErr(t *testing.T, err error) map[string]any {
	t.Helper()
	var m map[string]any
	if jerr := json.Unmarshal([]byte(logLine(t, err)), &m); jerr != nil {
		t.Fatalf("the log line is not JSON: %v", jerr)
	}
	got, ok := m["err"].(map[string]any)
	if !ok {
		t.Fatalf(`m["err"] = %#v, want a group`, m["err"])
	}
	return got
}

func TestLogValue_Fault_GroupWithCodeMessagePairs(t *testing.T) {
	got := loggedErr(t, fault.New(errLogOrderNotFound, "orderID", 42))

	want := map[string]any{"code": float64(30101), "message": "Order not found", "orderID": float64(42)}
	if !reflect.DeepEqual(got, want) {
		t.Errorf(`m["err"] = %v, want %v`, got, want)
	}
}

func TestLogValue_Metadata_NestedGroup(t *testing.T) {
	got := loggedErr(t, fault.New(errLogOrderNotFound, fault.Metadata{"retryAfter": "30"}))

	want := map[string]any{"retryAfter": "30"}
	if !reflect.DeepEqual(got["metadata"], want) {
		t.Errorf(`err["metadata"] = %v, want %v`, got["metadata"], want)
	}
}

func TestLogValue_Metadata_SortedByKey(t *testing.T) {
	// A decoded map has no order, so this one checks the line itself: the same fault must log the
	// same line on every run.
	line := logLine(t, fault.New(errLogOrderNotFound, fault.Metadata{"b": "2", "c": "3", "a": "1"}))

	want := `"metadata":{"a":"1","b":"2","c":"3"}`
	if !strings.Contains(line, want) {
		t.Errorf("line = %s, want it to contain %s", line, want)
	}
}

func TestLogValue_NoMetadataNoCause_KeysAbsent(t *testing.T) {
	got := loggedErr(t, fault.New(errLogOrderNotFound))

	for _, key := range []string{"metadata", "cause"} {
		if _, ok := got[key]; ok {
			t.Errorf("err has a %q key, want none: %v", key, got)
		}
	}
}

func TestLogValue_PlainCause_Text(t *testing.T) {
	got := loggedErr(t, fault.Wrap(errors.New("dial tcp: refused"), errLogPublish))

	if got["cause"] != "dial tcp: refused" {
		t.Errorf(`err["cause"] = %v, want the text of the plain error`, got["cause"])
	}
}

func TestLogValue_FieldsCause_Text(t *testing.T) {
	got := loggedErr(t, fault.Wrap(fault.Fields{"items": "At least one item"}, errLogInvalid))

	if got["cause"] != "items: At least one item" {
		t.Errorf(`err["cause"] = %v, want the text of the Fields`, got["cause"])
	}
}

func TestLogValue_NestedCauses_NestedGroups(t *testing.T) {
	err := fault.Wrap(fault.Wrap(errors.New("disk full"), errLogStore, "table", "orders"), errLogPublish)

	got := loggedErr(t, err)

	inner, ok := got["cause"].(map[string]any)
	if !ok {
		t.Fatalf(`err["cause"] = %#v, want a group`, got["cause"])
	}
	if got["code"] != float64(30102) {
		t.Errorf(`err["code"] = %v, want 30102`, got["code"])
	}
	if inner["code"] != float64(30103) {
		t.Errorf(`cause["code"] = %v, want 30103`, inner["code"])
	}
	if inner["table"] != "orders" {
		t.Errorf(`cause["table"] = %v, want the inner pair`, inner["table"])
	}
	if inner["cause"] != "disk full" {
		t.Errorf(`cause["cause"] = %v, want "disk full"`, inner["cause"])
	}
}

func TestLogValue_BadPair_KeptUnderBadKey(t *testing.T) {
	// Error() shows the same !BADKEY, so a log line and the text of the fault agree.
	got := loggedErr(t, fault.New(errLogOrderNotFound, "orderID"))

	if got["!BADKEY"] != "orderID" {
		t.Errorf(`err["!BADKEY"] = %v, want "orderID"`, got["!BADKEY"])
	}
}

func TestLogValue_ReservedKey_KeptUnderBangKeyAndCodeIntact(t *testing.T) {
	got := loggedErr(t, fault.New(errLogOrderNotFound, "code", "ABC123"))

	if got["code"] != float64(30101) {
		t.Errorf(`err["code"] = %v, want the fault's number 30101`, got["code"])
	}
	if got["!code"] != "ABC123" {
		t.Errorf(`err["!code"] = %v, want "ABC123"`, got["!code"])
	}
}

func TestLogValue_SlogAttr_LoggedUnderItsKey(t *testing.T) {
	got := loggedErr(t, fault.New(errLogOrderNotFound, slog.Int("orderID", 42)))

	if got["orderID"] != float64(42) {
		t.Errorf(`err["orderID"] = %v, want 42`, got["orderID"])
	}
}
