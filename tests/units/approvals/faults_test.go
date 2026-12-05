package approvals_test

import (
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

func TestFaults_NumberKindAndMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		give        fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"ErrMalformed", approvals.ErrMalformed, 91901, fault.InvalidArgument, "The approval receipt is malformed"},
		{"ErrUnsupportedSuite", approvals.ErrUnsupportedSuite, 91902, fault.InvalidArgument, "The approval suite is not supported"},
		{"ErrMismatch", approvals.ErrMismatch, 91903, fault.PermissionDenied, "The approval is for another action"},
		{"ErrExpired", approvals.ErrExpired, 91904, fault.PermissionDenied, "The approval has expired"},
		{"ErrNotYetValid", approvals.ErrNotYetValid, 91905, fault.PermissionDenied, "The approval is not valid yet"},
		{"ErrTTLTooLong", approvals.ErrTTLTooLong, 91906, fault.PermissionDenied, "The approval's lifetime is too long"},
		{"ErrUnknownKey", approvals.ErrUnknownKey, 91907, fault.PermissionDenied, "The approval key is not trusted"},
		{"ErrKeyRevoked", approvals.ErrKeyRevoked, 91908, fault.PermissionDenied, "The approval key is revoked"},
		{"ErrKeyNotAllowed", approvals.ErrKeyNotAllowed, 91909, fault.PermissionDenied, "The key may not sign this"},
		{"ErrAssertion", approvals.ErrAssertion, 91910, fault.PermissionDenied, "The passkey assertion is invalid"},
		{"ErrSignature", approvals.ErrSignature, 91911, fault.PermissionDenied, "The approval signature is invalid"},
		{"ErrReplay", approvals.ErrReplay, 91912, fault.PermissionDenied, "The approval was already used"},
		{"ErrCounter", approvals.ErrCounter, 91913, fault.PermissionDenied, "The passkey's signature counter did not increase"},
		{"ErrManifest", approvals.ErrManifest, 91914, fault.PermissionDenied, "The key manifest is invalid"},
		{"ErrInvalidConfig", approvals.ErrInvalidConfig, 91915, fault.InvalidArgument, "Invalid approvals setting"},
		{"ErrInvalidCall", approvals.ErrInvalidCall, 91916, fault.Internal, "Invalid call to approvals"},
		{"ErrInvalidArgs", approvals.ErrInvalidArgs, 91917, fault.InvalidArgument, "The action's arguments are not acceptable JSON"},
		{"ErrManifestStale", approvals.ErrManifestStale, 91918, fault.FailedPrecondition, "The trusted key manifest is too old or dated in the future"},
		{"ErrFactor", approvals.ErrFactor, 91919, fault.PermissionDenied, "A second factor of the approval is not proven"},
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

// The root package and its sub-packages expose each shared code under both names; fault.Is must
// agree whichever one a caller holds.
func TestFaults_SubPackageNamesAreTheSameCodes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give fault.Code
		want fault.Code
	}{
		{"jcs.ErrMalformed", jcs.ErrMalformed, approvals.ErrMalformed},
		{"jcs.ErrInvalidArgs", jcs.ErrInvalidArgs, approvals.ErrInvalidArgs},
		{"webauthn.ErrAssertion", webauthn.ErrAssertion, approvals.ErrAssertion},
		{"webauthn.ErrSignature", webauthn.ErrSignature, approvals.ErrSignature},
		{"webauthn.ErrInvalidCall", webauthn.ErrInvalidCall, approvals.ErrInvalidCall},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.give != tt.want {
				t.Fatalf("%s = %v, want %v", tt.name, tt.give, tt.want)
			}
			if err := fault.New(tt.give); !fault.Is(err, tt.want) {
				t.Errorf("fault.Is(New(%s), root name) = false, want true", tt.name)
			}
			if err := fault.New(tt.want); !fault.Is(err, tt.give) {
				t.Errorf("fault.Is(New(root name), %s) = false, want true", tt.name)
			}
		})
	}
}
