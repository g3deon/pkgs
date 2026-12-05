package messaging_test

import (
	"context"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

type paid struct {
	OrderID string `json:"orderID"`
}

func jsonMessage(body string) messaging.Message {
	return messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte(body), Attempt: 1}
}

func TestJSON_Decodes(t *testing.T) {
	t.Parallel()
	var got paid
	var calls int
	handler := messaging.JSON(func(_ context.Context, msg messaging.Message, v paid) error {
		calls++
		got = v
		if msg.ID != "evt-1" {
			t.Errorf("msg.ID = %q, want the message passed through", msg.ID)
		}
		return nil
	})

	err := handler(context.Background(), jsonMessage(`{"orderID":"7","extra":1}`))

	if err != nil {
		t.Fatalf("handler error = %v", err)
	}
	if calls != 1 || got != (paid{OrderID: "7"}) {
		t.Errorf("handler ran %d times with %+v, want once with {OrderID:7}", calls, got)
	}
}

func TestJSON_ReturnsTheHandlersError(t *testing.T) {
	t.Parallel()
	handler := messaging.JSON(func(context.Context, messaging.Message, paid) error { return failure })

	err := handler(context.Background(), jsonMessage(`{"orderID":"7"}`))

	if err != failure {
		t.Errorf("error = %v, want the handler's own", err)
	}
}

func TestJSON_Malformed(t *testing.T) {
	t.Parallel()
	var calls int
	handler := messaging.JSON(func(context.Context, messaging.Message, paid) error {
		calls++
		return nil
	})

	err := handler(context.Background(), jsonMessage(`{"orderID":"s3cr3t`))

	requireRefusal(t, err, messaging.ErrDecode, "topic", "order.paid", "Malformed JSON")
	if !strings.Contains(err.Error(), " type=messaging_test.paid") {
		t.Errorf("error = %q, want the pair type=messaging_test.paid", err)
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("error = %q, want no byte of the payload", err)
	}
	if calls != 0 {
		t.Errorf("handler ran %d times, want 0", calls)
	}

	// Through Process: a body that can never decode goes straight to the dead-letter queue.
	cfg := processConfig(t)
	sub := messaging.Subscription{Queue: "orders.markPaid", Handler: handler}
	out := messaging.Process(context.Background(), cfg, sub, jsonMessage(`{"orderID":"s3cr3t`))
	if out.Action != messaging.DeadLetter {
		t.Fatalf("Action = %v, want deadLetter", out.Action)
	}
	if got := out.Message.Headers[messaging.HeaderReason]; got != "permanent" {
		t.Errorf("%s = %q, want permanent", messaging.HeaderReason, got)
	}
	if got := out.Message.Headers[messaging.HeaderError]; got != "90812" {
		t.Errorf("%s = %q, want 90812", messaging.HeaderError, got)
	}
}

func TestJSON_WrongType(t *testing.T) {
	t.Parallel()
	var calls int
	handler := messaging.JSON(func(context.Context, messaging.Message, paid) error {
		calls++
		return nil
	})

	err := handler(context.Background(), jsonMessage(`{"orderID":7}`))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	if strings.Contains(err.Error(), " field=orderID") == jsonV2 {
		t.Errorf("error = %q, want the pair field=orderID on json v1 and no pair on json v2", err)
	}
	if calls != 0 {
		t.Errorf("handler ran %d times, want 0", calls)
	}
}

func TestJSON_WrongTypeAtTheRoot(t *testing.T) {
	t.Parallel()
	handler := messaging.JSON(func(context.Context, messaging.Message, paid) error { return nil })

	err := handler(context.Background(), jsonMessage(`7`))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
	if strings.Contains(err.Error(), " field=") {
		t.Errorf("error = %q, want no field when there is no path", err)
	}
}

func TestJSON_EmptyBody(t *testing.T) {
	t.Parallel()
	handler := messaging.JSON(func(context.Context, messaging.Message, paid) error { return nil })

	err := handler(context.Background(), jsonMessage(``))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Malformed JSON", "")
}

// A map key is payload: a type error inside a map must not name it in the field pair.
func TestJSON_WrongTypeInAMapNeverQuotesTheKey(t *testing.T) {
	t.Parallel()
	type tagged struct {
		M map[string]int `json:"m"`
	}
	handler := messaging.JSON(func(context.Context, messaging.Message, tagged) error { return nil })

	err := handler(context.Background(), jsonMessage(`{"m":{"s3cr3t":"x"}}`))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("error = %q, want no key of the payload", err)
	}
}

// A slice index is payload position, not a field name: the pair holds struct fields only.
func TestJSON_WrongTypeInASliceNeverHoldsTheIndex(t *testing.T) {
	t.Parallel()
	type tagged struct {
		Items []int `json:"items"`
	}
	handler := messaging.JSON(func(context.Context, messaging.Message, tagged) error { return nil })

	err := handler(context.Background(), jsonMessage(`{"items":[1,2,"x"]}`))

	requireRefusal(t, err, messaging.ErrDecode, "reason", "Wrong type", "")
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	if strings.Contains(err.Error(), " field=items") == jsonV2 || strings.Contains(err.Error(), "items.") || strings.Contains(err.Error(), "[") {
		t.Errorf("error = %q, want the pair field=items (json v1 only) and no index", err)
	}
}

// The pair "field" is the path of the type's own JSON names: the name in the json tag, else the Go field's
// name, joined by dots for nested structs. It is never the payload's spelling, which can differ (JSON
// matches keys ignoring case) and is the publisher's to choose.
func TestJSON_FieldPairIsTheTypesJSONName(t *testing.T) {
	t.Parallel()
	type line struct {
		Price int `json:"unitPrice"`
	}
	type order struct {
		OrderID string `json:"orderID"`
		Amount  int    // no tag: the Go name
		Line    line   `json:"line"`
		Note    string `json:"-"`
	}
	tests := []struct {
		name      string
		giveBody  string
		wantField string
	}{
		{"tagged", `{"orderID":7}`, "orderID"},
		{"untagged", `{"Amount":"x"}`, "Amount"},
		{"nested", `{"line":{"unitPrice":"x"}}`, "line.unitPrice"},
		{"payload key in other case, tagged", `{"ORDERID":7}`, "orderID"},
		{"payload key in other case, untagged", `{"amount":"x"}`, "Amount"},
		{"payload key in other case, nested", `{"LINE":{"UNITPRICE":"x"}}`, "line.unitPrice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handler := messaging.JSON(func(context.Context, messaging.Message, order) error { return nil })

			err := handler(context.Background(), jsonMessage(tt.giveBody))

			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			requireField(t, err, tt.wantField)
		})
	}
}

// The pair "type" is reflect.Type.String() of T: the package's name (not its path) and the type's name.
func TestJSON_TypePair(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		handler  messaging.Handler
		wantType string
	}{
		{"named struct", messaging.JSON(func(context.Context, messaging.Message, paid) error { return nil }), "messaging_test.paid"},
		{"slice", messaging.JSON(func(context.Context, messaging.Message, []paid) error { return nil }), "[]messaging_test.paid"},
		{"pointer", messaging.JSON(func(context.Context, messaging.Message, *paid) error { return nil }), "*messaging_test.paid"},
		{"built-in", messaging.JSON(func(context.Context, messaging.Message, map[string]int) error { return nil }), "map[string]int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.handler(context.Background(), jsonMessage(`{`))

			requireRefusal(t, err, messaging.ErrDecode, "type", tt.wantType, "Malformed JSON")
		})
	}
}
