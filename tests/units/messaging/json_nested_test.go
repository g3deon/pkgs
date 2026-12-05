package messaging_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// refuse decodes body into a T and returns the refusal.
func refuse[T any](body string) error {
	handler := messaging.JSON(func(context.Context, messaging.Message, T) error { return nil })
	return handler(context.Background(), jsonMessage(body))
}

// requireField checks that err is an ErrDecode "Wrong type". want is the pair on json v1, where the pair is
// the decoder's own path of names; an empty want is no pair at all. On json v2 no field is ever named, so
// the pair must be absent whatever want is.
func requireField(t *testing.T, err error, want string) {
	t.Helper()
	// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
	if jsonV2 {
		want = ""
	}
	if want == "" {
		requireRefusalNoField(t, err, "Wrong type")
		return
	}
	requireRefusal(t, err, messaging.ErrDecode, "field", want, "Wrong type")
}

// payment holds a currency.Amount, a type with its own UnmarshalJSON, next to a member that has the
// name of the Amount's inner one ("currency").
type payment struct {
	Currency string          `json:"currency"`
	Total    currency.Amount `json:"total"`
}

// line is the "alias" idiom: an UnmarshalJSON that fills defaults and decodes through a type that has
// no method, so a type error comes from the inner decode with a Field relative to the line.
type line struct {
	ID  int `json:"id"`
	Qty int `json:"qty"`
}

func (l *line) UnmarshalJSON(b []byte) error {
	type alias line
	a := alias{Qty: 1}
	if err := json.Unmarshal(b, &a); err != nil {
		return err
	}
	*l = line(a)
	return nil
}

type order struct {
	ID    string `json:"id"`
	Lines []line `json:"lines"`
}

// The path of a type error inside a type with its own UnmarshalJSON starts at the body, not at the
// method's type: json v1 prefixes the method's Field with the holder's path ("total.currency", where a
// walk of the Field from the root would name Payment.Currency instead). json v2 passes on the method's
// own error, whose Field is relative to the type or invented; json v2 names no field at all, so there is
// no pair there (lead engineer, 2026-12-05).
func TestJSON_FieldPairInsideATypeWithItsOwnUnmarshalJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		run       func(string) error
		giveBody  string
		wantField string // json v1
	}{
		{"alias idiom, a member that is a root member too", refuse[order], `{"id":"o1","lines":[{"id":"x"}]}`, "lines.id"},
		{"alias idiom, the other member", refuse[order], `{"lines":[{"id":1},{"qty":"x"}]}`, "lines.qty"},
		{"alias idiom, an element that is not an object", refuse[order], `{"lines":[5]}`, "lines"},
		{"alias idiom, another case", refuse[order], `{"id":"o1","lines":[{"ID":"x"}]}`, "lines.id"},
		{"Amount, the member of the root's name", refuse[payment], `{"total":{"amountMinor":5,"currency":214}}`, "total.currency"},
		{"Amount, the other member", refuse[payment], `{"total":{"amountMinor":"5","currency":"USD"}}`, "total.amountMinor"},
		{"Amount, not an object", refuse[payment], `{"total":"x"}`, "total"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := tt.wantField
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).

			err := tt.run(tt.giveBody)

			requireField(t, err, want)
		})
	}
}

type ambLeaf struct {
	N int `json:"n"`
}

type ambInner struct {
	A ambLeaf `json:"a"`
	N int     `json:"n"`
}

type amb struct {
	M map[string]ambInner `json:"m"`
}

// A map key that has a dot in it must not steer the pair to another field: the wrong value is
// Inner.N, whatever the sender made of the key. When the dotted Field reads two ways (the key
// "x.a" is also the member "a" of a key "x"), json v1 still names the member from the type, and json v2
// names no field.
func TestJSON_FieldPairIsNotSteeredByADottedKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveBody string
	}{
		{"the key looks like a member", `{"m":{"x.a":{"n":"s"}}}`},
		{"the key ends in a member's name", `{"m":{"za":{"n":"s"}}}`},
		{"the key is the member's name", `{"m":{"a":{"n":"s"}}}`},
		{"the key is all dots", `{"m":{"...":{"n":"s"}}}`},
		{"the key is empty", `{"m":{"":{"n":"s"}}}`},
		{"the key is a path to the other member", `{"m":{"a.n":{"n":"s"}}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := refuse[amb](tt.giveBody)

			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			requireField(t, err, "m.n")
		})
	}
}

// requireRefusalNoField checks that err is an ErrDecode with the reason and no field pair.
// requireRefusalNoField wants ErrDecode with exactly the pairs topic, type and reason, in that order: no
// "field" and no other pair that could carry the decoder's Field (no-field re-check JN-1).
func requireRefusalNoField(t *testing.T, err error, reason string) {
	t.Helper()
	text := ""
	if err != nil {
		text = err.Error()
	}
	if !fault.Is(err, messaging.ErrDecode) || !strings.HasSuffix(text, " reason="+reason) ||
		strings.Count(text, "=") != 3 || !strings.Contains(text, " topic=") || !strings.Contains(text, " type=") {
		t.Errorf("error = %v, want ErrDecode with only the pairs topic, type and reason %q", err, reason)
	}
}
