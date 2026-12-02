package kvstore_test

import (
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

func TestCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		give         fault.Code
		wantNumber   int
		wantKind     fault.Code
		wantMessage  string
		wantExpected bool
	}{
		{"ErrInvalidArgument", kvstore.ErrInvalidArgument, 91001, fault.InvalidArgument, "Invalid key-value store argument", true},
		{"ErrNotCounter", kvstore.ErrNotCounter, 91002, fault.FailedPrecondition, "The value is not a counter", true},
		{"ErrClosed", kvstore.ErrClosed, 91003, fault.FailedPrecondition, "The key-value store is closed", true},
		{"ErrCanceled", kvstore.ErrCanceled, 91004, fault.Canceled, "The key-value store call was canceled", true},
		{"ErrTimeout", kvstore.ErrTimeout, 91005, fault.DeadlineExceeded, "The key-value store did not answer in time", false},
		{"ErrUnavailable", kvstore.ErrUnavailable, 91006, fault.Unavailable, "The key-value store is unavailable", false},
		{"ErrCommand", kvstore.ErrCommand, 91007, fault.Internal, "A key-value store command failed", false},
		{"ErrInvalidConfig", kvstore.ErrInvalidConfig, 91008, fault.InvalidArgument, "Invalid key-value store setting", true},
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
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
		})
	}
}
