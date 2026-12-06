package approvals_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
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
	// Factors is the statement's second factors; absent from the v1 vectors, which serialize as before.
	Factors      []string `json:"factors,omitempty"`
	Nonce        string   `json:"nonce"`
	IssuedAt     int64    `json:"issuedAt"`
	ExpiresAt    int64    `json:"expiresAt"`
	Bytes        string   `json:"bytes"`
	ChallengeHex string   `json:"challengeHex"`
}

type manifestVector struct {
	Body      string `json:"body"`
	DigestHex string `json:"digestHex"`
	// ChallengeHex is what each administrator's passkey signs for this body.
	ChallengeHex string `json:"challengeHex"`
}

// refusedVector is a document a port's reader must refuse, with the reason the Go reader gives: an
// accepted-only file lets a reader built on JSON.parse pass every line while accepting duplicates,
// floats and case collisions. The document is "doc" when it is all ASCII and "docHex" otherwise (a
// JSON file cannot carry invalid UTF-8). Every reason is one of package jcs's closed list; "Null" is
// refused only as arguments (Decode, CanonicalizeArgs, ArgsHash), because the reader itself accepts
// null. MaxBytes is the size limit the reader was given.
type refusedVector struct {
	Name     string  `json:"name"`
	Doc      *string `json:"doc,omitempty"`    // a pointer: the empty document is "doc": ""
	DocHex   *string `json:"docHex,omitempty"` // exactly one of the two is present
	MaxBytes int     `json:"maxBytes"`
	Reason   string  `json:"reason"`
}

type vectors struct {
	Description string            `json:"description"`
	Args        []argsVector      `json:"args"`
	Evidence    []evidenceVector  `json:"evidence"`
	Statements  []statementVector `json:"statements"`
	Manifests   []manifestVector  `json:"manifests"`
	Refused     []refusedVector   `json:"refused"`
}

// vectorMaxBytes is the limit every refused vector but "Too long" is read with.
const vectorMaxBytes = 1 << 16

// refusedInputs are the documents of the "refused" section. Escapes are spelled "~u" (see u). Each
// reason of the reader's closed list has at least one, and TestVectors_RefusedCoverEveryReason fails
// when one has none.
var refusedInputs = []struct {
	name, reason string
	doc          string
	maxBytes     int
}{
	{"more bytes than the limit", "Too long", `[1,1,1,1,1,1,1,1]`, 16},
	{"byte order mark", "Byte order mark", "\xef\xbb\xbf{}", 0},
	{"empty document", "Syntax", ``, 0},
	{"missing value", "Syntax", `{"a":}`, 0},
	{"trailing comma", "Syntax", `[1,]`, 0},
	{"unknown escape", "Syntax", `"\q"`, 0},
	{"single quotes", "Syntax", `{'a':1}`, 0},
	{"overlong slash", "Invalid UTF-8", "\"\xc0\xaf\"", 0},
	{"encoded surrogate", "Invalid UTF-8", "\"\xed\xa0\x80\"", 0},
	{"lone high surrogate", "Lone surrogate", `"~ud800"`, 0},
	{"lone low surrogate", "Lone surrogate", `"~udfff"`, 0},
	{"high surrogate then a plain escape", "Lone surrogate", `"~ud800~u0041"`, 0},
	{"raw line feed in a string", "Control character", "\"a\nb\"", 0},
	{"raw nul in a string", "Control character", "\"a\x00b\"", 0},
	{"raw U+FFFF", "Noncharacter", "\"\xef\xbf\xbf\"", 0},
	{"escaped U+FDD0", "Noncharacter", `"~ufdd0"`, 0},
	{"escaped U+FFFE", "Noncharacter", `"~ufffe"`, 0},
	{"escaped pair for U+1FFFF", "Noncharacter", `"~ud83f~udfff"`, 0},
	{"duplicate name", "Duplicate name", `{"a":1,"a":2}`, 0},
	{"duplicate name, one escaped", "Duplicate name", `{"a":1,"~u0061":2}`, 0},
	{"case collision, ASCII", "Case-colliding name", `{"amount":1,"Amount":2}`, 0},
	{"case collision, Kelvin sign", "Case-colliding name", `{"k":1,"~u212a":2}`, 0},
	{"fraction", "Not an integer", `1.0`, 0},
	{"exponent", "Not an integer", `1e2`, 0},
	{"minus zero", "Not an integer", `-0`, 0},
	{"leading zero", "Not an integer", `01`, 0},
	{"2^53", "Number out of range", `9007199254740992`, 0},
	{"minus 2^53", "Number out of range", `-9007199254740992`, 0},
	{"2^63", "Number out of range", `9223372036854775808`, 0},
	{"nested 33 deep", "Too deep", strings.Repeat("[", 33) + "1" + strings.Repeat("]", 33), 0},
	{"text after the value", "Trailing text", `{}x`, 0},
	{"two values", "Trailing text", `1 2`, 0},
	{"null in arguments", "Null", `{"a":null}`, 0},
	{"null alone", "Null", `null`, 0},
}

// readerReasons is the closed list of package jcs, plus "Null".
var readerReasons = []string{
	"Too long", "Byte order mark", "Syntax", "Invalid UTF-8", "Lone surrogate", "Control character",
	"Noncharacter", "Duplicate name", "Case-colliding name", "Not an integer", "Number out of range",
	"Too deep", "Trailing text", "Null",
}

// reasonOf is the "reason" pair of a fault's text, which always ends the text.
func reasonOf(err error) string {
	if err == nil {
		return ""
	}
	_, reason, _ := strings.Cut(err.Error(), " reason=")
	return reason
}

// refusedDoc turns an input into the bytes the reader gets: "~u" is a backslash-u (see u); raw bytes
// are Go escapes in the table.
func refusedDoc(in string) []byte { return []byte(u(in)) }

func refusedVectors(t *testing.T) []refusedVector {
	t.Helper()
	var out []refusedVector
	for _, in := range refusedInputs {
		doc := refusedDoc(in.doc)
		limit := in.maxBytes
		if limit == 0 {
			limit = vectorMaxBytes
		}
		// The generator refuses to write a reason the package does not give, for arguments (which
		// refuse null as well) and, except for "Null", for the reader itself.
		if _, err := jcs.CanonicalizeArgs(doc, limit); reasonOf(err) != in.reason {
			t.Fatalf("refused vector %q: CanonicalizeArgs reason = %q, want %q", in.name, reasonOf(err), in.reason)
		}
		rv := refusedVector{Name: in.name, MaxBytes: limit, Reason: in.reason}
		if isASCII(doc) {
			text := string(doc)
			rv.Doc = &text
		} else {
			digits := hex.EncodeToString(doc)
			rv.DocHex = &digits
		}
		out = append(out, rv)
	}
	return out
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// doc is the vector's document, from whichever field holds it.
func (r refusedVector) doc(t *testing.T) []byte {
	t.Helper()
	if (r.Doc == nil) == (r.DocHex == nil) {
		t.Fatalf("refused vector %q must have exactly one of doc and docHex", r.Name)
	}
	if r.DocHex != nil {
		b, err := hex.DecodeString(*r.DocHex)
		if err != nil {
			t.Fatalf("refused vector %q: docHex: %v", r.Name, err)
		}
		return b
	}
	return []byte(*r.Doc)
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
	v := vectors{Description: "Test vectors of go.g3deon.com/pkgs/approvals: arguments -> canonical form -> ArgsHash; evidence -> EvidenceHash; statement -> Bytes -> Challenge (three v1 statements and one that requires the one-time code: suite webauthn-es256+factors and a factors member); manifest body -> digest (the genesis, a version 2 and a no-change refresh of version 2 that changes only version, previous and issuedAt). Regenerate with go test -run TestVectors -update in tests/units/approvals. A port in another language must reproduce every line, and its reader must refuse every document under refused with that reason (a reader built on JSON.parse accepts duplicate names, floats, case collisions and a BOM)."}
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
		// Text fields holding / < > & ~ !, which some JSON writers escape (encoding/json escapes < > &
		// unless told not to, JavaScript's JSON.stringify never does): the canonical bytes keep them raw.
		{
			Suite: approvals.SuiteWebAuthnES256, Deployment: "dep/<>&~!", Host: "host/a<b>&c~d!", Proposal: "p/~!",
			Capability: "crm.<contacts>&/update~!", JobVersion: "v~1!/<2>&",
			Nonce: []byte("0123456789abcdef"), IssuedAt: issued, ExpiresAt: issued.Add(time.Minute),
		},
		// The base statement requiring a second factor: the factors member sorts between expiresAt and
		// host, and the suite changes with it (DEVOPS-575).
		{
			Suite: approvals.SuiteWebAuthnES256Factors, Deployment: "mejia-prod", Host: "host_01", Proposal: "p_123",
			Capability: "crm.contacts.update", JobVersion: "7", Factors: []string{approvals.FactorOTP},
			Nonce: []byte("0123456789abcdef"), IssuedAt: issued, ExpiresAt: issued.Add(2 * time.Minute),
		},
	} {
		hashes := []int{1, 2}
		switch i {
		case 1:
			hashes = []int{3, 0}
		case 2:
			hashes = []int{4, 2}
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
			Factors: s.Factors, Nonce: b64(s.Nonce), IssuedAt: s.IssuedAt.Unix(), ExpiresAt: s.ExpiresAt.Unix(),
			Bytes: string(b), ChallengeHex: hex.EncodeToString(c),
		})
	}
	v.Manifests = manifestVectors(t)
	v.Refused = refusedVectors(t)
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
	// The committed statement bytes parse back to the fields the vector lists, factors included.
	factorVectors := 0
	for _, s := range v.Statements {
		var proofs []fixture.Doc
		for _, f := range s.Factors {
			proofs = append(proofs, proofDoc(f, []byte("proof")))
		}
		receipt := fixture.SignReceipt([]byte(s.Bytes), "k_p1", appr1, 1)
		if len(s.Factors) > 0 {
			factorVectors++
			receipt = fixture.SignFactorReceipt([]byte(s.Bytes), "k_p1", appr1, 1, proofs...)
		}
		r, err := approvals.ParseReceipt(receipt)
		if err != nil {
			t.Errorf("statement %s: its bytes do not parse back: %v", s.Proposal, err)
			continue
		}
		if r.Statement.Suite != s.Suite || !slices.Equal(r.Statement.Factors, s.Factors) || r.Statement.Host != s.Host ||
			r.Statement.IssuedAt.Unix() != s.IssuedAt || r.Statement.ExpiresAt.Unix() != s.ExpiresAt {
			t.Errorf("statement %s: parsed %+v does not match the vector", s.Proposal, r.Statement)
		}
		if c, err := r.Statement.Challenge(); err != nil || hex.EncodeToString(c) != s.ChallengeHex {
			t.Errorf("statement %s: challenge recomputed as %x (%v), want %s", s.Proposal, c, err, s.ChallengeHex)
		}
	}
	if factorVectors != 1 {
		t.Errorf("vectors.json holds %d factor statements, want 1", factorVectors)
	}
	// Every body carries issuedAt and the chain is a chain: the genesis passes ReviewGenesis, and each
	// later body is reviewed and accepted by the head before it (the first is the world's genesis).
	if len(v.Manifests) < 3 {
		t.Fatalf("vectors.json holds %d manifests, want the genesis, a version 2 and a refresh", len(v.Manifests))
	}
	w := newWorld(t)
	if _, err := approvals.ReviewGenesis(deployment, []byte(v.Manifests[0].Body)); err != nil || v.Manifests[0].Body != string(w.body) {
		t.Errorf("manifest 0: ReviewGenesis error = %v, or not the world's genesis", err)
	}
	head := w.m
	for i, m := range v.Manifests {
		if !strings.Contains(m.Body, `"issuedAt":`) {
			t.Errorf("manifest %d has no issuedAt", i)
		}
		if i == 0 {
			continue
		}
		if _, err := head.Review([]byte(m.Body)); err != nil {
			t.Errorf("manifest %d: Review against its predecessor error = %v", i, err)
		}
		next, err := head.Next(w.v, fixture.Envelope([]byte(m.Body), sign12...))
		if err != nil {
			t.Fatalf("manifest %d: Next error = %v", i, err)
		}
		head = next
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

// Every refused document of the committed file is refused by the package, with the reason the file
// names: by Parse as ErrMalformed (except null, which the reader accepts), and as arguments by
// CanonicalizeArgs as ErrInvalidArgs. A document is round-tripped from the file, never from the
// generator's table, so invalid UTF-8 survives only through docHex.
func TestVectors_RefusedAreRefusedWithTheirReason(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Skipf("no vectors yet: %v", err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Refused) == 0 {
		t.Fatal("vectors.json has no refused section")
	}
	for _, r := range v.Refused {
		t.Run(r.Name, func(t *testing.T) {
			doc := r.doc(t)
			_, err := jcs.Parse(doc, r.MaxBytes)
			if r.Reason == "Null" {
				if err != nil {
					t.Errorf("Parse error = %v, want null accepted by the reader", err)
				}
			} else if !fault.Is(err, jcs.ErrMalformed) || reasonOf(err) != r.Reason {
				t.Errorf("Parse error = %v, want ErrMalformed reason=%s", err, r.Reason)
			}
			_, err = jcs.CanonicalizeArgs(doc, r.MaxBytes)
			if !fault.Is(err, jcs.ErrInvalidArgs) || reasonOf(err) != r.Reason {
				t.Errorf("CanonicalizeArgs error = %v, want ErrInvalidArgs reason=%s", err, r.Reason)
			}
		})
	}
}

// A reason with no document would let a port skip that rule unnoticed.
func TestVectors_RefusedCoverEveryReason(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Skipf("no vectors yet: %v", err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, r := range v.Refused {
		seen[r.Reason]++
	}
	for _, reason := range readerReasons {
		if seen[reason] == 0 {
			t.Errorf("no refused vector with the reason %q", reason)
		}
		delete(seen, reason)
	}
	for reason := range seen {
		t.Errorf("a refused vector names %q, which is not a reason of the reader's list", reason)
	}
}
