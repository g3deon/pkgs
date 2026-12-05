package approvals

import "go.g3deon.com/pkgs/fault"

// CheckCounter applies WebAuthn Level 3 section 6.1.1 and 7.2 to the counter of the key that
// signed: both zero is accepted (authenticators that do not count, synced passkeys among them);
// otherwise got must exceed stored, else ErrCounter. A key with no stored count (known == false)
// accepts any count. The caller stores Approval.SignCount after a nil result, atomically with the
// nonce record.
//
// The counter is a weak signal. Synced passkeys count 0. Each verifier keeps its own count, so a
// clone used only against a verifier the original never reaches is never noticed. Manifest
// signatures are not counted at all, so nothing here watches administrator keys.
func CheckCounter(stored uint32, known bool, got uint32) error {
	if !known || (stored == 0 && got == 0) || got > stored {
		return nil
	}
	return fault.New(ErrCounter)
}
