package webauthn_test

import (
	"fmt"

	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
)

func Example() {
	// The relying party issued this challenge; the person's authenticator signs it in the app's
	// WebAuthn ceremony (here a test double stands for the authenticator).
	key := authn.Key(0)
	challenge := []byte("0123456789abcdef0123456789abcdef")
	assertion := authn.Standard(key, "example.org", "https://example.org", challenge, authn.UP|authn.UV, 7)

	opts := webauthn.Options{
		Challenge: challenge,
		RPID:      "example.org",
		Origins:   []string{"https://example.org"},
		RequireUV: true,
	}
	result, err := webauthn.VerifyAssertion(assertion, &key.PublicKey, opts)
	fmt.Println(err, result.Flags.UV, result.SignCount)

	// The same assertion on an origin that is not listed is refused, and the pair says which check.
	opts.Origins = []string{"https://login.example.org"}
	_, err = webauthn.VerifyAssertion(assertion, &key.PublicKey, opts)
	fmt.Println(err)
	// Output:
	// <nil> true 7
	// 91910 The passkey assertion is invalid check=origin
}
