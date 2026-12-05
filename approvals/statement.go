package approvals

import (
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"time"

	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
)

// SuiteWebAuthnES256 is the suite of a statement that requires no second factor: a WebAuthn
// assertion, ES256 on P-256, whose challenge is Statement.Challenge. Any suite other than this and
// SuiteWebAuthnES256Factors is refused, so a receipt carrying another proof is never half-checked.
const SuiteWebAuthnES256 = "webauthn-es256"

// SuiteWebAuthnES256Factors is a WebAuthn assertion, ES256 on P-256, over Statement.Challenge, plus
// a proof for each second factor Statement.Factors requires, which the caller checks
// (Expected.Factors).
const SuiteWebAuthnES256Factors = "webauthn-es256+factors"

// FactorOTP is a one-time code sent to the person by the calling system (by email, WhatsApp or any
// other channel) and checked by it. This package never sends, sees or stores the code.
const FactorOTP = "otp"

const maxFactors = 4

// validFactors says whether f is a list a statement may carry: 1 to 4 known types, sorted, each
// once.
func validFactors(f []string) bool {
	if len(f) < 1 || len(f) > maxFactors {
		return false
	}
	for i, t := range f {
		if t != FactorOTP || (i > 0 && f[i-1] >= t) {
			return false
		}
	}
	return true
}

// The domain tags of every digest this module computes. Each one is distinct, so a digest made for
// one purpose can never be read as another: an approval challenge is never a manifest challenge, an
// argument hash or an evidence hash. The NUL ends the tag, so no tag is a prefix of another's
// input.
const (
	tagArgs         = "g3deon.approvals.v1.args\x00"
	tagEvidence     = "g3deon.approvals.v1.evidence\x00"
	tagApproval     = "g3deon.approvals.v1.approval\x00"
	tagManifestBody = "g3deon.approvals.v1.manifest-body\x00"
	tagManifest     = "g3deon.approvals.v1.manifest\x00"

	statementType = "g3deon.approvals.approval"

	maxArgs      = 256 << 10
	maxTextBytes = 128
	minNonce     = 16
	maxNonce     = 64
	maxUnix      = 1<<53 - 1 // the reader's integer ceiling
)

// Statement is what a person approves: this deployment, this Host, this proposal, this capability,
// these exact arguments, this evidence and this job version, within a lifetime. Atta builds it and
// Host rebuilds it; both get the same bytes from Bytes.
type Statement struct {
	Suite        string // SuiteWebAuthnES256 or SuiteWebAuthnES256Factors; any other is refused
	Deployment   string // Config.Deployment
	Host         string // the ID of the Host that will execute
	Proposal     string
	Capability   string   // e.g. "crm.contacts.update"
	ArgsHash     [32]byte // ArgsHash(args)
	EvidenceHash [32]byte // EvidenceHash(evidence)
	JobVersion   string
	// Factors are the second factors this approval requires besides the passkey, sorted, each once, 1
	// to 4 of the known types (FactorOTP); nil for none. Non-empty only with the suite
	// SuiteWebAuthnES256Factors, and empty only with SuiteWebAuthnES256. They are inside the
	// challenge, so the person's passkey signs that the approval needs them.
	Factors   []string
	Nonce     []byte    // 16 to 64 random bytes, from Atta
	IssuedAt  time.Time // whole seconds
	ExpiresAt time.Time // whole seconds, after IssuedAt
}

// ArgsHash is SHA-256("g3deon.approvals.v1.args\x00" || jcs.Canonicalize(args)): the arguments in
// canonical form, so a reordered member hashes the same and a changed value does not. args is at
// most 256 KiB of strict JSON (integers only, no duplicate or case-colliding names, and no null
// anywhere: jcs.Decode refuses null too, so an action approved with a null in its arguments could
// never be executed, and Atta learns it here, before the person signs); anything else is
// ErrInvalidArgs.
func ArgsHash(args []byte) ([32]byte, error) {
	_, h, err := canonicalArgs(args)
	return h, err
}

// canonicalArgs is the canonical form of args and its ArgsHash together, so that Verify returns the
// very bytes it hashed (Approval.Args), never a second canonicalization.
func canonicalArgs(args []byte) ([]byte, [32]byte, error) {
	canon, err := jcs.CanonicalizeArgs(args, maxArgs)
	if err != nil {
		return nil, [32]byte{}, err
	}
	return canon, sha256.Sum256(append([]byte(tagArgs), canon...)), nil
}

// EvidenceHash is SHA-256("g3deon.approvals.v1.evidence\x00" || evidence): the raw bytes, whatever
// they are (a file, a JSON document), so issuer and verifier hash the same bytes.
func EvidenceHash(evidence []byte) [32]byte {
	return sha256.Sum256(append([]byte(tagEvidence), evidence...))
}

// Bytes is the statement's canonical JSON, what the challenge commits to, with its members in
// RFC 8785 order:
//
//	{"argsHash":"<b64url>","capability":"...","deployment":"...","evidenceHash":"<b64url>",
//	 "expiresAt":<unix seconds>,"host":"...","issuedAt":<unix seconds>,"jobVersion":"...",
//	 "nonce":"<b64url>","proposal":"...","suite":"webauthn-es256","type":"g3deon.approvals.approval"}
//
// It refuses a statement that breaks the rules the verifier applies (an issuer bug), so Atta cannot
// emit one Host would refuse: an unsupported suite is ErrUnsupportedSuite; any other broken field
// is ErrInvalidCall naming it, a zero ArgsHash or EvidenceHash (a field never filled) among them.
func (s Statement) Bytes() ([]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	return s.appendBytes(), nil
}

// appendBytes writes the canonical document of a statement that passed validate (or
// validateFields).
func (s Statement) appendBytes() []byte {
	// Every name sorts in ASCII, every value needs no escape (the text rule excludes quote,
	// backslash and controls), so the document is written directly in canonical order; the tests
	// check it equals jcs.Canonicalize of itself.
	b := make([]byte, 0, 512)
	b = append(b, `{"argsHash":"`...)
	b = base64.RawURLEncoding.AppendEncode(b, s.ArgsHash[:])
	b = appendText(b, `","capability":"`, s.Capability)
	b = appendText(b, `","deployment":"`, s.Deployment)
	b = append(b, `","evidenceHash":"`...)
	b = base64.RawURLEncoding.AppendEncode(b, s.EvidenceHash[:])
	b = append(b, `","expiresAt":`...)
	b = strconv.AppendInt(b, s.ExpiresAt.Unix(), 10)
	if len(s.Factors) > 0 {
		// Between expiresAt and host in RFC 8785 order; the types are known text that needs no escape.
		b = append(b, `,"factors":[`...)
		for i, f := range s.Factors {
			if i > 0 {
				b = append(b, ',')
			}
			b = append(b, '"')
			b = append(b, f...)
			b = append(b, '"')
		}
		b = append(b, ']')
	}
	b = appendText(b, `,"host":"`, s.Host)
	b = append(b, `","issuedAt":`...)
	b = strconv.AppendInt(b, s.IssuedAt.Unix(), 10)
	b = appendText(b, `,"jobVersion":"`, s.JobVersion)
	b = append(b, `","nonce":"`...)
	b = base64.RawURLEncoding.AppendEncode(b, s.Nonce)
	b = appendText(b, `","proposal":"`, s.Proposal)
	b = appendText(b, `","suite":"`, s.Suite)
	b = append(b, `","type":"`+statementType+`"}`...)
	return b
}

func appendText(b []byte, prefix, text string) []byte {
	b = append(b, prefix...)
	return append(b, text...)
}

// Challenge is SHA-256("g3deon.approvals.v1.approval\x00" || s.Bytes()): the WebAuthn challenge the
// person's passkey signs. Deterministic, no effects: the app recomputes it from what it displays
// before starting the ceremony.
func (s Statement) Challenge() ([]byte, error) {
	b, err := s.Bytes()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte(tagApproval), b...))
	return sum[:], nil
}

// challenge is Challenge for a statement the receipt reader parsed, without the rule that the
// lifetime is positive: Verify checks the signature over the challenge (step 7) before it judges
// the time (step 9), and a statement with expiresAt <= issuedAt must still be refused there with
// its true reason, "Lifetime not positive". That is safe because ParseReceipt already enforces
// every other rule validateFields applies, and Verify the suite.
func (s Statement) challenge() ([]byte, error) {
	if err := s.validateFields(); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte(tagApproval), s.appendBytes()...))
	return sum[:], nil
}

func (s Statement) validate() error {
	if err := s.validateFields(); err != nil {
		return err
	}
	if !s.ExpiresAt.After(s.IssuedAt) {
		return fault.New(ErrInvalidCall, "argument", "Statement.ExpiresAt")
	}
	return nil
}

// validateFields is every rule of validate but the lifetime's positivity.
func (s Statement) validateFields() error {
	if s.Suite != SuiteWebAuthnES256 && s.Suite != SuiteWebAuthnES256Factors {
		return fault.New(ErrUnsupportedSuite)
	}
	// The suite and the member are tied both ways, so each meaning has one encoding.
	if (s.Suite == SuiteWebAuthnES256Factors) != (len(s.Factors) > 0) ||
		(len(s.Factors) > 0 && !validFactors(s.Factors)) {
		return fault.New(ErrInvalidCall, "argument", "Statement.Factors")
	}
	for _, f := range [...]struct{ name, value string }{
		{"Deployment", s.Deployment}, {"Host", s.Host}, {"Proposal", s.Proposal},
		{"Capability", s.Capability}, {"JobVersion", s.JobVersion},
	} {
		if !validText(f.value) {
			return fault.New(ErrInvalidCall, "argument", "Statement."+f.name)
		}
	}
	// A zero hash is a field the issuer forgot to fill: ArgsHash and EvidenceHash never return it.
	if s.ArgsHash == [32]byte{} {
		return fault.New(ErrInvalidCall, "argument", "Statement.ArgsHash")
	}
	if s.EvidenceHash == [32]byte{} {
		return fault.New(ErrInvalidCall, "argument", "Statement.EvidenceHash")
	}
	if len(s.Nonce) < minNonce || len(s.Nonce) > maxNonce {
		return fault.New(ErrInvalidCall, "argument", "Statement.Nonce")
	}
	for _, f := range [...]struct {
		name string
		t    time.Time
	}{{"IssuedAt", s.IssuedAt}, {"ExpiresAt", s.ExpiresAt}} {
		if f.t.Nanosecond() != 0 || f.t.Unix() < 0 || f.t.Unix() > maxUnix {
			return fault.New(ErrInvalidCall, "argument", "Statement."+f.name)
		}
	}
	return nil
}

// validText is the text rule: 1 to 128 bytes of ASCII 0x21 to 0x7E except quote and backslash. It
// holds for every identifier in a statement, a manifest and a receipt, key IDs included, so none
// needs escaping and none can hide a control or a space.
func validText(s string) bool {
	if len(s) < 1 || len(s) > maxTextBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; c < 0x21 || c > 0x7E || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// decodeB64 reads base64url without padding (RFC 4648 section 5) in its one canonical spelling:
// Go's decoder skips carriage returns and line feeds (a JSON escape can put one in a string) and
// ignores non-zero trailing bits, so the text must equal the re-encoding of what it decoded.
// Padding and the standard alphabet fail the decode.
func decodeB64(s string) ([]byte, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || base64.RawURLEncoding.EncodeToString(b) != s {
		return nil, false
	}
	return b, true
}
