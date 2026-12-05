// Package webauthn verifies one WebAuthn assertion (W3C WebAuthn Level 3, §7.2 "Verifying an
// Authentication Assertion") given the challenge, RP ID and origins the relying party expects and the
// credential's P-256 public key. It knows nothing of approvals, signs nothing and keeps no state.
//
// VerifyAssertion runs, in this order, the steps of §7.2 that apply once the relying party holds the
// response, each refusal an ErrAssertion whose "check" pair is the value in brackets:
//
//  1. The client data: UTF-8 with a leading byte order mark stripped; the strict JSON reader of
//     package jcs, tolerant of unknown members (§5.8.1) and refusing duplicate names, invalid UTF-8
//     and numbers that are not integers; also a member whose name is "type", "challenge", "origin",
//     "crossOrigin" or "topOrigin" under Unicode simple folding without being that name byte for
//     byte ("CrossOrigin", "TOPORIGIN"), because a reader that matches names without case would
//     read it as the member [clientData, also for a type, challenge or origin that is not a string
//     and a crossOrigin that is not a boolean]; "type" is "webauthn.get" [type];
//     "challenge" equals, as a string, the base64url encoding without padding of the expected
//     challenge, compared in constant time [challenge]; "origin" is exactly one of the configured
//     origins (§13.4.9) [origin]; no "topOrigin" [topOrigin]; "crossOrigin" absent or false
//     [crossOrigin].
//  2. The authenticator data (§6.1): at least 37 bytes [authenticatorData]; "rpIdHash" is the
//     SHA-256 of the RP ID [rpIdHash]; the UP flag is set [userPresent]; the UV flag is set when
//     Options.RequireUV [userVerified]; the AT flag is clear [attestedData]; BS is not set without BE
//     [backupState]; exactly 37 bytes when ED is clear, and at least one more when it is set
//     [extensions]. The extension map is signed but not parsed: §7.2 lets a relying party ignore
//     extension outputs.
//  3. The signature: an ASN.1 DER Ecdsa-Sig-Value (§6.5.5) by ECDSA over SHA-256 of the
//     authenticator data followed by the SHA-256 of the client data as received. A failure is
//     ErrSignature. A key that is nil or not on P-256, or an empty challenge, RP ID or origin list,
//     is ErrInvalidCall.
//
// The steps of §7.2 that are not here belong to the application, each for a reason:
//
//   - the ceremony itself (navigator.credentials.get, the response type, getClientExtensionResults):
//     the browser's;
//   - "allowCredentials" and "credential.id", "userHandle" and the credential record's lookup: the
//     key is found by the receipt's key ID and bound by the signature, there are no user accounts
//     in this package;
//   - the BE/BS comparison with the stored record and any policy on backup state: not used as policy
//     (synced passkeys are accepted), only the consistency rule above is applied;
//   - the signature counter's comparison with the stored one: the caller's record, see
//     approvals.CheckCounter;
//   - client extension outputs, the extension outputs in authData and the appid extension: none is
//     requested, and the relying party may ignore them;
//   - updating the credential record (signCount, backupState, uvInitialized): the caller's.
//
// The reserved flag bits (RFU1 and RFU2) are ignored: §7.2 does not ask for them to be checked and a
// later revision may give them a meaning.
//
// The client data is read by the strict reader, which accepts only integers, so a member a future
// revision adds to the client data (§5.8.1 allows it) that holds a non-integer number, or a string
// with a noncharacter, fails closed as a "clientData" refusal rather than being skipped. Members
// the reader accepts and this package does not know are ignored, unless their name folds to one of
// the five it reads (see 1): names are looked up exactly, so no second spelling of them may exist.
// Underscores and dashes are dropped before that comparison, as encoding/json/v2's case-insensitive
// matching drops them, so "cross_origin" is refused too; a space or a dot is not dropped, so
// "crossOrigin " is an unknown member.
//
// # Usage
//
// One assertion verified against the challenge, RP ID and origins the relying party expects;
// tests/units/approvals/webauthn/example_test.go holds this example as a test, with a test double for
// the authenticator.
//
//	// The relying party issued this challenge; the person's authenticator signs it in the app's
//	// WebAuthn ceremony (here a test double stands for the authenticator).
//	key := authn.Key(0)
//	challenge := []byte("0123456789abcdef0123456789abcdef")
//	assertion := authn.Standard(key, "example.org", "https://example.org", challenge, authn.UP|authn.UV, 7)
//
//	opts := webauthn.Options{
//		Challenge: challenge,
//		RPID:      "example.org",
//		Origins:   []string{"https://example.org"},
//		RequireUV: true,
//	}
//	result, err := webauthn.VerifyAssertion(assertion, &key.PublicKey, opts)
//	fmt.Println(err, result.Flags.UV, result.SignCount)
//
//	// The same assertion on an origin that is not listed is refused, and the pair says which check.
//	opts.Origins = []string{"https://login.example.org"}
//	_, err = webauthn.VerifyAssertion(assertion, &key.PublicKey, opts)
//	fmt.Println(err)
//	// Output:
//	// <nil> true 7
//	// 91910 The passkey assertion is invalid check=origin
package webauthn
