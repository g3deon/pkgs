package webauthn

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
)

// The bits of the flags byte, WebAuthn Level 3 §6.1 (bit 0 is the least significant).
const (
	flagUP = 1 << 0 // user present
	flagUV = 1 << 2 // user verified
	flagBE = 1 << 3 // backup eligible
	flagBS = 1 << 4 // backup state
	flagAT = 1 << 6 // attested credential data included
	flagED = 1 << 7 // extension data included

	rpIDHashLen = 32
	flagsOffset = rpIDHashLen
	counterAt   = flagsOffset + 1
	minAuthData = counterAt + 4 // 37 bytes, §6.1
)

// checkAuthenticatorData runs §7.2's steps on the authenticator data and returns its flags and
// counter, or the name of the first check that fails.
func checkAuthenticatorData(authData []byte, o Options) (Flags, uint32, string) {
	// §6.1: "a byte array of 37 bytes or more".
	if len(authData) < minAuthData {
		return Flags{}, 0, checkAuthenticatorDataLen
	}
	// §7.2: "Verify that the rpIdHash in authData is the SHA-256 hash of the RP ID expected by the
	// Relying Party."
	rpHash := sha256.Sum256([]byte(o.RPID))
	if subtle.ConstantTimeCompare(authData[:rpIDHashLen], rpHash[:]) != 1 {
		return Flags{}, 0, checkRPIDHash
	}
	b := authData[flagsOffset]
	f := Flags{
		UP: b&flagUP != 0,
		UV: b&flagUV != 0,
		BE: b&flagBE != 0,
		BS: b&flagBS != 0,
		ED: b&flagED != 0,
	}
	// §7.2: "Verify that the UP bit of the flags in authData is set."
	if !f.UP {
		return Flags{}, 0, checkUserPresent
	}
	// §7.2: when user verification is required, "verify that the UV bit of the flags in authData is
	// set"; otherwise the flag is ignored here (and reported in the result).
	if o.RequireUV && !f.UV {
		return Flags{}, 0, checkUserVerified
	}
	// §6.1: "For assertion signatures, the AT flag MUST NOT be set and the attestedCredentialData
	// MUST NOT be included."
	if b&flagAT != 0 {
		return Flags{}, 0, checkAttestedData
	}
	// §7.2: "If the BE bit of the flags in authData is not set, verify that the BS bit is not set."
	if f.BS && !f.BE {
		return Flags{}, 0, checkBackupState
	}
	// §6.1: with AT clear the data "is always 37 bytes long" unless ED is set, and then the
	// extensions (a CBOR map, signed but not parsed: §7.2 lets a relying party ignore them) follow,
	// so ED without bytes, and bytes without ED, are both malformed.
	extra := len(authData) - minAuthData
	if f.ED != (extra > 0) {
		return Flags{}, 0, checkExtensions
	}
	return f, binary.BigEndian.Uint32(authData[counterAt:]), ""
}
