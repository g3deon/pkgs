package approvals

import (
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

const (
	maxReceipt = 16 << 10

	minAuthData, maxAuthData     = 37, 1024
	minClientData, maxClientData = 1, 4096
	minSignature, maxSignature   = 8, 72
	hashLen                      = 32
	partJSON, partReceipt        = "json", "receipt"
	partStatement, partWebAuthn  = "statement", "webauthn"
)

// The "reason" values of ErrMalformed, a closed list; "part" says where in the receipt.
const (
	reasonNotObject   = "Not an object"
	reasonMissing     = "Missing member"
	reasonUnknown     = "Unknown member"
	reasonNotString   = "Not a string"
	reasonNotInteger  = "Not an integer"
	reasonBadText     = "Invalid text"
	reasonBadBase64   = "Invalid base64url"
	reasonWrongLength = "Wrong length"
	reasonWrongType   = "Wrong type"
	reasonTimeRange   = "Time out of range"
	reasonLifetime    = "Lifetime not positive"
	reasonBadKeyID    = "Invalid key ID"
	reasonZeroHash    = "Zero hash"

	reasonInvalidFactors = "Invalid factors"
	reasonFactorsDiffer  = "Factors disagree"
	reasonSuiteFactors   = "Suite and factors disagree"
)

const maxFactorProof = 1024

// Receipt is a parsed approval receipt: the statement the person signed, the ID of the key that
// signed, and the passkey's assertion. Parsing proves the shape only; Verify proves the rest.
type Receipt struct {
	Statement Statement
	KeyID     string
	WebAuthn  webauthn.Assertion
	// Factors are the receipt's proofs of the second factors the statement requires, in the
	// statement's order, one per type; nil when it requires none.
	Factors []FactorProof
}

// FactorProof is a receipt's proof for one second factor: its type and the bytes the calling system
// produced when it checked the factor. The proof is opaque to this package and is not covered by
// the passkey's signature; the caller's FactorCheck decides what it means.
type FactorProof struct {
	Type  string
	Proof []byte
}

// ParseReceipt reads a receipt:
//
//	{"statement":{...},"keyId":"k_9f2c",
//	 "webauthn":{"authenticatorData":"<b64url>","clientDataJSON":"<b64url>","signature":"<b64url>"}}
//
// at most 16 KiB, through the strict reader, with every member required but "factors" (present
// exactly when the statement requires factors: see Statement.Factors) and unknown members refused.
// A receipt with factors adds {"factors":[{"proof":"<b64url, 1 to 1024 bytes>","type":"otp"},
// ...]}, one proof per required type in the statement's order. Byte fields are base64url without
// padding in their one canonical spelling; authenticator data is 37 to 1024 bytes, client data 1 to
// 4096, the signature 8 to 72 (a text that is not the canonical spelling of some bytes is "Invalid
// base64url", checked before its length, which is "Wrong length"); an argsHash or evidenceHash of
// 32 zero bytes is "Zero hash" (no real hash is that, and Statement.Bytes never writes one); the
// statement follows Statement's rules, its suite excepted (an unknown suite is Verify's
// ErrUnsupportedSuite). Every refusal is ErrMalformed with "part" (json, receipt, statement or
// webauthn) and a "reason" from a closed list, never a piece of the input.
//
// The rules are read in this order, and the first one broken is the reason given:
//
//  1. the document, by the strict reader (part json: its own reasons, "Number out of range" among
//     them);
//  2. the receipt's members: an object, with no unknown member, none of the three required ones
//     missing (part receipt: "Not an object", "Unknown member", "Missing member");
//  3. "keyId": "Not a string", "Invalid key ID";
//  4. the statement (part statement), in this order: its members (the same three reasons); its
//     "factors", when present, an array of 1 to 4 known, sorted, distinct types ("Invalid
//     factors"); its text members capability, deployment, host, jobVersion, proposal and suite
//     ("Not a string", "Invalid text"); the suite's agreement with "factors", when the suite is one
//     of the two known ones ("Suite and factors disagree"); "type" ("Wrong type"); argsHash,
//     evidenceHash, nonce ("Invalid base64url", "Wrong length", "Zero hash"); issuedAt and
//     expiresAt ("Not an integer", "Time out of range");
//  5. "webauthn" (part webauthn): authenticatorData, clientDataJSON, signature ("Invalid
//     base64url", "Wrong length");
//  6. the receipt's "factors", when present: 1 to 4 objects of exactly "proof" and "type"
//     ("Invalid factors", part receipt);
//  7. the proofs' agreement with the statement's types, both absent or the same types in the same
//     order ("Factors disagree", part receipt).
//
// So a statement's "factors" is judged before its other members' values, and its agreement with the
// suite after the text members and before "type"; the receipt's "factors" is read after "webauthn",
// and a broken assertion is reported even when the receipt's own "factors" is also invalid.
//
// A proof is judged by the factor rules alone. A proof that is not the canonical spelling of some
// bytes, one of 0 or more than 1024 bytes, one whose type is not text or is not a known type, and
// an object with another member set are all "Invalid factors", never "Invalid base64url" or "Wrong
// length" (the factor rule takes precedence over the general base64url rule). "Factors disagree" is
// for proofs that are well-formed and differ from the statement's types: in number, or, once a
// second type exists, in type; today there is one known type, so a proof of another type is
// "Invalid factors". An issuedAt or expiresAt above 2^53-1 never reaches the statement rules: the
// strict reader refuses the number first ("Number out of range", part json), so "Time out of range"
// means a negative time.
func ParseReceipt(b []byte) (Receipt, error) {
	root, err := jcs.Parse(b, maxReceipt)
	if err != nil {
		return Receipt{}, err
	}
	m, reason := members(root, []string{"keyId", "statement", "webauthn"}, []string{"factors"})
	if reason != "" {
		return Receipt{}, malformed(partReceipt, reason)
	}
	keyID := m["keyId"]
	if keyID.Kind() != jcs.KindString {
		return Receipt{}, malformed(partReceipt, reasonNotString)
	}
	if !validText(keyID.String()) {
		return Receipt{}, malformed(partReceipt, reasonBadKeyID)
	}
	stmt, reason := parseStatement(m["statement"])
	if reason != "" {
		return Receipt{}, malformed(partStatement, reason)
	}
	assertion, reason := parseAssertion(m["webauthn"])
	if reason != "" {
		return Receipt{}, malformed(partWebAuthn, reason)
	}
	var proofs []FactorProof
	if fv, ok := m["factors"]; ok {
		if proofs, reason = parseProofs(fv); reason != "" {
			return Receipt{}, malformed(partReceipt, reason)
		}
	}
	// The proofs and the statement's types agree: both absent, or the same types in the same order.
	if len(proofs) != len(stmt.Factors) {
		return Receipt{}, malformed(partReceipt, reasonFactorsDiffer)
	}
	for i, p := range proofs {
		if p.Type != stmt.Factors[i] {
			return Receipt{}, malformed(partReceipt, reasonFactorsDiffer)
		}
	}
	return Receipt{Statement: stmt, KeyID: keyID.String(), WebAuthn: assertion, Factors: proofs}, nil
}

// parseProofs reads a receipt's "factors": 1 to 4 objects of exactly "proof" and "type".
func parseProofs(v jcs.Value) ([]FactorProof, string) {
	if v.Kind() != jcs.KindArray || len(v.Items()) < 1 || len(v.Items()) > maxFactors {
		return nil, reasonInvalidFactors
	}
	out := make([]FactorProof, 0, len(v.Items()))
	for _, e := range v.Items() {
		m, reason := members(e, []string{"proof", "type"}, nil)
		if reason != "" {
			return nil, reasonInvalidFactors
		}
		proof, reason := bytesOf(m["proof"], 1, maxFactorProof)
		t := m["type"]
		if reason != "" || t.Kind() != jcs.KindString || t.String() != FactorOTP {
			return nil, reasonInvalidFactors
		}
		out = append(out, FactorProof{Type: t.String(), Proof: proof})
	}
	return out, ""
}

func malformed(part, reason string) error {
	return fault.New(ErrMalformed, "part", part, "reason", reason)
}

// members checks that an object has exactly the required members (plus any of the optional ones)
// and returns them by name; reason is "" when it does.
func members(v jcs.Value, required, optional []string) (map[string]jcs.Value, string) {
	if v.Kind() != jcs.KindObject {
		return nil, reasonNotObject
	}
	known := make(map[string]bool, len(required)+len(optional))
	for _, n := range required {
		known[n] = true
	}
	for _, n := range optional {
		known[n] = true
	}
	out := make(map[string]jcs.Value, len(v.Members()))
	for _, mem := range v.Members() {
		if !known[mem.Name] {
			return nil, reasonUnknown
		}
		out[mem.Name] = mem.Value
	}
	for _, n := range required {
		if _, ok := out[n]; !ok {
			return nil, reasonMissing
		}
	}
	return out, ""
}

// text reads a string member that must follow the text rule.
func text(v jcs.Value) (string, string) {
	if v.Kind() != jcs.KindString {
		return "", reasonNotString
	}
	if !validText(v.String()) {
		return "", reasonBadText
	}
	return v.String(), ""
}

// bytesOf reads a base64url member whose decoded length is within [lo, hi].
func bytesOf(v jcs.Value, lo, hi int) ([]byte, string) {
	if v.Kind() != jcs.KindString {
		return nil, reasonNotString
	}
	// A text that is not the one canonical spelling of some bytes (padding, the standard alphabet,
	// stray bits) is Invalid base64url whatever its length; only then is the length judged. The text
	// is already bounded by the document's own limit.
	b, ok := decodeB64(v.String())
	if !ok {
		return nil, reasonBadBase64
	}
	if len(b) < lo || len(b) > hi {
		return nil, reasonWrongLength
	}
	return b, ""
}

var statementOptional = []string{"factors"}

var statementMembers = []string{
	"argsHash", "capability", "deployment", "evidenceHash", "expiresAt", "host",
	"issuedAt", "jobVersion", "nonce", "proposal", "suite", "type",
}

// parseStatement reads a statement object under the rules of Statement.Bytes, except that the suite
// is only checked to be text.
func parseStatement(v jcs.Value) (Statement, string) {
	m, reason := members(v, statementMembers, statementOptional)
	if reason != "" {
		return Statement{}, reason
	}
	var s Statement
	if fv, ok := m["factors"]; ok {
		if s.Factors, reason = parseStatementFactors(fv); reason != "" {
			return Statement{}, reason
		}
	}
	for _, f := range []struct {
		name string
		dst  *string
	}{
		{"capability", &s.Capability}, {"deployment", &s.Deployment}, {"host", &s.Host},
		{"jobVersion", &s.JobVersion}, {"proposal", &s.Proposal}, {"suite", &s.Suite},
	} {
		if *f.dst, reason = text(m[f.name]); reason != "" {
			return Statement{}, reason
		}
	}
	// The suite and the member are tied both ways; an unknown suite is Verify's to refuse.
	switch s.Suite {
	case SuiteWebAuthnES256:
		if s.Factors != nil {
			return Statement{}, reasonSuiteFactors
		}
	case SuiteWebAuthnES256Factors:
		if s.Factors == nil {
			return Statement{}, reasonSuiteFactors
		}
	}
	if t := m["type"]; t.Kind() != jcs.KindString || t.String() != statementType {
		return Statement{}, reasonWrongType
	}
	for _, f := range []struct {
		name string
		dst  *[32]byte
	}{{"argsHash", &s.ArgsHash}, {"evidenceHash", &s.EvidenceHash}} {
		b, reason := bytesOf(m[f.name], hashLen, hashLen)
		if reason != "" {
			return Statement{}, reason
		}
		copy(f.dst[:], b)
		// No ArgsHash or EvidenceHash is all zero bytes: such a statement was never issued by
		// Statement.Bytes.
		if *f.dst == [32]byte{} {
			return Statement{}, reasonZeroHash
		}
	}
	nonce, reason := bytesOf(m["nonce"], minNonce, maxNonce)
	if reason != "" {
		return Statement{}, reason
	}
	s.Nonce = nonce
	for _, f := range []struct {
		name string
		dst  *time.Time
	}{{"issuedAt", &s.IssuedAt}, {"expiresAt", &s.ExpiresAt}} {
		n := m[f.name]
		if n.Kind() != jcs.KindInteger {
			return Statement{}, reasonNotInteger
		}
		if n.Int() < 0 {
			return Statement{}, reasonTimeRange
		}
		*f.dst = time.Unix(n.Int(), 0).UTC()
	}
	return s, ""
}

// parseStatementFactors reads a statement's "factors": 1 to 4 known types, sorted, each once.
func parseStatementFactors(v jcs.Value) ([]string, string) {
	if v.Kind() != jcs.KindArray {
		return nil, reasonInvalidFactors
	}
	out := make([]string, 0, len(v.Items()))
	for _, e := range v.Items() {
		if e.Kind() != jcs.KindString {
			return nil, reasonInvalidFactors
		}
		out = append(out, e.String())
	}
	if !validFactors(out) {
		return nil, reasonInvalidFactors
	}
	return out, ""
}

// parseAssertion reads the "webauthn" object of a receipt or of a manifest signature.
func parseAssertion(v jcs.Value) (webauthn.Assertion, string) {
	m, reason := members(v, []string{"authenticatorData", "clientDataJSON", "signature"}, nil)
	if reason != "" {
		return webauthn.Assertion{}, reason
	}
	var a webauthn.Assertion
	for _, f := range []struct {
		name   string
		lo, hi int
		dst    *[]byte
	}{
		{"authenticatorData", minAuthData, maxAuthData, &a.AuthenticatorData},
		{"clientDataJSON", minClientData, maxClientData, &a.ClientDataJSON},
		{"signature", minSignature, maxSignature, &a.Signature},
	} {
		if *f.dst, reason = bytesOf(m[f.name], f.lo, f.hi); reason != "" {
			return webauthn.Assertion{}, reason
		}
	}
	return a, ""
}
