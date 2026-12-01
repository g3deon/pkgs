package messaging_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

func TestValidName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give string
		want bool
	}{
		{"order.paid", true},
		{"user.emailUpdated", true},
		{"my-svc.order_paid", true},
		{"a", true},
		{"amq.topic", true}, // a driver's exchange has the amq. rule, a name does not
		{strings.Repeat("a", 200), true},
		{"", false},
		{"a..b", false},
		{".a", false},
		{"a.", false},
		{"a b", false},
		{"order.*", false},
		{"order.#", false},
		{"order.*x", false},
		{"or#der.paid", false},
		{"ordér.paid", false},
		{strings.Repeat("a", 201), false},
	}
	for _, tt := range tests {
		if got := messaging.ValidName(tt.give); got != tt.want {
			t.Errorf("ValidName(%.20q, %d bytes) = %t, want %t", tt.give, len(tt.give), got, tt.want)
		}
	}
}
