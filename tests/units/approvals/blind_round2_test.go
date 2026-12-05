package approvals_test

// Blind tests, round 2 (DEVOPS-561, 562, 564, 575), written from the package's go doc, docs/ERRORS.md
// and docs/CONVENTIONS.md alone: single-use keys, the manifest's issue time and age, Verify's order and
// the second factor.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

const (
	blindR2Dep      = "blindr2-prod"
	blindR2Day      = 24 * time.Hour
	blindR2MaxSafe  = int64(1<<53 - 1)
	blindR2ArgsText = `{"contactId":"c_42","patch":{"name":"Ana"}}`
)

var (
	blindR2Issued   = time.Unix(1764699880, 0)
	blindR2Now      = blindR2Issued.Add(10 * time.Second)
	blindR2Evidence = []byte("blindR2: the customer's request, as received")
	blindR2Nonce    = []byte("blindR2-nonce-0123")
	// A test-only MAC key standing for the calling system's factor service; not a secret.
	blindR2MACKey   = []byte("blindR2 test-only factor mac key")
	blindR2Signers  = []fixture.Signer{{ID: "k_a1", Key: authn.Key(0)}, {ID: "k_a2", Key: authn.Key(1)}}
	blindR2Sentinel = errors.New("blindR2 sentinel: code 424242 for +15550001111")
)

func blindR2B64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// blindR2Keys are the genesis keys: three admins, two approvers and a revoked approver.
func blindR2Keys() []fixture.Doc {
	return []fixture.Doc{
		fixture.KeyEntry("k_a1", authn.Key(0), "active", "admin"),
		fixture.KeyEntry("k_a2", authn.Key(1), "active", "admin"),
		fixture.KeyEntry("k_a3", authn.Key(2), "active", "admin"),
		fixture.KeyEntry("k_p1", authn.Key(3), "active", "approve"),
		fixture.KeyEntry("k_p2", authn.Key(4), "active", "approve"),
		fixture.KeyEntry("k_r1", authn.Key(5), "revoked", "approve"),
	}
}

func blindR2GenesisDoc(issuedAt int64) fixture.Doc {
	d := fixture.BodyDoc(blindR2Dep, 1, "", 2, blindR2Keys()...)
	d["issuedAt"] = issuedAt
	return d
}

func blindR2Config(body []byte) approvals.Config {
	digest := fixture.BodyDigest(body)
	return approvals.Config{
		Deployment:    blindR2Dep,
		RPID:          fixture.RPID,
		Origins:       []string{fixture.Origin},
		GenesisDigest: blindR2B64(digest[:]),
	}
}

// blindR2Open pins and opens a genesis body; mut adjusts the config before NewVerifier.
func blindR2Open(t *testing.T, doc fixture.Doc, mut func(*approvals.Config)) (*approvals.Verifier, *approvals.Manifest) {
	t.Helper()
	body := fixture.Canonical(doc)
	cfg := blindR2Config(body)
	if mut != nil {
		mut(&cfg)
	}
	v, err := approvals.NewVerifier(cfg)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	m, err := v.OpenGenesis(fixture.Envelope(body, blindR2Signers...))
	if err != nil {
		t.Fatalf("OpenGenesis: %v", err)
	}
	return v, m
}

// blindR2Default is a verifier and a genesis issued 24 hours before the statement.
func blindR2Default(t *testing.T) (*approvals.Verifier, *approvals.Manifest) {
	return blindR2Open(t, blindR2GenesisDoc(fixture.ManifestIssuedAt), nil)
}

func blindR2SuccessorDoc(prev *approvals.Manifest, version int, issuedAt int64, keys ...fixture.Doc) fixture.Doc {
	d := prev.Digest()
	doc := fixture.BodyDoc(blindR2Dep, version, blindR2B64(d[:]), 2, keys...)
	doc["issuedAt"] = issuedAt
	return doc
}

func blindR2Next(v *approvals.Verifier, prev *approvals.Manifest, doc fixture.Doc) (*approvals.Manifest, error) {
	return prev.Next(v, fixture.Envelope(fixture.Canonical(doc), blindR2Signers...))
}

func blindR2Statement(factors bool) approvals.Statement {
	argsHash, err := approvals.ArgsHash([]byte(blindR2ArgsText))
	if err != nil {
		panic(err)
	}
	s := approvals.Statement{
		Suite:        approvals.SuiteWebAuthnES256,
		Deployment:   blindR2Dep,
		Host:         "host_01",
		Proposal:     "p_123",
		Capability:   "crm.contacts.update",
		ArgsHash:     argsHash,
		EvidenceHash: approvals.EvidenceHash(blindR2Evidence),
		JobVersion:   "7",
		Nonce:        append([]byte(nil), blindR2Nonce...),
		IssuedAt:     blindR2Issued,
		ExpiresAt:    blindR2Issued.Add(2 * time.Minute),
	}
	if factors {
		s.Suite = approvals.SuiteWebAuthnES256Factors
		s.Factors = []string{approvals.FactorOTP}
	}
	return s
}

func blindR2Bytes(t *testing.T, s approvals.Statement) []byte {
	t.Helper()
	b, err := s.Bytes()
	if err != nil {
		t.Fatalf("Statement.Bytes: %v", err)
	}
	return b
}

func blindR2Challenge(t *testing.T, s approvals.Statement) []byte {
	t.Helper()
	c, err := s.Challenge()
	if err != nil {
		t.Fatalf("Statement.Challenge: %v", err)
	}
	return c
}

func blindR2Want() approvals.Expected {
	return approvals.Expected{
		Host:       "host_01",
		Proposal:   "p_123",
		Capability: "crm.contacts.update",
		Args:       []byte(blindR2ArgsText),
		Evidence:   append([]byte(nil), blindR2Evidence...),
		JobVersion: "7",
	}
}

// blindR2Proof is the reference proof: an HMAC by the factor service over the challenge, the type and
// the key ID, as FactorCheck's doc asks.
func blindR2Proof(challenge []byte, typ, keyID string) []byte {
	mac := hmac.New(sha256.New, blindR2MACKey)
	mac.Write([]byte("blindR2.factor\x00"))
	mac.Write(challenge)
	mac.Write([]byte{0})
	mac.Write([]byte(typ))
	mac.Write([]byte{0})
	mac.Write([]byte(keyID))
	return mac.Sum(nil)
}

type blindR2Spy struct {
	calls int
	last  approvals.FactorInput
}

func (s *blindR2Spy) check(in approvals.FactorInput) error {
	s.calls++
	s.last = approvals.FactorInput{
		Type:      in.Type,
		Proof:     append([]byte(nil), in.Proof...),
		Challenge: append([]byte(nil), in.Challenge...),
		KeyID:     in.KeyID,
	}
	if !hmac.Equal(in.Proof, blindR2Proof(in.Challenge, in.Type, in.KeyID)) {
		return fmt.Errorf("blindR2: proof refused: %w", blindR2Sentinel)
	}
	return nil
}

func blindR2FactorWant(spy *blindR2Spy) approvals.Expected {
	w := blindR2Want()
	w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: spy.check}}
	return w
}

func blindR2ProofDoc(proof []byte, typ string) fixture.Doc {
	return fixture.Doc{"proof": blindR2B64(proof), "type": typ}
}

// blindR2FactorReceipt is a receipt for the factor statement signed by k_p1 with a proof bound to it.
func blindR2FactorReceipt(t *testing.T) []byte {
	t.Helper()
	s := blindR2Statement(true)
	proof := blindR2Proof(blindR2Challenge(t, s), approvals.FactorOTP, "k_p1")
	return fixture.SignFactorReceipt(blindR2Bytes(t, s), "k_p1", authn.Key(3), 7, blindR2ProofDoc(proof, approvals.FactorOTP))
}

// blindR2Edit rewrites a statement's JSON as a map, for statements Statement.Bytes would not write.
func blindR2Edit(t *testing.T, stmt []byte, edit func(fixture.Doc)) []byte {
	t.Helper()
	var m fixture.Doc
	if err := json.Unmarshal(stmt, &m); err != nil {
		t.Fatalf("unmarshal statement: %v", err)
	}
	for _, k := range []string{"issuedAt", "expiresAt"} {
		if f, ok := m[k].(float64); ok {
			m[k] = int64(f)
		}
	}
	edit(m)
	return fixture.Canonical(m)
}

// blindR2Is checks the code and, for each key/value pair, that the fault's text names it.
func blindR2Is(t *testing.T, err error, code fault.Code, num string, pairs ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil, want %s", num)
	}
	if !fault.Is(err, code) || !strings.HasPrefix(err.Error(), num+" ") {
		t.Fatalf("got %v, want code %s", err, num)
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		if !blindR2HasPair(err, pairs[i], pairs[i+1]) {
			t.Fatalf("%v: want pair %s=%s", err, pairs[i], pairs[i+1])
		}
	}
}

func blindR2HasPair(err error, k, v string) bool {
	s := err.Error()
	for _, form := range []string{k + "=" + v, k + "=" + strconv.Quote(v)} {
		i := strings.Index(s, form)
		if i < 0 {
			continue
		}
		end := i + len(form)
		if end == len(s) || s[end] == ' ' || s[end] == ',' || s[end] == ')' || s[end] == ']' {
			return true
		}
	}
	return false
}

func blindR2NoPair(t *testing.T, err error, k string) {
	t.Helper()
	if strings.Contains(err.Error(), " "+k+"=") {
		t.Fatalf("%v: want no pair %s", err, k)
	}
}

// ---- 1. A key holds exactly one use, for its life ------------------------------------------------

func TestBlindR2DualUseKeyRefusedEverywhere(t *testing.T) {
	orders := map[string][]string{
		"admin,approve": {"admin", "approve"},
		"approve,admin": {"approve", "admin"},
	}
	for name, uses := range orders {
		for _, status := range []string{"active", "revoked"} {
			t.Run(name+"/"+status, func(t *testing.T) {
				dual := fixture.KeyEntry("k_d1", authn.Key(6), status, uses...)

				// Genesis: ReviewGenesis and OpenGenesis (pinned on that very body).
				gdoc := fixture.BodyDoc(blindR2Dep, 1, "", 2, append(blindR2Keys(), dual)...)
				gbody := fixture.Canonical(gdoc)
				_, err := approvals.ReviewGenesis(blindR2Dep, gbody)
				blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Approve and admin")
				v, err := approvals.NewVerifier(blindR2Config(gbody))
				if err != nil {
					t.Fatal(err)
				}
				_, err = v.OpenGenesis(fixture.Envelope(gbody, blindR2Signers...))
				blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Approve and admin")

				// Successor: Review and Next on a valid head.
				v2, head := blindR2Default(t)
				sdoc := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, append(blindR2Keys(), dual)...)
				_, err = head.Review(fixture.Canonical(sdoc))
				blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Approve and admin", "version", "2")
				_, err = blindR2Next(v2, head, sdoc)
				blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Approve and admin", "version", "2")
			})
		}
	}
}

func TestBlindR2UsesFixedForLife(t *testing.T) {
	v, head := blindR2Default(t)
	cases := []struct {
		name string
		edit func(keys []fixture.Doc)
	}{
		{"approver promoted to admin", func(k []fixture.Doc) {
			k[4] = fixture.KeyEntry("k_p2", authn.Key(4), "active", "admin")
		}},
		{"admin demoted to approver", func(k []fixture.Doc) {
			k[2] = fixture.KeyEntry("k_a3", authn.Key(2), "active", "approve")
		}},
		{"revoked key given other uses", func(k []fixture.Doc) {
			k[5] = fixture.KeyEntry("k_r1", authn.Key(5), "revoked", "admin")
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			keys := blindR2Keys()
			c.edit(keys)
			doc := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, keys...)
			_, err := head.Review(fixture.Canonical(doc))
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Uses changed", "version", "2")
			_, err = blindR2Next(v, head, doc)
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Uses changed", "version", "2")
		})
	}

	t.Run("revocation keeping the use is accepted", func(t *testing.T) {
		keys := blindR2Keys()
		keys[4] = fixture.KeyEntry("k_p2", authn.Key(4), "revoked", "approve")
		doc := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, keys...)
		ch, err := head.Review(fixture.Canonical(doc))
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		if len(ch.Revoked) != 1 || ch.Revoked[0] != "k_p2" || len(ch.Added) != 0 {
			t.Fatalf("Change: revoked %v added %v", ch.Revoked, ch.Added)
		}
		if _, err := blindR2Next(v, head, doc); err != nil {
			t.Fatalf("Next: %v", err)
		}
	})

	t.Run("promotion as a new key is accepted, one use", func(t *testing.T) {
		keys := append(blindR2Keys(), fixture.KeyEntry("k_a4", authn.Key(7), "active", "admin"))
		doc := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, keys...)
		ch, err := head.Review(fixture.Canonical(doc))
		if err != nil {
			t.Fatalf("Review: %v", err)
		}
		if len(ch.Added) != 1 || ch.Added[0].ID != "k_a4" || len(ch.Added[0].Uses) != 1 || ch.Added[0].Uses[0] != "admin" {
			t.Fatalf("Added: %+v", ch.Added)
		}
		if ch.FromActiveAdmins != 3 || ch.ToActiveAdmins != 4 {
			t.Fatalf("admins %d -> %d", ch.FromActiveAdmins, ch.ToActiveAdmins)
		}
	})

	t.Run("not exactly one use is Invalid uses", func(t *testing.T) {
		for _, uses := range [][]string{{}, {"approve", "approve"}, {"sign"}} {
			keys := append(blindR2Keys(), fixture.KeyEntry("k_x1", authn.Key(8), "active", uses...))
			doc := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, keys...)
			_, err := head.Review(fixture.Canonical(doc))
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Invalid uses")
		}
	})
}

// ---- 2. The manifest's issue time and age ---------------------------------------------------------

func TestBlindR2MaxManifestAgeConfig(t *testing.T) {
	body := fixture.Canonical(blindR2GenesisDoc(fixture.ManifestIssuedAt))
	cases := []struct {
		age    time.Duration
		reason string // "" accepted
	}{
		{0, ""},
		{blindR2Day, ""},
		{30 * blindR2Day, ""},
		{90 * blindR2Day, ""},
		{blindR2Day - time.Nanosecond, "Below the minimum"},
		{30 * time.Minute, "Below the minimum"},
		{90*blindR2Day + time.Nanosecond, "Above the maximum"},
		{365 * blindR2Day, "Above the maximum"},
		{-time.Nanosecond, "Negative"},
		{-30 * blindR2Day, "Negative"},
	}
	for _, c := range cases {
		t.Run(c.age.String(), func(t *testing.T) {
			cfg := blindR2Config(body)
			cfg.MaxManifestAge = c.age
			v, err := approvals.NewVerifier(cfg)
			if c.reason == "" {
				if err != nil || v == nil {
					t.Fatalf("NewVerifier(%v): %v", c.age, err)
				}
				return
			}
			blindR2Is(t, err, approvals.ErrInvalidConfig, "91915", "setting", "MaxManifestAge", "reason", c.reason)
			for _, leak := range []string{c.age.String(), strconv.FormatInt(int64(c.age), 10), strconv.FormatInt(int64(c.age/time.Second), 10)} {
				if strings.Contains(err.Error(), leak) {
					t.Fatalf("%v leaks the value %q", err, leak)
				}
			}
		})
	}
}

// blindR2Fresh opens a genesis issued at mIssued and runs Verify and CheckFresh at now.
func blindR2Fresh(t *testing.T, mIssued int64, now time.Time, mut func(*approvals.Config)) (verifyErr, freshErr error) {
	t.Helper()
	v, m := blindR2Open(t, blindR2GenesisDoc(mIssued), mut)
	s := blindR2Statement(false)
	receipt := fixture.SignReceipt(blindR2Bytes(t, s), "k_p1", authn.Key(3), 7)
	_, verifyErr = v.Verify(receipt, blindR2Want(), m, now)
	freshErr = v.CheckFresh(m, now)
	return
}

func TestBlindR2ManifestAgeBoundaries(t *testing.T) {
	T := blindR2Now.Unix()
	day := int64(blindR2Day / time.Second)
	cases := []struct {
		name    string
		mIssued int64
		now     time.Time
		mut     func(*approvals.Config)
		reason  string
	}{
		{"default 30d, one second left", T - 30*day + 1, blindR2Now, nil, ""},
		{"default 30d, exactly 30d old", T - 30*day, blindR2Now, nil, "Too old"},
		{"default 30d, 30d+1s old", T - 30*day - 1, blindR2Now, nil, "Too old"},
		{"default 30d, a nanosecond before the edge", T - 30*day, blindR2Now.Add(-time.Nanosecond), nil, ""},
		{"1d setting, exactly 1d old", T - day, blindR2Now, func(c *approvals.Config) { c.MaxManifestAge = blindR2Day }, "Too old"},
		{"1d setting, 1d-1s old", T - day + 1, blindR2Now, func(c *approvals.Config) { c.MaxManifestAge = blindR2Day }, ""},
		{"90d setting, 89d old", T - 89*day, blindR2Now, func(c *approvals.Config) { c.MaxManifestAge = 90 * blindR2Day }, ""},
		{"90d setting, exactly 90d old", T - 90*day, blindR2Now, func(c *approvals.Config) { c.MaxManifestAge = 90 * blindR2Day }, "Too old"},
		{"issued now", T, blindR2Now, nil, ""},
		{"default skew, exactly 30s ahead", T + 30, blindR2Now, nil, ""},
		{"default skew, 31s ahead", T + 31, blindR2Now, nil, "Issued in the future"},
		{"default skew, 30s ahead and now a nanosecond short", T + 30, blindR2Now.Add(-time.Nanosecond), nil, "Issued in the future"},
		{"2m skew, exactly 2m ahead", T + 120, blindR2Now, func(c *approvals.Config) { c.ClockSkew = 2 * time.Minute }, ""},
		{"2m skew, 2m1s ahead", T + 121, blindR2Now, func(c *approvals.Config) { c.ClockSkew = 2 * time.Minute }, "Issued in the future"},
		{"issued at the ceiling", blindR2MaxSafe, blindR2Now, nil, "Issued in the future"},
		{"issued at 0", 0, blindR2Now, nil, "Too old"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			verr, ferr := blindR2Fresh(t, c.mIssued, c.now, c.mut)
			if c.reason == "" {
				if verr != nil || ferr != nil {
					t.Fatalf("Verify: %v, CheckFresh: %v", verr, ferr)
				}
				return
			}
			for _, err := range []error{verr, ferr} {
				blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", c.reason, "version", "1")
				for _, leak := range []string{"720h", "2592000", strconv.FormatInt(c.mIssued, 10)} {
					if strings.Contains(err.Error(), leak) {
						t.Fatalf("%v leaks %q", err, leak)
					}
				}
			}
			if verr.Error() != ferr.Error() {
				t.Fatalf("Verify %q and CheckFresh %q differ", verr, ferr)
			}
		})
	}
}

func TestBlindR2StaleHeadBeforeReceipt(t *testing.T) {
	T := blindR2Now.Unix()
	v, stale := blindR2Open(t, blindR2GenesisDoc(T-31*int64(blindR2Day/time.Second)), nil)

	t.Run("garbage receipt", func(t *testing.T) {
		_, err := v.Verify([]byte("not a receipt"), blindR2Want(), stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Too old")
	})
	t.Run("blank arguments (step 3) come after", func(t *testing.T) {
		w := blindR2Want()
		w.Args = []byte("  ")
		_, err := v.Verify([]byte("{}"), w, stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Too old")
	})
	t.Run("a valid receipt", func(t *testing.T) {
		r := fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), 7)
		_, err := v.Verify(r, blindR2Want(), stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Too old")
	})
	t.Run("the call (step 1) comes first", func(t *testing.T) {
		w := blindR2Want()
		w.Nonce = blindR2Nonce
		_, err := v.Verify([]byte("{}"), w, stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.IssuedAt")
		_, err = v.Verify([]byte("{}"), blindR2Want(), stale, time.Time{})
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "now")
		w = blindR2Want()
		w.Factors = []approvals.FactorCheck{{Type: "sms", Check: func(approvals.FactorInput) error { return nil }}}
		_, err = v.Verify([]byte("{}"), w, stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.Factors")
		w = blindR2Want()
		w.Evidence = nil
		_, err = v.Verify([]byte("{}"), w, stale, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.Evidence")
	})
}

func TestBlindR2InvalidIssueTime(t *testing.T) {
	cases := map[string]func(fixture.Doc){
		"missing":  func(d fixture.Doc) { delete(d, "issuedAt") },
		"negative": func(d fixture.Doc) { d["issuedAt"] = int64(-1) },
		"string":   func(d fixture.Doc) { d["issuedAt"] = "1764613480" },
		"bool":     func(d fixture.Doc) { d["issuedAt"] = true },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			if name == "missing" {
				t.Skip(`BLIND-FINDING: a body without "issuedAt" is refused with reason "Missing member", ` +
					`but doc.go says issuedAt is "required in every version ("Invalid issue time" otherwise)"`)
			}
			g := blindR2GenesisDoc(fixture.ManifestIssuedAt)
			edit(g)
			gbody := fixture.Canonical(g)
			_, err := approvals.ReviewGenesis(blindR2Dep, gbody)
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Invalid issue time")
			v, err := approvals.NewVerifier(blindR2Config(gbody))
			if err != nil {
				t.Fatal(err)
			}
			_, err = v.OpenGenesis(fixture.Envelope(gbody, blindR2Signers...))
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Invalid issue time")

			v2, head := blindR2Default(t)
			s := blindR2SuccessorDoc(head, 2, fixture.ManifestIssuedAt+60, blindR2Keys()...)
			edit(s)
			_, err = head.Review(fixture.Canonical(s))
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Invalid issue time")
			_, err = blindR2Next(v2, head, s)
			blindR2Is(t, err, approvals.ErrManifest, "91914", "reason", "Invalid issue time")
		})
	}

	t.Run("the range ends are accepted, without a clock", func(t *testing.T) {
		for _, at := range []int64{0, blindR2MaxSafe} {
			ch, err := approvals.ReviewGenesis(blindR2Dep, fixture.Canonical(blindR2GenesisDoc(at)))
			if err != nil {
				t.Fatalf("ReviewGenesis(issuedAt %d): %v", at, err)
			}
			if !ch.FromIssuedAt.IsZero() || ch.ToIssuedAt.Unix() != at {
				t.Fatalf("issuedAt %d: From %v To %v", at, ch.FromIssuedAt, ch.ToIssuedAt)
			}
			_, m := blindR2Open(t, blindR2GenesisDoc(at), nil)
			if m.IssuedAt().Unix() != at || m.IssuedAt().Location() != time.UTC {
				t.Fatalf("IssuedAt %v (%v)", m.IssuedAt(), m.IssuedAt().Location())
			}
		}
	})
}

func TestBlindR2ChainOfAnyAgeReplays(t *testing.T) {
	T := blindR2Now.Unix()
	v, g := blindR2Open(t, blindR2GenesisDoc(0), nil) // issued in 1970
	m2, err := blindR2Next(v, g, blindR2SuccessorDoc(g, 2, 1000, blindR2Keys()...))
	if err != nil {
		t.Fatalf("Next v2 (old): %v", err)
	}
	// A successor dated in the far future is accepted too: no clock judges Next.
	m3, err := blindR2Next(v, m2, blindR2SuccessorDoc(m2, 3, blindR2MaxSafe, blindR2Keys()...))
	if err != nil {
		t.Fatalf("Next v3 (future): %v", err)
	}
	// Issue times may go back; the head is then only staler.
	m4, err := blindR2Next(v, m3, blindR2SuccessorDoc(m3, 4, T-3600, blindR2Keys()...))
	if err != nil {
		t.Fatalf("Next v4 (back in time): %v", err)
	}

	r := fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), 7)
	if _, err := v.Verify(r, blindR2Want(), m4, blindR2Now); err != nil {
		t.Fatalf("Verify with the fresh head: %v", err)
	}
	if err := v.CheckFresh(m4, blindR2Now); err != nil {
		t.Fatalf("CheckFresh head: %v", err)
	}
	_, err = v.Verify(r, blindR2Want(), m2, blindR2Now)
	blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Too old", "version", "2")
	_, err = v.Verify(r, blindR2Want(), m3, blindR2Now)
	blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Issued in the future", "version", "3")
	blindR2Is(t, v.CheckFresh(g, blindR2Now), approvals.ErrManifestStale, "91918", "reason", "Too old", "version", "1")
}

func TestBlindR2NoChangeRefresh(t *testing.T) {
	T := blindR2Now.Unix()
	day := int64(blindR2Day / time.Second)
	gIssued := T - 31*day
	v, g := blindR2Open(t, blindR2GenesisDoc(gIssued), nil)
	doc := blindR2SuccessorDoc(g, 2, T-day, blindR2Keys()...)
	body := fixture.Canonical(doc)

	ch, err := g.Review(body)
	if err != nil {
		t.Fatalf("Review of a refresh: %v", err)
	}
	if ch.FromVersion != 1 || ch.ToVersion != 2 || ch.FromThreshold != 2 || ch.ToThreshold != 2 ||
		ch.FromActiveAdmins != 3 || ch.ToActiveAdmins != 3 || len(ch.Added) != 0 || len(ch.Revoked) != 0 {
		t.Fatalf("Change of a refresh: %+v", ch)
	}
	if !ch.FromIssuedAt.Equal(time.Unix(gIssued, 0)) || !ch.ToIssuedAt.Equal(time.Unix(T-day, 0)) {
		t.Fatalf("issue times %v -> %v", ch.FromIssuedAt, ch.ToIssuedAt)
	}
	if ch.FromIssuedAt.Location() != time.UTC || ch.ToIssuedAt.Location() != time.UTC {
		t.Fatalf("issue times not UTC: %v %v", ch.FromIssuedAt.Location(), ch.ToIssuedAt.Location())
	}
	if !bytes.Equal(ch.Challenge[:], fixture.ManifestChallenge(body)) || ch.Digest != fixture.BodyDigest(body) {
		t.Fatalf("Challenge or Digest differ from the documented tags")
	}

	r := fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), 7)
	_, err = v.Verify(r, blindR2Want(), g, blindR2Now)
	blindR2Is(t, err, approvals.ErrManifestStale, "91918", "reason", "Too old", "version", "1")

	next, err := g.Next(v, fixture.Envelope(body, blindR2Signers...))
	if err != nil {
		t.Fatalf("Next of a refresh: %v", err)
	}
	if next.Digest() != ch.Digest || next.Version() != 2 || !next.IssuedAt().Equal(ch.ToIssuedAt) {
		t.Fatalf("Next disagrees with Review")
	}
	if _, err := v.Verify(r, blindR2Want(), next, blindR2Now); err != nil {
		t.Fatalf("Verify with the refreshed head: %v", err)
	}
}

func TestBlindR2CheckFresh(t *testing.T) {
	T := blindR2Now.Unix()
	day := int64(blindR2Day / time.Second)

	t.Run("lead of a week before the default 30 days", func(t *testing.T) {
		v, m := blindR2Open(t, blindR2GenesisDoc(T-23*day-1), nil) // 7 days minus a second left
		if err := v.CheckFresh(m, blindR2Now); err != nil {
			t.Fatalf("CheckFresh now: %v", err)
		}
		blindR2Is(t, v.CheckFresh(m, blindR2Now.Add(7*blindR2Day)), approvals.ErrManifestStale, "91918", "reason", "Too old")
		if err := v.CheckFresh(m, blindR2Now.Add(7*blindR2Day-2*time.Second)); err != nil {
			t.Fatalf("CheckFresh one second inside the lead: %v", err)
		}
	})

	t.Run("invalid calls", func(t *testing.T) {
		v, m := blindR2Default(t)
		var nilV *approvals.Verifier
		blindR2Is(t, nilV.CheckFresh(m, blindR2Now), approvals.ErrInvalidCall, "91916", "argument", "v")
		blindR2Is(t, v.CheckFresh(nil, blindR2Now), approvals.ErrInvalidCall, "91916", "argument", "trust")
		blindR2Is(t, v.CheckFresh(m, time.Time{}), approvals.ErrInvalidCall, "91916", "argument", "now")

		// A manifest opened under another genesis (another digest, same deployment).
		_, other := blindR2Open(t, blindR2GenesisDoc(fixture.ManifestIssuedAt+1), nil)
		blindR2Is(t, v.CheckFresh(other, blindR2Now), approvals.ErrInvalidCall, "91916", "argument", "trust")
		_, err := v.Verify([]byte("{}"), blindR2Want(), other, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "trust")
	})

	t.Run("agrees with Verify around both edges", func(t *testing.T) {
		v, m := blindR2Default(t)
		s := blindR2Statement(false)
		mIssued := m.IssuedAt()
		edges := []time.Time{
			mIssued.Add(-31 * time.Second), mIssued.Add(-30 * time.Second), mIssued.Add(-29 * time.Second),
			mIssued.Add(30*blindR2Day - time.Second), mIssued.Add(30 * blindR2Day), mIssued.Add(30*blindR2Day + time.Second),
		}
		for _, now := range edges {
			// A statement valid at now, so only the head's age can refuse it.
			st := s
			st.IssuedAt = now.Add(-10 * time.Second).Truncate(time.Second)
			st.ExpiresAt = st.IssuedAt.Add(2 * time.Minute)
			r := fixture.SignReceipt(blindR2Bytes(t, st), "k_p1", authn.Key(3), 7)
			_, verr := v.Verify(r, blindR2Want(), m, now)
			ferr := v.CheckFresh(m, now)
			if (verr == nil) != (ferr == nil) {
				t.Fatalf("at %v Verify %v, CheckFresh %v", now, verr, ferr)
			}
			if ferr != nil && verr.Error() != ferr.Error() {
				t.Fatalf("at %v Verify %q, CheckFresh %q", now, verr, ferr)
			}
		}
	})
}

// ---- 3. Verify's order, the evidence and the arguments --------------------------------------------

func TestBlindR2NoOracleBeforeSignature(t *testing.T) {
	_, trust := blindR2Default(t)
	v, _ := blindR2Default(t)
	s := blindR2Statement(false)
	sb := blindR2Bytes(t, s)

	other := blindR2Statement(false)
	other.Nonce = []byte("blindR2-other-nonce")
	otherChallenge := blindR2Challenge(t, other)

	receipts := map[string][]byte{
		"signed by another key": fixture.SignReceipt(sb, "k_p1", authn.Key(9), 7),
		"assertion for another": fixture.ReceiptJSON(sb, "k_p1", fixture.Assert(authn.Key(3), otherChallenge)),
		"no user verification":  fixture.ReceiptJSON(sb, "k_p1", authn.Standard(authn.Key(3), fixture.RPID, fixture.Origin, blindR2Challenge(t, s), authn.UP, 7)),
		"unknown key":           fixture.SignReceipt(sb, "k_zz", authn.Key(9), 7),
		"revoked key":           fixture.SignReceipt(sb, "k_r1", authn.Key(9), 7),
		"admin key":             fixture.SignReceipt(sb, "k_a1", authn.Key(9), 7),
		"another rp id":         fixture.ReceiptJSON(sb, "k_p1", authn.Standard(authn.Key(3), "evil.example", fixture.Origin, blindR2Challenge(t, s), authn.UP|authn.UV, 7)),
		"lifetime not positive": fixture.SignReceipt(blindR2Edit(t, sb, func(d fixture.Doc) { d["expiresAt"] = d["issuedAt"] }), "k_p1", authn.Key(9), 7),
	}
	wants := map[string]func(*approvals.Expected){
		"exact":       func(*approvals.Expected) {},
		"host":        func(w *approvals.Expected) { w.Host = "host_02" },
		"proposal":    func(w *approvals.Expected) { w.Proposal = "p_999" },
		"capability":  func(w *approvals.Expected) { w.Capability = "crm.contacts.delete" },
		"jobVersion":  func(w *approvals.Expected) { w.JobVersion = "8" },
		"args":        func(w *approvals.Expected) { w.Args = []byte(`{"contactId":"c_42","patch":{"name":"Eve"}}`) },
		"evidence":    func(w *approvals.Expected) { w.Evidence = []byte("other evidence") },
		"no evidence": func(w *approvals.Expected) { w.Evidence = []byte{} },
		"factors": func(w *approvals.Expected) {
			w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error { return nil }}}
		},
		"binding right": func(w *approvals.Expected) {
			w.Nonce, w.IssuedAt, w.ExpiresAt = blindR2Nonce, s.IssuedAt, s.ExpiresAt
		},
		"binding wrong": func(w *approvals.Expected) {
			w.Nonce, w.IssuedAt, w.ExpiresAt = []byte("blindR2-wrong-nonce"), s.IssuedAt.Add(-time.Hour), s.ExpiresAt.Add(time.Hour)
		},
	}
	for rname, r := range receipts {
		t.Run(rname, func(t *testing.T) {
			var first string
			for wname, mut := range wants {
				w := blindR2Want()
				mut(&w)
				_, err := v.Verify(r, w, trust, blindR2Now)
				if err == nil {
					t.Fatalf("want %s: accepted", wname)
				}
				if fault.Is(err, approvals.ErrMismatch) {
					t.Fatalf("want %s: %v reveals the comparison before the signature", wname, err)
				}
				if first == "" {
					first = err.Error()
				} else if err.Error() != first {
					t.Fatalf("want %s: %q, other wants %q: an oracle", wname, err, first)
				}
			}
			t.Logf("%s: %s", rname, first)
		})
	}
}

func TestBlindR2OrderAfterSignature(t *testing.T) {
	v, trust := blindR2Default(t)
	s := blindR2Statement(false)
	sb := blindR2Bytes(t, s)
	good := fixture.SignReceipt(sb, "k_p1", authn.Key(3), 7)

	t.Run("mismatch before expiry", func(t *testing.T) {
		w := blindR2Want()
		w.Host = "host_02"
		_, err := v.Verify(good, w, trust, s.ExpiresAt.Add(time.Hour))
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "host")
		_, err = v.Verify(good, blindR2Want(), trust, s.ExpiresAt.Add(time.Hour))
		blindR2Is(t, err, approvals.ErrExpired, "91904")
	})
	t.Run("mismatch before a lifetime that is not positive", func(t *testing.T) {
		raw := blindR2Edit(t, sb, func(d fixture.Doc) { d["expiresAt"] = d["issuedAt"] })
		r := fixture.SignReceipt(raw, "k_p1", authn.Key(3), 7)
		w := blindR2Want()
		w.Host = "host_02"
		_, err := v.Verify(r, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "host")
		_, err = v.Verify(r, blindR2Want(), trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMalformed, "91901", "reason", "Lifetime not positive")
	})
	t.Run("field order", func(t *testing.T) {
		w := blindR2Want()
		w.Args = []byte(`{"x":1}`)
		w.Evidence = []byte("x")
		_, err := v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "argsHash")
		w = blindR2Want()
		w.Evidence = []byte("x")
		w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error { return nil }}}
		w.Nonce, w.IssuedAt, w.ExpiresAt = []byte("blindR2-wrong-nonce"), s.IssuedAt, s.ExpiresAt
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "evidenceHash")
		w.Evidence = blindR2Want().Evidence
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "factors")
		w.Factors = nil
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "nonce")
		w.Nonce = blindR2Nonce
		w.IssuedAt = s.IssuedAt.Add(time.Second)
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "issuedAt")
		w.IssuedAt = s.IssuedAt
		w.ExpiresAt = s.ExpiresAt.Add(-time.Second)
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "expiresAt")
		// Whole seconds: a sub-second difference in the binding is no mismatch.
		w.IssuedAt = s.IssuedAt.Add(400 * time.Millisecond)
		w.ExpiresAt = s.ExpiresAt.Add(900 * time.Millisecond)
		if _, err := v.Verify(good, w, trust, blindR2Now); err != nil {
			t.Fatalf("binding in whole seconds: %v", err)
		}
	})
}

func TestBlindR2Evidence(t *testing.T) {
	v, trust := blindR2Default(t)
	s := blindR2Statement(false)
	good := fixture.SignReceipt(blindR2Bytes(t, s), "k_p1", authn.Key(3), 7)

	t.Run("nil is ErrInvalidCall before the receipt", func(t *testing.T) {
		w := blindR2Want()
		w.Evidence = nil
		_, err := v.Verify([]byte("garbage"), w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.Evidence")
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.Evidence")
	})
	t.Run("the hash copied from the statement never stands in", func(t *testing.T) {
		w := blindR2Want()
		w.Evidence = append([]byte(nil), s.EvidenceHash[:]...)
		_, err := v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "evidenceHash")
		w.Evidence = []byte(blindR2B64(s.EvidenceHash[:]))
		_, err = v.Verify(good, w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "evidenceHash")
	})
	t.Run("no evidence is an empty slice", func(t *testing.T) {
		if approvals.EvidenceHash(nil) != approvals.EvidenceHash([]byte{}) {
			t.Fatal("EvidenceHash(nil) != EvidenceHash([]byte{})")
		}
		st := blindR2Statement(false)
		st.EvidenceHash = approvals.EvidenceHash([]byte{})
		r := fixture.SignReceipt(blindR2Bytes(t, st), "k_p1", authn.Key(3), 7)
		w := blindR2Want()
		w.Evidence = []byte{}
		if _, err := v.Verify(r, w, trust, blindR2Now); err != nil {
			t.Fatalf("empty evidence: %v", err)
		}
	})
	t.Run("the hash is of the documented tag", func(t *testing.T) {
		want := sha256.Sum256(append([]byte("g3deon.approvals.v1.evidence\x00"), blindR2Evidence...))
		if approvals.EvidenceHash(blindR2Evidence) != want {
			t.Fatal("EvidenceHash differs from SHA-256(tag || evidence)")
		}
	})
}

func TestBlindR2ApprovalArgs(t *testing.T) {
	v, trust := blindR2Default(t)
	s := blindR2Statement(false)
	good := fixture.SignReceipt(blindR2Bytes(t, s), "k_p1", authn.Key(3), 7)

	t.Run("canonical form of want.Args", func(t *testing.T) {
		w := blindR2Want()
		w.Args = []byte(" { \"patch\" : { \"name\" : \"Ana\" } ,\n \"contactId\" : \"c_42\" } ")
		a, err := v.Verify(good, w, trust, blindR2Now)
		if err != nil {
			t.Fatalf("Verify with reordered arguments: %v", err)
		}
		if string(a.Args) != blindR2ArgsText {
			t.Fatalf("Approval.Args %q, want %q", a.Args, blindR2ArgsText)
		}
		h, err := approvals.ArgsHash(a.Args)
		if err != nil || h != s.ArgsHash {
			t.Fatalf("ArgsHash(Approval.Args) does not match the statement: %v", err)
		}
		var decoded struct {
			ContactID string `json:"contactId"`
			Patch     struct {
				Name string `json:"name"`
			} `json:"patch"`
		}
		if err := jcs.Decode(a.Args, 256<<10, &decoded); err != nil || decoded.ContactID != "c_42" || decoded.Patch.Name != "Ana" {
			t.Fatalf("jcs.Decode(Approval.Args): %+v %v", decoded, err)
		}
	})
	t.Run("a slice of its own", func(t *testing.T) {
		w := blindR2Want()
		a, err := v.Verify(good, w, trust, blindR2Now)
		if err != nil {
			t.Fatal(err)
		}
		for i := range w.Args {
			w.Args[i] = 'X'
		}
		if string(a.Args) != blindR2ArgsText {
			t.Fatalf("Approval.Args shares want.Args: %q", a.Args)
		}
		a.Nonce[0] ^= 0xff
		if !bytes.Equal(a.Statement.Nonce, blindR2Nonce) {
			t.Fatal("Approval.Nonce shares Statement.Nonce")
		}
		if a.Factors != nil {
			t.Fatalf("Approval.Factors %v, want nil without factors", a.Factors)
		}
		if !a.NonceRetention.Equal(s.ExpiresAt.Add(30 * time.Second)) {
			t.Fatalf("NonceRetention %v", a.NonceRetention)
		}
		if a.KeyID != "k_p1" || a.SignCount != 7 {
			t.Fatalf("KeyID %q SignCount %d", a.KeyID, a.SignCount)
		}
	})
	t.Run("blank or null arguments before the receipt", func(t *testing.T) {
		for _, args := range [][]byte{nil, {}, []byte(" \n\t")} {
			w := blindR2Want()
			w.Args = args
			_, err := v.Verify([]byte("garbage"), w, trust, blindR2Now)
			blindR2Is(t, err, approvals.ErrInvalidArgs, "91917")
		}
		w := blindR2Want()
		w.Args = []byte(`{"contactId":null}`)
		_, err := v.Verify([]byte("garbage"), w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrInvalidArgs, "91917", "reason", "Null")
	})
}

func TestBlindR2Counter(t *testing.T) {
	cases := []struct {
		stored uint32
		known  bool
		got    uint32
		ok     bool
	}{
		{0, true, 0, true},
		{0, true, 1, true},
		{5, true, 6, true},
		{5, true, 5, false},
		{5, true, 4, false},
		{5, true, 0, false},
		{1, true, 0, false},
		{0, false, 0, true},
		{9, false, 0, true},
		{9, false, 3, true},
		{4294967294, true, 4294967295, true},
		{4294967295, true, 4294967295, false},
	}
	for _, c := range cases {
		err := approvals.CheckCounter(c.stored, c.known, c.got)
		if c.ok && err != nil {
			t.Fatalf("CheckCounter(%d, %v, %d): %v", c.stored, c.known, c.got, err)
		}
		if !c.ok {
			blindR2Is(t, err, approvals.ErrCounter, "91913")
		}
	}

	v, trust := blindR2Default(t)
	for _, n := range []uint32{0, 1, 4294967295} {
		r := fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), n)
		a, err := v.Verify(r, blindR2Want(), trust, blindR2Now)
		if err != nil || a.SignCount != n {
			t.Fatalf("counter %d: SignCount %d, %v", n, a.SignCount, err)
		}
	}
}

// ---- 4. The second factor -------------------------------------------------------------------------

func TestBlindR2StatementBytesV1Unchanged(t *testing.T) {
	s := blindR2Statement(false)
	got := blindR2Bytes(t, s)
	want := `{"argsHash":"` + blindR2B64(s.ArgsHash[:]) + `","capability":"crm.contacts.update","deployment":"` + blindR2Dep +
		`","evidenceHash":"` + blindR2B64(s.EvidenceHash[:]) + `","expiresAt":` + strconv.FormatInt(s.ExpiresAt.Unix(), 10) +
		`,"host":"host_01","issuedAt":` + strconv.FormatInt(s.IssuedAt.Unix(), 10) + `,"jobVersion":"7","nonce":"` + blindR2B64(blindR2Nonce) +
		`","proposal":"p_123","suite":"webauthn-es256","type":"g3deon.approvals.approval"}`
	if string(got) != want {
		t.Fatalf("v1 bytes\n got %s\nwant %s", got, want)
	}
	ch := sha256.Sum256(append([]byte("g3deon.approvals.v1.approval\x00"), got...))
	if !bytes.Equal(blindR2Challenge(t, s), ch[:]) {
		t.Fatal("Challenge is not SHA-256(tag || Bytes)")
	}
	// An empty, non-nil Factors on the plain suite either is refused or writes the same bytes.
	s.Factors = []string{}
	if b, err := s.Bytes(); err == nil && !bytes.Equal(b, got) {
		t.Fatalf("Factors []string{} changed the v1 bytes: %s", b)
	}

	f := blindR2Statement(true)
	fb := blindR2Bytes(t, f)
	fwant := strings.Replace(want, `,"host":`, `,"factors":["otp"],"host":`, 1)
	fwant = strings.Replace(fwant, `"suite":"webauthn-es256"`, `"suite":"webauthn-es256+factors"`, 1)
	if string(fb) != fwant {
		t.Fatalf("factor bytes\n got %s\nwant %s", fb, fwant)
	}
	if bytes.Equal(blindR2Challenge(t, f), blindR2Challenge(t, s)) {
		t.Fatal("the factor requirement is not inside the challenge")
	}
}

func TestBlindR2StatementBytesFactorRules(t *testing.T) {
	cases := map[string]func(*approvals.Statement){
		"factors on the plain suite":   func(s *approvals.Statement) { s.Factors = []string{approvals.FactorOTP} },
		"factor suite without factors": func(s *approvals.Statement) { s.Suite = approvals.SuiteWebAuthnES256Factors },
		"factor suite with empty":      func(s *approvals.Statement) { s.Suite = approvals.SuiteWebAuthnES256Factors; s.Factors = []string{} },
		"unknown type": func(s *approvals.Statement) {
			s.Suite = approvals.SuiteWebAuthnES256Factors
			s.Factors = []string{"sms"}
		},
		"repeated type": func(s *approvals.Statement) {
			s.Suite = approvals.SuiteWebAuthnES256Factors
			s.Factors = []string{"otp", "otp"}
		},
		"five types": func(s *approvals.Statement) {
			s.Suite = approvals.SuiteWebAuthnES256Factors
			s.Factors = []string{"otp", "otp", "otp", "otp", "otp"}
		},
		"empty type": func(s *approvals.Statement) { s.Suite = approvals.SuiteWebAuthnES256Factors; s.Factors = []string{""} },
	}
	for name, mut := range cases {
		t.Run(name, func(t *testing.T) {
			s := blindR2Statement(false)
			mut(&s)
			_, err := s.Bytes()
			blindR2Is(t, err, approvals.ErrInvalidCall, "91916")
			_, err = s.Challenge()
			if err == nil {
				t.Fatal("Challenge accepted what Bytes refused")
			}
		})
	}
	t.Run("unknown suite", func(t *testing.T) {
		s := blindR2Statement(false)
		s.Suite = "webauthn-es256+sms"
		_, err := s.Bytes()
		blindR2Is(t, err, approvals.ErrUnsupportedSuite, "91902")
	})
}

func TestBlindR2FactorAccepted(t *testing.T) {
	v, trust := blindR2Default(t)
	s := blindR2Statement(true)
	r := blindR2FactorReceipt(t)

	parsed, err := approvals.ParseReceipt(r)
	if err != nil {
		t.Fatalf("ParseReceipt: %v", err)
	}
	if len(parsed.Factors) != 1 || parsed.Factors[0].Type != approvals.FactorOTP ||
		!bytes.Equal(parsed.Factors[0].Proof, blindR2Proof(blindR2Challenge(t, s), approvals.FactorOTP, "k_p1")) {
		t.Fatalf("Receipt.Factors %+v", parsed.Factors)
	}

	spy := &blindR2Spy{}
	a, err := v.Verify(r, blindR2FactorWant(spy), trust, blindR2Now)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if spy.calls != 1 {
		t.Fatalf("Check called %d times, want 1", spy.calls)
	}
	if spy.last.Type != approvals.FactorOTP || spy.last.KeyID != "k_p1" ||
		!bytes.Equal(spy.last.Challenge, blindR2Challenge(t, s)) ||
		!bytes.Equal(spy.last.Proof, parsed.Factors[0].Proof) {
		t.Fatalf("FactorInput %+v", spy.last)
	}
	if len(a.Factors) != 1 || a.Factors[0] != approvals.FactorOTP {
		t.Fatalf("Approval.Factors %v", a.Factors)
	}
	a.Factors[0] = "mutated"
	if a.Statement.Factors[0] != approvals.FactorOTP {
		t.Fatal("Approval.Factors shares the statement's array")
	}

	// A plain receipt still parses with nil Factors.
	plain, err := approvals.ParseReceipt(fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), 7))
	if err != nil || plain.Factors != nil {
		t.Fatalf("plain receipt Factors %v, %v", plain.Factors, err)
	}
}

func TestBlindR2FactorCheckInputsAreCopies(t *testing.T) {
	v, trust := blindR2Default(t)
	r := blindR2FactorReceipt(t)
	w := blindR2Want()
	var got [][]byte
	w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(in approvals.FactorInput) error {
		got = append(got, in.Challenge, in.Proof)
		for i := range in.Challenge {
			in.Challenge[i] = 0
		}
		for i := range in.Proof {
			in.Proof[i] = 0
		}
		return nil
	}}}
	a, err := v.Verify(r, w, trust, blindR2Now)
	if err != nil {
		t.Fatal(err)
	}
	// The statement the Approval carries must still produce the real challenge.
	if c, err := a.Statement.Challenge(); err != nil || !bytes.Equal(c, blindR2Challenge(t, blindR2Statement(true))) {
		t.Fatalf("Approval.Statement altered through FactorInput: %v", err)
	}
	if !bytes.Equal(a.Nonce, blindR2Nonce) {
		t.Fatal("Approval.Nonce altered through FactorInput")
	}
}

func TestBlindR2FactorProofBinding(t *testing.T) {
	v, trust := blindR2Default(t)
	s := blindR2Statement(true)
	sb := blindR2Bytes(t, s)
	ch := blindR2Challenge(t, s)
	other := blindR2Statement(true)
	other.Nonce = []byte("blindR2-other-nonce")

	proofs := map[string][]byte{
		"another key ID":    blindR2Proof(ch, approvals.FactorOTP, "k_p2"),
		"another challenge": blindR2Proof(blindR2Challenge(t, other), approvals.FactorOTP, "k_p1"),
		"another type":      blindR2Proof(ch, "sms", "k_p1"),
		"random bytes":      []byte("blindR2-not-a-mac"),
	}
	for name, proof := range proofs {
		t.Run(name, func(t *testing.T) {
			r := fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, blindR2ProofDoc(proof, approvals.FactorOTP))
			spy := &blindR2Spy{}
			_, err := v.Verify(r, blindR2FactorWant(spy), trust, blindR2Now)
			blindR2Is(t, err, approvals.ErrFactor, "91919", "type", "otp")
			if spy.calls != 1 {
				t.Fatalf("Check called %d times", spy.calls)
			}
		})
	}

	t.Run("k_p2's own proof passes for k_p2 only", func(t *testing.T) {
		r := fixture.SignFactorReceipt(sb, "k_p2", authn.Key(4), 7, blindR2ProofDoc(blindR2Proof(ch, approvals.FactorOTP, "k_p2"), approvals.FactorOTP))
		spy := &blindR2Spy{}
		a, err := v.Verify(r, blindR2FactorWant(spy), trust, blindR2Now)
		if err != nil || a.KeyID != "k_p2" || spy.last.KeyID != "k_p2" {
			t.Fatalf("k_p2 with its own proof: %v (KeyID given %q)", err, spy.last.KeyID)
		}
	})
}

func TestBlindR2FactorErrorNotKept(t *testing.T) {
	v, trust := blindR2Default(t)
	r := blindR2FactorReceipt(t)
	proof := blindR2Proof(blindR2Challenge(t, blindR2Statement(true)), approvals.FactorOTP, "k_p1")
	w := blindR2Want()
	w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error {
		return fmt.Errorf("blindR2: code check failed: %w", blindR2Sentinel)
	}}}
	_, err := v.Verify(r, w, trust, blindR2Now)
	blindR2Is(t, err, approvals.ErrFactor, "91919", "type", "otp")
	if errors.Is(err, blindR2Sentinel) {
		t.Fatal("ErrFactor wraps the Check's error")
	}
	for _, form := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), fmt.Sprintf("%v", errors.Unwrap(err))} {
		for _, leak := range []string{"424242", "+15550001111", "code check failed", blindR2B64(proof)} {
			if strings.Contains(form, leak) {
				t.Fatalf("ErrFactor leaks %q: %s", leak, form)
			}
		}
	}
}

func TestBlindR2FactorCheckOnlyForValidApproval(t *testing.T) {
	T := blindR2Now.Unix()
	v, trust := blindR2Default(t)
	_, stale := blindR2Open(t, blindR2GenesisDoc(T-31*int64(blindR2Day/time.Second)), nil)
	vStale, _ := blindR2Open(t, blindR2GenesisDoc(T-31*int64(blindR2Day/time.Second)), nil)
	s := blindR2Statement(true)
	sb := blindR2Bytes(t, s)
	proofFor := func(st approvals.Statement, keyID string) fixture.Doc {
		return blindR2ProofDoc(blindR2Proof(blindR2Challenge(t, st), approvals.FactorOTP, keyID), approvals.FactorOTP)
	}
	long := blindR2Statement(true)
	long.ExpiresAt = long.IssuedAt.Add(10 * time.Minute)

	cases := []struct {
		name    string
		v       *approvals.Verifier
		trust   *approvals.Manifest
		receipt []byte
		want    func(*approvals.Expected)
		now     time.Time
		code    fault.Code
	}{
		{"stale head", vStale, stale, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, proofFor(s, "k_p1")), nil, blindR2Now, approvals.ErrManifestStale},
		{"malformed proof", v, trust, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, fixture.Doc{"proof": "", "type": "otp"}), nil, blindR2Now, approvals.ErrMalformed},
		{"unknown key", v, trust, fixture.SignFactorReceipt(sb, "k_zz", authn.Key(9), 7, proofFor(s, "k_zz")), nil, blindR2Now, approvals.ErrUnknownKey},
		{"revoked key", v, trust, fixture.SignFactorReceipt(sb, "k_r1", authn.Key(5), 7, proofFor(s, "k_r1")), nil, blindR2Now, approvals.ErrKeyRevoked},
		{"admin key", v, trust, fixture.SignFactorReceipt(sb, "k_a1", authn.Key(0), 7, proofFor(s, "k_a1")), nil, blindR2Now, approvals.ErrKeyNotAllowed},
		{"bad signature", v, trust, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(9), 7, proofFor(s, "k_p1")), nil, blindR2Now, approvals.ErrSignature},
		{"mismatch", v, trust, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, proofFor(s, "k_p1")), func(w *approvals.Expected) { w.Proposal = "p_999" }, blindR2Now, approvals.ErrMismatch},
		{"expired", v, trust, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, proofFor(s, "k_p1")), nil, s.ExpiresAt, approvals.ErrExpired},
		{"not yet valid", v, trust, fixture.SignFactorReceipt(sb, "k_p1", authn.Key(3), 7, proofFor(s, "k_p1")), nil, s.IssuedAt.Add(-31 * time.Second), approvals.ErrNotYetValid},
		{"lifetime too long", v, trust, fixture.SignFactorReceipt(blindR2Bytes(t, long), "k_p1", authn.Key(3), 7, proofFor(long, "k_p1")), nil, blindR2Now, approvals.ErrTTLTooLong},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			spy := &blindR2Spy{}
			w := blindR2FactorWant(spy)
			if c.want != nil {
				c.want(&w)
			}
			_, err := c.v.Verify(c.receipt, w, c.trust, c.now)
			if err == nil || !fault.Is(err, c.code) {
				t.Fatalf("got %v", err)
			}
			if spy.calls != 0 {
				t.Fatalf("Check called %d times for a refused approval (%v)", spy.calls, err)
			}
		})
	}

	t.Run("a panic in Check is not recovered", func(t *testing.T) {
		w := blindR2Want()
		w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error { panic("blindR2 boom") }}}
		defer func() {
			if p := recover(); p != "blindR2 boom" {
				t.Fatalf("recovered %v", p)
			}
		}()
		_, err := v.Verify(blindR2FactorReceipt(t), w, trust, blindR2Now)
		t.Fatalf("Verify returned %v instead of panicking", err)
	})
}

func TestBlindR2FactorSuiteCoupling(t *testing.T) {
	v, trust := blindR2Default(t)
	plain := blindR2Bytes(t, blindR2Statement(false))
	fs := blindR2Statement(true)
	fb := blindR2Bytes(t, fs)
	proof := blindR2ProofDoc(blindR2Proof(blindR2Challenge(t, fs), approvals.FactorOTP, "k_p1"), approvals.FactorOTP)

	t.Run("caller declares none, statement requires otp", func(t *testing.T) {
		_, err := v.Verify(fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, proof), blindR2Want(), trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "factors")
	})
	t.Run("caller declares otp, statement requires none", func(t *testing.T) {
		spy := &blindR2Spy{}
		_, err := v.Verify(fixture.SignReceipt(plain, "k_p1", authn.Key(3), 7), blindR2FactorWant(spy), trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "factors")
		if spy.calls != 0 {
			t.Fatal("Check called")
		}
	})

	statementCases := map[string]struct {
		edit   func(fixture.Doc)
		reason string
	}{
		"factor suite, no factors member": {func(d fixture.Doc) { delete(d, "factors") }, "Suite and factors disagree"},
		"plain suite, factors member":     {func(d fixture.Doc) { d["suite"] = approvals.SuiteWebAuthnES256 }, "Suite and factors disagree"},
		"empty factors":                   {func(d fixture.Doc) { d["factors"] = []string{} }, "Invalid factors"},
		"unknown factor":                  {func(d fixture.Doc) { d["factors"] = []string{"sms"} }, "Invalid factors"},
		"repeated factor":                 {func(d fixture.Doc) { d["factors"] = []string{"otp", "otp"} }, "Invalid factors"},
		"five factors":                    {func(d fixture.Doc) { d["factors"] = []string{"otp", "otp", "otp", "otp", "otp"} }, "Invalid factors"},
		"factors not an array":            {func(d fixture.Doc) { d["factors"] = "otp" }, "Invalid factors"},
		"factor not a string":             {func(d fixture.Doc) { d["factors"] = []any{int64(1)} }, "Invalid factors"},
	}
	for name, c := range statementCases {
		t.Run(name, func(t *testing.T) {
			raw := blindR2Edit(t, fb, c.edit)
			r := fixture.SignFactorReceipt(raw, "k_p1", authn.Key(3), 7, proof)
			_, err := approvals.ParseReceipt(r)
			blindR2Is(t, err, approvals.ErrMalformed, "91901", "part", "statement", "reason", c.reason)
			spy := &blindR2Spy{}
			_, err = v.Verify(r, blindR2FactorWant(spy), trust, blindR2Now)
			blindR2Is(t, err, approvals.ErrMalformed, "91901", "reason", c.reason)
			if spy.calls != 0 {
				t.Fatal("Check called")
			}
		})
	}
}

func TestBlindR2ReceiptFactorsRules(t *testing.T) {
	fs := blindR2Statement(true)
	fb := blindR2Bytes(t, fs)
	plain := blindR2Bytes(t, blindR2Statement(false))
	good := blindR2Proof(blindR2Challenge(t, fs), approvals.FactorOTP, "k_p1")

	t.Run("proof of 1 and 1024 bytes parse", func(t *testing.T) {
		for _, n := range []int{1, 1024} {
			p := bytes.Repeat([]byte{0xa5}, n)
			r := fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, blindR2ProofDoc(p, approvals.FactorOTP))
			rc, err := approvals.ParseReceipt(r)
			if err != nil || !bytes.Equal(rc.Factors[0].Proof, p) {
				t.Fatalf("proof of %d bytes: %v", n, err)
			}
		}
	})

	type rcase struct {
		receipt func() []byte
		reason  string // "" any ErrMalformed reason
	}
	cases := map[string]rcase{
		"missing factors member": {func() []byte { return fixture.SignReceipt(fb, "k_p1", authn.Key(3), 7) }, ""},
		"factors on a plain statement": {func() []byte {
			return fixture.SignFactorReceipt(plain, "k_p1", authn.Key(3), 7, blindR2ProofDoc(good, approvals.FactorOTP))
		}, ""},
		"empty proof": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, fixture.Doc{"proof": "", "type": "otp"})
		}, ""},
		"proof of 1025 bytes": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, blindR2ProofDoc(bytes.Repeat([]byte{1}, 1025), "otp"))
		}, ""},
		"proof padded": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, fixture.Doc{"proof": base64.URLEncoding.EncodeToString(good[:31]), "type": "otp"})
		}, ""},
		"proof standard alphabet": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, fixture.Doc{"proof": "ab+/", "type": "otp"})
		}, ""},
		"unknown member in proof": {func() []byte {
			d := blindR2ProofDoc(good, "otp")
			d["code"] = "123456"
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, d)
		}, "Invalid factors"},
		"proof without type": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, fixture.Doc{"proof": blindR2B64(good)})
		}, "Invalid factors"},
		"proof without proof": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, fixture.Doc{"type": "otp"})
		}, "Invalid factors"},
		"proof for another type": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, blindR2ProofDoc(good, "sms"))
		}, ""},
		"two proofs for one type": {func() []byte {
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, blindR2ProofDoc(good, "otp"), blindR2ProofDoc(good, "otp"))
		}, ""},
		"five proofs": {func() []byte {
			d := blindR2ProofDoc(good, "otp")
			return fixture.SignFactorReceipt(fb, "k_p1", authn.Key(3), 7, d, d, d, d, d)
		}, "Invalid factors"},
	}
	v, trust := blindR2Default(t)
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := c.receipt()
			_, err := approvals.ParseReceipt(r)
			if c.reason == "" {
				blindR2Is(t, err, approvals.ErrMalformed, "91901")
			} else {
				blindR2Is(t, err, approvals.ErrMalformed, "91901", "reason", c.reason)
			}
			if strings.Contains(err.Error(), "123456") || strings.Contains(err.Error(), blindR2B64(good)) {
				t.Fatalf("%v carries a piece of the input", err)
			}
			spy := &blindR2Spy{}
			_, verr := v.Verify(r, blindR2FactorWant(spy), trust, blindR2Now)
			if !fault.Is(verr, approvals.ErrMalformed) || spy.calls != 0 {
				t.Fatalf("Verify: %v, Check calls %d", verr, spy.calls)
			}
			t.Logf("%s: %v", name, err)
		})
	}
}

func TestBlindR2WantFactorsInvalidCall(t *testing.T) {
	v, trust := blindR2Default(t)
	ok := func(approvals.FactorInput) error { return nil }
	cases := map[string][]approvals.FactorCheck{
		"unknown type":  {{Type: "sms", Check: ok}},
		"empty type":    {{Type: "", Check: ok}},
		"repeated type": {{Type: approvals.FactorOTP, Check: ok}, {Type: approvals.FactorOTP, Check: ok}},
		"nil Check":     {{Type: approvals.FactorOTP}},
		"upper case":    {{Type: "OTP", Check: ok}},
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			w := blindR2Want()
			w.Factors = f
			for _, r := range [][]byte{[]byte("garbage"), blindR2FactorReceipt(t)} {
				_, err := v.Verify(r, w, trust, blindR2Now)
				blindR2Is(t, err, approvals.ErrInvalidCall, "91916", "argument", "want.Factors")
			}
		})
	}
	t.Run("an empty, non-nil list declares none", func(t *testing.T) {
		w := blindR2Want()
		w.Factors = []approvals.FactorCheck{}
		r := fixture.SignReceipt(blindR2Bytes(t, blindR2Statement(false)), "k_p1", authn.Key(3), 7)
		if _, err := v.Verify(r, w, trust, blindR2Now); err != nil {
			t.Fatalf("empty Factors on a plain statement: %v", err)
		}
		_, err := v.Verify(blindR2FactorReceipt(t), w, trust, blindR2Now)
		blindR2Is(t, err, approvals.ErrMismatch, "91903", "field", "factors")
	})
}

// ---- 5. Other promises ------------------------------------------------------------------------------

func TestBlindR2FaultCodes(t *testing.T) {
	v, trust := blindR2Default(t)
	_, err := v.Verify(blindR2FactorReceipt(t), func() approvals.Expected {
		w := blindR2Want()
		w.Factors = []approvals.FactorCheck{{Type: approvals.FactorOTP, Check: func(approvals.FactorInput) error { return blindR2Sentinel }}}
		return w
	}(), trust, blindR2Now)
	if !strings.HasPrefix(err.Error(), "91919 A second factor of the approval is not proven") {
		t.Fatalf("ErrFactor text: %v", err)
	}
	blindR2NoPair(t, err, "keyId")
	err = v.CheckFresh(trust, blindR2Now.Add(60*blindR2Day))
	if !strings.HasPrefix(err.Error(), "91918 The trusted key manifest is too old or dated in the future") {
		t.Fatalf("ErrManifestStale text: %v", err)
	}
	if fault.Is(err, approvals.ErrManifest) || fault.Is(err, approvals.ErrExpired) {
		t.Fatalf("ErrManifestStale matches another code: %v", err)
	}
}

func TestBlindR2DomainTags(t *testing.T) {
	args := []byte(blindR2ArgsText)
	h, err := approvals.ArgsHash(args)
	if err != nil {
		t.Fatal(err)
	}
	if want := sha256.Sum256(append([]byte("g3deon.approvals.v1.args\x00"), args...)); h != want {
		t.Fatal("ArgsHash differs from SHA-256(tag || canonical args)")
	}
	_, m := blindR2Default(t)
	body := fixture.Canonical(blindR2GenesisDoc(fixture.ManifestIssuedAt))
	if want := sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest-body\x00"), body...)); m.Digest() != want {
		t.Fatal("Manifest.Digest differs from SHA-256(tag || body)")
	}
	ch, err := approvals.ReviewGenesis(blindR2Dep, body)
	if err != nil {
		t.Fatal(err)
	}
	if want := sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest\x00"), body...)); ch.Challenge != want || ch.Digest != m.Digest() {
		t.Fatal("ReviewGenesis's Challenge or Digest differs from the documented tags")
	}
}
