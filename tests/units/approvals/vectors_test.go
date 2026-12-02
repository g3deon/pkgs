package approvals_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
)

// update rewrites testdata/vectors.json from the inputs below: `go test -run TestVectors -update`.
// Without it the test compares: a change to any encoding or domain tag breaks it, and the app's
// TypeScript port is tested against the same file.
var update = flag.Bool("update", false, "rewrite testdata/vectors.json")

const vectorsPath = "testdata/vectors.json"

type argsVector struct {
	Args      string `json:"args"`
	Canonical string `json:"canonical"`
	HashHex   string `json:"argsHashHex"`
}

type evidenceVector struct {
	EvidenceHex string `json:"evidenceHex"`
	HashHex     string `json:"evidenceHashHex"`
}

type statementVector struct {
	Suite        string `json:"suite"`
	Deployment   string `json:"deployment"`
	Host         string `json:"host"`
	Proposal     string `json:"proposal"`
	Capability   string `json:"capability"`
	ArgsHash     string `json:"argsHash"` // base64url
	EvidenceHash string `json:"evidenceHash"`
	JobVersion   string `json:"jobVersion"`
	Nonce        string `json:"nonce"`
	IssuedAt     int64  `json:"issuedAt"`
	ExpiresAt    int64  `json:"expiresAt"`
	Bytes        string `json:"bytes"`
	ChallengeHex string `json:"challengeHex"`
}

type manifestVector struct {
	Body      string `json:"body"`
	DigestHex string `json:"digestHex"`
	// ChallengeHex is what each administrator's passkey signs for this body.
	ChallengeHex string `json:"challengeHex"`
}

type vectors struct {
	Description string            `json:"description"`
	Args        []argsVector      `json:"args"`
	Evidence    []evidenceVector  `json:"evidence"`
	Statements  []statementVector `json:"statements"`
	Manifests   []manifestVector  `json:"manifests"`
}

// Inputs. Escapes are spelled "~u" and turned into backslash-u by u().
var vectorArgs = []string{
	`{"b":2,"a":1}`,
	`{"contactId":"c_42","patch":{"name":"Ana","email":"ana@example.org"}}`,
	`{"amountMinor":12345,"currency":"USD"}`,
	`["z",{"y":false,"x":true},-5,0,9007199254740991]`,
	`{"text":"~u00e9~ud83d~ude00 line~n tab~t quote~u0022 back~u005c slash\/ nul~u0000 del~u007f"}`,
	`{"~u20ac":"Euro Sign","~r":"Carriage Return","~ufb33":"Hebrew","1":"One","~ud83d~ude00":"Emoji","~u0080":"Control","~u00f6":"Latin"}`,
	` { "k" : [ ] , "e" : { } , "s" : "" } `,
}

var vectorEvidence = [][]byte{nil, []byte("hello"), {0x00, 0x01, 0x02, 0xff}}

func vectorInputs() (args []string, evidence [][]byte) {
	args = make([]string, len(vectorArgs))
	for i, a := range vectorArgs {
		// "~n", "~r" and "~t" stand for JSON's short escapes, which need no hex.
		a = u(a)
		for _, p := range [][2]string{{"~n", `\n`}, {"~r", `\r`}, {"~t", `\t`}} {
			a = string(bytes.ReplaceAll([]byte(a), []byte(p[0]), []byte(p[1])))
		}
		args[i] = a
	}
	return args, vectorEvidence
}

func computeVectors(t *testing.T) vectors {
	t.Helper()
	args, evidence := vectorInputs()
	v := vectors{Description: "Test vectors of go.g3deon.com/pkgs/approvals: arguments -> canonical form -> ArgsHash; evidence -> EvidenceHash; statement -> Bytes -> Challenge; manifest body -> digest. Regenerate with go test -run TestVectors -update in tests/units/approvals. A port in another language must reproduce every line."}
	for _, a := range args {
		canon, err := jcs.Canonicalize([]byte(a), 1<<16)
		if err != nil {
			t.Fatalf("vector arguments %q: %v", a, err)
		}
		h, err := approvals.ArgsHash([]byte(a))
		if err != nil {
			t.Fatalf("ArgsHash(%q) error = %v", a, err)
		}
		v.Args = append(v.Args, argsVector{Args: a, Canonical: string(canon), HashHex: hex.EncodeToString(h[:])})
	}
	for _, e := range evidence {
		h := approvals.EvidenceHash(e)
		v.Evidence = append(v.Evidence, evidenceVector{EvidenceHex: hex.EncodeToString(e), HashHex: hex.EncodeToString(h[:])})
	}
	issued := time.Unix(1764699880, 0).UTC()
	for i, s := range []approvals.Statement{
		{
			Suite: approvals.SuiteWebAuthnES256, Deployment: "mejia-prod", Host: "host_01", Proposal: "p_123",
			Capability: "crm.contacts.update", JobVersion: "7",
			Nonce: []byte("0123456789abcdef"), IssuedAt: issued, ExpiresAt: issued.Add(2 * time.Minute),
		},
		{
			Suite: approvals.SuiteWebAuthnES256, Deployment: "d", Host: "h", Proposal: "p",
			Capability: "c", JobVersion: "1",
			Nonce: bytes.Repeat([]byte{0xff, 0x00, 0x7f, 0x80}, 16), IssuedAt: time.Unix(0, 0), ExpiresAt: time.Unix(1<<53-1, 0),
		},
	} {
		hashes := []int{1, 2}
		if i == 1 {
			hashes = []int{3, 0}
		}
		s.ArgsHash, _ = approvals.ArgsHash([]byte(args[hashes[0]]))
		s.EvidenceHash = approvals.EvidenceHash(evidence[hashes[1]%len(evidence)])
		b, err := s.Bytes()
		if err != nil {
			t.Fatalf("Bytes error = %v", err)
		}
		c, err := s.Challenge()
		if err != nil {
			t.Fatalf("Challenge error = %v", err)
		}
		v.Statements = append(v.Statements, statementVector{
			Suite: s.Suite, Deployment: s.Deployment, Host: s.Host, Proposal: s.Proposal, Capability: s.Capability,
			ArgsHash: b64(s.ArgsHash[:]), EvidenceHash: b64(s.EvidenceHash[:]), JobVersion: s.JobVersion,
			Nonce: b64(s.Nonce), IssuedAt: s.IssuedAt.Unix(), ExpiresAt: s.ExpiresAt.Unix(),
			Bytes: string(b), ChallengeHex: hex.EncodeToString(c),
		})
	}
	v.Manifests = manifestVectors(t)
	return v
}

func marshalVectors(t *testing.T, v vectors) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVectors(t *testing.T) {
	got := marshalVectors(t, computeVectors(t))
	if *update {
		if err := os.WriteFile(vectorsPath, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("read %s: %v (run go test -run TestVectors -update)", vectorsPath, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s differs from what the package computes: an encoding or a domain tag changed.\nIf that is intended, regenerate with go test -run TestVectors -update, and update the TypeScript port.", vectorsPath)
	}
}

// The committed file is also checked with nothing but crypto/sha256 and the canonical bytes it
// holds, so a wrong generator and a wrong package cannot agree by accident.
func TestVectors_AreIndependentlyConsistent(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Skipf("no vectors yet: %v", err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Args) == 0 || len(v.Evidence) == 0 || len(v.Statements) == 0 {
		t.Fatal("vectors.json is missing a section")
	}
	for _, a := range v.Args {
		sum := sha256.Sum256([]byte("g3deon.approvals.v1.args\x00" + a.Canonical))
		if hex.EncodeToString(sum[:]) != a.HashHex {
			t.Errorf("args %q: hash %s does not follow from the canonical form", a.Args, a.HashHex)
		}
	}
	for _, e := range v.Evidence {
		raw, _ := hex.DecodeString(e.EvidenceHex)
		sum := sha256.Sum256(append([]byte("g3deon.approvals.v1.evidence\x00"), raw...))
		if hex.EncodeToString(sum[:]) != e.HashHex {
			t.Errorf("evidence %s: hash does not follow", e.EvidenceHex)
		}
	}
	for _, s := range v.Statements {
		sum := sha256.Sum256([]byte("g3deon.approvals.v1.approval\x00" + s.Bytes))
		if hex.EncodeToString(sum[:]) != s.ChallengeHex {
			t.Errorf("statement %s: challenge does not follow from its bytes", s.Proposal)
		}
	}
	for _, m := range v.Manifests {
		sum := sha256.Sum256([]byte("g3deon.approvals.v1.manifest-body\x00" + m.Body))
		if hex.EncodeToString(sum[:]) != m.DigestHex {
			t.Errorf("manifest body %.40s...: digest does not follow", m.Body)
		}
		ch := sha256.Sum256([]byte("g3deon.approvals.v1.manifest\x00" + m.Body))
		if hex.EncodeToString(ch[:]) != m.ChallengeHex {
			t.Errorf("manifest body %.40s...: challenge does not follow", m.Body)
		}
	}
}
