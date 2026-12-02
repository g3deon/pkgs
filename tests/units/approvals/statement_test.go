package approvals_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/jcs"
	"go.g3deon.com/pkgs/fault"
)

var (
	testIssuedAt = time.Unix(1764699880, 0).UTC()
	testNonce    = []byte("0123456789abcdef") // 16 bytes
)

// sampleStatement is a valid statement over fixed inputs.
func sampleStatement(t testing.TB) approvals.Statement {
	t.Helper()
	argsHash, err := approvals.ArgsHash([]byte(`{"contactId":"c_42","patch":{"name":"Ana"}}`))
	if err != nil {
		t.Fatal(err)
	}
	return approvals.Statement{
		Suite:        approvals.SuiteWebAuthnES256,
		Deployment:   "mejia-prod",
		Host:         "host_01",
		Proposal:     "p_123",
		Capability:   "crm.contacts.update",
		ArgsHash:     argsHash,
		EvidenceHash: approvals.EvidenceHash([]byte("evidence")),
		JobVersion:   "7",
		Nonce:        testNonce,
		IssuedAt:     testIssuedAt,
		ExpiresAt:    testIssuedAt.Add(2 * time.Minute),
	}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func TestStatement_Bytes(t *testing.T) {
	t.Parallel()
	s := sampleStatement(t)
	got, err := s.Bytes()
	if err != nil {
		t.Fatalf("Bytes error = %v", err)
	}
	want := `{"argsHash":"` + b64(s.ArgsHash[:]) + `","capability":"crm.contacts.update","deployment":"mejia-prod",` +
		`"evidenceHash":"` + b64(s.EvidenceHash[:]) + `","expiresAt":1764700000,"host":"host_01","issuedAt":1764699880,` +
		`"jobVersion":"7","nonce":"` + b64(testNonce) + `","proposal":"p_123","suite":"webauthn-es256",` +
		`"type":"g3deon.approvals.approval"}`
	if string(got) != want {
		t.Errorf("Bytes =\n%s\nwant\n%s", got, want)
	}
	// Bytes is already canonical: the same document through the canonical form is unchanged.
	canon, err := jcs.Canonicalize(got, 1<<16)
	if err != nil || !bytes.Equal(canon, got) {
		t.Errorf("Canonicalize(Bytes) = %q, %v, want the same bytes", canon, err)
	}
}

func TestStatement_Challenge(t *testing.T) {
	t.Parallel()
	s := sampleStatement(t)
	b, err := s.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(append([]byte("g3deon.approvals.v1.approval\x00"), b...))
	got, err := s.Challenge()
	if err != nil || !bytes.Equal(got, want[:]) {
		t.Fatalf("Challenge = %x, %v, want %x", got, err, want)
	}
	again, _ := s.Challenge()
	if !bytes.Equal(got, again) {
		t.Error("Challenge is not deterministic")
	}
}

// Every field of the statement is in the challenge: changing any one changes it.
func TestStatement_EveryFieldChangesTheChallenge(t *testing.T) {
	t.Parallel()
	base := sampleStatement(t)
	baseChallenge, _ := base.Challenge()
	tests := []struct {
		name   string
		mutate func(*approvals.Statement)
	}{
		{"Deployment", func(s *approvals.Statement) { s.Deployment = "mejia-test" }},
		{"Host", func(s *approvals.Statement) { s.Host = "host_02" }},
		{"Proposal", func(s *approvals.Statement) { s.Proposal = "p_124" }},
		{"Capability", func(s *approvals.Statement) { s.Capability = "crm.contacts.delete" }},
		{"ArgsHash", func(s *approvals.Statement) { s.ArgsHash[31] ^= 1 }},
		{"EvidenceHash", func(s *approvals.Statement) { s.EvidenceHash[0] ^= 1 }},
		{"JobVersion", func(s *approvals.Statement) { s.JobVersion = "8" }},
		{"Nonce", func(s *approvals.Statement) { s.Nonce = []byte("0123456789abcdeg") }},
		{"Nonce length", func(s *approvals.Statement) { s.Nonce = append(append([]byte{}, testNonce...), 0) }},
		{"IssuedAt", func(s *approvals.Statement) { s.IssuedAt = s.IssuedAt.Add(time.Second) }},
		{"ExpiresAt", func(s *approvals.Statement) { s.ExpiresAt = s.ExpiresAt.Add(time.Second) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := sampleStatement(t)
			tt.mutate(&s)
			got, err := s.Challenge()
			if err != nil {
				t.Fatalf("Challenge error = %v", err)
			}
			if bytes.Equal(got, baseChallenge) {
				t.Errorf("changing %s did not change the challenge", tt.name)
			}
		})
	}
}

// The five digests of the module use five domain tags: the same input hashes differently under each.
func TestStatement_DomainSeparation(t *testing.T) {
	t.Parallel()
	// ArgsHash(`1`) hashes the canonical form "1"; EvidenceHash([]byte("1")) hashes the same bytes.
	a, err := approvals.ArgsHash([]byte(`1`))
	if err != nil {
		t.Fatal(err)
	}
	e := approvals.EvidenceHash([]byte(`1`))
	if a == e {
		t.Error("ArgsHash and EvidenceHash of the same bytes are equal: the domain tags do not separate them")
	}
	wantA := sha256.Sum256([]byte("g3deon.approvals.v1.args\x001"))
	wantE := sha256.Sum256([]byte("g3deon.approvals.v1.evidence\x001"))
	if a != wantA || e != wantE {
		t.Errorf("hashes do not follow the documented tags: %x %x", a, e)
	}
}

func TestStatement_Refusals(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("a", 129)
	tests := []struct {
		name         string
		mutate       func(*approvals.Statement)
		wantArgument string // pair of ErrInvalidCall; "" with wantSuite
		wantSuite    bool
	}{
		{"suite empty", func(s *approvals.Statement) { s.Suite = "" }, "", true},
		{"suite other", func(s *approvals.Statement) { s.Suite = "webauthn-es256+totp" }, "", true},
		{"suite in capitals", func(s *approvals.Statement) { s.Suite = "WEBAUTHN-ES256" }, "", true},

		{"deployment empty", func(s *approvals.Statement) { s.Deployment = "" }, "Statement.Deployment", false},
		{"deployment 129 bytes", func(s *approvals.Statement) { s.Deployment = long }, "Statement.Deployment", false},
		{"deployment with a space", func(s *approvals.Statement) { s.Deployment = "mejia prod" }, "Statement.Deployment", false},
		{"host with a quote", func(s *approvals.Statement) { s.Host = `ho"st` }, "Statement.Host", false},
		{"host with a backslash", func(s *approvals.Statement) { s.Host = `ho\st` }, "Statement.Host", false},
		{"proposal with a newline", func(s *approvals.Statement) { s.Proposal = "p\n1" }, "Statement.Proposal", false},
		{"proposal with a NUL", func(s *approvals.Statement) { s.Proposal = "p\x001" }, "Statement.Proposal", false},
		{"capability with DEL", func(s *approvals.Statement) { s.Capability = "crm\x7f" }, "Statement.Capability", false},
		{"capability non-ASCII", func(s *approvals.Statement) { s.Capability = "crm.\xc3\xa9" }, "Statement.Capability", false},
		{"jobVersion empty", func(s *approvals.Statement) { s.JobVersion = "" }, "Statement.JobVersion", false},
		{"jobVersion invalid UTF-8", func(s *approvals.Statement) { s.JobVersion = "\xff" }, "Statement.JobVersion", false},

		{"argsHash zero", func(s *approvals.Statement) { s.ArgsHash = [32]byte{} }, "Statement.ArgsHash", false},
		{"evidenceHash zero", func(s *approvals.Statement) { s.EvidenceHash = [32]byte{} }, "Statement.EvidenceHash", false},

		{"nonce nil", func(s *approvals.Statement) { s.Nonce = nil }, "Statement.Nonce", false},
		{"nonce 15 bytes", func(s *approvals.Statement) { s.Nonce = make([]byte, 15) }, "Statement.Nonce", false},
		{"nonce 65 bytes", func(s *approvals.Statement) { s.Nonce = make([]byte, 65) }, "Statement.Nonce", false},

		{"issuedAt with nanoseconds", func(s *approvals.Statement) { s.IssuedAt = s.IssuedAt.Add(time.Nanosecond) }, "Statement.IssuedAt", false},
		{"expiresAt with milliseconds", func(s *approvals.Statement) { s.ExpiresAt = s.ExpiresAt.Add(time.Millisecond) }, "Statement.ExpiresAt", false},
		{"issuedAt zero time", func(s *approvals.Statement) { s.IssuedAt = time.Time{} }, "Statement.IssuedAt", false},
		{"issuedAt before 1970", func(s *approvals.Statement) { s.IssuedAt = time.Unix(-1, 0) }, "Statement.IssuedAt", false},
		{"expiresAt above 2^53-1", func(s *approvals.Statement) { s.ExpiresAt = time.Unix(1<<53, 0) }, "Statement.ExpiresAt", false},
		{"expiresAt equal to issuedAt", func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt }, "Statement.ExpiresAt", false},
		{"expiresAt before issuedAt", func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt.Add(-time.Second) }, "Statement.ExpiresAt", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := sampleStatement(t)
			tt.mutate(&s)
			for name, fn := range map[string]func() error{
				"Bytes":     func() error { _, err := s.Bytes(); return err },
				"Challenge": func() error { _, err := s.Challenge(); return err },
			} {
				err := fn()
				if tt.wantSuite {
					if !fault.Is(err, approvals.ErrUnsupportedSuite) {
						t.Errorf("%s error = %v, want ErrUnsupportedSuite", name, err)
					}
					continue
				}
				if !fault.Is(err, approvals.ErrInvalidCall) {
					t.Fatalf("%s error = %v, want ErrInvalidCall", name, err)
				}
				if want := " argument=" + tt.wantArgument; !strings.HasSuffix(err.Error(), want) {
					t.Errorf("%s error = %q, want it to end with %q", name, err, want)
				}
			}
		})
	}
	t.Run("the zero statement", func(t *testing.T) {
		t.Parallel()
		if _, err := (approvals.Statement{}).Bytes(); err == nil {
			t.Error("Bytes of the zero Statement succeeded")
		}
	})
}

func TestStatement_Boundaries(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*approvals.Statement)
	}{
		{"text of 128 bytes", func(s *approvals.Statement) { s.Host = strings.Repeat("h", 128) }},
		{"text of 1 byte", func(s *approvals.Statement) { s.Host = "h" }},
		{"text with the lowest and highest characters", func(s *approvals.Statement) { s.Proposal = "!~" }},
		{"nonce of 16 bytes", func(s *approvals.Statement) { s.Nonce = make([]byte, 16) }},
		{"nonce of 64 bytes", func(s *approvals.Statement) { s.Nonce = make([]byte, 64) }},
		{"one second of lifetime", func(s *approvals.Statement) { s.ExpiresAt = s.IssuedAt.Add(time.Second) }},
		{"issuedAt at the epoch", func(s *approvals.Statement) { s.IssuedAt = time.Unix(0, 0); s.ExpiresAt = time.Unix(1, 0) }},
		{"expiresAt at 2^53-1", func(s *approvals.Statement) { s.ExpiresAt = time.Unix(1<<53-1, 0) }},
		{"times in another zone", func(s *approvals.Statement) {
			s.IssuedAt = s.IssuedAt.In(time.FixedZone("x", 3600))
			s.ExpiresAt = s.ExpiresAt.In(time.FixedZone("y", -7200))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := sampleStatement(t)
			tt.mutate(&s)
			b, err := s.Bytes()
			if err != nil {
				t.Fatalf("Bytes error = %v", err)
			}
			if canon, err := jcs.Canonicalize(b, 1<<16); err != nil || !bytes.Equal(canon, b) {
				t.Errorf("Bytes is not canonical: %q vs %q (%v)", b, canon, err)
			}
		})
	}
}

func TestArgsHash(t *testing.T) {
	t.Parallel()
	a, err := approvals.ArgsHash([]byte(`{"b":2,"a":{"y":1,"x":[true,false]}}`))
	if err != nil {
		t.Fatal(err)
	}
	reordered, err := approvals.ArgsHash([]byte(" {\"a\" : {\"x\":[true,false],\"y\":1},\n\"b\":2} "))
	if err != nil || reordered != a {
		t.Errorf("a reordered, re-spaced document hashes differently: %x vs %x (%v)", reordered, a, err)
	}
	changed, err := approvals.ArgsHash([]byte(`{"b":3,"a":{"y":1,"x":[true,false]}}`))
	if err != nil || changed == a {
		t.Errorf("a changed value hashes the same (%v)", err)
	}
	renamed, err := approvals.ArgsHash([]byte(`{"b":2,"a":{"y":1,"z":[true,false]}}`))
	if err != nil || renamed == a {
		t.Errorf("a changed name hashes the same (%v)", err)
	}
	want := sha256.Sum256([]byte(`g3deon.approvals.v1.args` + "\x00" + `{"a":{"x":[true,false],"y":1},"b":2}`))
	if a != want {
		t.Errorf("ArgsHash = %x, want %x", a, want)
	}
}

func TestArgsHash_Refusals(t *testing.T) {
	t.Parallel()
	over := []byte(`"` + strings.Repeat("a", 256<<10) + `"`)
	tests := []struct {
		name       string
		give       []byte
		wantReason string
	}{
		{"1.0 for 1", []byte(`{"n":1.0}`), "Not an integer"},
		{"exponent", []byte(`{"n":1e2}`), "Not an integer"},
		{"above 2^53-1", []byte(`{"n":9007199254740992}`), "Number out of range"},
		{"case-colliding member", []byte(`{"amount":1,"Amount":2}`), "Case-colliding name"},
		{"duplicate member", []byte(`{"a":1,"a":2}`), "Duplicate name"},
		{"empty", nil, "Syntax"},
		{"not JSON", []byte(`name=Ana`), "Syntax"},
		{"BOM", []byte("\xef\xbb\xbf{}"), "Byte order mark"},
		{"over 256 KiB", over, "Too long"},
		{"null: jcs.Decode refuses it, so the executor could not run it", []byte(`{"a":[1,null]}`), "Null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := approvals.ArgsHash(tt.give)
			if !fault.Is(err, approvals.ErrInvalidArgs) {
				t.Fatalf("error = %v, want ErrInvalidArgs", err)
			}
			if want := " reason=" + tt.wantReason; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %q, want it to end with %q", err, want)
			}
		})
	}
	t.Run("exactly 256 KiB is accepted", func(t *testing.T) {
		t.Parallel()
		doc := []byte(`"` + strings.Repeat("a", 256<<10-2) + `"`)
		if len(doc) != 256<<10 {
			t.Fatalf("test document has %d bytes", len(doc))
		}
		if _, err := approvals.ArgsHash(doc); err != nil {
			t.Errorf("error = %v, want accepted", err)
		}
	})
	t.Run("the error never holds the arguments", func(t *testing.T) {
		t.Parallel()
		_, err := approvals.ArgsHash([]byte(`{"secret-name-1234":1.5}`))
		if err == nil || strings.Contains(err.Error(), "secret-name-1234") {
			t.Errorf("error = %v, must not hold the arguments", err)
		}
	})
}

func TestEvidenceHash(t *testing.T) {
	t.Parallel()
	for _, evidence := range [][]byte{nil, {}, []byte("hello"), {0, 1, 2, 0xff}, bytes.Repeat([]byte("x"), 1<<20)} {
		want := sha256.Sum256(append([]byte("g3deon.approvals.v1.evidence\x00"), evidence...))
		if got := approvals.EvidenceHash(evidence); got != want {
			t.Errorf("EvidenceHash(%d bytes) = %x, want %x", len(evidence), got, want)
		}
	}
	if approvals.EvidenceHash([]byte("a")) == approvals.EvidenceHash([]byte("b")) {
		t.Error("different evidence hashes the same")
	}
}
