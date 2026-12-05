package approvals_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

func wantMalformed(t *testing.T, err error, part, reason string) {
	t.Helper()
	if !fault.Is(err, approvals.ErrMalformed) {
		t.Fatalf("error = %v, want ErrMalformed part=%s reason=%s", err, part, reason)
	}
	want := " part=" + part + " reason=" + reason
	if !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

// receiptDoc is a valid receipt as a Doc: statement, keyId, webauthn.
func receiptDoc(t testing.TB, w *world) fixture.Doc {
	t.Helper()
	var d fixture.Doc
	if err := json.Unmarshal(w.receipt(t), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func marshal(d any) []byte {
	b, err := json.Marshal(d)
	if err != nil {
		panic(err)
	}
	return b
}

func TestParseReceipt_Valid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r, err := approvals.ParseReceipt(w.receipt(t))
	if err != nil {
		t.Fatalf("ParseReceipt error = %v", err)
	}
	if r.KeyID != "k_p1" {
		t.Errorf("KeyID = %q, want k_p1", r.KeyID)
	}
	if r.Statement.Host != hostID || r.Statement.Proposal != "p_123" || string(r.Statement.Nonce) != "0123456789abcdef" {
		t.Errorf("Statement = %+v", r.Statement)
	}
	if !r.Statement.IssuedAt.Equal(testIssuedAt) || !r.Statement.ExpiresAt.Equal(testIssuedAt.Add(2*60*1e9)) {
		t.Errorf("times = %v, %v", r.Statement.IssuedAt, r.Statement.ExpiresAt)
	}
	if len(r.WebAuthn.AuthenticatorData) != 37 || len(r.WebAuthn.Signature) < 8 {
		t.Errorf("WebAuthn = %+v", r.WebAuthn)
	}
	// The statement round-trips: its bytes are the ones that were signed.
	got, _ := r.Statement.Bytes()
	want, _ := w.stmt.Bytes()
	if string(got) != string(want) {
		t.Errorf("parsed statement Bytes = %s, want %s", got, want)
	}
}

func TestParseReceipt_SizeLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	valid := w.receipt(t)
	pad := func(n int) []byte { return append(append([]byte{}, valid...), []byte(strings.Repeat(" ", n))...) }
	if _, err := approvals.ParseReceipt(pad(16<<10 - len(valid))); err != nil {
		t.Errorf("a receipt of exactly 16 KiB error = %v, want accepted", err)
	}
	_, err := approvals.ParseReceipt(pad(16<<10 - len(valid) + 1))
	wantMalformed(t, err, "json", "Too long")
}

func TestParseReceipt_Refusals(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	tests := []struct {
		name       string
		mutate     func(d fixture.Doc)
		wantPart   string
		wantReason string
	}{
		{"missing statement", func(d fixture.Doc) { delete(d, "statement") }, "receipt", "Missing member"},
		{"missing keyId", func(d fixture.Doc) { delete(d, "keyId") }, "receipt", "Missing member"},
		{"missing webauthn", func(d fixture.Doc) { delete(d, "webauthn") }, "receipt", "Missing member"},
		{"unknown member", func(d fixture.Doc) { d["extra"] = 1 }, "receipt", "Unknown member"},
		{"factors without the proofs it needs", func(d fixture.Doc) { d["factors"] = []any{} }, "receipt", "Invalid factors"},
		{"keyId is a number", func(d fixture.Doc) { d["keyId"] = 7 }, "receipt", "Not a string"},
		{"keyId empty", func(d fixture.Doc) { d["keyId"] = "" }, "receipt", "Invalid key ID"},
		{"keyId with a space", func(d fixture.Doc) { d["keyId"] = "k 1" }, "receipt", "Invalid key ID"},
		{"keyId of 129 bytes", func(d fixture.Doc) { d["keyId"] = strings.Repeat("k", 129) }, "receipt", "Invalid key ID"},
		{"keyId with a quote", func(d fixture.Doc) { d["keyId"] = `k"1` }, "receipt", "Invalid key ID"},

		{"statement is a string", func(d fixture.Doc) { d["statement"] = "x" }, "statement", "Not an object"},
		{"statement is an array", func(d fixture.Doc) { d["statement"] = []any{} }, "statement", "Not an object"},
		{"statement missing a member", func(d fixture.Doc) { delete(d["statement"].(map[string]any), "host") }, "statement", "Missing member"},
		{"statement missing type", func(d fixture.Doc) { delete(d["statement"].(map[string]any), "type") }, "statement", "Missing member"},
		{"statement with an unknown member", func(d fixture.Doc) { d["statement"].(map[string]any)["extra"] = 1 }, "statement", "Unknown member"},
		{"statement with factors that are not a list", func(d fixture.Doc) { d["statement"].(map[string]any)["factors"] = 1 }, "statement", "Invalid factors"},
		{"statement type is another", func(d fixture.Doc) { d["statement"].(map[string]any)["type"] = "g3deon.approvals.manifest" }, "statement", "Wrong type"},
		{"statement type is a number", func(d fixture.Doc) { d["statement"].(map[string]any)["type"] = 1 }, "statement", "Wrong type"},
		{"host is a number", func(d fixture.Doc) { d["statement"].(map[string]any)["host"] = 1 }, "statement", "Not a string"},
		{"host empty", func(d fixture.Doc) { d["statement"].(map[string]any)["host"] = "" }, "statement", "Invalid text"},
		{"host with a space", func(d fixture.Doc) { d["statement"].(map[string]any)["host"] = "h 1" }, "statement", "Invalid text"},
		{"proposal with a newline", func(d fixture.Doc) { d["statement"].(map[string]any)["proposal"] = "p\n1" }, "statement", "Invalid text"},
		{"capability non-ASCII", func(d fixture.Doc) { d["statement"].(map[string]any)["capability"] = "crm.é" }, "statement", "Invalid text"},
		{"deployment of 129 bytes", func(d fixture.Doc) { d["statement"].(map[string]any)["deployment"] = strings.Repeat("d", 129) }, "statement", "Invalid text"},
		{"jobVersion empty", func(d fixture.Doc) { d["statement"].(map[string]any)["jobVersion"] = "" }, "statement", "Invalid text"},
		{"suite empty", func(d fixture.Doc) { d["statement"].(map[string]any)["suite"] = "" }, "statement", "Invalid text"},
		{"argsHash all zero", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 32)) }, "statement", "Zero hash"},
		{"evidenceHash all zero", func(d fixture.Doc) { d["statement"].(map[string]any)["evidenceHash"] = b64(make([]byte, 32)) }, "statement", "Zero hash"},
		{"argsHash of 31 bytes", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 31)) }, "statement", "Wrong length"},
		{"argsHash of 33 bytes", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 33)) }, "statement", "Wrong length"},
		{"argsHash with padding", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 32)) + "=" }, "statement", "Invalid base64url"},
		{"evidenceHash with padding", func(d fixture.Doc) { d["statement"].(map[string]any)["evidenceHash"] = b64(make([]byte, 32)) + "=" }, "statement", "Invalid base64url"},
		{"argsHash padded to a longer text", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 32)) + "====" }, "statement", "Invalid base64url"},
		{"argsHash of 33 bytes with padding", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = b64(make([]byte, 33)) + "=" }, "statement", "Invalid base64url"},
		{"argsHash in the standard alphabet", func(d fixture.Doc) { d["statement"].(map[string]any)["argsHash"] = strings.Repeat("+", 43) }, "statement", "Invalid base64url"},
		{"nonce with padding", func(d fixture.Doc) { d["statement"].(map[string]any)["nonce"] = b64(make([]byte, 16)) + "==" }, "statement", "Invalid base64url"},
		{"nonce of 65 bytes with padding", func(d fixture.Doc) { d["statement"].(map[string]any)["nonce"] = b64(make([]byte, 65)) + "=" }, "statement", "Invalid base64url"},
		{"evidenceHash not base64url", func(d fixture.Doc) { d["statement"].(map[string]any)["evidenceHash"] = strings.Repeat("!", 43) }, "statement", "Invalid base64url"},
		{"evidenceHash with trailing bits", func(d fixture.Doc) { d["statement"].(map[string]any)["evidenceHash"] = strings.Repeat("A", 42) + "B" }, "statement", "Invalid base64url"},
		{"evidenceHash with a newline escape", func(d fixture.Doc) {
			d["statement"].(map[string]any)["evidenceHash"] = b64(make([]byte, 32))[:20] + "\n" + b64(make([]byte, 32))[20:]
		}, "statement", "Invalid base64url"},
		{"nonce of 15 bytes", func(d fixture.Doc) { d["statement"].(map[string]any)["nonce"] = b64(make([]byte, 15)) }, "statement", "Wrong length"},
		{"nonce of 65 bytes", func(d fixture.Doc) { d["statement"].(map[string]any)["nonce"] = b64(make([]byte, 65)) }, "statement", "Wrong length"},
		{"nonce in the standard alphabet", func(d fixture.Doc) {
			d["statement"].(map[string]any)["nonce"] = "+/+/+/+/+/+/+/+/+/+/+w"
		}, "statement", "Invalid base64url"},
		{"nonce is a number", func(d fixture.Doc) { d["statement"].(map[string]any)["nonce"] = 5 }, "statement", "Not a string"},
		{"issuedAt is a string", func(d fixture.Doc) { d["statement"].(map[string]any)["issuedAt"] = "1764699880" }, "statement", "Not an integer"},
		{"expiresAt is null", func(d fixture.Doc) { d["statement"].(map[string]any)["expiresAt"] = nil }, "statement", "Not an integer"},
		{"issuedAt negative", func(d fixture.Doc) { d["statement"].(map[string]any)["issuedAt"] = -1 }, "statement", "Time out of range"},

		{"webauthn is a string", func(d fixture.Doc) { d["webauthn"] = "x" }, "webauthn", "Not an object"},
		{"webauthn missing signature", func(d fixture.Doc) { delete(d["webauthn"].(map[string]any), "signature") }, "webauthn", "Missing member"},
		{"webauthn missing authenticatorData", func(d fixture.Doc) { delete(d["webauthn"].(map[string]any), "authenticatorData") }, "webauthn", "Missing member"},
		{"webauthn with an unknown member", func(d fixture.Doc) { d["webauthn"].(map[string]any)["userHandle"] = "x" }, "webauthn", "Unknown member"},
		{"authenticatorData of 36 bytes", func(d fixture.Doc) { d["webauthn"].(map[string]any)["authenticatorData"] = b64(make([]byte, 36)) }, "webauthn", "Wrong length"},
		{"authenticatorData of 1025 bytes", func(d fixture.Doc) { d["webauthn"].(map[string]any)["authenticatorData"] = b64(make([]byte, 1025)) }, "webauthn", "Wrong length"},
		{"authenticatorData empty", func(d fixture.Doc) { d["webauthn"].(map[string]any)["authenticatorData"] = "" }, "webauthn", "Wrong length"},
		{"clientDataJSON empty", func(d fixture.Doc) { d["webauthn"].(map[string]any)["clientDataJSON"] = "" }, "webauthn", "Wrong length"},
		{"clientDataJSON of 4097 bytes", func(d fixture.Doc) { d["webauthn"].(map[string]any)["clientDataJSON"] = b64(make([]byte, 4097)) }, "webauthn", "Wrong length"},
		{"signature of 7 bytes", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = b64(make([]byte, 7)) }, "webauthn", "Wrong length"},
		{"signature of 73 bytes", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = b64(make([]byte, 73)) }, "webauthn", "Wrong length"},
		{"signature with padding", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = b64(make([]byte, 70)) + "==" }, "webauthn", "Invalid base64url"},
		{"signature with padding of the right length", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = b64(make([]byte, 8)) + "==" }, "webauthn", "Invalid base64url"},
		{"signature in the standard alphabet", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = "+/+/+/+/+/+/+w" }, "webauthn", "Invalid base64url"},
		{"signature is a number", func(d fixture.Doc) { d["webauthn"].(map[string]any)["signature"] = 3 }, "webauthn", "Not a string"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			d := receiptDoc(t, w)
			tt.mutate(d)
			_, err := approvals.ParseReceipt(marshal(d))
			wantMalformed(t, err, tt.wantPart, tt.wantReason)
		})
	}
}

func TestParseReceipt_WebAuthnLengthBoundaries(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	tests := []struct {
		name string
		part string
		n    int
		ok   bool
	}{
		{"authenticatorData", "authenticatorData", 37, true},
		{"authenticatorData", "authenticatorData", 1024, true},
		{"clientDataJSON", "clientDataJSON", 1, true},
		{"clientDataJSON", "clientDataJSON", 4096, true},
		{"signature", "signature", 8, true},
		{"signature", "signature", 72, true},
	}
	for _, tt := range tests {
		t.Run(tt.name+"/"+string(rune('0'+tt.n%10)), func(t *testing.T) {
			t.Parallel()
			d := receiptDoc(t, w)
			d["webauthn"].(map[string]any)[tt.part] = b64(make([]byte, tt.n))
			if _, err := approvals.ParseReceipt(marshal(d)); err != nil {
				t.Errorf("%s of %d bytes error = %v, want parsed", tt.part, tt.n, err)
			}
		})
	}
}

func TestParseReceipt_StrictReader(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	valid := string(w.receipt(t))
	tests := []struct {
		name string
		give string
	}{
		{"empty", ""},
		{"not JSON", "receipt"},
		{"array", "[]"},
		{"trailing text", valid + "x"},
		{"duplicate member", strings.Replace(valid, `"keyId":"k_p1"`, `"keyId":"k_p1","keyId":"k_p2"`, 1)},
		{"case-colliding member", strings.Replace(valid, `"keyId":"k_p1"`, `"keyId":"k_p1","KeyId":"k_p2"`, 1)},
		{"BOM", "\xef\xbb\xbf" + valid},
		{"float for the issuedAt", strings.Replace(valid, `"issuedAt":1764699880`, `"issuedAt":1764699880.0`, 1)},
		{"exponent for the issuedAt", strings.Replace(valid, `"issuedAt":1764699880`, `"issuedAt":1.76469988e9`, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := approvals.ParseReceipt([]byte(tt.give))
			if !fault.Is(err, approvals.ErrMalformed) {
				t.Errorf("error = %v, want ErrMalformed", err)
			}
		})
	}
	t.Run("duplicate member in the statement", func(t *testing.T) {
		t.Parallel()
		doc := strings.Replace(valid, `"host":"host_01"`, `"host":"host_01","host":"host_02"`, 1)
		_, err := approvals.ParseReceipt([]byte(doc))
		wantMalformed(t, err, "json", "Duplicate name")
	})
	t.Run("a one-space-different spelling parses to the same receipt", func(t *testing.T) {
		t.Parallel()
		spaced := strings.ReplaceAll(valid, `":`, `" : `)
		a, err1 := approvals.ParseReceipt([]byte(valid))
		b, err2 := approvals.ParseReceipt([]byte(spaced))
		if err1 != nil || err2 != nil || a.KeyID != b.KeyID || string(a.WebAuthn.Signature) != string(b.WebAuthn.Signature) {
			t.Errorf("spaced receipt: %v, %v", err1, err2)
		}
	})
}

// An unknown but well-formed suite parses (so that Verify can say ErrUnsupportedSuite at step 4);
// a statement with expiresAt <= issuedAt parses too (Verify says ErrMalformed at step 6).
func TestParseReceipt_LeavesSuiteAndLifetimeToVerify(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	doc := w.stmtDoc(t)
	doc["suite"] = "webauthn-es256+totp"
	doc["expiresAt"] = doc["issuedAt"]
	r, err := approvals.ParseReceipt(fixture.SignReceipt(fixture.Canonical(doc), "k_p1", appr1, 1))
	if err != nil || r.Statement.Suite != "webauthn-es256+totp" {
		t.Errorf("ParseReceipt = %+v, %v", r.Statement.Suite, err)
	}
}

func TestParseReceipt_ErrorsNeverHoldTheInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	d := receiptDoc(t, w)
	d["keyId"] = "secret-key-id-1234 with space"
	d["statement"].(map[string]any)["host"] = "secret-host-9876\n"
	_, err := approvals.ParseReceipt(marshal(d))
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v, must not hold the input", err)
	}
}

// A time above 2^53-1 cannot appear in a statement: the strict reader refuses the number before the
// statement rules see it, so "Time out of range" is for a negative time only.
func TestParseReceipt_TimeAbove2To53IsTheReaders(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	good := string(w.receipt(t))
	for _, name := range []string{"issuedAt", "expiresAt"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := strings.Index(good, `"`+name+`":`)
			if i < 0 {
				t.Fatalf("no %s in %s", name, good)
			}
			j := i + len(name) + 3
			k := j
			for good[k] >= '0' && good[k] <= '9' {
				k++
			}
			for lit, reason := range map[string]string{
				"9007199254740991": "",
				"9007199254740992": "Number out of range",
				"-1":               "Time out of range",
			} {
				_, err := approvals.ParseReceipt([]byte(good[:j] + lit + good[k:]))
				switch {
				case reason == "":
					if err != nil {
						t.Errorf("%s %s: error = %v, want accepted", name, lit, err)
					}
				case reason == "Number out of range":
					wantMalformed(t, err, "json", reason)
				default:
					wantMalformed(t, err, "statement", reason)
				}
			}
		})
	}
}
