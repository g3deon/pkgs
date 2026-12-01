package notify_test

import (
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

func TestCodes_NumbersKindsMessages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		give        fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"invalid message", notify.ErrInvalidMessage, 91201, fault.InvalidArgument, "The message is invalid"},
		{"invalid config", notify.ErrInvalidConfig, 91202, fault.InvalidArgument, "Invalid notify setting"},
		{"canceled", notify.ErrCanceled, 91203, fault.Canceled, "Sending was canceled"},
		{"timeout", notify.ErrTimeout, 91204, fault.DeadlineExceeded, "Sending timed out"},
		{"unavailable", notify.ErrUnavailable, 91205, fault.Unavailable, "The message service is unavailable"},
		{"rate limited", notify.ErrRateLimited, 91206, fault.Unavailable, "The message service is limiting the rate"},
		{"unauthorized", notify.ErrUnauthorized, 91207, fault.Internal, "The message service refused the credentials"},
		{"recipient refused", notify.ErrRecipientRefused, 91208, fault.Internal, "The message service refused a recipient"},
		{"rejected", notify.ErrRejected, 91209, fault.Internal, "The message service refused the message"},
		{"tls", notify.ErrTLS, 91210, fault.Internal, "Cannot secure the connection to the message service"},
		{"protocol", notify.ErrProtocol, 91211, fault.Internal, "The message service answered unexpectedly"},
		{"maybe sent", notify.ErrMaybeSent, 91212, fault.Unavailable, "The message may have been sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}

// Only what the caller causes may reach a client as it is: a provider outcome would tell an
// anonymous caller whether a mailbox or a number exists (design, question 2).
func TestCodes_Expected(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		give         fault.Code
		wantExpected bool
	}{
		{"invalid message", notify.ErrInvalidMessage, true},
		{"invalid config", notify.ErrInvalidConfig, true},
		{"canceled", notify.ErrCanceled, true},
		{"timeout", notify.ErrTimeout, false},
		{"unavailable", notify.ErrUnavailable, false},
		{"rate limited", notify.ErrRateLimited, false},
		{"unauthorized", notify.ErrUnauthorized, false},
		{"recipient refused", notify.ErrRecipientRefused, false},
		{"rejected", notify.ErrRejected, false},
		{"tls", notify.ErrTLS, false},
		{"protocol", notify.ErrProtocol, false},
		{"maybe sent", notify.ErrMaybeSent, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
		})
	}
}
