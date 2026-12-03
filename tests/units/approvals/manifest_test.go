package approvals_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

type (
	doc    = fixture.Doc
	signer = fixture.Signer
)

var newKey = authn.Key(8) // test key, never use elsewhere: a key added by a later manifest

var (
	sign12 = []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: adm2}}
	sign23 = []signer{{ID: "k_a2", Key: adm2}, {ID: "k_a3", Key: adm3}}
)

// wantManifest checks ErrManifest, its reason and its version pair (0: none, the version was not read).
func wantManifest(t *testing.T, err error, reason string, version uint64) {
	t.Helper()
	if !fault.Is(err, approvals.ErrManifest) {
		t.Fatalf("error = %v, want ErrManifest reason=%s", err, reason)
	}
	want := " reason=" + reason
	if version != 0 {
		want += " version=" + strconv.FormatUint(version, 10)
	}
	if !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

func digestOf(body []byte) string {
	d := fixture.BodyDigest(body)
	return b64(d[:])
}

// openWith pins the digest of body and opens it as the genesis.
func openWith(t testing.TB, body []byte, signers ...signer) (*approvals.Verifier, *approvals.Manifest, error) {
	t.Helper()
	v, err := approvals.NewVerifier(approvals.Config{
		Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(body),
	})
	if err != nil {
		t.Fatalf("NewVerifier error = %v", err)
	}
	m, err := v.OpenGenesis(fixture.Envelope(body, signers...))
	return v, m, err
}

// genesisBodyWith is a version 1 body of the given keys and threshold.
func genesisBodyWith(threshold int, keys ...doc) []byte {
	return fixture.Canonical(fixture.BodyDoc(deployment, 1, "", threshold, keys...))
}

// nextBody is the body of a manifest after m's: the given version, naming m's digest.
func nextBody(m *approvals.Manifest, version, threshold int, keys ...doc) []byte {
	d := m.Digest()
	return fixture.Canonical(fixture.BodyDoc(deployment, version, b64(d[:]), threshold, keys...))
}

func with(keys []doc, extra ...doc) []doc { return append(append([]doc{}, keys...), extra...) }

// mapKeys returns keys with the entry of id replaced by f(entry).
func mapKeys(keys []doc, id string, f func(doc) doc) []doc {
	out := make([]doc, 0, len(keys))
	for _, k := range keys {
		if k["id"] == id {
			if k = f(cloneDoc(k)); k == nil {
				continue // removed
			}
		}
		out = append(out, k)
	}
	return out
}

func cloneDoc(d doc) doc {
	out := make(doc, len(d))
	for k, v := range d {
		out[k] = v
	}
	return out
}

func TestOpenGenesis_Valid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	if w.m.Version() != 1 {
		t.Errorf("Version = %d, want 1", w.m.Version())
	}
	if want := fixture.BodyDigest(w.body); w.m.Digest() != want {
		t.Errorf("Digest = %x, want %x", w.m.Digest(), want)
	}
	// Any two of the three administrators, or more.
	for name, signers := range map[string][]signer{
		"a2 and a3":                 sign23,
		"all four admin keys":       {{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: adm2}, {ID: "k_a3", Key: adm3}, {ID: "k_both", Key: bothKey}},
		"a key with both uses":      {{ID: "k_a1", Key: adm1}, {ID: "k_both", Key: bothKey}},
		"exactly the threshold (2)": sign12,
	} {
		if _, _, err := openWith(t, w.body, signers...); err != nil {
			t.Errorf("%s: OpenGenesis error = %v, want accepted", name, err)
		}
	}
}

func TestOpenGenesis_Refusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	keys := genesisKeys()
	tests := []struct {
		name       string
		body       []byte
		signers    []signer
		wantReason string
	}{
		{"one signature under a threshold of 2", w.body, sign12[:1], "Below threshold"},
		{"a signature by an approve-only key", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_p1", Key: appr1}}, "Signer not admin"},
		{"a signature by a key not listed", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_host", Key: hostCred}}, "Signer not admin"},
		{"a signature by a revoked approver", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_old", Key: oldKey}}, "Signer not admin"},
		{"a valid signer under the wrong ID", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: adm3}}, "Invalid signature"},
		{"two admins, one of them with another key's signature", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a3", Key: hostCred}}, "Invalid signature"},
		{"the same signer twice", w.body, []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a1", Key: adm1}}, "Duplicate signer"},
		{"no signatures", w.body, nil, "Invalid signatures"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, m, err := openWith(t, tt.body, tt.signers...)
			wantManifest(t, err, tt.wantReason, versionPair(tt.wantReason))
			if m != nil {
				t.Errorf("OpenGenesis = %v, want nil with the error", m)
			}
		})
	}

	t.Run("a digest other than the pinned one", func(t *testing.T) {
		t.Parallel()
		other := genesisBodyWith(2, keys[:4]...) // a different body
		v, err := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = v.OpenGenesis(fixture.Envelope(other, sign12...))
		wantManifest(t, err, "Genesis digest mismatch", 0)
	})
	t.Run("version 2 is not a genesis", func(t *testing.T) {
		t.Parallel()
		body := fixture.Canonical(fixture.BodyDoc(deployment, 2, "", 2, keys...))
		_, _, err := openWith(t, body, sign12...)
		wantManifest(t, err, "Not genesis", 2)
	})
	t.Run("a genesis with a previous", func(t *testing.T) {
		t.Parallel()
		body := fixture.Canonical(fixture.BodyDoc(deployment, 1, b64(make([]byte, 32)), 2, keys...))
		_, _, err := openWith(t, body, sign12...)
		wantManifest(t, err, "Previous not allowed", 1)
	})
	t.Run("the pin is checked before the signatures", func(t *testing.T) {
		t.Parallel()
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: b64(make([]byte, 32)),
		})
		_, err := v.OpenGenesis(fixture.Envelope(w.body, sign12[:1]...))
		wantManifest(t, err, "Genesis digest mismatch", 0)
	})
	t.Run("a signature without user verification", func(t *testing.T) {
		t.Parallel()
		sigs := make([]doc, 0, 2)
		for _, s := range sign12 {
			ad := authn.AuthData(fixture.RPID, authn.UP, 1) // UV off
			cd := authn.ClientData("webauthn.get", fixture.ManifestChallenge(w.body), fixture.Origin, "")
			sigs = append(sigs, fixture.SignatureDoc(s.ID, assertWith(s.Key, ad, cd)))
		}
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		_, err := v.OpenGenesis(fixture.EnvelopeOf(w.body, sigs...))
		wantManifest(t, err, "Invalid signature", 1)
	})
	t.Run("signatures over another body", func(t *testing.T) {
		t.Parallel()
		sigs := make([]doc, 0, 2)
		for _, s := range sign12 {
			sigs = append(sigs, fixture.SignatureDoc(s.ID, fixture.Assert(s.Key, fixture.ManifestChallenge([]byte("another body")))))
		}
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		_, err := v.OpenGenesis(fixture.EnvelopeOf(w.body, sigs...))
		wantManifest(t, err, "Invalid signature", 1)
	})
	t.Run("an approval challenge is not a manifest challenge", func(t *testing.T) {
		t.Parallel()
		// Domain separation: signing SHA-256(approval tag || body) does not sign the body as a manifest.
		sigs := make([]doc, 0, 2)
		for _, s := range sign12 {
			sigs = append(sigs, fixture.SignatureDoc(s.ID, fixture.Assert(s.Key, fixture.StatementChallenge(w.body))))
		}
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		_, err := v.OpenGenesis(fixture.EnvelopeOf(w.body, sigs...))
		wantManifest(t, err, "Invalid signature", 1)
	})
	t.Run("a signature on another origin or RP ID", func(t *testing.T) {
		t.Parallel()
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		ch := fixture.ManifestChallenge(w.body)
		for name, mk := range map[string]func(*ecdsa.PrivateKey) webauthn.Assertion{
			"origin": func(k *ecdsa.PrivateKey) webauthn.Assertion {
				return authn.Standard(k, fixture.RPID, "https://evil.example", ch, authn.UP|authn.UV, 1)
			},
			"RP ID": func(k *ecdsa.PrivateKey) webauthn.Assertion {
				return authn.Standard(k, "evil.example", fixture.Origin, ch, authn.UP|authn.UV, 1)
			},
		} {
			sigs := []doc{fixture.SignatureDoc("k_a1", mk(adm1)), fixture.SignatureDoc("k_a2", mk(adm2))}
			_, err := v.OpenGenesis(fixture.EnvelopeOf(w.body, sigs...))
			wantManifest(t, err, "Invalid signature", 1)
			_ = name
		}
	})
	t.Run("17 signatures", func(t *testing.T) {
		t.Parallel()
		sigs := make([]doc, 0, 17)
		for i := 0; i < 17; i++ {
			sigs = append(sigs, fixture.SignatureDoc("k_s"+strconv.Itoa(i), fixture.Assert(adm1, fixture.ManifestChallenge(w.body))))
		}
		v, _ := approvals.NewVerifier(approvals.Config{
			Deployment: deployment, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(w.body),
		})
		_, err := v.OpenGenesis(fixture.EnvelopeOf(w.body, sigs...))
		wantManifest(t, err, "Invalid signatures", 0)
	})
	t.Run("a signature by a revoked admin", func(t *testing.T) {
		t.Parallel()
		oldAdmin := authn.Key(9)
		body := genesisBodyWith(2, with(genesisKeys(), fixture.KeyEntry("k_adm_old", oldAdmin, "revoked", "admin"))...)
		_, _, err := openWith(t, body, signer{ID: "k_a1", Key: adm1}, signer{ID: "k_adm_old", Key: oldAdmin})
		wantManifest(t, err, "Signer not admin", 1)
	})
	t.Run("a nil verifier", func(t *testing.T) {
		t.Parallel()
		var v *approvals.Verifier
		if _, err := v.OpenGenesis(fixture.Envelope(w.body, sign12...)); !fault.Is(err, approvals.ErrInvalidCall) {
			t.Errorf("error = %v, want ErrInvalidCall", err)
		}
	})
}

// versionPair is the version the refusal names: the body was read for every reason but the envelope's.
func versionPair(reason string) uint64 {
	switch reason {
	case "Invalid signatures", "Duplicate signer", "Invalid signature encoding", "Invalid body encoding",
		"Malformed body", "Body not canonical", "Too long", "Malformed JSON", "Not an object", "Missing member", "Unknown member":
		return 0
	}
	return 1
}

func TestManifest_BodyRules(t *testing.T) {
	t.Parallel()
	keys := genesisKeys()
	tests := []struct {
		name       string
		body       doc
		wantReason string
		wantVer    uint64
	}{
		{"wrong type", doc{"deployment": deployment, "keys": keys, "threshold": 2, "type": "g3deon.approvals.approval", "version": 1}, "Wrong type", 1},
		{"no type", doc{"deployment": deployment, "keys": keys, "threshold": 2, "version": 1}, "Missing member", 0},
		{"another deployment", fixture.BodyDoc("mejia-test", 1, "", 2, keys...), "Wrong deployment", 1},
		{"version 0", fixture.BodyDoc(deployment, 0, "", 2, keys...), "Invalid version", 0},
		{"negative version", fixture.BodyDoc(deployment, -1, "", 2, keys...), "Invalid version", 0},
		{"version as a string", doc{"deployment": deployment, "keys": keys, "threshold": 2, "type": "g3deon.approvals.manifest", "version": "1"}, "Invalid version", 0},
		{"threshold 1", fixture.BodyDoc(deployment, 1, "", 1, keys...), "Invalid threshold", 1},
		{"threshold 0", fixture.BodyDoc(deployment, 1, "", 0, keys...), "Invalid threshold", 1},
		{"threshold as a string", doc{"deployment": deployment, "keys": keys, "threshold": "2", "type": "g3deon.approvals.manifest", "version": 1}, "Invalid threshold", 1},
		{"threshold above the active admins", fixture.BodyDoc(deployment, 1, "", 5, keys...), "Threshold above admins", 1},
		{"threshold counting a revoked admin", fixture.BodyDoc(deployment, 1, "", 4, with(keys[:3], fixture.KeyEntry("k_x", hostCred, "revoked", "admin"))...), "Threshold above admins", 1},
		{"no keys", fixture.BodyDoc(deployment, 1, "", 2), "Invalid keys", 1},
		{"keys not an array", doc{"deployment": deployment, "keys": "x", "threshold": 2, "type": "g3deon.approvals.manifest", "version": 1}, "Invalid keys", 1},
		{"an unknown body member", doc{"deployment": deployment, "keys": keys, "threshold": 2, "type": "g3deon.approvals.manifest", "version": 1, "roles": []any{}}, "Unknown member", 0},
		{"no deployment", doc{"keys": keys, "threshold": 2, "type": "g3deon.approvals.manifest", "version": 1}, "Missing member", 0},
		{"previous of 31 bytes", fixture.BodyDoc(deployment, 1, b64(make([]byte, 31)), 2, keys...), "Invalid previous", 1},
		{"previous with padding", fixture.BodyDoc(deployment, 1, b64(make([]byte, 32))+"=", 2, keys...), "Invalid previous", 1},
		{"duplicate key ID", fixture.BodyDoc(deployment, 1, "", 2, with(keys, fixture.KeyEntry("k_a1", hostCred, "active", "approve"))...), "Duplicate key ID", 1},
		{"duplicate public key", fixture.BodyDoc(deployment, 1, "", 2, with(keys, fixture.KeyEntry("k_dup", adm1, "active", "approve"))...), "Duplicate public key", 1},
		{"a key ID with a space", fixture.BodyDoc(deployment, 1, "", 2, with(keys, fixture.KeyEntry("k x", hostCred, "active", "approve"))...), "Invalid key ID", 1},
		{"an empty key ID", fixture.BodyDoc(deployment, 1, "", 2, with(keys, fixture.KeyEntry("", hostCred, "active", "approve"))...), "Invalid key ID", 1},
		{"another algorithm", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["alg"] = "ES384"; return d })...), "Invalid algorithm", 1},
		{"lowercase algorithm", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["alg"] = "es256"; return d })...), "Invalid algorithm", 1},
		{"a public key of 33 bytes", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["publicKey"] = b64(make([]byte, 33)); return d })...), "Invalid public key", 1},
		{"a point not on the curve", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc {
			p := make([]byte, 65)
			p[0] = 4
			for i := 1; i < 65; i++ {
				p[i] = 1
			}
			d["publicKey"] = b64(p)
			return d
		})...), "Invalid public key", 1},
		{"the point at infinity", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["publicKey"] = b64(make([]byte, 65)); return d })...), "Invalid public key", 1},
		{"a compressed point padded to 65 bytes", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc {
			p := authn.PublicKey(appr1)
			p[0] = 2
			d["publicKey"] = b64(p)
			return d
		})...), "Invalid public key", 1},
		{"a public key with padding", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["publicKey"] = b64(authn.PublicKey(appr1)) + "="; return d })...), "Invalid public key", 1},
		{"another status", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["status"] = "suspended"; return d })...), "Invalid status", 1},
		{"no uses", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = []string{}; return d })...), "Invalid uses", 1},
		{"an unknown use", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = []string{"sign"}; return d })...), "Invalid uses", 1},
		{"a repeated admin use", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = []string{"admin", "admin"}; return d })...), "Invalid uses", 1},
		{"a repeated use", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = []string{"approve", "approve"}; return d })...), "Invalid uses", 1},
		{"three uses", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = []string{"approve", "admin", "admin"}; return d })...), "Invalid uses", 1},
		{"uses as a string", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["uses"] = "approve"; return d })...), "Invalid uses", 1},
		{"a key with an unknown member", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { d["name"] = "Ana"; return d })...), "Unknown member", 1},
		{"a key missing a member", fixture.BodyDoc(deployment, 1, "", 2, mapKeys(keys, "k_p1", func(d doc) doc { delete(d, "status"); return d })...), "Missing member", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := fixture.Canonical(tt.body)
			_, m, err := openWith(t, body, sign12...)
			wantManifest(t, err, tt.wantReason, tt.wantVer)
			if m != nil {
				t.Errorf("OpenGenesis = %v, want nil", m)
			}
		})
	}
}

func TestManifest_BodyMustBeCanonical(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	spaced := []byte(strings.Replace(string(w.body), `"deployment":`, ` "deployment" : `, 1))
	reordered := fixture.Canonical(fixture.BodyDoc(deployment, 1, "", 2, genesisKeys()...))
	// Same members, member order changed by hand: version first.
	reordered = []byte(strings.Replace(string(reordered), `,"version":1}`, `}`, 1))
	reordered = []byte(strings.Replace(string(reordered), `{"deployment"`, `{"version":1,"deployment"`, 1))
	tests := []struct {
		name string
		body []byte
	}{
		{"extra whitespace", spaced},
		{"members out of order", reordered},
		{"an escaped letter", []byte(strings.Replace(string(w.body), `"keys"`, u(`"k~u0065ys"`), 1))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if string(tt.body) == string(w.body) {
				t.Fatal("the variant equals the canonical body")
			}
			_, _, err := openWith(t, tt.body, sign12...)
			wantManifest(t, err, "Body not canonical", 0)
		})
	}
	t.Run("a body that is not JSON", func(t *testing.T) {
		t.Parallel()
		_, _, err := openWith(t, []byte("not json"), sign12...)
		wantManifest(t, err, "Malformed body", 0)
	})
	t.Run("a body with a duplicate member", func(t *testing.T) {
		t.Parallel()
		_, _, err := openWith(t, []byte(`{"a":1,"a":2}`), sign12...)
		wantManifest(t, err, "Malformed body", 0)
	})
	t.Run("a body with a fraction", func(t *testing.T) {
		t.Parallel()
		body := strings.Replace(string(w.body), `"threshold":2`, `"threshold":2.0`, 1)
		_, _, err := openWith(t, []byte(body), sign12...)
		wantManifest(t, err, "Malformed body", 0)
	})
}

func TestManifest_EnvelopeRules(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	v, err := approvals.NewVerifier(w.cfg)
	if err != nil {
		t.Fatal(err)
	}
	valid := string(fixture.Envelope(w.body, sign12...))
	tests := []struct {
		name       string
		give       string
		wantReason string
	}{
		{"empty", "", "Malformed JSON"},
		{"not JSON", "manifest", "Malformed JSON"},
		{"an array", "[]", "Not an object"},
		{"no body", `{"signatures":[]}`, "Missing member"},
		{"no signatures member", `{"body":"e30"}`, "Missing member"},
		{"an unknown member", strings.Replace(valid, `{"body"`, `{"version":1,"body"`, 1), "Unknown member"},
		{"signatures not an array", `{"body":"e30","signatures":"x"}`, "Invalid signatures"},
		{"signatures empty", `{"body":"e30","signatures":[]}`, "Invalid signatures"},
		{"a signature that is not an object", `{"body":"e30","signatures":[1]}`, "Not an object"},
		{"a signature with an unknown member", strings.Replace(valid, `"keyId"`, `"extra":1,"keyId"`, 1), "Unknown member"},
		{"a signature without a key ID", strings.Replace(valid, `"keyId":"k_a1",`, "", 1), "Missing member"},
		{"a signature key ID with a space", strings.Replace(valid, `"k_a1"`, `"k a1"`, 1), "Invalid signature encoding"},
		{"a signature with bad base64url", strings.Replace(valid, `"signature":"`, `"signature":"!`, 1), "Invalid signature encoding"},
		{"a signature of the wrong length", strings.Replace(valid, `"signature":"`, `"signature":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA`, 1), "Invalid signature encoding"},
		{"a body that is not base64url", `{"body":"!!","signatures":` + valid[strings.Index(valid, `"signatures":`)+len(`"signatures":`):], "Invalid body encoding"},
		{"a body with padding", strings.Replace(valid, `"body":"`, `"body":"=`, 1), "Invalid body encoding"},
		{"a body that is not a string", `{"body":7,"signatures":` + valid[strings.Index(valid, `"signatures":`)+len(`"signatures":`):], "Invalid body encoding"},
		{"an empty body", `{"body":"","signatures":` + valid[strings.Index(valid, `"signatures":`)+len(`"signatures":`):], "Invalid body encoding"},
		{"a duplicate member", strings.Replace(valid, `{"body"`, `{"body":"e30","body"`, 1), "Malformed JSON"},
		{"over 512 KiB", valid + strings.Repeat(" ", 512<<10), "Too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := v.OpenGenesis([]byte(tt.give))
			wantManifest(t, err, tt.wantReason, 0)
		})
	}
	t.Run("exactly 512 KiB of envelope is read", func(t *testing.T) {
		t.Parallel()
		pad := strings.Repeat(" ", 512<<10-len(valid))
		if _, err := v.OpenGenesis([]byte(valid + pad)); err != nil {
			t.Errorf("error = %v, want accepted", err)
		}
	})
}

func TestManifest_KeyCountLimit(t *testing.T) {
	t.Parallel()
	mk := func(n int) []doc {
		keys := []doc{fixture.KeyEntry("k_a1", adm1, "active", "admin"), fixture.KeyEntry("k_a2", adm2, "active", "admin")}
		for i := len(keys); i < n; i++ {
			k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, fixture.KeyEntry("k_"+strconv.Itoa(i), k, "revoked", "approve"))
		}
		return keys
	}
	if _, _, err := openWith(t, genesisBodyWith(2, mk(1024)...), sign12...); err != nil {
		t.Errorf("1024 keys error = %v, want accepted", err)
	}
	_, _, err := openWith(t, genesisBodyWith(2, mk(1025)...), sign12...)
	wantManifest(t, err, "Invalid keys", 1)
}

// nextWorld is a world and a version 2 that adds approver k_p3 and revokes k_p2.
func (w *world) v2Keys() []doc {
	keys := mapKeys(genesisKeys(), "k_p2", func(d doc) doc { d["status"] = "revoked"; return d })
	return with(keys, fixture.KeyEntry("k_p3", newKey, "active", "approve"))
}

func TestNext_Valid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body2 := nextBody(w.m, 2, 2, w.v2Keys()...)
	m2, err := w.m.Next(w.v, fixture.Envelope(body2, sign12...))
	if err != nil {
		t.Fatalf("Next error = %v", err)
	}
	if m2.Version() != 2 || m2.Digest() != fixture.BodyDigest(body2) {
		t.Errorf("Version, Digest = %d, %x", m2.Version(), m2.Digest())
	}
	if w.m.Version() != 1 {
		t.Error("Next changed the manifest it was called on")
	}
	// The new manifest trusts the new key and distrusts the revoked one; the old one is unchanged.
	stmt := w.stmtDoc(t)
	if _, err := w.v.Verify(receiptFor(stmt, "k_p2", appr2), w.want(), w.m, w.now); err != nil {
		t.Errorf("k_p2 under v1 error = %v, want accepted", err)
	}
	_, err = w.v.Verify(receiptFor(stmt, "k_p2", appr2), w.want(), m2, w.now)
	wantKeyFault(t, err, approvals.ErrKeyRevoked, "k_p2")
	if _, err := w.v.Verify(receiptFor(stmt, "k_p3", newKey), w.want(), m2, w.now); err != nil {
		t.Errorf("k_p3 under v2 error = %v, want accepted", err)
	}
	_, err = w.v.Verify(receiptFor(stmt, "k_p3", newKey), w.want(), w.m, w.now)
	wantUnknownKey(t, err, "k_p3")

	t.Run("a chain: version 3 on version 2", func(t *testing.T) {
		body3 := nextBody(m2, 3, 2, m2keys(w)...)
		m3, err := m2.Next(w.v, fixture.Envelope(body3, sign23...))
		if err != nil || m3.Version() != 3 {
			t.Errorf("Next = %v, %v, want version 3", m3, err)
		}
	})
	t.Run("versions need not be consecutive", func(t *testing.T) {
		body := nextBody(w.m, 9, 2, w.v2Keys()...)
		m, err := w.m.Next(w.v, fixture.Envelope(body, sign12...))
		if err != nil || m.Version() != 9 {
			t.Errorf("Next = %v, %v, want version 9", m, err)
		}
	})
	t.Run("a key's uses may change: an approver becomes an admin who can sign the next manifest", func(t *testing.T) {
		keys := mapKeys(genesisKeys(), "k_p1", func(d doc) doc { d["uses"] = []string{"approve", "admin"}; return d })
		m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, keys...), sign12...))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 2, keys...), []signer{{ID: "k_p1", Key: appr1}, {ID: "k_a1", Key: adm1}}...)); err != nil {
			t.Errorf("the new admin's signature error = %v, want accepted", err)
		}
	})
	t.Run("the threshold may change, and binds the next manifest", func(t *testing.T) {
		m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 3, genesisKeys()...), sign12...)) // signed under v1's threshold of 2
		if err != nil {
			t.Fatal(err)
		}
		_, err = m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 3, genesisKeys()...), sign12...)) // v2 needs 3
		wantManifest(t, err, "Below threshold", 0)
		three := []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: adm2}, {ID: "k_a3", Key: adm3}}
		if _, err := m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 3, genesisKeys()...), three...)); err != nil {
			t.Errorf("three signatures error = %v, want accepted", err)
		}
	})
}

// m2keys is v2's key list again, for a version 3 that changes nothing.
func m2keys(w *world) []doc { return w.v2Keys() }

func TestNext_Refusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	prev := w.m.Digest()
	tests := []struct {
		name       string
		body       []byte
		signers    []signer
		wantReason string
		wantVer    uint64
	}{
		{"version equal", fixture.Canonical(fixture.BodyDoc(deployment, 1, b64(prev[:]), 2, g...)), sign12, "Version not greater", 1},
		// A version below the head's is TestNext_VersionLower's: from version 1 nothing valid is lower.
		{"the genesis again", w.body, sign12, "Version not greater", 1},
		{"previous wrong", fixture.Canonical(fixture.BodyDoc(deployment, 2, b64(make([]byte, 32)), 2, g...)), sign12, "Previous mismatch", 2},
		{"previous absent", fixture.Canonical(fixture.BodyDoc(deployment, 2, "", 2, g...)), sign12, "Previous mismatch", 2},
		{"previous naming the body's hash without the domain tag", fixture.Canonical(fixture.BodyDoc(deployment, 2, b64(rawSHA256(w.body)), 2, g...)), sign12, "Previous mismatch", 2},

		{"one admin signature under a threshold of 2", nextBody(w.m, 2, 2, g...), sign12[:1], "Below threshold", 0},
		{"a signature by a key added in that same version", nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_new", newKey, "active", "admin"))...),
			[]signer{{ID: "k_a1", Key: adm1}, {ID: "k_new", Key: newKey}}, "Signer not admin", 0},
		{"a signature by an approve-only key", nextBody(w.m, 2, 2, g...), []signer{{ID: "k_a1", Key: adm1}, {ID: "k_p1", Key: appr1}}, "Signer not admin", 0},
		{"a signature by a revoked approver", nextBody(w.m, 2, 2, g...), []signer{{ID: "k_a1", Key: adm1}, {ID: "k_old", Key: oldKey}}, "Signer not admin", 0},
		{"a signature by Host's own key", nextBody(w.m, 2, 2, g...), []signer{{ID: "k_a1", Key: adm1}, {ID: "k_host", Key: hostCred}}, "Signer not admin", 0},
		{"a signature that is invalid", nextBody(w.m, 2, 2, g...), []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: hostCred}}, "Invalid signature", 0},

		{"a key removed", nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(doc) doc { return nil })...), sign12, "Key removed", 2},
		{"a revoked key removed", nextBody(w.m, 2, 2, mapKeys(g, "k_old", func(doc) doc { return nil })...), sign12, "Key removed", 2},
		{"a revoked key reactivated", nextBody(w.m, 2, 2, mapKeys(g, "k_old", func(d doc) doc { d["status"] = "active"; return d })...), sign12, "Key reactivated", 2},
		{"a key's public key changed", nextBody(w.m, 2, 2, mapKeys(g, "k_p1", func(d doc) doc { d["publicKey"] = b64(authn.PublicKey(hostCred)); return d })...), sign12, "Key changed", 2},
		{"a public key reused under a new ID, the old one removed", nextBody(w.m, 2, 2,
			with(mapKeys(g, "k_old", func(doc) doc { return nil }), fixture.KeyEntry("k_new", oldKey, "active", "approve"))...), sign12, "Key removed", 2},
		{"a public key reused under a new ID, the old one kept", nextBody(w.m, 2, 2, with(g, fixture.KeyEntry("k_new", oldKey, "active", "approve"))...), sign12, "Duplicate public key", 2},
		{"a threshold above the active admins", nextBody(w.m, 2, 5, g...), sign12, "Threshold above admins", 2},
		{"revoking admins below the threshold", nextBody(w.m, 2, 2, mapKeys(mapKeys(mapKeys(g, "k_a2", revoke), "k_a3", revoke), "k_both", revoke)...), sign12, "Threshold above admins", 2},
		{"another deployment", fixture.Canonical(fixture.BodyDoc("mejia-test", 2, b64(prev[:]), 2, g...)), sign12, "Wrong deployment", 2},
		{"a body that is not canonical", []byte(strings.Replace(string(nextBody(w.m, 2, 2, g...)), `"deployment":`, ` "deployment" : `, 1)), sign12, "Body not canonical", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m, err := w.m.Next(w.v, fixture.Envelope(tt.body, tt.signers...))
			wantManifest(t, err, tt.wantReason, tt.wantVer)
			if m != nil {
				t.Errorf("Next = %v, want nil with the error", m)
			}
		})
	}
}

func revoke(d doc) doc { d["status"] = "revoked"; return d }

// rawSHA256 is the plain digest of a body, without the domain tag the manifest's digest carries.
func rawSHA256(b []byte) []byte {
	d := sha256.Sum256(b)
	return d[:]
}

// A revoked administrator can no longer sign: the signing set is the previous manifest, in which
// the key is revoked.
func TestNext_RevokedAdminCannotSign(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, mapKeys(g, "k_a3", revoke)...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	_, err = m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 2, mapKeys(g, "k_a3", revoke)...), []signer{{ID: "k_a1", Key: adm1}, {ID: "k_a3", Key: adm3}}...))
	wantManifest(t, err, "Signer not admin", 0)
}

// Two different manifests of one version on the same predecessor: one verifier never accepts both.
func TestNext_ForksAreNotBothAccepted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	a := fixture.Envelope(nextBody(w.m, 2, 2, mapKeys(g, "k_p1", revoke)...), sign12...)
	b := fixture.Envelope(nextBody(w.m, 2, 2, mapKeys(g, "k_p2", revoke)...), sign23...)
	ma, err := w.m.Next(w.v, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.Next(w.v, b); err != nil {
		t.Fatalf("the genesis alone can accept either fork: %v", err)
	}
	// Having accepted a, b is neither a successor of ma (the version is not greater) ...
	_, err = ma.Next(w.v, b)
	wantManifest(t, err, "Version not greater", 2)
	if ma.Digest() == fixture.BodyDigest(nextBody(w.m, 2, 2, mapKeys(g, "k_p2", revoke)...)) {
		t.Error("the forks have the same digest")
	}
}

// Audit S3: only a colluding threshold is not the whole story. The signers of a successor are the active
// admins of the manifest Next is called on, so two administrators revoked by the real version 2 can still
// sign a forged version 2 on the genesis, which adds a key of their own. Next on the real head refuses it,
// a verifier replaying from the genesis accepts it, and the forged key's approval then verifies. This pins
// the behavior the documentation states: the defense is the caller's persisted head and the pinned
// checkpoint, never Next alone.
func TestNext_ARevokedAdminCanStillSignASuccessorOfAnOlderManifest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	real2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, mapKeys(mapKeys(g, "k_a2", revoke), "k_a3", revoke)...), sign12...))
	if err != nil {
		t.Fatalf("the real version 2: %v", err)
	}
	evil := newKey
	forgedKeys := with(mapKeys(mapKeys(g, "k_a2", revoke), "k_a3", revoke), fixture.KeyEntry("k_evil", evil, "active", "approve"))
	forged := fixture.Envelope(nextBody(w.m, 2, 2, forgedKeys...), sign23...)
	if _, err := real2.Next(w.v, forged); err == nil {
		t.Error("the real head accepted a forged version 2")
	}
	m2, err := w.m.Next(w.v, forged)
	if err != nil {
		t.Fatalf("Next on the genesis refused a version 2 signed by two administrators active in it: %v", err)
	}
	if _, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_evil", evil), w.want(), m2, w.now); err != nil {
		t.Errorf("the forged key's approval under the replayed forged manifest: %v (the documented gap)", err)
	}
}

func TestNext_InvalidCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	env := fixture.Envelope(nextBody(w.m, 2, 2, genesisKeys()...), sign12...)
	var nilManifest *approvals.Manifest
	if _, err := nilManifest.Next(w.v, env); !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("nil manifest: error = %v, want ErrInvalidCall", err)
	}
	if _, err := w.m.Next(nil, env); !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("nil verifier: error = %v, want ErrInvalidCall", err)
	}
	other, err := approvals.NewVerifier(approvals.Config{
		Deployment: "other-prod", RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: b64(make([]byte, 32)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.m.Next(other, env); !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("a verifier of another deployment: error = %v, want ErrInvalidCall", err)
	}
}

// The genesis is its own signing set but is also pinned; a fresh verifier replays a stored chain.
func TestNext_ReplayFromTheGenesis(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	envs := [][]byte{fixture.Envelope(w.body, sign12...)}
	m := w.m
	for i, keys := range [][]doc{mapKeys(g, "k_p1", revoke), mapKeys(mapKeys(g, "k_p1", revoke), "k_p2", revoke)} {
		env := fixture.Envelope(nextBody(m, i+2, 2, keys...), sign12...)
		next, err := m.Next(w.v, env)
		if err != nil {
			t.Fatal(err)
		}
		envs = append(envs, env)
		m = next
	}
	// A new Verifier from the same Config opens the genesis and replays the chain to the same head.
	v2, err := approvals.NewVerifier(w.cfg)
	if err != nil {
		t.Fatal(err)
	}
	head, err := v2.OpenGenesis(envs[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, env := range envs[1:] {
		if head, err = head.Next(v2, env); err != nil {
			t.Fatalf("replay error = %v", err)
		}
	}
	if head.Version() != 3 || head.Digest() != m.Digest() {
		t.Errorf("replayed head = %d %x, want 3 %x", head.Version(), head.Digest(), m.Digest())
	}
	// Skipping a stored manifest is refused: "previous" binds each to one predecessor.
	skip, _ := v2.OpenGenesis(envs[0])
	_, err = skip.Next(v2, envs[2])
	wantManifest(t, err, "Previous mismatch", 3)
}

func TestManifest_ErrorsNeverHoldTheSecrets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	env := fixture.Envelope(nextBody(w.m, 2, 2, genesisKeys()...), sign12[:1]...)
	_, err := w.m.Next(w.v, env)
	if err == nil {
		t.Fatal("accepted one signature")
	}
	for _, secret := range []string{b64(authn.PublicKey(adm1)), mustGetBody(env), deployment} {
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Errorf("error %q holds %q", err, secret)
		}
	}
	_ = time.Second
}

func mustGetBody(env []byte) string {
	s := string(env)
	i := strings.Index(s, `"body":"`) + len(`"body":"`)
	return s[i : i+40]
}

// Version lower: from a version 3 head, a version 2 naming the head's digest is refused, though its
// version is greater than the genesis's and it names a real digest.
func TestNext_VersionLower(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, g...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	m3, err := m2.Next(w.v, fixture.Envelope(nextBody(m2, 3, 2, g...), sign12...))
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{3, 2, 1} {
		_, err = m3.Next(w.v, fixture.Envelope(nextBody(m3, version, 2, g...), sign12...))
		wantManifest(t, err, "Version not greater", uint64(version))
	}
	if _, err = m3.Next(w.v, fixture.Envelope(nextBody(m3, 4, 2, g...), sign12...)); err != nil {
		t.Errorf("version 4 error = %v, want accepted", err)
	}
}

// adminKeys are n active administrators of fresh keys, with their private keys.
func adminKeys(t *testing.T, n int) ([]doc, []*ecdsa.PrivateKey) {
	t.Helper()
	var keys []doc
	var privs []*ecdsa.PrivateKey
	for i := 0; i < n; i++ {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, fixture.KeyEntry("k_x"+strconv.Itoa(i), k, "active", "admin"))
		privs = append(privs, k)
	}
	return keys, privs
}

// A threshold above 16 could never be met: a manifest holds at most 16 signatures, so a manifest
// with it would lock itself, and no later version could replace it.
func TestManifest_ThresholdAboveTheSignatureLimit(t *testing.T) {
	t.Parallel()
	keys, privs := adminKeys(t, 17)
	signAll := func(n int) []signer {
		out := make([]signer, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, signer{ID: "k_x" + strconv.Itoa(i), Key: privs[i]})
		}
		return out
	}
	t.Run("a genesis of 17 administrators with threshold 17", func(t *testing.T) {
		t.Parallel()
		_, _, err := openWith(t, genesisBodyWith(17, keys...), signAll(16)...)
		wantManifest(t, err, "Invalid threshold", 1)
	})
	t.Run("a genesis of 17 administrators with threshold 16", func(t *testing.T) {
		t.Parallel()
		if _, _, err := openWith(t, genesisBodyWith(16, keys...), signAll(16)...); err != nil {
			t.Errorf("threshold 16 error = %v, want accepted", err)
		}
	})
	t.Run("a version 2 with threshold 17", func(t *testing.T) {
		t.Parallel()
		v, m, err := openWith(t, genesisBodyWith(2, keys...), signAll(2)...)
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Next(v, fixture.Envelope(nextBody(m, 2, 17, keys...), signAll(2)...))
		wantManifest(t, err, "Invalid threshold", 2)
		if _, err = m.Next(v, fixture.Envelope(nextBody(m, 2, 16, keys...), signAll(2)...)); err != nil {
			t.Errorf("threshold 16 error = %v, want accepted", err)
		}
	})
}

// Next checks the signatures against the current manifest before it parses the body, so a sender with
// no admin key cannot make the verifier parse and canonicalize a large body. A body that is not even
// JSON therefore meets the signature rules first.
func TestNext_SignaturesComeBeforeTheBody(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	garbage := []byte("not json")
	for _, tc := range []struct {
		signers []signer
		reason  string
	}{
		{[]signer{{ID: "k_p1", Key: appr1}, {ID: "k_p2", Key: appr2}}, "Signer not admin"},
		{sign12[:1], "Below threshold"},
		{[]signer{{ID: "k_a1", Key: adm1}, {ID: "k_a2", Key: hostCred}}, "Invalid signature"},
	} {
		_, err := w.m.Next(w.v, fixture.Envelope(garbage, tc.signers...))
		wantManifest(t, err, tc.reason, 0)
	}
	// Signed by the admins, the same body reaches the body rules.
	_, err := w.m.Next(w.v, fixture.Envelope(garbage, sign12...))
	wantManifest(t, err, "Malformed body", 0)
	// Signatures over a body whose bytes were then changed do not verify: the challenge is over the raw bytes.
	body := nextBody(w.m, 2, 2, genesisKeys()...)
	env := fixture.Envelope(body, sign12...)
	_, err = w.m.Next(w.v, fixture.EnvelopeOf([]byte(" "+string(body)), signaturesOf(t, env)...))
	wantManifest(t, err, "Invalid signature", 0)
}

// signaturesOf reads the signature entries of an envelope.
func signaturesOf(t *testing.T, env []byte) []doc {
	t.Helper()
	var e struct {
		Signatures []doc `json:"signatures"`
	}
	if err := json.Unmarshal(env, &e); err != nil {
		t.Fatal(err)
	}
	return e.Signatures
}

// The genesis digest pin is checked on the raw body bytes before anything is parsed.
func TestOpenGenesis_PinComesBeforeTheBody(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, body := range [][]byte{[]byte("not json"), []byte(`{ "a" : 1 }`), []byte(strings.Repeat("[", 100))} {
		_, err := w.v.OpenGenesis(fixture.Envelope(body, sign12...))
		wantManifest(t, err, "Genesis digest mismatch", 0)
	}
}

// Every manifest signature, the genesis's and each Next's, requires user verification.
func TestNext_SignaturesRequireUserVerification(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := nextBody(w.m, 2, 2, genesisKeys()...)
	sigs := make([]doc, 0, 2)
	for _, s := range sign12 {
		ad := authn.AuthData(fixture.RPID, authn.UP, 1) // UV off
		cd := authn.ClientData("webauthn.get", fixture.ManifestChallenge(body), fixture.Origin, "")
		sigs = append(sigs, fixture.SignatureDoc(s.ID, assertWith(s.Key, ad, cd)))
	}
	_, err := w.m.Next(w.v, fixture.EnvelopeOf(body, sigs...))
	wantManifest(t, err, "Invalid signature", 0)
}

// A successor's version is greater than the head's and at most 1000 above it: a version at the
// ceiling of the reader's integers would forbid every later revocation, and a manifest that can no
// longer be replaced is a lock.
func TestNext_VersionStep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	next := func(m *approvals.Manifest, version int) (*approvals.Manifest, error) {
		return m.Next(w.v, fixture.Envelope(nextBody(m, version, 2, g...), sign12...))
	}
	t.Run("from version 1", func(t *testing.T) {
		t.Parallel()
		m, err := next(w.m, 1001)
		if err != nil || m.Version() != 1001 {
			t.Errorf("+1000: Next = %v, %v, want version 1001", m, err)
		}
		m, err = next(w.m, 1002)
		wantManifest(t, err, "Version jump too large", 1002)
		if m != nil {
			t.Errorf("+1001: Next = %v, want nil with the error", m)
		}
	})
	t.Run("from a later head the step counts from it", func(t *testing.T) {
		t.Parallel()
		m2, err := next(w.m, 2)
		if err != nil {
			t.Fatal(err)
		}
		if m, err := next(m2, 1002); err != nil || m.Version() != 1002 {
			t.Errorf("+1000 from 2: Next = %v, %v, want version 1002", m, err)
		}
		_, err = next(m2, 1003)
		wantManifest(t, err, "Version jump too large", 1003)
	})
	t.Run("a version at the reader's ceiling", func(t *testing.T) {
		t.Parallel()
		_, err := next(w.m, 1<<53-1)
		wantManifest(t, err, "Version jump too large", 1<<53-1)
	})
	t.Run("the step is judged after greater, before previous", func(t *testing.T) {
		t.Parallel()
		_, err := w.m.Next(w.v, fixture.Envelope(fixture.Canonical(fixture.BodyDoc(deployment, 5000, b64(make([]byte, 32)), 2, g...)), sign12...))
		wantManifest(t, err, "Version jump too large", 5000)
		_, err = next(w.m, 1)
		wantManifest(t, err, "Version not greater", 1)
	})
}

// A Manifest remembers the genesis the verifier that opened it was pinned to: another verifier of the
// same deployment, pinned to another genesis, is another trust chain and does not take it.
func TestManifest_BoundToItsVerifiersGenesis(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	g := genesisKeys()
	otherBody := genesisBodyWith(2, with(g, fixture.KeyEntry("k_p3", newKey, "active", "approve"))...)
	otherV, otherM, err := openWith(t, otherBody, sign12...)
	if err != nil {
		t.Fatal(err)
	}
	if otherM.Digest() == w.m.Digest() {
		t.Fatal("the two genesis manifests have the same digest")
	}
	wantArgument := func(t *testing.T, err error, argument string) {
		t.Helper()
		if !fault.Is(err, approvals.ErrInvalidCall) {
			t.Fatalf("error = %v, want ErrInvalidCall argument=%s", err, argument)
		}
		if want := " argument=" + argument; !strings.HasSuffix(err.Error(), want) {
			t.Errorf("error = %q, want it to end with %q", err, want)
		}
	}
	t.Run("Verify", func(t *testing.T) {
		t.Parallel()
		_, err := w.v.Verify(w.receipt(t), w.want(), otherM, w.now)
		wantArgument(t, err, "trust")
		if _, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now); err != nil {
			t.Errorf("its own manifest error = %v, want accepted", err)
		}
	})
	t.Run("Next, either way round", func(t *testing.T) {
		t.Parallel()
		_, err := otherM.Next(w.v, fixture.Envelope(nextBody(otherM, 2, 2, otherBodyKeys(g)...), sign12...))
		wantArgument(t, err, "m")
		_, err = w.m.Next(otherV, fixture.Envelope(nextBody(w.m, 2, 2, g...), sign12...))
		wantArgument(t, err, "m")
	})
	t.Run("a manifest from Next carries the genesis on", func(t *testing.T) {
		t.Parallel()
		m2, err := w.m.Next(w.v, fixture.Envelope(nextBody(w.m, 2, 2, g...), sign12...))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.v.Verify(w.receipt(t), w.want(), m2, w.now); err != nil {
			t.Errorf("Verify under its own chain's version 2 error = %v, want accepted", err)
		}
		_, err = otherV.Verify(w.receipt(t), w.want(), m2, w.now)
		wantArgument(t, err, "trust")
		_, err = m2.Next(otherV, fixture.Envelope(nextBody(m2, 3, 2, g...), sign12...))
		wantArgument(t, err, "m")
	})
}

// otherBodyKeys are the other genesis's keys.
func otherBodyKeys(g []doc) []doc {
	return with(g, fixture.KeyEntry("k_p3", newKey, "active", "approve"))
}
