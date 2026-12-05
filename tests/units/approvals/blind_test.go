package approvals_test

// Blind tests: written from the packages' `go doc -all`, docs/ERRORS.md, docs/CONVENTIONS.md,
// WebAuthn Level 3 and RFC 8785 only. The manifest's wire format and its challenge's domain tag
// are not in the doc; they were found by probing the public API's refusal reasons, and the tests
// that build a manifest rest on that finding.

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
)

var blindB64 = base64.RawURLEncoding

const (
	blindDeployment = "blind-prod"
	blindRPID       = "g3deon.example"
	blindOrigin     = "https://g3deon.example"
	blindHost       = "host_01"
	blindProposal   = "p_123"
	blindCapability = "crm.contacts.update"
	blindJobVersion = "7"
	blindArgs       = `{"contactId":"c_42","patch":{"name":"Ana","tags":["a","b"]}}`
	blindEvidence   = "SENTINEL-EVIDENCE the customer's request, as received"
)

var (
	blindAndroidOrigin = "android:apk-key-hash:" + blindB64.EncodeToString(func() []byte { h := sha256.Sum256([]byte("blind apk cert")); return h[:] }())
	blindIssued        = time.Unix(1764699880, 0)
	blindNonce         = []byte("NONCE-SENTINEL-0123456789abcdef")
)

// Flag bits of the authenticator data (WebAuthn L3 §6.1).
const (
	blindUP byte = 1 << 0
	blindUV byte = 1 << 2
	blindBE byte = 1 << 3
	blindBS byte = 1 << 4
	blindAT byte = 1 << 6
	blindED byte = 1 << 7
)

// blindKey is a fixed P-256 test key: test key, never use elsewhere.
func blindKey(t testing.TB, seed byte) *ecdsa.PrivateKey {
	t.Helper()
	d := make([]byte, 32)
	d[0] = 0x2a
	d[15] = 0x5c
	d[31] = seed
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		t.Fatalf("test key %d: %v", seed, err)
	}
	return k
}

func blindPub(t testing.TB, k *ecdsa.PrivateKey) []byte {
	t.Helper()
	b, err := k.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ---- the authenticator ----

type blindAuth struct {
	rpID       string
	origin     string
	flags      byte
	count      uint32
	ext        []byte
	clientData func(challengeB64 string) []byte
	authData   []byte // replaces the built authenticator data when set
}

func blindDefaultAuth() blindAuth {
	return blindAuth{rpID: blindRPID, origin: blindOrigin, flags: blindUP | blindUV, count: 1}
}

func blindAssert(t testing.TB, k *ecdsa.PrivateKey, challenge []byte, o blindAuth) webauthn.Assertion {
	t.Helper()
	ad := o.authData
	if ad == nil {
		rp := sha256.Sum256([]byte(o.rpID))
		ad = append([]byte{}, rp[:]...)
		ad = append(ad, o.flags)
		ad = binary.BigEndian.AppendUint32(ad, o.count)
		ad = append(ad, o.ext...)
	}
	chB64 := blindB64.EncodeToString(challenge)
	var cd []byte
	if o.clientData != nil {
		cd = o.clientData(chB64)
	} else {
		cd = []byte(`{"type":"webauthn.get","challenge":"` + chB64 + `","origin":"` + o.origin + `","crossOrigin":false}`)
	}
	cdh := sha256.Sum256(cd)
	h := sha256.Sum256(append(append([]byte{}, ad...), cdh[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k, h[:])
	if err != nil {
		t.Fatal(err)
	}
	return webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: sig}
}

// ---- the manifest ----

type blindEntry struct {
	id     string
	key    *ecdsa.PrivateKey
	status string
	uses   []string
	alg    string
	pub    []byte // replaces the key's public key when set
}

func blindKeysJSON(t testing.TB, keys []blindEntry) string {
	t.Helper()
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		alg := k.alg
		if alg == "" {
			alg = "ES256"
		}
		pub := k.pub
		if pub == nil {
			pub = blindPub(t, k.key)
		}
		uses := make([]string, 0, len(k.uses))
		for _, u := range k.uses {
			uses = append(uses, `"`+u+`"`)
		}
		parts = append(parts, fmt.Sprintf(`{"alg":%q,"id":%q,"publicKey":%q,"status":%q,"uses":[%s]}`,
			alg, k.id, blindB64.EncodeToString(pub), k.status, strings.Join(uses, ",")))
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// blindBody writes a canonical manifest body; previous empty leaves the member out.
func blindBody(t testing.TB, deployment string, version uint64, previous []byte, threshold int, keys []blindEntry) []byte {
	t.Helper()
	prev := ""
	if previous != nil {
		prev = `"previous":"` + blindB64.EncodeToString(previous) + `",`
	}
	// The design changed (DEVOPS-562): every body carries issuedAt, here blindIssued minus 24 hours, so
	// every blind Verify (now within an hour of blindIssued) sees a fresh head.
	return []byte(fmt.Sprintf(`{"deployment":%q,"issuedAt":1764613480,"keys":%s,%s"threshold":%d,"type":"g3deon.approvals.manifest","version":%d}`,
		deployment, blindKeysJSON(t, keys), prev, threshold, version))
}

func blindManifestChallenge(body []byte) []byte {
	h := sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest\x00"), body...))
	return h[:]
}

func blindBodyDigest(body []byte) [32]byte {
	return sha256.Sum256(append([]byte("g3deon.approvals.v1.manifest-body\x00"), body...))
}

func blindAssertionJSON(a webauthn.Assertion) string {
	return `{"authenticatorData":"` + blindB64.EncodeToString(a.AuthenticatorData) +
		`","clientDataJSON":"` + blindB64.EncodeToString(a.ClientDataJSON) +
		`","signature":"` + blindB64.EncodeToString(a.Signature) + `"}`
}

type blindSig struct {
	id string
	a  webauthn.Assertion
}

func blindManifest(body []byte, sigs ...blindSig) []byte {
	parts := make([]string, 0, len(sigs))
	for _, s := range sigs {
		parts = append(parts, `{"keyId":"`+s.id+`","webauthn":`+blindAssertionJSON(s.a)+`}`)
	}
	return []byte(`{"body":"` + blindB64.EncodeToString(body) + `","signatures":[` + strings.Join(parts, ",") + `]}`)
}

func blindSigned(t testing.TB, body []byte, signers ...blindEntry) []byte {
	t.Helper()
	sigs := make([]blindSig, 0, len(signers))
	for _, s := range signers {
		sigs = append(sigs, blindSig{s.id, blindAssert(t, s.key, blindManifestChallenge(body), blindDefaultAuth())})
	}
	return blindManifest(body, sigs...)
}

// ---- the world ----

type blindWorld struct {
	cfg        approvals.Config
	v          *approvals.Verifier
	a1, a2, a3 blindEntry // admins
	p1, r1     blindEntry // approvers; r1 is revoked in v2
	hostKey    *ecdsa.PrivateKey
	keysV1     []blindEntry
	keysV2     []blindEntry
	bodyV1     []byte
	v1, v2     *approvals.Manifest
}

func blindNewWorld(t testing.TB) *blindWorld {
	t.Helper()
	w := &blindWorld{
		a1:      blindEntry{id: "k_a1", key: blindKey(t, 1), status: "active", uses: []string{"admin"}},
		a2:      blindEntry{id: "k_a2", key: blindKey(t, 2), status: "active", uses: []string{"admin"}},
		a3:      blindEntry{id: "k_a3", key: blindKey(t, 3), status: "active", uses: []string{"admin"}},
		p1:      blindEntry{id: "k_p1", key: blindKey(t, 4), status: "active", uses: []string{"approve"}},
		r1:      blindEntry{id: "k_r1", key: blindKey(t, 5), status: "active", uses: []string{"approve"}},
		hostKey: blindKey(t, 9),
	}
	w.keysV1 = []blindEntry{w.a1, w.a2, w.a3, w.p1, w.r1}
	w.bodyV1 = blindBody(t, blindDeployment, 1, nil, 2, w.keysV1)
	d := blindBodyDigest(w.bodyV1)
	w.cfg = approvals.Config{
		Deployment:    blindDeployment,
		RPID:          blindRPID,
		Origins:       []string{blindOrigin, blindAndroidOrigin},
		GenesisDigest: blindB64.EncodeToString(d[:]),
	}
	v, err := approvals.NewVerifier(w.cfg)
	if err != nil {
		t.Fatalf("NewVerifier: %v", err)
	}
	w.v = v
	w.v1, err = v.OpenGenesis(blindSigned(t, w.bodyV1, w.a1, w.a2))
	if err != nil {
		t.Fatalf("OpenGenesis: %v", err)
	}
	revoked := w.r1
	revoked.status = "revoked"
	w.keysV2 = []blindEntry{w.a1, w.a2, w.a3, w.p1, revoked}
	d1 := w.v1.Digest()
	bodyV2 := blindBody(t, blindDeployment, 2, d1[:], 2, w.keysV2)
	w.v2, err = w.v1.Next(v, blindSigned(t, bodyV2, w.a1, w.a3))
	if err != nil {
		t.Fatalf("Next v2: %v", err)
	}
	return w
}

func blindStatement(t testing.TB) approvals.Statement {
	t.Helper()
	ah, err := approvals.ArgsHash([]byte(blindArgs))
	if err != nil {
		t.Fatal(err)
	}
	return approvals.Statement{
		Suite:        approvals.SuiteWebAuthnES256,
		Deployment:   blindDeployment,
		Host:         blindHost,
		Proposal:     blindProposal,
		Capability:   blindCapability,
		ArgsHash:     ah,
		EvidenceHash: approvals.EvidenceHash([]byte(blindEvidence)),
		JobVersion:   blindJobVersion,
		Nonce:        append([]byte{}, blindNonce...),
		IssuedAt:     blindIssued,
		ExpiresAt:    blindIssued.Add(2 * time.Minute),
	}
}

// blindBind sets what Atta binds together: the nonce and the times of blindStatement (all or none).
func blindBind(e *approvals.Expected, nonce []byte) {
	e.Nonce = nonce
	e.IssuedAt = blindIssued
	e.ExpiresAt = blindIssued.Add(2 * time.Minute)
}

func blindExpected() approvals.Expected {
	return approvals.Expected{
		Host:       blindHost,
		Proposal:   blindProposal,
		Capability: blindCapability,
		Args:       []byte(blindArgs),
		Evidence:   []byte(blindEvidence),
		JobVersion: blindJobVersion,
	}
}

func blindNow() time.Time { return blindIssued.Add(10 * time.Second) }

func blindStmtChallenge(stmtJSON []byte) []byte {
	h := sha256.Sum256(append([]byte("g3deon.approvals.v1.approval\x00"), stmtJSON...))
	return h[:]
}

func blindReceiptJSON(stmtJSON []byte, keyID string, a webauthn.Assertion) []byte {
	return []byte(`{"keyId":"` + keyID + `","statement":` + string(stmtJSON) + `,"webauthn":` + blindAssertionJSON(a) + `}`)
}

// blindReceiptRaw signs a hand-written statement JSON.
func blindReceiptRaw(t testing.TB, stmtJSON []byte, keyID string, k *ecdsa.PrivateKey, o blindAuth) []byte {
	t.Helper()
	return blindReceiptJSON(stmtJSON, keyID, blindAssert(t, k, blindStmtChallenge(stmtJSON), o))
}

func blindReceipt(t testing.TB, s approvals.Statement, keyID string, k *ecdsa.PrivateKey, o blindAuth) []byte {
	t.Helper()
	b, err := s.Bytes()
	if err != nil {
		t.Fatalf("Statement.Bytes: %v", err)
	}
	return blindReceiptRaw(t, b, keyID, k, o)
}

// blindStmtFields is a statement as raw JSON values, to write statements Bytes would refuse.
func blindStmtFields(t testing.TB) map[string]string {
	t.Helper()
	s := blindStatement(t)
	return map[string]string{
		"argsHash":     `"` + blindB64.EncodeToString(s.ArgsHash[:]) + `"`,
		"capability":   `"` + s.Capability + `"`,
		"deployment":   `"` + s.Deployment + `"`,
		"evidenceHash": `"` + blindB64.EncodeToString(s.EvidenceHash[:]) + `"`,
		"expiresAt":    fmt.Sprint(s.ExpiresAt.Unix()),
		"host":         `"` + s.Host + `"`,
		"issuedAt":     fmt.Sprint(s.IssuedAt.Unix()),
		"jobVersion":   `"` + s.JobVersion + `"`,
		"nonce":        `"` + blindB64.EncodeToString(s.Nonce) + `"`,
		"proposal":     `"` + s.Proposal + `"`,
		"suite":        `"webauthn-es256"`,
		"type":         `"g3deon.approvals.approval"`,
	}
}

func blindStmtJSON(f map[string]string) []byte {
	names := []string{"argsHash", "capability", "deployment", "evidenceHash", "expiresAt", "host", "issuedAt", "jobVersion", "nonce", "proposal", "suite", "type"}
	parts := []string{}
	for _, n := range names {
		if v, ok := f[n]; ok {
			parts = append(parts, `"`+n+`":`+v)
		}
	}
	for n, v := range f { // extra members, at the end
		known := false
		for _, k := range names {
			known = known || k == n
		}
		if !known {
			parts = append(parts, `"`+n+`":`+v)
		}
	}
	return []byte("{" + strings.Join(parts, ",") + "}")
}

// ---- assertions on faults ----

func blindWant(t testing.TB, err error, code fault.Code, pairs ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("got nil, want %v %v", code, pairs)
	}
	if !fault.Is(err, code) {
		t.Fatalf("got %v, want code %v", err, code)
	}
	for _, p := range pairs {
		if !strings.Contains(err.Error(), p) {
			t.Fatalf("got %q, want pair %q", err.Error(), p)
		}
	}
}

func blindNoLeak(t testing.TB, err error, secrets ...[]byte) {
	t.Helper()
	if err == nil {
		return
	}
	texts := []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), fmt.Sprintf("%v", err)}
	for k, v := range fault.MetadataOf(err) {
		texts = append(texts, k, v)
	}
	for k, v := range fault.FieldsOf(err) {
		texts = append(texts, k, v)
	}
	all := strings.Join(texts, "\n")
	for _, s := range secrets {
		if len(s) < 6 {
			continue
		}
		forms := []string{string(s), hex.EncodeToString(s), blindB64.EncodeToString(s), base64.StdEncoding.EncodeToString(s), base64.RawStdEncoding.EncodeToString(s)}
		for _, f := range forms {
			if len(f) >= 6 && strings.Contains(all, f) {
				t.Fatalf("fault leaks a secret (%q) in %q", f, all)
			}
		}
	}
}

func blindNoPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s panicked: %v", name, r)
		}
	}()
	f()
}

// ============================ Verify ============================

func TestBlindVerifyAccepts(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	o := blindDefaultAuth()
	o.count = 41
	rcpt := blindReceipt(t, s, w.p1.id, w.p1.key, o)
	for name, trust := range map[string]*approvals.Manifest{"v1": w.v1, "v2": w.v2} {
		a, err := w.v.Verify(rcpt, blindExpected(), trust, blindNow())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if a.KeyID != w.p1.id || !bytes.Equal(a.Nonce, blindNonce) || a.SignCount != 41 || !a.Flags.UP || !a.Flags.UV {
			t.Fatalf("%s: approval %+v", name, a)
		}
		if !a.NonceRetention.Equal(s.ExpiresAt.Add(30 * time.Second)) {
			t.Fatalf("%s: NonceRetention %v, want ExpiresAt + default ClockSkew", name, a.NonceRetention)
		}
		if a.Statement.Host != blindHost || a.Statement.ArgsHash != s.ArgsHash || !a.Statement.ExpiresAt.Equal(s.ExpiresAt) {
			t.Fatalf("%s: statement %+v", name, a.Statement)
		}
	}
}

func TestBlindVerifyAndroidOrigin(t *testing.T) {
	w := blindNewWorld(t)
	o := blindDefaultAuth()
	o.origin = blindAndroidOrigin
	_, err := w.v.Verify(blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, o), blindExpected(), w.v2, blindNow())
	if err != nil {
		t.Fatal(err)
	}
}

func TestBlindVerifyArgsReorderedAccepted(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	for _, args := range []string{
		`{"patch":{"tags":["a","b"],"name":"Ana"},"contactId":"c_42"}`,
		" {\n\t\"contactId\" : \"c_42\" , \"patch\":{\"name\":\"Ana\",\"tags\":[\"a\" ,\"b\"]}}\r\n",
		`{"contactId":"c\u005f42","patch":{"name":"\u0041na","tags":["a","b"]}}`,
	} {
		want := blindExpected()
		want.Args = []byte(args)
		if _, err := w.v.Verify(rcpt, want, w.v2, blindNow()); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
	}
}

func TestBlindVerifyArgsChangedRefused(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	for _, args := range []string{
		`{"contactId":"c_42","patch":{"name":"Eve","tags":["a","b"]}}`,
		`{"contactId":"c_42","patch":{"name":"Ana","tags":["b","a"]}}`, // array order is meaning
		`{"contactId":"c_42","patch":{"name":"Ana","tags":["a","b"]},"x":1}`,
		`{"contactId":"c_42","patch":{"name":"Ana"}}`,
		`{"contactId":"c_43","patch":{"name":"Ana","tags":["a","b"]}}`,
		`{"contactId":"C_42","patch":{"name":"Ana","tags":["a","b"]}}`,
	} {
		want := blindExpected()
		want.Args = []byte(args)
		_, err := w.v.Verify(rcpt, want, w.v2, blindNow())
		blindWant(t, err, approvals.ErrMismatch, "field=argsHash")
		blindNoLeak(t, err, []byte(args), []byte("Ana"), []byte("c_42"))
	}
}

func TestBlindVerifyInvalidArgs(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	big := []byte(`{"a":"` + strings.Repeat("x", 256*1024) + `"}`)
	for name, args := range map[string][]byte{
		"duplicate":      []byte(`{"a":1,"a":1}`),
		"duplicate esc":  []byte(`{"a":1,"\u0061":1}`),
		"case":           []byte(`{"name":1,"Name":1}`),
		"kelvin":         []byte(`{"k":1,"` + "\u212a" + `":1}`),
		"long s":         []byte(`{"s":1,"` + "\u017f" + `":1}`),
		"float":          []byte(`{"a":1.0}`),
		"exp":            []byte(`{"a":1e3}`),
		"minus zero":     []byte(`{"a":-0}`),
		"leading zero":   []byte(`{"a":01}`),
		"too big":        []byte(`{"a":9007199254740992}`),
		"bad utf8":       []byte("{\"a\":\"\xff\"}"),
		"encoded surr":   []byte("{\"a\":\"\xed\xa0\x80\"}"),
		"overlong":       []byte("{\"a\":\"\xc0\xaf\"}"),
		"lone surrogate": []byte(`{"a":"\ud800"}`),
		"lone low":       []byte(`{"a":"\udc00x"}`),
		"control":        []byte("{\"a\":\"\x01\"}"),
		"bom":            []byte("\xef\xbb\xbf{}"),
		"trailing":       []byte(`{} {}`),
		"empty":          []byte(``),
		"over 256 KiB":   big,
		"syntax":         []byte(`{"a":}`),
		"nul in name":    []byte("{\"a\x00\":1}"),
		"unknown escape": []byte(`{"a":"\q"}`),
		"short escape":   []byte(`{"a":"\u00"}`),
		"single quotes":  []byte(`{'a':1}`),
		"trailing comma": []byte(`{"a":1,}`),
		"nan":            []byte(`{"a":NaN}`),
		"plus":           []byte(`{"a":+1}`),
	} {
		want := blindExpected()
		want.Args = args
		_, err := w.v.Verify(rcpt, want, w.v2, blindNow())
		if !fault.Is(err, approvals.ErrInvalidArgs) {
			t.Errorf("%s: got %v, want ErrInvalidArgs", name, err)
		}
		if _, err := approvals.ArgsHash(args); !fault.Is(err, approvals.ErrInvalidArgs) {
			t.Errorf("%s: ArgsHash got %v, want ErrInvalidArgs", name, err)
		}
	}
}

func TestBlindVerifyMismatchFields(t *testing.T) {
	w := blindNewWorld(t)
	cases := []struct {
		field string
		stmt  func(*approvals.Statement)
		want  func(*approvals.Expected)
	}{
		{"deployment", func(s *approvals.Statement) { s.Deployment = "other-prod" }, nil},
		{"host", func(s *approvals.Statement) { s.Host = "host_02" }, nil},
		{"host", nil, func(e *approvals.Expected) { e.Host = "host_02" }},
		{"proposal", func(s *approvals.Statement) { s.Proposal = "p_124" }, nil},
		{"capability", nil, func(e *approvals.Expected) { e.Capability = "crm.contacts.delete" }},
		{"capability", func(s *approvals.Statement) { s.Capability = "CRM.contacts.update" }, nil},
		{"jobVersion", nil, func(e *approvals.Expected) { e.JobVersion = "8" }},
		{"evidenceHash", nil, func(e *approvals.Expected) { e.Evidence = []byte("other evidence") }},
		{"nonce", nil, func(e *approvals.Expected) { blindBind(e, []byte("another-nonce-0123456789")) }},
		{"nonce", nil, func(e *approvals.Expected) { blindBind(e, blindNonce[:len(blindNonce)-1]) }},
		// field order: host before capability, capability before argsHash
		{"host", func(s *approvals.Statement) { s.Host = "host_02"; s.Capability = "x.y" }, nil},
		{"proposal", func(s *approvals.Statement) { s.Proposal = "p_9" }, func(e *approvals.Expected) { e.Args = []byte(`{}`); e.JobVersion = "0" }},
		{"jobVersion", nil, func(e *approvals.Expected) { e.JobVersion = "0"; e.Args = []byte(`{}`) }},
		{"deployment", func(s *approvals.Statement) { s.Deployment = "other-prod"; s.Host = "h" }, nil},
	}
	for i, c := range cases {
		s := blindStatement(t)
		if c.stmt != nil {
			c.stmt(&s)
		}
		want := blindExpected()
		if c.want != nil {
			c.want(&want)
		}
		_, err := w.v.Verify(blindReceipt(t, s, w.p1.id, w.p1.key, blindDefaultAuth()), want, w.v2, blindNow())
		blindWant(t, err, approvals.ErrMismatch, "field="+c.field)
		if strings.Count(err.Error(), "field=") != 1 {
			t.Errorf("case %d: %v", i, err)
		}
		blindNoLeak(t, err, blindNonce, want.Nonce)
	}
	// The nonce Atta issued, when it matches.
	want := blindExpected()
	blindBind(&want, append([]byte{}, blindNonce...))
	if _, err := w.v.Verify(blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth()), want, w.v2, blindNow()); err != nil {
		t.Fatal(err)
	}
}

func TestBlindVerifyTime(t *testing.T) {
	w := blindNewWorld(t)
	type tc struct {
		name           string
		issued, expire time.Time
		now            time.Time
		code           *fault.Code
	}
	i := blindIssued
	cases := []tc{
		{"ok", i, i.Add(time.Minute), i, nil},
		{"last second", i, i.Add(time.Minute), i.Add(59 * time.Second), nil},
		{"at expiry", i, i.Add(time.Minute), i.Add(time.Minute), &approvals.ErrExpired},
		{"after expiry", i, i.Add(time.Minute), i.Add(time.Hour), &approvals.ErrExpired},
		{"skew edge", i, i.Add(time.Minute), i.Add(-30 * time.Second), nil},
		{"beyond skew", i, i.Add(time.Minute), i.Add(-31 * time.Second), &approvals.ErrNotYetValid},
		{"far future", i, i.Add(time.Minute), i.Add(-time.Hour), &approvals.ErrNotYetValid},
		{"ttl max", i, i.Add(5 * time.Minute), i, nil},
		{"ttl over", i, i.Add(5*time.Minute + time.Second), i, &approvals.ErrTTLTooLong},
		{"ttl huge", i, i.Add(24 * time.Hour), i, &approvals.ErrTTLTooLong},
		// order: expired before TTL, not-yet-valid before expired
		{"expired and long", i, i.Add(time.Hour), i.Add(2 * time.Hour), &approvals.ErrExpired},
	}
	for _, c := range cases {
		f := blindStmtFields(t)
		f["issuedAt"] = fmt.Sprint(c.issued.Unix())
		f["expiresAt"] = fmt.Sprint(c.expire.Unix())
		_, err := w.v.Verify(blindReceiptRaw(t, blindStmtJSON(f), w.p1.id, w.p1.key, blindDefaultAuth()), blindExpected(), w.v2, c.now)
		if c.code == nil {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if !fault.Is(err, *c.code) {
			t.Errorf("%s: got %v, want %v", c.name, err, *c.code)
		}
		if fault.Is(err, approvals.ErrTTLTooLong) && strings.Contains(err.Error(), "=") {
			t.Errorf("%s: ErrTTLTooLong has no pair: %v", c.name, err)
		}
	}
	// Times at the edge of the integer range never verify and never panic.
	for _, c := range [][2]int64{{blindIssued.Unix(), 9007199254740991}, {9007199254740990, 9007199254740991}, {0, 9007199254740991}} {
		f := blindStmtFields(t)
		f["issuedAt"] = fmt.Sprint(c[0])
		f["expiresAt"] = fmt.Sprint(c[1])
		var err error
		blindNoPanic(t, "huge times", func() {
			_, err = w.v.Verify(blindReceiptRaw(t, blindStmtJSON(f), w.p1.id, w.p1.key, blindDefaultAuth()), blindExpected(), w.v2, blindNow())
		})
		if err == nil {
			t.Errorf("times %v verified", c)
		}
	}
	// expiresAt not after issuedAt is malformed, whatever now is.
	for _, d := range []time.Duration{0, -time.Second} {
		f := blindStmtFields(t)
		f["expiresAt"] = fmt.Sprint(blindIssued.Add(d).Unix())
		_, err := w.v.Verify(blindReceiptRaw(t, blindStmtJSON(f), w.p1.id, w.p1.key, blindDefaultAuth()), blindExpected(), w.v2, blindIssued)
		blindWant(t, err, approvals.ErrMalformed)
	}
}

func TestBlindVerifyConfiguredTimes(t *testing.T) {
	w := blindNewWorld(t)
	cfg := w.cfg
	cfg.MaxTTL = time.Minute
	cfg.ClockSkew = 2 * time.Second
	v, err := approvals.NewVerifier(cfg)
	if err != nil {
		t.Fatal(err)
	}
	trust, err := v.OpenGenesis(blindSigned(t, w.bodyV1, w.a1, w.a2))
	if err != nil {
		t.Fatal(err)
	}
	s := blindStatement(t) // two minutes
	rcpt := blindReceipt(t, s, w.p1.id, w.p1.key, blindDefaultAuth())
	_, err = v.Verify(rcpt, blindExpected(), trust, blindNow())
	blindWant(t, err, approvals.ErrTTLTooLong)
	s.ExpiresAt = s.IssuedAt.Add(time.Minute)
	rcpt = blindReceipt(t, s, w.p1.id, w.p1.key, blindDefaultAuth())
	a, err := v.Verify(rcpt, blindExpected(), trust, s.IssuedAt.Add(-2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !a.NonceRetention.Equal(s.ExpiresAt.Add(2 * time.Second)) {
		t.Fatalf("NonceRetention %v", a.NonceRetention)
	}
	_, err = v.Verify(rcpt, blindExpected(), trust, s.IssuedAt.Add(-3*time.Second))
	blindWant(t, err, approvals.ErrNotYetValid)
}

func TestBlindVerifyKeys(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	o := blindDefaultAuth()
	cases := []struct {
		name  string
		rcpt  []byte
		trust *approvals.Manifest
		code  fault.Code
		pairs []string
	}{
		{"unknown", blindReceipt(t, s, "k_zz", w.p1.key, o), w.v2, approvals.ErrUnknownKey, nil},
		{"host key", blindReceipt(t, s, "k_host", w.hostKey, o), w.v2, approvals.ErrUnknownKey, nil},
		{"case of id", blindReceipt(t, s, "K_P1", w.p1.key, o), w.v2, approvals.ErrUnknownKey, nil},
		{"revoked", blindReceipt(t, s, w.r1.id, w.r1.key, o), w.v2, approvals.ErrKeyRevoked, []string{"keyId=k_r1"}},
		{"admin only", blindReceipt(t, s, w.a1.id, w.a1.key, o), w.v2, approvals.ErrKeyNotAllowed, []string{"keyId=k_a1", "use=approve"}},
		{"other key's signature", blindReceipt(t, s, w.p1.id, w.hostKey, o), w.v2, approvals.ErrSignature, nil},
		{"admin signs for approver", blindReceipt(t, s, w.p1.id, w.a1.key, o), w.v2, approvals.ErrSignature, nil},
	}
	for _, c := range cases {
		_, err := w.v.Verify(c.rcpt, blindExpected(), c.trust, blindNow())
		if err == nil || !fault.Is(err, c.code) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.code)
			continue
		}
		for _, p := range c.pairs {
			if !strings.Contains(err.Error(), p) {
				t.Errorf("%s: %v lacks %s", c.name, err, p)
			}
		}
		blindNoLeak(t, err, blindPub(t, w.p1.key), blindPub(t, w.hostKey), blindNonce)
	}
	// r1 is active in v1: the same receipt verifies against the older manifest.
	if _, err := w.v.Verify(blindReceipt(t, s, w.r1.id, w.r1.key, o), blindExpected(), w.v1, blindNow()); err != nil {
		t.Fatalf("r1 under v1: %v", err)
	}
}

// A Host's own key signing the challenge with plain ECDSA, not a WebAuthn assertion.
func TestBlindVerifyRawECDSARefused(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	b, _ := s.Bytes()
	ch := blindStmtChallenge(b)
	for _, k := range []*ecdsa.PrivateKey{w.p1.key, w.hostKey} {
		h := sha256.Sum256(ch)
		sig, _ := ecdsa.SignASN1(rand.Reader, k, h[:])
		sig2, _ := ecdsa.SignASN1(rand.Reader, k, ch)
		for _, sg := range [][]byte{sig, sig2} {
			a := blindAssert(t, w.p1.key, ch, blindDefaultAuth())
			a.Signature = sg
			_, err := w.v.Verify(blindReceiptJSON(b, w.p1.id, a), blindExpected(), w.v2, blindNow())
			if !fault.Is(err, approvals.ErrSignature) {
				t.Fatalf("got %v, want ErrSignature", err)
			}
		}
	}
}

func TestBlindVerifyAssertionChecks(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	b, _ := s.Bytes()
	other := blindStatement(t)
	other.Proposal = "p_999"
	ob, _ := other.Bytes()
	cd := func(body string) func(string) []byte {
		return func(ch string) []byte { return []byte(strings.ReplaceAll(body, "CH", ch)) }
	}
	cases := []struct {
		name  string
		mod   func(*blindAuth)
		chal  []byte
		check string // "" means accepted
	}{
		{"no UV", func(o *blindAuth) { o.flags = blindUP }, nil, "userVerified"},
		{"no UP", func(o *blindAuth) { o.flags = blindUV }, nil, "userPresent"},
		{"AT", func(o *blindAuth) { o.flags |= blindAT }, nil, "attestedData"},
		{"BS without BE", func(o *blindAuth) { o.flags |= blindBS }, nil, "backupState"},
		{"BE and BS", func(o *blindAuth) { o.flags |= blindBE | blindBS }, nil, ""},
		{"BE only", func(o *blindAuth) { o.flags |= blindBE }, nil, ""},
		{"RFU bits", func(o *blindAuth) { o.flags |= 1<<1 | 1<<5 }, nil, ""},
		{"extension bytes, ED clear", func(o *blindAuth) { o.ext = []byte{0xa0} }, nil, "extensions"},
		{"ED set, no bytes", func(o *blindAuth) { o.flags |= blindED }, nil, "extensions"},
		{"ED set with bytes", func(o *blindAuth) { o.flags |= blindED; o.ext = []byte{0xa0} }, nil, ""},
		{"short authData", func(o *blindAuth) { o.authData = make([]byte, 37)[:36] }, nil, ""}, // parse refuses it (ErrMalformed)
		{"wrong RP ID", func(o *blindAuth) { o.rpID = "evil.example" }, nil, "rpIdHash"},
		{"RP ID upper", func(o *blindAuth) { o.rpID = "G3deon.example" }, nil, "rpIdHash"},
		{"wrong origin", func(o *blindAuth) { o.origin = "https://evil.example" }, nil, "origin"},
		{"origin with slash", func(o *blindAuth) { o.origin = blindOrigin + "/" }, nil, "origin"},
		{"origin http", func(o *blindAuth) { o.origin = "http://g3deon.example" }, nil, "origin"},
		{"other statement's challenge", nil, blindStmtChallenge(ob), "challenge"},
		{"manifest-tag challenge", nil, blindManifestChallenge(b), "challenge"},
		{"raw bytes as challenge", nil, b, "challenge"},
		{"type create", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.create","challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, "type"},
		{"type missing", func(o *blindAuth) {
			o.clientData = cd(`{"challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, "clientData"}, // a missing type is "not a string"
		{"type number", func(o *blindAuth) {
			o.clientData = cd(`{"type":1,"challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, "clientData"},
		{"challenge padded", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH=","origin":"` + blindOrigin + `"}`)
		}, nil, "challenge"},
		{"topOrigin", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `","topOrigin":"` + blindOrigin + `"}`)
		}, nil, "topOrigin"},
		{"crossOrigin true", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `","crossOrigin":true}`)
		}, nil, "crossOrigin"},
		{"crossOrigin string", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `","crossOrigin":"false"}`)
		}, nil, "clientData"},
		{"crossOrigin absent, unknown members", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `","other_keys_can_be_added_here":"x","n":5}`)
		}, nil, ""},
		{"BOM", func(o *blindAuth) {
			o.clientData = cd("\xef\xbb\xbf" + `{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, ""},
		{"duplicate type", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.create","type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, "clientData"},
		{"duplicate challenge", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"AAAA","challenge":"CH","origin":"` + blindOrigin + `"}`)
		}, nil, "clientData"},
		{"float member", func(o *blindAuth) {
			o.clientData = cd(`{"type":"webauthn.get","challenge":"CH","origin":"` + blindOrigin + `","x":1.5}`)
		}, nil, "clientData"},
		{"invalid UTF-8", func(o *blindAuth) {
			o.clientData = cd("{\"type\":\"webauthn.get\",\"challenge\":\"CH\",\"origin\":\"" + blindOrigin + "\",\"x\":\"\xff\"}")
		}, nil, "clientData"},
		{"not JSON", func(o *blindAuth) { o.clientData = cd(`webauthn.get CH`) }, nil, "clientData"},
		{"array", func(o *blindAuth) { o.clientData = cd(`["webauthn.get","CH"]`) }, nil, "clientData"},
	}
	for _, c := range cases {
		o := blindDefaultAuth()
		if c.mod != nil {
			c.mod(&o)
		}
		ch := c.chal
		if ch == nil {
			ch = blindStmtChallenge(b)
		}
		a := blindAssert(t, w.p1.key, ch, o)
		_, err := w.v.Verify(blindReceiptJSON(b, w.p1.id, a), blindExpected(), w.v2, blindNow())
		switch {
		case c.name == "short authData":
			blindWant(t, err, approvals.ErrMalformed)
		case c.check == "":
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
		default:
			if !fault.Is(err, approvals.ErrAssertion) || !strings.Contains(err.Error(), "check="+c.check) {
				t.Errorf("%s: got %v, want ErrAssertion check=%s", c.name, err, c.check)
			}
			blindNoLeak(t, err, ch, a.Signature, a.ClientDataJSON, blindNonce)
		}
	}
}

func TestBlindVerifySignatureTampering(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	b, _ := s.Bytes()
	a := blindAssert(t, w.p1.key, blindStmtChallenge(b), blindDefaultAuth())
	mut := []func(webauthn.Assertion) webauthn.Assertion{
		func(x webauthn.Assertion) webauthn.Assertion { // counter changed after signing
			ad := append([]byte{}, x.AuthenticatorData...)
			ad[36]++
			x.AuthenticatorData = ad
			return x
		},
		func(x webauthn.Assertion) webauthn.Assertion { // client data re-spaced after signing
			x.ClientDataJSON = append([]byte{' '}, x.ClientDataJSON...)
			return x
		},
		func(x webauthn.Assertion) webauthn.Assertion { // signature bit flipped in s
			sg := append([]byte{}, x.Signature...)
			sg[len(sg)-1] ^= 1
			x.Signature = sg
			return x
		},
		func(x webauthn.Assertion) webauthn.Assertion { // BE added after signing
			ad := append([]byte{}, x.AuthenticatorData...)
			ad[32] |= blindBE
			x.AuthenticatorData = ad
			return x
		},
		func(x webauthn.Assertion) webauthn.Assertion { // not DER: raw r||s, 64 bytes
			x.Signature = bytes.Repeat([]byte{0x42}, 64)
			return x
		},
	}
	for i, m := range mut {
		x := m(a)
		_, err := w.v.Verify(blindReceiptJSON(b, w.p1.id, x), blindExpected(), w.v2, blindNow())
		if !fault.Is(err, approvals.ErrSignature) {
			t.Errorf("case %d: got %v, want ErrSignature", i, err)
		}
		if fault.Is(err, approvals.ErrSignature) && !strings.Contains(err.Error(), "keyId=k_p1") {
			t.Errorf("case %d: ErrSignature without keyId: %v", i, err)
		}
		blindNoLeak(t, err, x.Signature, blindPub(t, w.p1.key))
	}
}

// ECDSA lets anyone rewrite (r, s) as (r, n-s); whatever Verify says of it, the nonce stays the
// same, so the caller's replay record still catches it.
func TestBlindVerifyMalleatedSignatureSameNonce(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	b, _ := s.Bytes()
	a := blindAssert(t, w.p1.key, blindStmtChallenge(b), blindDefaultAuth())
	r, sv := blindParseDER(t, a.Signature)
	n := elliptic.P256().Params().N
	sv.Sub(n, sv)
	a2 := a
	a2.Signature = blindDER(r.Bytes(), sv.Bytes())
	first, err := w.v.Verify(blindReceiptJSON(b, w.p1.id, a), blindExpected(), w.v2, blindNow())
	if err != nil {
		t.Fatal(err)
	}
	second, err := w.v.Verify(blindReceiptJSON(b, w.p1.id, a2), blindExpected(), w.v2, blindNow())
	t.Logf("high-s rewrite of a valid signature: %v", err)
	if err == nil && !bytes.Equal(first.Nonce, second.Nonce) {
		t.Fatalf("malleated signature gave another nonce")
	}
}

func TestBlindVerifyCallBugs(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	// A manifest of another deployment, opened by its own verifier.
	other := blindNewWorldDeployment(t, "other-prod")
	_, err := w.v.Verify(rcpt, blindExpected(), nil, blindNow())
	blindWant(t, err, approvals.ErrInvalidCall)
	_, err = w.v.Verify(rcpt, blindExpected(), other.v2, blindNow())
	blindWant(t, err, approvals.ErrInvalidCall)
	_, err = w.v.Verify(rcpt, blindExpected(), &approvals.Manifest{}, blindNow())
	blindWant(t, err, approvals.ErrInvalidCall)
	for _, mod := range map[string]func(*approvals.Expected){
		"host":       func(e *approvals.Expected) { e.Host = "" },
		"proposal":   func(e *approvals.Expected) { e.Proposal = "" },
		"capability": func(e *approvals.Expected) { e.Capability = "" },
		"jobVersion": func(e *approvals.Expected) { e.JobVersion = "" },
	} {
		want := blindExpected()
		mod(&want)
		_, err := w.v.Verify(rcpt, want, w.v2, blindNow())
		blindWant(t, err, approvals.ErrInvalidCall)
	}
	// No arguments at all: a call bug or unacceptable arguments, never a pass.
	nilArgs := blindExpected()
	nilArgs.Args = nil
	_, err = w.v.Verify(rcpt, nilArgs, w.v2, blindNow())
	if !fault.Is(err, approvals.ErrInvalidCall) && !fault.Is(err, approvals.ErrInvalidArgs) {
		t.Errorf("nil Args: %v", err)
	}
	// No evidence at all (DEVOPS-564: the evidence is bytes, nil is the caller's bug): incomplete want,
	// or a mismatch, never a pass.
	noEvidence := blindExpected()
	noEvidence.Evidence = nil
	_, err = w.v.Verify(rcpt, noEvidence, w.v2, blindNow())
	if !fault.Is(err, approvals.ErrInvalidCall) && !fault.Is(err, approvals.ErrMismatch) {
		t.Errorf("nil Evidence: %v", err)
	}
	// Order: the call is checked before the arguments, the arguments before the receipt.
	want := blindExpected()
	want.Args = []byte(`{"a":1.5}`)
	_, err = w.v.Verify([]byte(`garbage`), want, nil, blindNow())
	blindWant(t, err, approvals.ErrInvalidCall)
	_, err = w.v.Verify([]byte(`garbage`), want, w.v2, blindNow())
	blindWant(t, err, approvals.ErrInvalidArgs)
	// A nil *Verifier must not panic.
	var nv *approvals.Verifier
	blindNoPanic(t, "nil verifier", func() { _, _ = nv.Verify(rcpt, blindExpected(), w.v2, blindNow()) })
}

func blindNewWorldDeployment(t testing.TB, dep string) *blindWorld {
	t.Helper()
	w := blindNewWorld(t)
	body := blindBody(t, dep, 1, nil, 2, w.keysV1)
	d := blindBodyDigest(body)
	cfg := w.cfg
	cfg.Deployment = dep
	cfg.GenesisDigest = blindB64.EncodeToString(d[:])
	v, err := approvals.NewVerifier(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m, err := v.OpenGenesis(blindSigned(t, body, w.a1, w.a2))
	if err != nil {
		t.Fatal(err)
	}
	return &blindWorld{v: v, v1: m, v2: m, cfg: cfg}
}

func TestBlindVerifyCheckOrder(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	expiredSuiteHost := blindStmtFields(t)
	expiredSuiteHost["suite"] = `"webauthn-rs256"`
	expiredSuiteHost["host"] = `"host_99"`
	mismatchExpired := blindStmtFields(t)
	mismatchExpired["host"] = `"host_99"`
	mismatchExpired["expiresAt"] = fmt.Sprint(blindIssued.Add(time.Second).Unix())
	expiredUnknown := blindStmtFields(t)
	expiredUnknown["expiresAt"] = fmt.Sprint(blindIssued.Add(time.Second).Unix())
	noUV := blindDefaultAuth()
	noUV.flags = blindUP
	cases := []struct {
		name string
		rcpt []byte
		code fault.Code
	}{
		{"suite before mismatch", blindReceiptRaw(t, blindStmtJSON(expiredSuiteHost), w.p1.id, w.p1.key, blindDefaultAuth()), approvals.ErrUnsupportedSuite},
		{"mismatch before time", blindReceiptRaw(t, blindStmtJSON(mismatchExpired), w.p1.id, w.p1.key, blindDefaultAuth()), approvals.ErrMismatch},
		// DEVOPS-564 moved the key and the signature before the comparison and the time (M-1), so an
		// expired statement under an unknown key is now an unknown key.
		{"key before time", blindReceiptRaw(t, blindStmtJSON(expiredUnknown), "k_none", w.p1.key, blindDefaultAuth()), approvals.ErrUnknownKey},
		{"key before assertion", blindReceipt(t, s, w.r1.id, w.r1.key, noUV), approvals.ErrKeyRevoked},
		{"not-approve before assertion", blindReceipt(t, s, w.a1.id, w.hostKey, noUV), approvals.ErrKeyNotAllowed},
	}
	for _, c := range cases {
		_, err := w.v.Verify(c.rcpt, blindExpected(), w.v2, blindNow())
		if !fault.Is(err, c.code) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.code)
		}
	}
}

func TestBlindVerifyUnsupportedSuite(t *testing.T) {
	w := blindNewWorld(t)
	for _, suite := range []string{"webauthn-rs256", "WEBAUTHN-ES256", "webauthn-es256x", "x"} {
		f := blindStmtFields(t)
		f["suite"] = `"` + suite + `"`
		_, err := w.v.Verify(blindReceiptRaw(t, blindStmtJSON(f), w.p1.id, w.p1.key, blindDefaultAuth()), blindExpected(), w.v2, blindNow())
		blindWant(t, err, approvals.ErrUnsupportedSuite)
		if _, err := approvals.ParseReceipt(blindReceiptRaw(t, blindStmtJSON(f), w.p1.id, w.p1.key, blindDefaultAuth())); err != nil {
			t.Errorf("ParseReceipt refused suite %q: %v (the doc leaves suites to Verify)", suite, err)
		}
	}
}

// The approval's replay record, as the doc's usage shows it: keyed on the nonce.
func TestBlindReplayKeyedOnNonce(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	used := map[string]bool{}
	stored, known := uint32(0), false
	record := func(a approvals.Approval) error {
		if used[string(a.Nonce)] {
			return fault.New(approvals.ErrReplay)
		}
		if err := approvals.CheckCounter(stored, known, a.SignCount); err != nil {
			return err
		}
		used[string(a.Nonce)] = true
		stored, known = a.SignCount, true
		return nil
	}
	for i := 0; i < 3; i++ { // three distinct signatures over one statement
		o := blindDefaultAuth()
		o.count = uint32(10 + i)
		a, err := w.v.Verify(blindReceipt(t, s, w.p1.id, w.p1.key, o), blindExpected(), w.v2, blindNow())
		if err != nil {
			t.Fatal(err)
		}
		err = record(a)
		if i == 0 && err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			blindWant(t, err, approvals.ErrReplay)
		}
	}
	// The returned nonce is the statement's, and a copy the caller can keep.
	a, _ := w.v.Verify(blindReceipt(t, s, w.p1.id, w.p1.key, blindDefaultAuth()), blindExpected(), w.v2, blindNow())
	if !bytes.Equal(a.Nonce, blindNonce) {
		t.Fatalf("nonce %x", a.Nonce)
	}
}

func TestBlindVerifyConcurrent(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	bad := blindReceipt(t, blindStatement(t), w.r1.id, w.r1.key, blindDefaultAuth())
	var wg sync.WaitGroup
	errs := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if i%2 == 0 {
				if _, err := w.v.Verify(rcpt, blindExpected(), w.v2, blindNow()); err != nil {
					errs <- err
				}
			} else if _, err := w.v.Verify(bad, blindExpected(), w.v2, blindNow()); !fault.Is(err, approvals.ErrKeyRevoked) {
				errs <- fmt.Errorf("revoked: %v", err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// ============================ ParseReceipt ============================

func TestBlindParseReceiptRoundTrip(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	rcpt := blindReceipt(t, s, w.p1.id, w.p1.key, blindDefaultAuth())
	r, err := approvals.ParseReceipt(rcpt)
	if err != nil {
		t.Fatal(err)
	}
	if r.KeyID != w.p1.id || r.Statement.Host != s.Host || !bytes.Equal(r.Statement.Nonce, s.Nonce) ||
		!r.Statement.IssuedAt.Equal(s.IssuedAt) || r.Statement.ArgsHash != s.ArgsHash || r.Statement.Suite != s.Suite {
		t.Fatalf("parsed %+v", r)
	}
	if len(r.WebAuthn.AuthenticatorData) != 37 {
		t.Fatalf("authData %d", len(r.WebAuthn.AuthenticatorData))
	}
	b1, _ := s.Bytes()
	b2, err := r.Statement.Bytes()
	if err != nil || !bytes.Equal(b1, b2) {
		t.Fatalf("statement bytes differ after parsing: %v", err)
	}
}

func TestBlindParseReceiptRefusals(t *testing.T) {
	w := blindNewWorld(t)
	s := blindStatement(t)
	sb, _ := s.Bytes()
	a := blindAssert(t, w.p1.key, blindStmtChallenge(sb), blindDefaultAuth())
	ad := blindB64.EncodeToString(a.AuthenticatorData)
	cd := blindB64.EncodeToString(a.ClientDataJSON)
	sg := blindB64.EncodeToString(a.Signature)
	wa := func(ad, cd, sg string) string {
		return `{"authenticatorData":"` + ad + `","clientDataJSON":"` + cd + `","signature":"` + sg + `"}`
	}
	rc := func(stmt, keyID, webauthnJSON string) []byte {
		return []byte(`{"keyId":` + keyID + `,"statement":` + stmt + `,"webauthn":` + webauthnJSON + `}`)
	}
	good := wa(ad, cd, sg)
	st := string(sb)
	stmtWith := func(name, value string) string {
		f := blindStmtFields(t)
		if value == "" {
			delete(f, name)
		} else {
			f[name] = value
		}
		return string(blindStmtJSON(f))
	}
	nonCanonical := blindB64.EncodeToString(a.AuthenticatorData)
	// Change the last char so that its unused low bits are not zero: a second spelling.
	last := nonCanonical[len(nonCanonical)-1]
	alt := strings.IndexByte("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_", last) + 1
	nonCanonical = nonCanonical[:len(nonCanonical)-1] + string("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"[alt%64])
	cases := []struct {
		name  string
		in    []byte
		pairs []string
	}{
		{"not JSON", []byte(`{`), []string{"part=json"}},
		{"array", []byte(`[]`), []string{"reason=Not an object"}},
		{"string", []byte(`"x"`), []string{"reason=Not an object"}},
		{"too long", append([]byte(`{"keyId":"`+strings.Repeat("k", 16*1024)), `"}`...), []string{"reason=Too long"}},
		{"duplicate keyId", []byte(`{"keyId":"k_p1","keyId":"k_p1","statement":` + st + `,"webauthn":` + good + `}`), []string{"part=json", "reason=Duplicate name"}},
		{"case keyId", []byte(`{"KeyId":"k_p1","keyId":"k_p1","statement":` + st + `,"webauthn":` + good + `}`), []string{"part=json", "reason=Case-colliding name"}},
		{"missing keyId", []byte(`{"statement":` + st + `,"webauthn":` + good + `}`), []string{"part=receipt", "reason=Missing member"}},
		// DEVOPS-575 gave the reserved receipt member a meaning: an empty list is now an invalid one.
		{"factors", []byte(`{"factors":[],"keyId":"k_p1","statement":` + st + `,"webauthn":` + good + `}`), []string{"part=receipt", "reason=Invalid factors"}},
		{"keyId number", rc(st, `5`, good), []string{"reason=Not a string"}},
		{"keyId empty", rc(st, `""`, good), []string{"reason=Invalid key ID"}},
		{"keyId space", rc(st, `"k p1"`, good), []string{"reason=Invalid key ID"}},
		{"keyId too long", rc(st, `"`+strings.Repeat("k", 129)+`"`, good), []string{"reason=Invalid key ID"}},
		{"webauthn missing member", rc(st, `"k_p1"`, `{"authenticatorData":"`+ad+`","clientDataJSON":"`+cd+`"}`), []string{"reason=Missing member"}},
		{"webauthn unknown member", rc(st, `"k_p1"`, `{"authenticatorData":"`+ad+`","clientDataJSON":"`+cd+`","signature":"`+sg+`","userHandle":"AA"}`), []string{"reason=Unknown member"}},
		{"authData padded", rc(st, `"k_p1"`, wa(ad+"=", cd, sg)), []string{"part=webauthn", "reason=Invalid base64url"}},
		{"authData std alphabet", rc(st, `"k_p1"`, wa(strings.NewReplacer("-", "+", "_", "/").Replace(ad)+"+", cd, sg)), []string{"reason=Invalid base64url"}},
		{"authData second spelling", rc(st, `"k_p1"`, wa(nonCanonical, cd, sg)), []string{"reason=Invalid base64url"}},
		{"authData 36", rc(st, `"k_p1"`, wa(blindB64.EncodeToString(make([]byte, 36)), cd, sg)), []string{"part=webauthn", "reason=Wrong length"}},
		{"authData 1025", rc(st, `"k_p1"`, wa(blindB64.EncodeToString(make([]byte, 1025)), cd, sg)), []string{"reason=Wrong length"}},
		{"clientData empty", rc(st, `"k_p1"`, wa(ad, "", sg)), []string{"reason=Wrong length"}},
		{"clientData 4097", rc(st, `"k_p1"`, wa(ad, blindB64.EncodeToString(make([]byte, 4097)), sg)), []string{"reason=Wrong length"}},
		{"signature 7", rc(st, `"k_p1"`, wa(ad, cd, blindB64.EncodeToString(make([]byte, 7)))), []string{"reason=Wrong length"}},
		{"signature 73", rc(st, `"k_p1"`, wa(ad, cd, blindB64.EncodeToString(make([]byte, 73)))), []string{"reason=Wrong length"}},
		{"statement array", rc(`[]`, `"k_p1"`, good), []string{"reason=Not an object"}},
		{"statement missing host", rc(stmtWith("host", ""), `"k_p1"`, good), []string{"part=statement", "reason=Missing member"}},
		{"statement unknown member", rc(stmtWith("zzz", `"x"`), `"k_p1"`, good), []string{"part=statement", "reason=Unknown member"}},
		{"host with space", rc(stmtWith("host", `"host 01"`), `"k_p1"`, good), []string{"part=statement", "reason=Invalid text"}},
		{"host with quote", rc(stmtWith("host", `"host\"01"`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host with backslash", rc(stmtWith("host", `"host\\01"`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host non-ASCII", rc(stmtWith("host", `"hóst"`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host DEL", rc(stmtWith("host", `"h\u007f"`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host empty", rc(stmtWith("host", `""`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host 129", rc(stmtWith("host", `"`+strings.Repeat("h", 129)+`"`), `"k_p1"`, good), []string{"reason=Invalid text"}},
		{"host number", rc(stmtWith("host", `1`), `"k_p1"`, good), []string{"reason=Not a string"}},
		{"argsHash 31", rc(stmtWith("argsHash", `"`+blindB64.EncodeToString(make([]byte, 31))+`"`), `"k_p1"`, good), []string{"reason=Wrong length"}},
		{"argsHash padded", rc(stmtWith("argsHash", `"`+base64.URLEncoding.EncodeToString(make([]byte, 32))+`"`), `"k_p1"`, good), nil}, // the doc names no reason for padding: Invalid base64url or Wrong length
		{"nonce 15", rc(stmtWith("nonce", `"`+blindB64.EncodeToString(make([]byte, 15))+`"`), `"k_p1"`, good), []string{"reason=Wrong length"}},
		{"nonce 65", rc(stmtWith("nonce", `"`+blindB64.EncodeToString(make([]byte, 65))+`"`), `"k_p1"`, good), []string{"reason=Wrong length"}},
		{"type other", rc(stmtWith("type", `"g3deon.approvals.manifest"`), `"k_p1"`, good), []string{"reason=Wrong type"}},
		{"issuedAt string", rc(stmtWith("issuedAt", `"1764699880"`), `"k_p1"`, good), []string{"reason=Not an integer"}},
		{"issuedAt fraction", rc(stmtWith("issuedAt", `1764699880.5`), `"k_p1"`, good), []string{"part=json", "reason=Not an integer"}},
		{"issuedAt negative", rc(stmtWith("issuedAt", `-1`), `"k_p1"`, good), []string{"reason=Time out of range"}},
	}
	for _, c := range cases {
		_, err := approvals.ParseReceipt(c.in)
		if err == nil || !fault.Is(err, approvals.ErrMalformed) {
			t.Errorf("%s: got %v, want ErrMalformed", c.name, err)
			continue
		}
		for _, p := range c.pairs {
			if !strings.Contains(err.Error(), p) {
				t.Errorf("%s: got %q, want %s", c.name, err.Error(), p)
			}
		}
		blindNoLeak(t, err, blindNonce, a.Signature, a.ClientDataJSON, []byte(strings.Repeat("h", 129)), []byte("hóst"))
	}
	// Bounds accepted: 16 and 64 bytes of nonce, a 128-byte host, 72-byte signature field length.
	for name, st := range map[string]string{
		"nonce 16":  stmtWith("nonce", `"`+blindB64.EncodeToString(bytes.Repeat([]byte{7}, 16))+`"`),
		"nonce 64":  stmtWith("nonce", `"`+blindB64.EncodeToString(bytes.Repeat([]byte{7}, 64))+`"`),
		"host 128":  stmtWith("host", `"`+strings.Repeat("h", 128)+`"`),
		"printable": stmtWith("host", `"!#$%&'()*+,-./09:;<=>?@AZ[]^_`+"`"+`az{|}~"`),
	} {
		if _, err := approvals.ParseReceipt(rc(st, `"k_p1"`, good)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBlindParseReceiptReasonsClosed(t *testing.T) {
	allowed := []string{"Not an object", "Missing member", "Unknown member", "Not a string", "Not an integer",
		"Invalid text", "Invalid base64url", "Wrong length", "Wrong type", "Time out of range", "Lifetime not positive",
		"Invalid key ID", "Too long", "Byte order mark", "Syntax", "Trailing text", "Invalid UTF-8", "Lone surrogate",
		"Control character", "Duplicate name", "Case-colliding name", "Number out of range", "Too deep"}
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	for i := 0; i < len(rcpt); i++ {
		for _, b := range []byte{'"', '{', '0', 'x', 0xff, ' '} {
			m := append([]byte{}, rcpt...)
			m[i] = b
			var err error
			blindNoPanic(t, "ParseReceipt", func() { _, err = approvals.ParseReceipt(m) })
			if err == nil {
				continue
			}
			if !fault.Is(err, approvals.ErrMalformed) {
				t.Fatalf("byte %d=%q: %v", i, b, err)
			}
			text := err.Error()
			idx := strings.Index(text, "reason=")
			if idx < 0 {
				t.Fatalf("no reason: %v", err)
			}
			reason := text[idx+len("reason="):]
			ok := false
			for _, a := range allowed {
				ok = ok || reason == a || strings.HasPrefix(reason, a+" ")
			}
			if !ok {
				t.Fatalf("reason outside the closed list: %q", text)
			}
		}
	}
}

// ============================ Statement ============================

func TestBlindStatementBytesFormat(t *testing.T) {
	s := blindStatement(t)
	b, err := s.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"argsHash":"` + blindB64.EncodeToString(s.ArgsHash[:]) + `","capability":"crm.contacts.update","deployment":"blind-prod","evidenceHash":"` +
		blindB64.EncodeToString(s.EvidenceHash[:]) + `","expiresAt":1764700000,"host":"host_01","issuedAt":1764699880,"jobVersion":"7","nonce":"` +
		blindB64.EncodeToString(blindNonce) + `","proposal":"p_123","suite":"webauthn-es256","type":"g3deon.approvals.approval"}`
	if string(b) != want {
		t.Fatalf("Bytes:\n got %s\nwant %s", b, want)
	}
	ch, err := s.Challenge()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(ch, blindStmtChallenge(b)) || len(ch) != 32 {
		t.Fatalf("Challenge is not SHA-256(tag || Bytes)")
	}
	// Deterministic, and the time zone of the time.Time does not matter.
	s2 := s
	s2.IssuedAt = s.IssuedAt.In(time.FixedZone("x", 5*3600))
	s2.ExpiresAt = s.ExpiresAt.UTC()
	ch2, _ := s2.Challenge()
	if !bytes.Equal(ch, ch2) {
		t.Fatal("challenge depends on the location")
	}
	// Each field is committed.
	muts := []func(*approvals.Statement){
		func(x *approvals.Statement) { x.Host = "host_02" },
		func(x *approvals.Statement) { x.Deployment = "blind-prod2" },
		func(x *approvals.Statement) { x.Proposal = "p_124" },
		func(x *approvals.Statement) { x.Capability = "crm.contacts.delete" },
		func(x *approvals.Statement) { x.ArgsHash[0] ^= 1 },
		func(x *approvals.Statement) { x.EvidenceHash[31] ^= 1 },
		func(x *approvals.Statement) { x.JobVersion = "8" },
		func(x *approvals.Statement) { x.Nonce = append([]byte{}, blindNonce...); x.Nonce[0] ^= 1 },
		func(x *approvals.Statement) { x.IssuedAt = x.IssuedAt.Add(-time.Second) },
		func(x *approvals.Statement) { x.ExpiresAt = x.ExpiresAt.Add(time.Second) },
	}
	for i, m := range muts {
		x := blindStatement(t)
		m(&x)
		c, err := x.Challenge()
		if err != nil || bytes.Equal(c, ch) {
			t.Errorf("mutation %d: same challenge or error %v", i, err)
		}
	}
}

func TestBlindStatementBytesRefusals(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*approvals.Statement)
		code fault.Code
	}{
		{"suite", func(s *approvals.Statement) { s.Suite = "webauthn-rs256" }, approvals.ErrUnsupportedSuite},
		{"suite empty", func(s *approvals.Statement) { s.Suite = "" }, approvals.ErrUnsupportedSuite},
		{"host empty", func(s *approvals.Statement) { s.Host = "" }, approvals.ErrInvalidCall},
		{"host space", func(s *approvals.Statement) { s.Host = "host 1" }, approvals.ErrInvalidCall},
		{"host quote", func(s *approvals.Statement) { s.Host = `h"` }, approvals.ErrInvalidCall},
		{"host backslash", func(s *approvals.Statement) { s.Host = `h\` }, approvals.ErrInvalidCall},
		{"host 129", func(s *approvals.Statement) { s.Host = strings.Repeat("h", 129) }, approvals.ErrInvalidCall},
		{"capability utf8", func(s *approvals.Statement) { s.Capability = "crm.cóntacts" }, approvals.ErrInvalidCall},
		{"deployment", func(s *approvals.Statement) { s.Deployment = "a\x00b" }, approvals.ErrInvalidCall},
		{"proposal", func(s *approvals.Statement) { s.Proposal = "" }, approvals.ErrInvalidCall},
		{"jobVersion", func(s *approvals.Statement) { s.JobVersion = "\x7f" }, approvals.ErrInvalidCall},
		{"nonce 15", func(s *approvals.Statement) { s.Nonce = make([]byte, 15) }, approvals.ErrInvalidCall},
		{"nonce 65", func(s *approvals.Statement) { s.Nonce = make([]byte, 65) }, approvals.ErrInvalidCall},
		{"nonce nil", func(s *approvals.Statement) { s.Nonce = nil }, approvals.ErrInvalidCall},
		{"expires = issued", func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt }, approvals.ErrInvalidCall},
		{"expires before", func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt.Add(-time.Minute) }, approvals.ErrInvalidCall},
		{"zero times", func(s *approvals.Statement) { s.IssuedAt = time.Time{}; s.ExpiresAt = time.Time{} }, approvals.ErrInvalidCall},
		{"sub-second issued", func(s *approvals.Statement) { s.IssuedAt = s.IssuedAt.Add(500 * time.Millisecond) }, approvals.ErrInvalidCall},
		{"sub-second expires", func(s *approvals.Statement) { s.ExpiresAt = s.ExpiresAt.Add(time.Nanosecond) }, approvals.ErrInvalidCall},
	}
	for _, c := range cases {
		s := blindStatement(t)
		c.mod(&s)
		_, err := s.Bytes()
		if !fault.Is(err, c.code) {
			t.Errorf("%s: Bytes got %v, want %v", c.name, err, c.code)
		}
		_, err2 := s.Challenge()
		if !fault.Is(err2, c.code) {
			t.Errorf("%s: Challenge got %v, want %v", c.name, err2, c.code)
		}
		blindNoLeak(t, err, blindNonce, []byte(strings.Repeat("h", 129)), []byte("crm.cóntacts"))
	}
	// Bounds accepted.
	for name, mod := range map[string]func(*approvals.Statement){
		"nonce 16":   func(s *approvals.Statement) { s.Nonce = make([]byte, 16) },
		"nonce 64":   func(s *approvals.Statement) { s.Nonce = make([]byte, 64) },
		"host 128":   func(s *approvals.Statement) { s.Host = strings.Repeat("h", 128) },
		"one second": func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt.Add(time.Second) },
	} {
		s := blindStatement(t)
		mod(&s)
		if _, err := s.Bytes(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ============================ hashes ============================

func TestBlindHashes(t *testing.T) {
	canon := []byte(`{"contactId":"c_42","patch":{"name":"Ana","tags":["a","b"]}}`)
	h, err := approvals.ArgsHash([]byte(`{"patch":{"tags":["a","b"],"name":"Ana"}, "contactId":"c_42"}`))
	if err != nil {
		t.Fatal(err)
	}
	if h != sha256.Sum256(append([]byte("g3deon.approvals.v1.args\x00"), canon...)) {
		t.Fatal("ArgsHash is not SHA-256(tag || canonical args)")
	}
	ev := []byte(blindEvidence)
	if approvals.EvidenceHash(ev) != sha256.Sum256(append([]byte("g3deon.approvals.v1.evidence\x00"), ev...)) {
		t.Fatal("EvidenceHash is not SHA-256(tag || evidence)")
	}
	// Raw bytes: evidence is not canonicalized.
	if approvals.EvidenceHash([]byte(`{"a":1,"b":2}`)) == approvals.EvidenceHash([]byte(`{"b":2,"a":1}`)) {
		t.Fatal("evidence is hashed as raw bytes")
	}
	// Domain separation between args and evidence of the same bytes.
	if h2, _ := approvals.ArgsHash(canon); h2 == approvals.EvidenceHash(canon) {
		t.Fatal("args and evidence digests collide")
	}
	// Integers keep their sign and size; a big integer within 2^53-1 is accepted.
	a, _ := approvals.ArgsHash([]byte(`{"n":9007199254740991}`))
	b, _ := approvals.ArgsHash([]byte(`{"n":-9007199254740991}`))
	if a == b {
		t.Fatal("sign lost")
	}
	// 256 KiB exactly is accepted, one byte more is refused.
	pad := 256*1024 - len(`{"a":""}`)
	ok := []byte(`{"a":"` + strings.Repeat("x", pad) + `"}`)
	if _, err := approvals.ArgsHash(ok); err != nil {
		t.Fatalf("256 KiB: %v", err)
	}
	over := []byte(`{"a":"` + strings.Repeat("x", pad+1) + `"}`)
	_, err = approvals.ArgsHash(over)
	blindWant(t, err, approvals.ErrInvalidArgs)
	blindNoLeak(t, err, []byte(strings.Repeat("x", 64)))
	// Error text never quotes the arguments.
	_, err = approvals.ArgsHash([]byte(`{"secretValue":"SENTINEL-ARG","secretValue":1}`))
	blindWant(t, err, approvals.ErrInvalidArgs, "reason=Duplicate name")
	blindNoLeak(t, err, []byte("SENTINEL-ARG"), []byte("secretValue"))
}

// ============================ CheckCounter ============================

func TestBlindCheckCounter(t *testing.T) {
	cases := []struct {
		stored uint32
		known  bool
		got    uint32
		ok     bool
	}{
		{0, false, 0, true},
		{0, false, 7, true},
		{99, false, 3, true},
		{0, true, 0, true},
		{0, true, 1, true},
		{5, true, 6, true},
		{5, true, 5, false},
		{5, true, 4, false},
		{5, true, 0, false},
		{0xffffffff, true, 0xffffffff, false},
		{0xfffffffe, true, 0xffffffff, true},
	}
	for _, c := range cases {
		err := approvals.CheckCounter(c.stored, c.known, c.got)
		if c.ok && err != nil {
			t.Errorf("%+v: %v", c, err)
		}
		if !c.ok && !fault.Is(err, approvals.ErrCounter) {
			t.Errorf("%+v: got %v, want ErrCounter", c, err)
		}
	}
}

// ============================ NewVerifier ============================

func TestBlindNewVerifierRefusals(t *testing.T) {
	w := blindNewWorld(t)
	secretDigest := w.cfg.GenesisDigest
	cases := []struct {
		name    string
		mod     func(*approvals.Config)
		setting string
		reason  string
	}{
		{"deployment empty", func(c *approvals.Config) { c.Deployment = "" }, "Deployment", "Required"},
		{"deployment space", func(c *approvals.Config) { c.Deployment = "blind prod" }, "Deployment", "Invalid"},
		{"rpid empty", func(c *approvals.Config) { c.RPID = "" }, "RPID", "Required"},
		{"rpid upper", func(c *approvals.Config) { c.RPID = "G3deon.Example" }, "RPID", "Not a lowercase DNS name"},
		{"rpid url", func(c *approvals.Config) { c.RPID = "https://g3deon.example" }, "RPID", "Not a lowercase DNS name"},
		{"rpid port", func(c *approvals.Config) { c.RPID = "g3deon.example:443" }, "RPID", "Not a lowercase DNS name"},
		{"rpid trailing dot label", func(c *approvals.Config) { c.RPID = "g3deon..example" }, "RPID", "Not a lowercase DNS name"},
		{"origins empty", func(c *approvals.Config) { c.Origins = nil }, "Origins", "Required"},
		{"origin http", func(c *approvals.Config) { c.Origins = []string{"http://g3deon.example"} }, "Origins", "Invalid origin"},
		{"origin path", func(c *approvals.Config) { c.Origins = []string{"https://g3deon.example/login"} }, "Origins", "Invalid origin"},
		{"origin slash", func(c *approvals.Config) { c.Origins = []string{"https://g3deon.example/"} }, "Origins", "Invalid origin"},
		{"origin userinfo", func(c *approvals.Config) { c.Origins = []string{"https://u@g3deon.example"} }, "Origins", "Invalid origin"},
		{"origin query", func(c *approvals.Config) { c.Origins = []string{"https://g3deon.example?x"} }, "Origins", "Invalid origin"},
		{"origin empty", func(c *approvals.Config) { c.Origins = []string{""} }, "Origins", "Invalid origin"},
		{"origin bare host", func(c *approvals.Config) { c.Origins = []string{"g3deon.example"} }, "Origins", "Invalid origin"},
		{"genesis empty", func(c *approvals.Config) { c.GenesisDigest = "" }, "GenesisDigest", "Required"},
		{"genesis short", func(c *approvals.Config) { c.GenesisDigest = secretDigest[:42] }, "GenesisDigest", "Invalid"},
		{"genesis padded", func(c *approvals.Config) { c.GenesisDigest = secretDigest + "=" }, "GenesisDigest", "Invalid"},
		{"genesis hex", func(c *approvals.Config) { c.GenesisDigest = strings.Repeat("ab", 32) }, "GenesisDigest", "Invalid"},
		{"maxttl negative", func(c *approvals.Config) { c.MaxTTL = -time.Second }, "MaxTTL", "Negative"},
		{"skew negative", func(c *approvals.Config) { c.ClockSkew = -time.Second }, "ClockSkew", "Negative"},
		{"maxttl huge", func(c *approvals.Config) { c.MaxTTL = 1000 * time.Hour }, "MaxTTL", "Above the maximum"},
		{"skew huge", func(c *approvals.Config) { c.ClockSkew = 1000 * time.Hour }, "ClockSkew", "Above the maximum"},
	}
	for _, c := range cases {
		cfg := w.cfg
		c.mod(&cfg)
		v, err := approvals.NewVerifier(cfg)
		if v != nil || !fault.Is(err, approvals.ErrInvalidConfig) {
			t.Errorf("%s: got %v, %v", c.name, v, err)
			continue
		}
		if !strings.Contains(err.Error(), "reason="+c.reason) {
			t.Errorf("%s: %v, want reason %s", c.name, err, c.reason)
		}
		if !strings.Contains(strings.ToLower(err.Error()), "setting=") {
			t.Errorf("%s: no setting pair: %v", c.name, err)
		}
		text := err.Error()
		for _, leak := range []string{secretDigest, "g3deon.example", "blind prod", "G3deon.Example", "1000h"} {
			if strings.Contains(text, leak) {
				t.Errorf("%s: leaks a setting's value %q: %q", c.name, leak, text)
			}
		}
	}
	// Too many origins.
	cfg := w.cfg
	cfg.Origins = nil
	for i := 0; i < 1000; i++ {
		cfg.Origins = append(cfg.Origins, fmt.Sprintf("https://o%d.g3deon.example", i))
	}
	_, err := approvals.NewVerifier(cfg)
	blindWant(t, err, approvals.ErrInvalidConfig, "reason=Too many")
	// Ports are fine; a lone ASCII host is no longer an origin (fix round 2, item 6: a single label is
	// a public suffix or a local name).
	cfg = w.cfg
	cfg.Origins = []string{"https://g3deon.example:8443"}
	if _, err := approvals.NewVerifier(cfg); err != nil {
		t.Fatalf("origins with port: %v", err)
	}
	cfg.Origins = []string{"https://g3deon.example:8443", "https://localhost"}
	_, err = approvals.NewVerifier(cfg)
	blindWant(t, err, approvals.ErrInvalidConfig, "reason=Single label")
}

// ============================ Manifest ============================

func TestBlindManifestGenesis(t *testing.T) {
	w := blindNewWorld(t)
	if w.v1.Version() != 1 || w.v2.Version() != 2 {
		t.Fatalf("versions %d %d", w.v1.Version(), w.v2.Version())
	}
	if w.v1.Digest() != blindBodyDigest(w.bodyV1) {
		t.Fatal("Digest is not SHA-256(tag || body)")
	}
	// Signed by all three admins, in another order, is fine too.
	if _, err := w.v.OpenGenesis(blindSigned(t, w.bodyV1, w.a3, w.a1, w.a2)); err != nil {
		t.Fatal(err)
	}
}

func TestBlindManifestGenesisRefusals(t *testing.T) {
	w := blindNewWorld(t)
	keys := w.keysV1
	body := func(dep string, version uint64, prev []byte, th int, ks []blindEntry) []byte {
		return blindBody(t, dep, version, prev, th, ks)
	}
	// A verifier pinned to whatever body the case uses, so the pin is not what refuses it.
	pinned := func(b []byte) *approvals.Verifier {
		d := blindBodyDigest(b)
		cfg := w.cfg
		cfg.GenesisDigest = blindB64.EncodeToString(d[:])
		v, err := approvals.NewVerifier(cfg)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	noUV := blindDefaultAuth()
	noUV.flags = blindUP
	dupPub := w.a2
	dupPub.pub = blindPub(t, w.a1.key)
	dupID := w.a2
	dupID.id = w.a1.id
	badAlg := w.p1
	badAlg.alg = "RS256"
	badPub := w.p1
	badPub.pub = append([]byte{0x04}, make([]byte, 64)...)
	compPub := w.p1
	compPub.pub = elliptic.MarshalCompressed(elliptic.P256(), w.p1.key.X, w.p1.key.Y)
	badStatus := w.p1
	badStatus.status = "suspended"
	badUses := w.p1
	badUses.uses = []string{"sign"}
	noUses := w.p1
	noUses.uses = nil
	badID := w.p1
	badID.id = "k p1"
	approveAdmin := blindEntry{id: "k_both", key: blindKey(t, 11), status: "active", uses: []string{"approve", "admin"}}

	type tc struct {
		name   string
		in     []byte
		v      *approvals.Verifier // nil means pinned to the case's body
		body   []byte
		reason string
	}
	bodyOK := w.bodyV1
	prevBody := body(blindDeployment, 1, make([]byte, 32), 2, keys)
	v2Body := body(blindDeployment, 2, nil, 2, keys)
	nonCanon := bytes.Replace(bodyOK, []byte(`,"threshold"`), []byte(`, "threshold"`), 1)
	cases := []tc{
		{name: "not JSON", in: []byte(`{`), v: w.v, reason: "Malformed JSON"},
		{name: "array", in: []byte(`[]`), v: w.v, reason: "Not an object"},
		{name: "missing", in: []byte(`{"body":"e30"}`), v: w.v, reason: "Missing member"},
		{name: "unknown", in: []byte(`{"body":"e30","signatures":[],"x":1}`), v: w.v, reason: "Unknown member"},
		{name: "no signatures", in: []byte(`{"body":"` + blindB64.EncodeToString(bodyOK) + `","signatures":[]}`), v: w.v, reason: "Invalid signatures"},
		{name: "signatures not array", in: []byte(`{"body":"` + blindB64.EncodeToString(bodyOK) + `","signatures":{}}`), v: w.v, reason: "Invalid signatures"},
		{name: "body padded", in: bytes.Replace(blindSigned(t, bodyOK, w.a1, w.a2), []byte(`","signatures"`), []byte(`=","signatures"`), 1), v: w.v, reason: "Invalid body encoding"},
		{name: "body not JSON", body: []byte(`{"deployment":`), reason: "Malformed body"},
		{name: "body not canonical", body: nonCanon, reason: "Body not canonical"},
		{name: "wrong type", body: bytes.Replace(bodyOK, []byte(`g3deon.approvals.manifest`), []byte(`g3deon.approvals.approval`), 1), reason: "Wrong type"},
		{name: "wrong deployment", body: body("other-prod", 1, nil, 2, keys), reason: "Wrong deployment"},
		{name: "version 0", body: body(blindDeployment, 0, nil, 2, keys), reason: "Invalid version"},
		{name: "threshold 1", body: body(blindDeployment, 1, nil, 1, keys), reason: "Invalid threshold"},
		{name: "threshold 0", body: body(blindDeployment, 1, nil, 0, keys), reason: "Invalid threshold"},
		{name: "threshold above admins", body: body(blindDeployment, 1, nil, 4, keys), reason: "Threshold above admins"},
		{name: "no keys", body: body(blindDeployment, 1, nil, 2, nil), reason: "Invalid keys"},
		{name: "duplicate key ID", body: body(blindDeployment, 1, nil, 2, []blindEntry{w.a1, dupID, w.a3}), reason: "Duplicate key ID"},
		{name: "duplicate public key", body: body(blindDeployment, 1, nil, 2, []blindEntry{w.a1, dupPub, w.a3}), reason: "Duplicate public key"},
		{name: "bad alg", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), badAlg)), reason: "Invalid algorithm"},
		{name: "point off curve", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), badPub)), reason: "Invalid public key"},
		{name: "compressed point", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), compPub)), reason: "Invalid public key"},
		{name: "bad status", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), badStatus)), reason: "Invalid status"},
		{name: "bad uses", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), badUses)), reason: "Invalid uses"},
		{name: "no uses", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), noUses)), reason: "Invalid uses"},
		{name: "bad key ID", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), badID)), reason: "Invalid key ID"},
		// The design changed (DEVOPS-561, founder item 25): a key holding both uses is refused.
		{name: "approve and admin", body: body(blindDeployment, 1, nil, 2, append(append([]blindEntry{}, w.a1, w.a2), approveAdmin)), reason: "Approve and admin"},
		{name: "previous in genesis", body: prevBody, reason: "Previous not allowed"},
		{name: "version 2 as genesis", body: v2Body, reason: "Not genesis"},
		{name: "pin mismatch", in: blindSigned(t, body(blindDeployment, 1, nil, 2, []blindEntry{w.a1, w.a2, w.a3, w.p1}), w.a1, w.a2), v: w.v, reason: "Genesis digest mismatch"},
		{name: "one admin", in: blindSigned(t, bodyOK, w.a1), v: w.v, reason: "Below threshold"},
		{name: "duplicate signer", in: blindSigned(t, bodyOK, w.a1, w.a1), v: w.v, reason: "Duplicate signer"},
		{name: "approver signs", in: blindSigned(t, bodyOK, w.a1, w.p1), v: w.v, reason: "Signer not admin"},
		{name: "unlisted signer", in: blindManifest(bodyOK,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(bodyOK), blindDefaultAuth())},
			blindSig{"k_host", blindAssert(t, w.hostKey, blindManifestChallenge(bodyOK), blindDefaultAuth())}), v: w.v, reason: "Signer not admin"},
		{name: "signature without UV", in: blindManifest(bodyOK,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(bodyOK), blindDefaultAuth())},
			blindSig{w.a2.id, blindAssert(t, w.a2.key, blindManifestChallenge(bodyOK), noUV)}), v: w.v, reason: "Invalid signature"},
		{name: "signature over other body", in: blindManifest(bodyOK,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(bodyOK), blindDefaultAuth())},
			blindSig{w.a2.id, blindAssert(t, w.a2.key, blindManifestChallenge(prevBody), blindDefaultAuth())}), v: w.v, reason: "Invalid signature"},
		{name: "signature with digest tag", in: blindManifest(bodyOK,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(bodyOK), blindDefaultAuth())},
			blindSig{w.a2.id, blindAssert(t, w.a2.key, func() []byte { d := blindBodyDigest(bodyOK); return d[:] }(), blindDefaultAuth())}), v: w.v, reason: "Invalid signature"},
		{name: "signature by other key", in: blindManifest(bodyOK,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(bodyOK), blindDefaultAuth())},
			blindSig{w.a2.id, blindAssert(t, w.a3.key, blindManifestChallenge(bodyOK), blindDefaultAuth())}), v: w.v, reason: "Invalid signature"},
		{name: "signature bad encoding", in: []byte(`{"body":"` + blindB64.EncodeToString(bodyOK) + `","signatures":[{"keyId":"k_a1","webauthn":{"authenticatorData":"!","clientDataJSON":"e30","signature":"AAAAAAAAAAA"}}]}`), v: w.v, reason: "Invalid signature encoding"},
		{name: "too long", in: append(append([]byte(`{"body":"`), bytes.Repeat([]byte("A"), 1<<20)...), `","signatures":[]}`...), v: w.v, reason: "Too long"},
	}
	for _, c := range cases {
		in, v := c.in, c.v
		if in == nil {
			in = blindSigned(t, c.body, w.a1, w.a2)
		}
		if v == nil {
			v = pinned(c.body)
		}
		var err error
		var m *approvals.Manifest
		blindNoPanic(t, c.name, func() { m, err = v.OpenGenesis(in) })
		if m != nil || !fault.Is(err, approvals.ErrManifest) || !strings.Contains(err.Error(), "reason="+c.reason) {
			t.Errorf("%s: got %v, want reason %s", c.name, err, c.reason)
		}
		blindNoLeak(t, err, blindPub(t, w.a1.key), blindPub(t, w.a2.key), blindPub(t, w.p1.key))
	}
	// A revoked admin in the genesis does not count toward its threshold.
	revA3 := w.a3
	revA3.status = "revoked"
	rg := body(blindDeployment, 1, nil, 2, []blindEntry{w.a1, w.a2, revA3, w.p1})
	_, err := pinned(rg).OpenGenesis(blindSigned(t, rg, w.a1, revA3))
	if !fault.Is(err, approvals.ErrManifest) || !(strings.Contains(err.Error(), "reason=Signer not admin") || strings.Contains(err.Error(), "reason=Below threshold")) {
		t.Errorf("genesis signed by a revoked admin: %v", err)
	}
	// (The block "a key holding both uses counts as an admin and as an approver" went with the design
	// change of DEVOPS-561: it is the case "approve and admin" of the table above.)
}

func TestBlindManifestVersionPair(t *testing.T) {
	w := blindNewWorld(t)
	// The pin is checked on the raw bytes before the body is read (fix round 1), so the body whose
	// rules are tested is the pinned one.
	body := blindBody(t, blindDeployment, 1, nil, 9, w.keysV1)
	d := blindBodyDigest(body)
	cfg := w.cfg
	cfg.GenesisDigest = blindB64.EncodeToString(d[:])
	v, verr := approvals.NewVerifier(cfg)
	if verr != nil {
		t.Fatal(verr)
	}
	_, err := v.OpenGenesis(blindSigned(t, body, w.a1, w.a2))
	blindWant(t, err, approvals.ErrManifest, "reason=Threshold above admins", "version=1")
	_, err = w.v.OpenGenesis([]byte(`[]`))
	blindWant(t, err, approvals.ErrManifest)
	if strings.Contains(err.Error(), "version=") {
		t.Fatalf("version pair before the body is read: %v", err)
	}
}

func TestBlindManifestNext(t *testing.T) {
	w := blindNewWorld(t)
	d2 := w.v2.Digest()
	d1 := w.v1.Digest()
	newAdmin := blindEntry{id: "k_a4", key: blindKey(t, 12), status: "active", uses: []string{"admin"}}
	newApprover := blindEntry{id: "k_p2", key: blindKey(t, 13), status: "active", uses: []string{"approve"}}
	revokedA3 := w.a3
	revokedA3.status = "revoked"
	reactivated := append([]blindEntry{}, w.keysV1...) // r1 active again
	changedPub := append([]blindEntry{}, w.keysV2...)
	changedPub[3].pub = blindPub(t, blindKey(t, 20))
	changedAlg := append([]blindEntry{}, w.keysV2...)
	changedAlg[3].alg = "ES384"
	removed := append([]blindEntry{}, w.keysV2[:3]...)
	removed = append(removed, w.keysV2[4])
	added := append(append([]blindEntry{}, w.keysV2...), newAdmin, newApprover)
	withA3Revoked := []blindEntry{w.a1, w.a2, revokedA3, w.p1, w.keysV2[4]}
	renamed := append([]blindEntry{}, w.keysV2...)
	renamed[3].id = "k_p1b"

	cases := []struct {
		name    string
		body    []byte
		signers []blindEntry
		reason  string // "" accepted
	}{
		{"ok v3", blindBody(t, blindDeployment, 3, d2[:], 2, added), []blindEntry{w.a1, w.a2}, ""},
		{"jump to v9", blindBody(t, blindDeployment, 9, d2[:], 2, w.keysV2), []blindEntry{w.a2, w.a3}, ""},
		{"three signers", blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.a2, w.a3}, ""},
		{"same version", blindBody(t, blindDeployment, 2, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Version not greater"},
		{"rollback", blindBody(t, blindDeployment, 1, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Version not greater"},
		{"previous of v1", blindBody(t, blindDeployment, 3, d1[:], 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Previous mismatch"},
		{"previous zero", blindBody(t, blindDeployment, 3, make([]byte, 32), 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Previous mismatch"},
		{"previous short", blindBody(t, blindDeployment, 3, d2[:31], 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Invalid previous"},
		{"previous missing", blindBody(t, blindDeployment, 3, nil, 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Invalid previous|Previous mismatch"},
		{"key removed", blindBody(t, blindDeployment, 3, d2[:], 2, removed), []blindEntry{w.a1, w.a2}, "Key removed"},
		{"key renamed", blindBody(t, blindDeployment, 3, d2[:], 2, renamed), []blindEntry{w.a1, w.a2}, "Key removed"},
		{"public key changed", blindBody(t, blindDeployment, 3, d2[:], 2, changedPub), []blindEntry{w.a1, w.a2}, "Key changed"},
		{"algorithm changed", blindBody(t, blindDeployment, 3, d2[:], 2, changedAlg), []blindEntry{w.a1, w.a2}, ""}, // ES384 is not an algorithm: refused one way or another
		{"reactivated", blindBody(t, blindDeployment, 3, d2[:], 2, reactivated), []blindEntry{w.a1, w.a2}, "Key reactivated"},
		{"one admin", blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), []blindEntry{w.a1}, "Below threshold"},
		{"new admin signs its own entry", blindBody(t, blindDeployment, 3, d2[:], 2, added), []blindEntry{w.a1, newAdmin}, "Signer not admin"},
		{"approver signs", blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.p1}, "Signer not admin"},
		{"revoked approver signs", blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.r1}, "Signer not admin"},
		{"duplicate signer", blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.a1}, "Duplicate signer"},
		{"wrong deployment", blindBody(t, "other-prod", 3, d2[:], 2, w.keysV2), []blindEntry{w.a1, w.a2}, "Wrong deployment"},
		{"revokes a3", blindBody(t, blindDeployment, 3, d2[:], 2, withA3Revoked), []blindEntry{w.a1, w.a3}, ""}, // a3 was active in v2
	}
	for _, c := range cases {
		m, err := w.v2.Next(w.v, blindSigned(t, c.body, c.signers...))
		switch {
		case c.name == "algorithm changed":
			if m != nil || !fault.Is(err, approvals.ErrManifest) {
				t.Errorf("%s: got %v", c.name, err)
			}
		case c.reason == "":
			if err != nil || m == nil {
				t.Errorf("%s: %v", c.name, err)
			}
		default:
			matched := false
			for _, r := range strings.Split(c.reason, "|") {
				matched = matched || (err != nil && strings.Contains(err.Error(), "reason="+r))
			}
			if m != nil || !fault.Is(err, approvals.ErrManifest) || !matched {
				t.Errorf("%s: got %v, want reason %s", c.name, err, c.reason)
			}
		}
		blindNoLeak(t, err, blindPub(t, w.a1.key), blindPub(t, w.a2.key), blindPub(t, w.p1.key), blindPub(t, blindKey(t, 20)), blindPub(t, newAdmin.key))
	}
	// A promoted approver (a new admin key; a listed key's uses never change, DEVOPS-561) added in v3
	// cannot sign v3: signers come from v2.
	promotedKey := blindEntry{id: "k_a5", key: blindKey(t, 14), status: "active", uses: []string{"admin"}}
	promoted := append(append([]blindEntry{}, w.keysV2...), promotedKey)
	pb := blindBody(t, blindDeployment, 3, d2[:], 2, promoted)
	_, err := w.v2.Next(w.v, blindSigned(t, pb, w.a1, promotedKey))
	blindWant(t, err, approvals.ErrManifest, "reason=Signer not admin")
	if _, err := w.v2.Next(w.v, blindSigned(t, pb, w.a1, w.a2)); err != nil {
		t.Fatalf("promotion signed by two admins: %v", err)
	}
	// The manifest's ceremony: wrong origin or RP ID is refused; without UV, reported.
	plain := blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2)
	for _, mod := range []func(*blindAuth){
		func(o *blindAuth) { o.origin = "https://evil.example" },
		func(o *blindAuth) { o.rpID = "evil.example" },
		func(o *blindAuth) { o.flags = blindUV },
		func(o *blindAuth) { o.flags |= blindBS },
	} {
		o := blindDefaultAuth()
		mod(&o)
		in := blindManifest(plain,
			blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(plain), blindDefaultAuth())},
			blindSig{w.a2.id, blindAssert(t, w.a2.key, blindManifestChallenge(plain), o)})
		_, err := w.v2.Next(w.v, in)
		blindWant(t, err, approvals.ErrManifest, "reason=Invalid signature")
	}
	noUV := blindDefaultAuth()
	noUV.flags = blindUP
	_, err = w.v2.Next(w.v, blindManifest(plain,
		blindSig{w.a1.id, blindAssert(t, w.a1.key, blindManifestChallenge(plain), blindDefaultAuth())},
		blindSig{w.a2.id, blindAssert(t, w.a2.key, blindManifestChallenge(plain), noUV)}))
	t.Logf("Next with a signer without UV (the doc promises UV for the genesis only): %v", err)
	// A revoked admin no longer counts: v3 revokes a3; v4 signed by a1 and a3 is refused.
	v3, err := w.v2.Next(w.v, blindSigned(t, blindBody(t, blindDeployment, 3, d2[:], 2, withA3Revoked), w.a1, w.a2))
	if err != nil {
		t.Fatal(err)
	}
	d3 := v3.Digest()
	v4body := blindBody(t, blindDeployment, 4, d3[:], 2, withA3Revoked)
	_, err = v3.Next(w.v, blindSigned(t, v4body, w.a1, w.a3))
	if !fault.Is(err, approvals.ErrManifest) || !(strings.Contains(err.Error(), "reason=Signer not admin") || strings.Contains(err.Error(), "reason=Below threshold")) {
		t.Fatalf("revoked admin signing: %v", err)
	}
	if _, err := v3.Next(w.v, blindSigned(t, v4body, w.a1, w.a2)); err != nil {
		t.Fatal(err)
	}
	// The threshold is the previous manifest's: v3 raises it to 3; v3 itself needs only 2.
	up := blindBody(t, blindDeployment, 3, d2[:], 3, w.keysV2)
	v3b, err := w.v2.Next(w.v, blindSigned(t, up, w.a1, w.a2))
	if err != nil {
		t.Fatalf("raising the threshold: %v", err)
	}
	d3b := v3b.Digest()
	v4b := blindBody(t, blindDeployment, 4, d3b[:], 2, w.keysV2)
	_, err = v3b.Next(w.v, blindSigned(t, v4b, w.a1, w.a2))
	blindWant(t, err, approvals.ErrManifest, "reason=Below threshold")
	if _, err := v3b.Next(w.v, blindSigned(t, v4b, w.a1, w.a2, w.a3)); err != nil {
		t.Fatal(err)
	}
	// Next under a verifier of another deployment, and on a nil manifest, never panics.
	other := blindNewWorldDeployment(t, "other-prod")
	ok := blindSigned(t, blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), w.a1, w.a2)
	blindNoPanic(t, "Next other verifier", func() {
		if m, err := w.v2.Next(other.v, ok); err == nil || m != nil {
			t.Errorf("Next under another deployment's verifier accepted")
		}
	})
	var nm *approvals.Manifest
	blindNoPanic(t, "nil manifest Next", func() { _, _ = nm.Next(w.v, ok) })
	blindNoPanic(t, "nil verifier Next", func() { _, _ = w.v2.Next(nil, ok) })
}

func TestBlindManifestRevocationTakesEffect(t *testing.T) {
	w := blindNewWorld(t)
	d2 := w.v2.Digest()
	ks := append([]blindEntry{}, w.keysV2...)
	ks[3].status = "revoked" // p1
	v3, err := w.v2.Next(w.v, blindSigned(t, blindBody(t, blindDeployment, 3, d2[:], 2, ks), w.a1, w.a2))
	if err != nil {
		t.Fatal(err)
	}
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	_, err = w.v.Verify(rcpt, blindExpected(), v3, blindNow())
	blindWant(t, err, approvals.ErrKeyRevoked, "keyId=k_p1")
}

// ============================ malformed input never panics ============================

func TestBlindNoPanicOnMutations(t *testing.T) {
	w := blindNewWorld(t)
	rcpt := blindReceipt(t, blindStatement(t), w.p1.id, w.p1.key, blindDefaultAuth())
	d2 := w.v2.Digest()
	man := blindSigned(t, blindBody(t, blindDeployment, 3, d2[:], 2, w.keysV2), w.a1, w.a2)
	gen := blindSigned(t, w.bodyV1, w.a1, w.a2)
	for i := 0; i <= len(rcpt); i++ {
		blindNoPanic(t, "Verify truncated", func() { _, _ = w.v.Verify(rcpt[:i], blindExpected(), w.v2, blindNow()) })
	}
	for i := 0; i <= len(man); i += 3 {
		blindNoPanic(t, "Next truncated", func() { _, _ = w.v2.Next(w.v, man[:i]) })
		blindNoPanic(t, "OpenGenesis truncated", func() { _, _ = w.v.OpenGenesis(gen[:min(i, len(gen))]) })
	}
	for i := 0; i < len(rcpt); i++ {
		m := append([]byte{}, rcpt...)
		m[i] ^= 0x01
		var err error
		blindNoPanic(t, "Verify flipped", func() { _, err = w.v.Verify(m, blindExpected(), w.v2, blindNow()) })
		blindNoLeak(t, err, blindNonce, []byte(blindArgs))
	}
	// The body's inner bytes.
	for _, raw := range [][]byte{nil, {}, []byte("null"), []byte(`{"body":null,"signatures":null}`), bytes.Repeat([]byte("["), 10000), bytes.Repeat([]byte(`{"a":`), 5000)} {
		blindNoPanic(t, "OpenGenesis odd", func() { _, _ = w.v.OpenGenesis(raw) })
		blindNoPanic(t, "ParseReceipt odd", func() { _, _ = approvals.ParseReceipt(raw) })
		blindNoPanic(t, "jcs.Parse odd", func() { _, _ = jcs.Parse(raw, 1<<20) })
		blindNoPanic(t, "Verify odd args", func() {
			want := blindExpected()
			want.Args = raw
			_, _ = w.v.Verify(rcpt, want, w.v2, blindNow())
		})
	}
	// Random bytes.
	buf := make([]byte, 300)
	for i := 0; i < 300; i++ {
		_, _ = rand.Read(buf[:i])
		blindNoPanic(t, "random", func() {
			_, _ = approvals.ParseReceipt(buf[:i])
			_, _ = w.v.OpenGenesis(buf[:i])
			_, _ = jcs.Canonicalize(buf[:i], 1<<10)
			_, _ = webauthn.VerifyAssertion(webauthn.Assertion{AuthenticatorData: buf[:i], ClientDataJSON: buf[:i/2], Signature: buf[:i/3]}, &w.p1.key.PublicKey, webauthn.Options{Challenge: []byte("c"), RPID: blindRPID, Origins: []string{blindOrigin}, RequireUV: true})
		})
	}
}

// ============================ webauthn ============================

func blindHex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// WebAuthn L3 §16.2, "ES256 Credential with No Attestation", authentication; and §16.4 and §16.5.
func TestBlindWebAuthnSpecVectors(t *testing.T) {
	type vec struct {
		name, priv, challenge, authData, clientData, sig string
		check                                            string
	}
	vs := []vec{
		{"16.2", "6e68e7a58484a3264f66b77f5d6dc5bc36a47085b615c9727ab334e8c369c2ee",
			"39c0e7521417ba54d43e8dc95174f423dee9bf3cd804ff6d65c857c9abf4d408",
			"bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b51900000000",
			"7b2274797065223a22776562617574686e2e676574222c226368616c6c656e6765223a224f63446e55685158756c5455506f334a5558543049393770767a7a59425039745a63685879617630314167222c226f726967696e223a2268747470733a2f2f6578616d706c652e6f7267222c2263726f73734f726967696e223a66616c73657d",
			"3046022100f50a4e2e4409249c4a853ba361282f09841df4dd4547a13a87780218deffcd380221008480ac0f0b93538174f575bf11a1dd5d78c6e486013f937295ea13653e331e87", ""},
		{"16.4 crossOrigin", "96c940e769bd9f1237c119f144fa61a4d56af0b3289685ae2bef7fb89620623d",
			"876aa517ba83fdee65fcffdbca4c84eeae5d54f8041a1fc85c991e5bbb273137",
			"bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b50500000000",
			"7b2274797065223a22776562617574686e2e676574222c226368616c6c656e6765223a226832716c463771445f65356c5f505f62796b7945377135645650674547685f49584a6b655737736e4d5463222c226f726967696e223a2268747470733a2f2f6578616d706c652e6f7267222c2263726f73734f726967696e223a747275652c22657874726144617461223a22636c69656e74446174614a534f4e206d617920626520657874656e6465642077697468206164646974696f6e616c206669656c647320696e20746865206675747572652c207375636820617320746869733a2039327063545644304162792d713464746d6a36656667227d",
			"3046022100eb12fcf23b12764c0f122e22371fab92e283879fd798f38ee1841c951b6e40e7022100c76237ff9db77b3c56f30837cda6a09acfa2e915544e609c0733b1184036d1cf", "crossOrigin"},
		{"16.5 topOrigin", "a2d6de40ab974b80d8c1ef78c6d4300097754f7e016afe7f8ea0ad9798b0d420",
			"d54a5c8ca4b62a8e3bb321e3b2bc73856f85a10150db2939ac195739eb1ea066",
			"bfabc37432958b063360d3ad6461c9c4735ae7f8edd46592a5e0f01452b2e4b50500000000",
			"7b2274797065223a22776562617574686e2e676574222c226368616c6c656e6765223a22315570636a4b53324b6f34377379486a7372787a68572d466f51465132796b3572426c584f6573656f4759222c226f726967696e223a2268747470733a2f2f6578616d706c652e6f7267222c2263726f73734f726967696e223a747275652c22746f704f726967696e223a2268747470733a2f2f6578616d706c652e636f6d222c22657874726144617461223a22636c69656e74446174614a534f4e206d617920626520657874656e6465642077697468206164646974696f6e616c206669656c647320696e20746865206675747572652c207375636820617320746869733a205569466f4a4d56525148444146574669347678557051227d",
			"3045022100b5a70c81780d5fcc9a4f2ae9caae99058f8accaf58b91fb59329646c28ac6ffc022012e101c165db3c8e9957f0c54dd6ca9b56bc3bd2f280bd2faa6c1d02c6e5c171", "topOrigin"},
	}
	for _, v := range vs {
		k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), blindHex(t, v.priv)) // test key, never use elsewhere (WebAuthn L3 §16's published key)
		if err != nil {
			t.Fatal(err)
		}
		a := webauthn.Assertion{AuthenticatorData: blindHex(t, v.authData), ClientDataJSON: blindHex(t, v.clientData), Signature: blindHex(t, v.sig)}
		o := webauthn.Options{Challenge: blindHex(t, v.challenge), RPID: "example.org", Origins: []string{"https://example.org"}}
		res, err := webauthn.VerifyAssertion(a, &k.PublicKey, o)
		if v.check != "" {
			if !fault.Is(err, webauthn.ErrAssertion) || !strings.Contains(err.Error(), "check="+v.check) {
				t.Errorf("%s: got %v, want check=%s", v.name, err, v.check)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", v.name, err)
		}
		// flags 0x19: UP, BE, BS; no UV.
		if !res.Flags.UP || res.Flags.UV || !res.Flags.BE || !res.Flags.BS || res.Flags.ED || res.SignCount != 0 {
			t.Fatalf("%s: result %+v", v.name, res)
		}
		o.RequireUV = true
		_, err = webauthn.VerifyAssertion(a, &k.PublicKey, o)
		blindWant(t, err, webauthn.ErrAssertion, "check=userVerified")
		o.RequireUV = false
		o.RPID = "example.com"
		_, err = webauthn.VerifyAssertion(a, &k.PublicKey, o)
		blindWant(t, err, webauthn.ErrAssertion, "check=rpIdHash")
		o.RPID = "example.org"
		o.Challenge = blindHex(t, v.challenge)[:31]
		_, err = webauthn.VerifyAssertion(a, &k.PublicKey, o)
		blindWant(t, err, webauthn.ErrAssertion, "check=challenge")
	}
}

func TestBlindWebAuthnCallBugsAndOrder(t *testing.T) {
	k := blindKey(t, 30)
	ch := []byte("0123456789abcdef0123456789abcdef")
	a := blindAssert(t, k, ch, blindDefaultAuth())
	o := webauthn.Options{Challenge: ch, RPID: blindRPID, Origins: []string{blindOrigin}, RequireUV: true}
	res, err := webauthn.VerifyAssertion(a, &k.PublicKey, o)
	if err != nil || res.SignCount != 1 || !res.Flags.UV {
		t.Fatalf("%+v %v", res, err)
	}
	p384, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	for name, c := range map[string]struct {
		pub *ecdsa.PublicKey
		o   webauthn.Options
	}{
		"nil key":      {nil, o},
		"P-384":        {&p384.PublicKey, o},
		"no challenge": {&k.PublicKey, webauthn.Options{RPID: blindRPID, Origins: o.Origins}},
		"no rpid":      {&k.PublicKey, webauthn.Options{Challenge: ch, Origins: o.Origins}},
		"no origins":   {&k.PublicKey, webauthn.Options{Challenge: ch, RPID: blindRPID}},
		"nil coords":   {&ecdsa.PublicKey{Curve: elliptic.P256()}, o},
	} {
		var err error
		blindNoPanic(t, name, func() { _, err = webauthn.VerifyAssertion(a, c.pub, c.o) })
		blindWant(t, err, webauthn.ErrInvalidCall)
	}
	// Order: client data first, then authenticator data, then the signature.
	bad := blindDefaultAuth()
	bad.flags = 0 // no UP
	bad.origin = "https://evil.example"
	ba := blindAssert(t, k, ch, bad)
	ba.Signature = []byte{0x30, 0x06, 0x02, 0x01, 0x01, 0x02, 0x01, 0x01}
	_, err = webauthn.VerifyAssertion(ba, &k.PublicKey, o)
	blindWant(t, err, webauthn.ErrAssertion, "check=origin")
	bad = blindDefaultAuth()
	bad.flags = 0
	ba = blindAssert(t, k, ch, bad)
	ba.Signature = []byte{0x30, 0x06, 0x02, 0x01, 0x01, 0x02, 0x01, 0x01}
	_, err = webauthn.VerifyAssertion(ba, &k.PublicKey, o)
	blindWant(t, err, webauthn.ErrAssertion, "check=userPresent")
	// Wrong type before challenge.
	bad = blindDefaultAuth()
	bad.clientData = func(string) []byte {
		return []byte(`{"type":"webauthn.create","challenge":"AAAA","origin":"https://evil.example"}`)
	}
	_, err = webauthn.VerifyAssertion(blindAssert(t, k, ch, bad), &k.PublicKey, o)
	blindWant(t, err, webauthn.ErrAssertion, "check=type")
	// A bad signature after everything else passes.
	a2 := a
	a2.Signature = []byte{0x30, 0x06, 0x02, 0x01, 0x01, 0x02, 0x01, 0x01}
	_, err = webauthn.VerifyAssertion(a2, &k.PublicKey, o)
	blindWant(t, err, webauthn.ErrSignature)
	// Short authData.
	a3 := a
	a3.AuthenticatorData = a.AuthenticatorData[:36]
	_, err = webauthn.VerifyAssertion(a3, &k.PublicKey, o)
	blindWant(t, err, webauthn.ErrAssertion, "check=authenticatorData")
	// The faults are approvals' own.
	if webauthn.ErrAssertion != approvals.ErrAssertion || webauthn.ErrSignature != approvals.ErrSignature || jcs.ErrMalformed != approvals.ErrMalformed {
		t.Fatal("codes are not shared")
	}
	if approvals.ErrMalformed.Number() != 91901 || approvals.ErrReplay.Number() != 91912 || approvals.ErrManifest.Number() != 91914 {
		t.Fatal("unexpected numbers")
	}
	for _, c := range []fault.Code{approvals.ErrMalformed, approvals.ErrUnsupportedSuite, approvals.ErrMismatch, approvals.ErrExpired,
		approvals.ErrNotYetValid, approvals.ErrTTLTooLong, approvals.ErrUnknownKey, approvals.ErrKeyRevoked, approvals.ErrKeyNotAllowed,
		approvals.ErrAssertion, approvals.ErrSignature, approvals.ErrReplay, approvals.ErrCounter, approvals.ErrManifest,
		approvals.ErrInvalidConfig, approvals.ErrInvalidCall, approvals.ErrInvalidArgs} {
		if c.Number()/100 != 919 {
			t.Errorf("%v is not module 919", c)
		}
	}
}

// ============================ jcs ============================

func TestBlindJCSParseReasons(t *testing.T) {
	deep := func(n int) []byte { return []byte(strings.Repeat("[", n) + strings.Repeat("]", n)) }
	cases := []struct {
		name   string
		in     []byte
		max    int
		reason string // "" accepted
	}{
		{"ok", []byte(`{"a":[1,true,null,"x"]}`), 100, ""},
		{"too long", []byte(`{"a":1}`), 6, "Too long"},
		{"exactly max", []byte(`{"a":1}`), 7, ""},
		{"too long garbage", []byte("\xff\xff\xff\xff"), 3, "Too long"},
		{"bom", []byte("\xef\xbb\xbf{}"), 100, "Byte order mark"},
		{"empty", []byte(``), 100, "Syntax"},
		{"spaces only", []byte("  "), 100, "Syntax"},
		{"trailing", []byte(`{}x`), 100, "Trailing text"},
		{"trailing ws ok", []byte("{} \t\r\n"), 100, ""},
		{"vertical tab", []byte("{}\v"), 100, "Trailing text"},
		{"bad utf8", []byte("\"\xff\""), 100, "Invalid UTF-8"},
		{"overlong", []byte("\"\xc0\xaf\""), 100, "Invalid UTF-8"},
		{"surrogate bytes", []byte("\"\xed\xa0\x80\""), 100, "Invalid UTF-8"},
		{"above max", []byte("\"\xf4\x90\x80\x80\""), 100, "Invalid UTF-8"},
		{"stray continuation", []byte("\"\x80\""), 100, "Invalid UTF-8"},
		{"truncated", []byte("\"\xe2\x82\""), 100, "Invalid UTF-8"},
		{"bad utf8 in name", []byte("{\"\xff\":1}"), 100, "Invalid UTF-8"},
		{"lone high", []byte(`"\ud83d"`), 100, "Lone surrogate"},
		{"lone low", []byte(`"\ude00"`), 100, "Lone surrogate"},
		{"reversed pair", []byte(`"\ude00\ud83d"`), 100, "Lone surrogate"},
		{"high then letter", []byte(`"\ud83dx"`), 100, "Lone surrogate"},
		{"high then high", []byte(`"\ud83d\ud83d"`), 100, "Lone surrogate"},
		{"pair ok", []byte(`"\ud83d\ude00"`), 100, ""},
		{"control", []byte("\"\x1f\""), 100, "Control character"},
		{"nul", []byte("\"\x00\""), 100, "Control character"},
		{"DEL ok", []byte("\"\x7f\""), 100, ""},
		{"dup", []byte(`{"a":1,"a":2}`), 100, "Duplicate name"},
		{"dup escaped", []byte(`{"a":1,"\u0061":2}`), 100, "Duplicate name"},
		{"dup nested", []byte(`{"x":{"a":1,"a":1}}`), 100, "Duplicate name"},
		{"dup in array", []byte(`[{"a":1,"a":1}]`), 100, "Duplicate name"},
		{"same name in siblings ok", []byte(`[{"a":1},{"a":1}]`), 100, ""},
		{"case", []byte(`{"amount":1,"Amount":2}`), 100, "Case-colliding name"},
		{"kelvin", []byte(`{"k":1,"\u212a":2}`), 100, "Case-colliding name"},
		{"kelvin raw", []byte("{\"K\":1,\"\u212a\":2}"), 100, "Case-colliding name"},
		{"long s", []byte("{\"S\":1,\"\u017f\":2}"), 100, "Case-colliding name"},
		{"greek sigma", []byte("{\"\u03c3\":1,\"\u03a3\":2}"), 100, "Case-colliding name"},
		{"distinct ok", []byte(`{"a":1,"b":2}`), 100, ""},
		{"fraction", []byte(`1.5`), 100, "Not an integer"},
		{"one point zero", []byte(`1.0`), 100, "Not an integer"},
		{"exponent", []byte(`1e2`), 100, "Not an integer"},
		{"exponent upper", []byte(`1E2`), 100, "Not an integer"},
		{"minus zero", []byte(`-0`), 100, "Not an integer"},
		{"leading zero", []byte(`01`), 100, "Not an integer"},
		{"negative leading zero", []byte(`-01`), 100, "Not an integer"},
		{"zero ok", []byte(`0`), 100, ""},
		{"max ok", []byte(`9007199254740991`), 100, ""},
		{"min ok", []byte(`-9007199254740991`), 100, ""},
		{"above max", []byte(`9007199254740992`), 100, "Number out of range"},
		{"below min", []byte(`-9007199254740992`), 100, "Number out of range"},
		{"huge", []byte(`123456789012345678901234567890`), 100, "Number out of range"},
		{"depth 32", deep(32), 1000, ""},
		{"depth 33", deep(33), 1000, "Too deep"},
		{"object depth 33", []byte(strings.Repeat(`{"a":`, 33) + "1" + strings.Repeat("}", 33)), 1000, "Too deep"},
		{"object depth 32", []byte(strings.Repeat(`{"a":`, 32) + "1" + strings.Repeat("}", 32)), 1000, ""},
		{"unknown escape", []byte(`"\x"`), 100, "Syntax"},
		{"short escape", []byte(`"\u12"`), 100, "Syntax"},
		{"unterminated", []byte(`"abc`), 100, "Syntax"},
		{"single quote", []byte(`'a'`), 100, "Syntax"},
		{"true caps", []byte(`True`), 100, "Syntax"},
		{"trailing comma", []byte(`[1,]`), 100, "Syntax"},
		{"plus", []byte(`+1`), 100, "Syntax"},
		{"minus only", []byte(`-`), 100, "Syntax"},
		{"name not string", []byte(`{a:1}`), 100, "Syntax"},
		{"comment", []byte(`{} // c`), 100, "Trailing text"},
	}
	for _, c := range cases {
		var err error
		blindNoPanic(t, c.name, func() { _, err = jcs.Parse(c.in, c.max) })
		if c.reason == "" {
			if err != nil {
				t.Errorf("%s: %v", c.name, err)
			}
			continue
		}
		if !fault.Is(err, jcs.ErrMalformed) || !strings.Contains(err.Error(), "part=json") || !strings.HasSuffix(err.Error(), "reason="+c.reason) {
			t.Errorf("%s: got %v, want reason=%s", c.name, err, c.reason)
		}
		_, err = jcs.CanonicalizeArgs(c.in, c.max)
		if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.Contains(err.Error(), "reason="+c.reason) {
			t.Errorf("%s: CanonicalizeArgs got %v", c.name, err)
		}
	}
	// "Too long" is checked before anything else: a document with every other fault reports it.
	_, err := jcs.Parse([]byte("\xef\xbb\xbf{\"a\":1.5,\"a\":\"\xff\"}"), 4)
	blindWant(t, err, jcs.ErrMalformed, "reason=Too long")
}

func TestBlindJCSCanonicalize(t *testing.T) {
	cases := []struct{ in, out string }{
		{` {"b":2,"a":{"y":1,"x":[true,null]}} `, `{"a":{"x":[true,null],"y":1},"b":2}`},
		// RFC 8785 §3.2.3 sorting sample.
		{`{"\u20ac":"Euro Sign","\r":"Carriage Return","\ufb33":"Hebrew Letter Dalet With Dagesh","1":"One","\ud83d\ude00":"Emoji: Grinning Face","\u0080":"Control","\u00f6":"Latin Small Letter O With Diaeresis"}`,
			"{\"\\r\":\"Carriage Return\",\"1\":\"One\",\"\u0080\":\"Control\",\"\u00f6\":\"Latin Small Letter O With Diaeresis\",\"\u20ac\":\"Euro Sign\",\"\U0001F600\":\"Emoji: Grinning Face\",\"\ufb33\":\"Hebrew Letter Dalet With Dagesh\"}"},
		// RFC 8785 §3.2.2 string sample.
		{`{"string":"\u20ac$\u000F\u000aA'\u0042\u0022\u005c\\\"\/"}`, "{\"string\":\"\u20ac$\\u000f\\nA'B\\\"\\\\\\\\\\\"/\"}"},
		{`"\b\f\n\r\t"`, `"\b\f\n\r\t"`},
		{`"\u0001\u001F\u007f"`, "\"\\u0001\\u001f\x7f\""},
		{`"\u00e9\u00E9é"`, `"ééé"`},
		{`[ 1 , -2 , 0 ]`, `[1,-2,0]`},
		{`{"a":[]," ":{}}`, `{" ":{},"a":[]}`},
		{`{"aa":1,"a":2,"c":3,"B":4}`, `{"B":4,"a":2,"aa":1,"c":3}`},
		{`"/"`, `"/"`},
		{`"<>&"`, `"<>&"`},
		{"\"\u2028\u2029\"", "\"\u2028\u2029\""},
	}
	for _, c := range cases {
		out, err := jcs.Canonicalize([]byte(c.in), 1<<16)
		if err != nil {
			t.Errorf("%s: %v", c.in, err)
			continue
		}
		if string(out) != c.out {
			t.Errorf("%s:\n got %s\nwant %s", c.in, out, c.out)
		}
		again, err := jcs.Canonicalize(out, 1<<16)
		if err != nil || !bytes.Equal(again, out) {
			t.Errorf("not idempotent: %s", out)
		}
	}
	// The case-colliding refusal reaches Canonicalize too.
	_, err := jcs.Canonicalize([]byte(`{"a":1,"A":1}`), 100)
	blindWant(t, err, jcs.ErrMalformed, "part=json", "reason=Case-colliding name")
}

func TestBlindJCSValue(t *testing.T) {
	v, err := jcs.Parse([]byte(`{"s":"a\u00e9\ud83d\ude00","n":-42,"b":true,"z":null,"arr":[1,"x"],"o":{"k":1}}`), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	if v.Kind() != jcs.KindObject || len(v.Members()) != 6 || v.Members()[0].Name != "s" {
		t.Fatalf("members %+v", v.Members())
	}
	s, ok := v.Lookup("s")
	if !ok || s.Kind() != jcs.KindString || s.String() != "aé\U0001F600" {
		t.Fatalf("s %q", s.String())
	}
	n, _ := v.Lookup("n")
	if n.Kind() != jcs.KindInteger || n.Int() != -42 || n.String() != "" || n.Bool() {
		t.Fatal("n")
	}
	b, _ := v.Lookup("b")
	if b.Kind() != jcs.KindBool || !b.Bool() || b.Int() != 0 {
		t.Fatal("b")
	}
	z, _ := v.Lookup("z")
	if z.Kind() != jcs.KindNull {
		t.Fatal("z")
	}
	arr, _ := v.Lookup("arr")
	if arr.Kind() != jcs.KindArray || len(arr.Items()) != 2 || arr.Items()[1].String() != "x" {
		t.Fatal("arr")
	}
	if _, ok := v.Lookup("S"); ok {
		t.Fatal("Lookup is exact")
	}
	if _, ok := v.Lookup("missing"); ok {
		t.Fatal("missing found")
	}
	var zero jcs.Value
	if zero.Kind() != 0 || zero.Members() != nil && len(zero.Members()) != 0 {
		t.Fatal("zero value")
	}
	big, _ := jcs.Parse([]byte(`9007199254740991`), 100)
	if big.Int() != 9007199254740991 {
		t.Fatal("max int")
	}
}

func TestBlindJCSDecode(t *testing.T) {
	var dst struct {
		ContactID string `json:"contactId"`
		Amount    int64  `json:"amount"`
		Any       any    `json:"any"`
	}
	if err := jcs.Decode([]byte(`{"contactId":"c_1","amount":9007199254740991,"any":5}`), 1<<10, &dst); err != nil {
		t.Fatal(err)
	}
	if dst.Amount != 9007199254740991 || dst.ContactID != "c_1" {
		t.Fatalf("%+v", dst)
	}
	if _, ok := dst.Any.(interface{ Int64() (int64, error) }); !ok {
		t.Fatalf("UseNumber not set: %T", dst.Any)
	}
	cases := []struct {
		name, in, reason string
	}{
		{"unknown field", `{"contactId":"c_1","other":1}`, "Not decodable"},
		{"wrong type", `{"amount":"1"}`, "Not decodable"},
		{"duplicate", `{"amount":1,"amount":2}`, "Duplicate name"},
		{"case colliding", `{"amount":1,"Amount":2}`, "Case-colliding name"},
		{"float", `{"amount":1.5}`, "Not an integer"},
		{"invalid utf8", "{\"contactId\":\"\xff\"}", "Invalid UTF-8"},
	}
	for _, c := range cases {
		var d2 struct {
			ContactID string `json:"contactId"`
			Amount    int64  `json:"amount"`
		}
		err := jcs.Decode([]byte(c.in), 1<<10, &d2)
		if !fault.Is(err, jcs.ErrInvalidArgs) || !strings.Contains(err.Error(), "reason="+c.reason) {
			t.Errorf("%s: got %v, want ErrInvalidArgs reason=%s", c.name, err, c.reason)
		}
		if err != nil && (strings.Contains(err.Error(), "c_1") || strings.Contains(err.Error(), "json:")) {
			t.Errorf("%s: quotes the document or encoding/json: %v", c.name, err)
		}
	}
	var notPtr struct{}
	err := jcs.Decode([]byte(`{}`), 10, notPtr)
	blindWant(t, err, approvals.ErrInvalidCall)
	var nilPtr *struct{}
	err = jcs.Decode([]byte(`{}`), 10, nilPtr)
	blindWant(t, err, approvals.ErrInvalidCall)
	err = jcs.Decode([]byte(`{}`), 10, nil)
	blindWant(t, err, approvals.ErrInvalidCall)
	// Too long for Decode is the caller's arguments: ErrInvalidArgs.
	var d3 struct{}
	err = jcs.Decode([]byte(`{}`), 1, &d3)
	blindWant(t, err, approvals.ErrInvalidArgs, "reason=Too long")
}

// ============================ helpers: DER ============================

func blindParseDER(t testing.TB, sig []byte) (*big.Int, *big.Int) {
	t.Helper()
	// SEQUENCE { INTEGER r, INTEGER s } with short lengths (P-256 signatures fit).
	if len(sig) < 8 || sig[0] != 0x30 || sig[2] != 0x02 {
		t.Fatalf("not DER: %x", sig)
	}
	rl := int(sig[3])
	r := sig[4 : 4+rl]
	if sig[4+rl] != 0x02 {
		t.Fatalf("not DER: %x", sig)
	}
	sl := int(sig[5+rl])
	s := sig[6+rl : 6+rl+sl]
	return new(big.Int).SetBytes(r), new(big.Int).SetBytes(s)
}

func blindDER(r, s []byte) []byte {
	enc := func(x []byte) []byte {
		x = bytes.TrimLeft(x, "\x00")
		if len(x) == 0 || x[0]&0x80 != 0 {
			x = append([]byte{0}, x...)
		}
		return append([]byte{0x02, byte(len(x))}, x...)
	}
	body := append(enc(r), enc(s)...)
	return append([]byte{0x30, byte(len(body))}, body...)
}
