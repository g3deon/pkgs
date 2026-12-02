package messaging_test

import (
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

func TestCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveCode    fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{messaging.ErrInvalidConfig, 90801, fault.InvalidArgument, "Invalid messaging setting"},
		{messaging.ErrInvalidMessage, 90802, fault.InvalidArgument, "The message is invalid"},
		{messaging.ErrInvalidSubscription, 90803, fault.InvalidArgument, "The subscription is invalid"},
		{messaging.ErrClosed, 90804, fault.FailedPrecondition, "The broker is closed"},
		{messaging.ErrCanceled, 90805, fault.Canceled, "The messaging call was canceled"},
		{messaging.ErrTimeout, 90806, fault.DeadlineExceeded, "The messaging call timed out"},
		{messaging.ErrUnavailable, 90807, fault.Unavailable, "The message broker is unavailable"},
		{messaging.ErrPublish, 90808, fault.Internal, "The broker refused the message"},
		{messaging.ErrTopology, 90809, fault.Internal, "Cannot declare the broker topology"},
		{messaging.ErrPanic, 90810, fault.Internal, "A message handler panicked"},
		{messaging.ErrHandlerTimeout, 90811, fault.DeadlineExceeded, "A message handler ran out of time"},
		{messaging.ErrDecode, 90812, fault.InvalidArgument, "The message body cannot be decoded"},
		{messaging.ErrShutdownTimeout, 90813, fault.DeadlineExceeded, "Handlers did not finish before the shutdown deadline"},
	}
	for _, tt := range tests {
		t.Run(tt.wantMessage, func(t *testing.T) {
			t.Parallel()
			if got := tt.giveCode.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.giveCode.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.giveCode.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}
