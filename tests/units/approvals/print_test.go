package approvals_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/approvals"
)

// Security review S2-5: Approval, Expected, Receipt, FactorProof, FactorInput and Statement hold the
// arguments, the evidence, the nonce and the factor proofs as plain fields. They print the key ID,
// the names of the action, the factor types and lengths through every fmt verb and through log/slog,
// never the bytes. What a method cannot reach (%p, a value nested in a struct given to slog's JSON
// handler) stays with the caller, as in permissions.

// secret is a named byte string a value below is built with: if any spelling of it shows up in an
// output, a value printed it.
type secret struct {
	name  string
	bytes []byte
}

// spellings are the ways a log line can hold bytes: as text, as base64 (both alphabets), as hex and
// as the list of numbers fmt writes for a byte slice (with and without brackets).
func (s secret) spellings() []string {
	return []string{
		string(s.bytes),
		base64.StdEncoding.EncodeToString(s.bytes),
		base64.RawStdEncoding.EncodeToString(s.bytes),
		base64.URLEncoding.EncodeToString(s.bytes),
		base64.RawURLEncoding.EncodeToString(s.bytes),
		hex.EncodeToString(s.bytes),
		strings.ToUpper(hex.EncodeToString(s.bytes)),
		fmt.Sprint(s.bytes),
		strings.Trim(fmt.Sprint(s.bytes), "[]"),
	}
}

func wantNoSecret(t *testing.T, where, out string, secrets []secret) {
	t.Helper()
	for _, s := range secrets {
		if len(s.bytes) == 0 {
			t.Fatalf("secret %s is empty: the test would prove nothing", s.name)
		}
		for _, spelling := range s.spellings() {
			if strings.Contains(out, spelling) {
				t.Errorf("%s holds the %s as %q: %s", where, s.name, spelling, out)
			}
		}
	}
}

// printedWorld is every printable value of the package built with canary bytes: from a real
// Verify (the Approval, the FactorInput Check saw, the parsed Receipt) and the Expected given to it.
type printedWorld struct {
	values  map[string]any // each is a value; the test also prints a pointer to a copy
	secrets []secret
}

func newPrintedWorld(t *testing.T) printedWorld {
	t.Helper()
	w := factorWorld(t)
	w.args = []byte(`{"iban":"DO28BAGR00000001212453611324","note":"CANARY-ARGS"}`)
	h, err := approvals.ArgsHash(w.args)
	if err != nil {
		t.Fatal(err)
	}
	w.stmt.ArgsHash = h
	w.evidence = []byte("CANARY-EVIDENCE")
	w.stmt.EvidenceHash = approvals.EvidenceHash(w.evidence)

	var seen approvals.FactorInput
	want := otpWant(w, func(in approvals.FactorInput) error { seen = in; return bindingCheck(in) })
	proof := otpProof(w.challenge(t), "otp", "k_p1")
	receipt := w.factorReceipt(t, "k_p1", appr1, proof)
	a, err := w.v.Verify(receipt, want, w.m, w.now)
	if err != nil {
		t.Fatal(err)
	}
	r, err := approvals.ParseReceipt(receipt)
	if err != nil {
		t.Fatal(err)
	}
	// The binding of Atta, so Expected prints its nonce and times too.
	want.Nonce, want.IssuedAt, want.ExpiresAt = w.stmt.Nonce, w.stmt.IssuedAt, w.stmt.ExpiresAt

	return printedWorld{
		values: map[string]any{
			"Approval":    a,
			"Expected":    want,
			"Receipt":     r,
			"FactorProof": r.Factors[0],
			"FactorInput": seen,
			"Statement":   w.stmt,
		},
		secrets: []secret{
			{"arguments", w.args}, {"canonical arguments", a.Args}, {"evidence", w.evidence}, {"nonce", a.Nonce},
			{"proof", proof}, {"challenge", w.challenge(t)},
			{"authenticator data", r.WebAuthn.AuthenticatorData}, {"client data", r.WebAuthn.ClientDataJSON},
			{"signature", r.WebAuthn.Signature},
			{"arguments hash", w.stmt.ArgsHash[:]}, {"evidence hash", w.stmt.EvidenceHash[:]},
		},
	}
}

var printVerbs = []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%10v", "%-30s", "%.3v", "%+q"}

// The PoC of S2-5 turned around: one log line of an approval, a request, a receipt or a factor input
// holds none of the bytes, by value and by pointer, through every verb and through slog's text and
// JSON handlers.
func TestPrint_NoVerbOrLogHandlerPrintsTheBytes(t *testing.T) {
	t.Parallel()
	pw := newPrintedWorld(t)
	for name, value := range pw.values {
		pointer := pointerTo(value)
		for form, v := range map[string]any{"value": value, "pointer": pointer} {
			t.Run(name+"/"+form, func(t *testing.T) {
				t.Parallel()
				for _, verb := range printVerbs {
					wantNoSecret(t, "Sprintf("+verb+")", fmt.Sprintf(verb, v), pw.secrets)
				}
				wantNoSecret(t, "Sprint", fmt.Sprint(v), pw.secrets)
				wantNoSecret(t, "Sprintln", fmt.Sprintln(v), pw.secrets)
				// Every verb gives the one text.
				want := fmt.Sprint(v)
				for _, verb := range printVerbs {
					if got := fmt.Sprintf(verb, v); got != want {
						t.Errorf("Sprintf(%q) = %q, want %q", verb, got, want)
					}
				}
				var jsonBuf, textBuf bytes.Buffer
				slog.New(slog.NewJSONHandler(&jsonBuf, nil)).Info("logged", "value", v)
				slog.New(slog.NewTextHandler(&textBuf, nil)).Info("logged", "value", v)
				wantNoSecret(t, "slog JSON", jsonBuf.String(), pw.secrets)
				wantNoSecret(t, "slog text", textBuf.String(), pw.secrets)
				if !strings.Contains(jsonBuf.String(), "approvals.") || !strings.Contains(textBuf.String(), "approvals.") {
					t.Errorf("slog did not use LogValue: %s | %s", jsonBuf.String(), textBuf.String())
				}
				lv, ok := v.(slog.LogValuer)
				if !ok {
					t.Fatalf("%T has no LogValue", v)
				}
				if got := lv.LogValue().String(); got != want {
					t.Errorf("LogValue = %q, want the printed text %q", got, want)
				}
			})
		}
	}
}

// pointerTo returns a pointer to a copy of v, whatever its type.
func pointerTo(v any) any {
	switch x := v.(type) {
	case approvals.Approval:
		return &x
	case approvals.Expected:
		return &x
	case approvals.Receipt:
		return &x
	case approvals.FactorProof:
		return &x
	case approvals.FactorInput:
		return &x
	case approvals.Statement:
		return &x
	}
	panic(fmt.Sprintf("no pointer for %T", v))
}

// What a printed value does say: the names and the lengths, so a log line is still useful.
func TestPrint_SaysWhatIsSafeToSay(t *testing.T) {
	t.Parallel()
	pw := newPrintedWorld(t)
	a := pw.values["Approval"].(approvals.Approval)
	for name, wants := range map[string][]string{
		"Approval": {
			"approvals.Approval{", `keyId: "k_p1"`, `proposal: "p_123"`, `capability: "crm.contacts.update"`,
			`deployment: "` + deployment + `"`, `host: "` + hostID + `"`, "factors: [otp]",
			fmt.Sprintf("args: %d bytes", len(a.Args)), fmt.Sprintf("signCount: %d", a.SignCount),
		},
		"Expected": {
			"approvals.Expected{", `host: "` + hostID + `"`, `proposal: "p_123"`, `capability: "crm.contacts.update"`,
			`jobVersion: "7"`, fmt.Sprintf("args: %d bytes", len(pw.values["Expected"].(approvals.Expected).Args)), "evidence: 15 bytes", "nonce: 16 bytes", "factors: [otp]",
		},
		"Receipt": {
			"approvals.Receipt{", `keyId: "k_p1"`, `proposal: "p_123"`, "factors: [otp: 32 bytes]",
			fmt.Sprintf("authenticatorData: %d bytes", len(pw.secrets[6].bytes)),
			fmt.Sprintf("clientDataJSON: %d bytes", len(pw.secrets[7].bytes)),
			fmt.Sprintf("signature: %d bytes", len(pw.secrets[8].bytes)),
		},
		"FactorProof": {`approvals.FactorProof{type: "otp", proof: 32 bytes}`},
		"FactorInput": {`approvals.FactorInput{type: "otp", keyId: "k_p1", proof: 32 bytes, challenge: 32 bytes}`},
		"Statement": {
			"approvals.Statement{", `suite: "webauthn-es256+factors"`, `proposal: "p_123"`, "factors: [otp]", "nonce: 16 bytes",
		},
	} {
		got := fmt.Sprint(pw.values[name])
		for _, want := range wants {
			if !strings.Contains(got, want) {
				t.Errorf("%s prints %q, want it to hold %q", name, got, want)
			}
		}
	}
}

// A value that holds nothing prints without a panic and says so; a nil Evidence is not an empty one.
func TestPrint_ZeroValuesAndNilEvidence(t *testing.T) {
	t.Parallel()
	for _, v := range []any{
		approvals.Approval{}, approvals.Expected{}, approvals.Receipt{}, approvals.FactorProof{},
		approvals.FactorInput{}, approvals.Statement{},
	} {
		if s := fmt.Sprintf("%v %+v %#v %s", v, v, v, v); s == "" {
			t.Errorf("%T prints nothing", v)
		}
	}
	nilEvidence := fmt.Sprint(approvals.Expected{Host: "h"})
	emptyEvidence := fmt.Sprint(approvals.Expected{Host: "h", Evidence: []byte{}})
	if nilEvidence == emptyEvidence || !strings.Contains(nilEvidence, "evidence: none") || !strings.Contains(emptyEvidence, "evidence: 0 bytes") {
		t.Errorf("nil evidence %q and empty evidence %q must differ", nilEvidence, emptyEvidence)
	}
	// Text that is not a safe token is quoted, so a line break cannot split a log line.
	if s := fmt.Sprint(approvals.FactorInput{KeyID: "k\nx"}); strings.Contains(s, "\n") {
		t.Errorf("a key ID with a line break splits the line: %q", s)
	}
}

// The factors of a Receipt are covered by the Receipt's own Format, and a slice of FactorProof or
// of Receipts, which fmt walks element by element, prints each through its own Format.
func TestPrint_ReceiptFactorsAndSlices(t *testing.T) {
	t.Parallel()
	pw := newPrintedWorld(t)
	r := pw.values["Receipt"].(approvals.Receipt)
	for _, v := range []any{[]approvals.FactorProof{r.Factors[0]}, []approvals.Receipt{r}, map[string]approvals.Approval{"a": pw.values["Approval"].(approvals.Approval)}} {
		for _, verb := range printVerbs {
			wantNoSecret(t, fmt.Sprintf("Sprintf(%s) of %T", verb, v), fmt.Sprintf(verb, v), pw.secrets)
		}
	}
}

// The fault of a refused receipt stays clean too (it did already).
func TestPrint_AFactorFaultStaysClean(t *testing.T) {
	t.Parallel()
	w := factorWorld(t)
	want := otpWant(w, bindingCheck)
	_, err := w.v.Verify(w.factorReceipt(t, "k_p1", appr1, []byte("PROOF-CANARY")), want, w.m, w.now)
	if err == nil || strings.Contains(err.Error(), "CANARY") {
		t.Errorf("fault = %v", err)
	}
}
