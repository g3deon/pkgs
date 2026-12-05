package approvals_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
)

// These benchmarks measure the package's own public API on its hot paths: Verify of a valid receipt
// (one P-256 verification dominates), the canonical form of 4 KiB of arguments, and Manifest.Next with
// two signatures over 50 keys. The signing helpers below are the benchmark's own: the units module's
// are internal to it, and the package under test never signs.
const (
	rpID   = "bench.example"
	origin = "https://bench.example"
)

// Results go to package-level variables so the compiler cannot drop the calls.
var (
	sinkApproval approvals.Approval
	sinkBytes    []byte
	sinkManifest *approvals.Manifest
	sinkError    error
)

// testKey returns a P-256 key from a constant scalar derived from i: test keys, never use elsewhere.
func testKey(b testing.TB, i int) *ecdsa.PrivateKey {
	b.Helper()
	scalar := sha256.Sum256([]byte("approvals bench test key " + strconv.Itoa(i)))
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), scalar[:])
	if err != nil {
		b.Fatal(err)
	}
	return key
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func canonical(b testing.TB, v any) []byte {
	b.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		b.Fatal(err)
	}
	out, err := jcs.Canonicalize(raw, 1<<20)
	if err != nil {
		b.Fatal(err)
	}
	return out
}

// assertion is what a passkey returns: UP and UV set, the counter 1, signed over challenge.
func assertion(b testing.TB, key *ecdsa.PrivateKey, challenge []byte) map[string]string {
	b.Helper()
	rp := sha256.Sum256([]byte(rpID))
	ad := append(rp[:], 0x05)
	ad = binary.BigEndian.AppendUint32(ad, 1)
	cd := []byte(`{"type":"webauthn.get","challenge":"` + b64(challenge) + `","origin":"` + origin + `","crossOrigin":false}`)
	ch := sha256.Sum256(cd)
	digest := sha256.Sum256(append(append([]byte{}, ad...), ch[:]...))
	sig, err := ecdsa.SignASN1(nil, key, digest[:])
	if err != nil {
		b.Fatal(err)
	}
	return map[string]string{"authenticatorData": b64(ad), "clientDataJSON": b64(cd), "signature": b64(sig)}
}

func tagged(tag string, body []byte) []byte {
	sum := sha256.Sum256(append([]byte(tag+"\x00"), body...))
	return sum[:]
}

func keyEntry(b testing.TB, id string, key *ecdsa.PrivateKey, uses ...string) map[string]any {
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		b.Fatal(err)
	}
	return map[string]any{"alg": "ES256", "id": id, "publicKey": b64(pub), "status": "active", "uses": uses}
}

// manifestKeys is 2 administrators and 48 approvers: 50 keys.
func manifestKeys(b testing.TB) []map[string]any {
	keys := []map[string]any{keyEntry(b, "k_a1", testKey(b, 0), "admin"), keyEntry(b, "k_a2", testKey(b, 1), "admin")}
	for i := 2; i < 50; i++ {
		keys = append(keys, keyEntry(b, "k_p"+strconv.Itoa(i), testKey(b, i), "approve"))
	}
	return keys
}

func envelope(b testing.TB, body []byte) []byte {
	challenge := tagged("g3deon.approvals.v1.manifest", body)
	sigs := []map[string]any{
		{"keyId": "k_a1", "webauthn": assertion(b, testKey(b, 0), challenge)},
		{"keyId": "k_a2", "webauthn": assertion(b, testKey(b, 1), challenge)},
	}
	raw, err := json.Marshal(map[string]any{"body": b64(body), "signatures": sigs})
	if err != nil {
		b.Fatal(err)
	}
	return raw
}

func manifestBody(version int, previous []byte, keys []map[string]any) map[string]any {
	d := map[string]any{"deployment": "bench-prod", "issuedAt": 1764613480, "keys": keys, "threshold": 2, "type": "g3deon.approvals.manifest", "version": version}
	if previous != nil {
		d["previous"] = b64(previous)
	}
	return d
}

// setup returns a verifier, its genesis manifest, and a verified-ready receipt.
func setup(b testing.TB) (v *approvals.Verifier, m *approvals.Manifest, v2 []byte, receipt []byte, want approvals.Expected, now time.Time) {
	b.Helper()
	keys := manifestKeys(b)
	genesis := canonical(b, manifestBody(1, nil, keys))
	pin := tagged("g3deon.approvals.v1.manifest-body", genesis)
	v, err := approvals.NewVerifier(approvals.Config{
		Deployment: "bench-prod", RPID: rpID, Origins: []string{origin}, GenesisDigest: b64(pin),
	})
	if err != nil {
		b.Fatal(err)
	}
	if m, err = v.OpenGenesis(envelope(b, genesis)); err != nil {
		b.Fatal(err)
	}
	// Version 2 revokes one approver, which every key of version 1 survives.
	keys2 := append([]map[string]any{}, keys...)
	revoked := map[string]any{}
	for k, val := range keys2[49] {
		revoked[k] = val
	}
	revoked["status"] = "revoked"
	keys2[49] = revoked
	v2 = envelope(b, canonical(b, manifestBody(2, pin, keys2)))

	args := []byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`)
	argsHash, err := approvals.ArgsHash(args)
	if err != nil {
		b.Fatal(err)
	}
	evidence := approvals.EvidenceHash([]byte("evidence"))
	issued := time.Unix(1764699880, 0)
	stmt := approvals.Statement{
		Suite: approvals.SuiteWebAuthnES256, Deployment: "bench-prod", Host: "host_01", Proposal: "p_1",
		Capability: "crm.contacts.update", ArgsHash: argsHash, EvidenceHash: evidence, JobVersion: "7",
		Nonce: []byte("0123456789abcdef"), IssuedAt: issued, ExpiresAt: issued.Add(2 * time.Minute),
	}
	statement, err := stmt.Bytes()
	if err != nil {
		b.Fatal(err)
	}
	challenge, err := stmt.Challenge()
	if err != nil {
		b.Fatal(err)
	}
	receipt, err = json.Marshal(map[string]any{
		"statement": json.RawMessage(statement), "keyId": "k_p2", "webauthn": assertion(b, testKey(b, 2), challenge),
	})
	if err != nil {
		b.Fatal(err)
	}
	want = approvals.Expected{
		Host: "host_01", Proposal: "p_1", Capability: "crm.contacts.update", Args: args, Evidence: []byte("evidence"), JobVersion: "7",
	}
	return v, m, v2, receipt, want, issued.Add(10 * time.Second)
}

func BenchmarkVerify(b *testing.B) {
	v, m, _, receipt, want, now := setup(b)
	b.ReportAllocs()
	for b.Loop() {
		sinkApproval, sinkError = v.Verify(receipt, want, m, now)
		if sinkError != nil {
			b.Fatal(sinkError)
		}
	}
}

func BenchmarkCanonicalize4KiB(b *testing.B) {
	// Arguments of about 4 KiB: thirty-two members out of order, each an object with text, an integer
	// and a list, so sorting, escaping and nesting all run.
	var sb strings.Builder
	sb.WriteString("{")
	for i := 31; i >= 0; i-- {
		if i != 31 {
			sb.WriteString(",")
		}
		n := strconv.Itoa(i)
		sb.WriteString(`"field` + n + `":{"name":"value ` + n + ` with \"quotes\" and tab\t","amountMinor":1` + n + `,"tags":["a","b","c"],"ok":true}`)
	}
	sb.WriteString("}")
	doc := []byte(sb.String())
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		sinkBytes, sinkError = jcs.Canonicalize(doc, 1<<20)
		if sinkError != nil {
			b.Fatal(sinkError)
		}
	}
}

func BenchmarkNext(b *testing.B) {
	v, m, v2, _, _, _ := setup(b)
	b.ReportAllocs()
	for b.Loop() {
		sinkManifest, sinkError = m.Next(v, v2)
		if sinkError != nil {
			b.Fatal(sinkError)
		}
	}
}
