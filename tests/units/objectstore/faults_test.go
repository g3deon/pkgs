package objectstore_test

import (
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

func TestCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveCode    fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"invalid key", objectstore.ErrInvalidKey, 91401, fault.InvalidArgument, "Invalid object key"},
		{"invalid content type", objectstore.ErrInvalidContentType, 91402, fault.InvalidArgument, "Invalid content type"},
		{"not found", objectstore.ErrNotFound, 91403, fault.NotFound, "Object not found"},
		{"key conflict", objectstore.ErrKeyConflict, 91404, fault.FailedPrecondition, "The key is a parent or a child of another key"},
		{"body read", objectstore.ErrBodyRead, 91405, fault.InvalidArgument, "Cannot read the content to store"},
		{"canceled", objectstore.ErrCanceled, 91406, fault.Canceled, "The object store call was canceled"},
		{"timeout", objectstore.ErrTimeout, 91407, fault.DeadlineExceeded, "The object store call timed out"},
		{"unavailable", objectstore.ErrUnavailable, 91408, fault.Unavailable, "The object store is unavailable"},
		{"access denied", objectstore.ErrAccessDenied, 91409, fault.Internal, "The object store refused access"},
		{"storage", objectstore.ErrStorage, 91410, fault.Internal, "Object store failure"},
		{"invalid config", objectstore.ErrInvalidConfig, 91411, fault.InvalidArgument, "Invalid object store setting"},
		{"open", objectstore.ErrOpen, 91412, fault.Internal, "Cannot open the object store"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
