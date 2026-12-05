package approvals_test

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/approvals/webauthn"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/authn"
	"go.g3deon.com/pkgs/tests/units/approvals/internal/fixture"
)

func TestVerify_Valid(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now)
	if err != nil {
		t.Fatalf("Verify error = %v", err)
	}
	if a.KeyID != "k_p1" {
		t.Errorf("KeyID = %q, want k_p1", a.KeyID)
	}
	if !bytes.Equal(a.Nonce, w.stmt.Nonce) {
		t.Errorf("Nonce = %x, want %x", a.Nonce, w.stmt.Nonce)
	}
	if a.SignCount != 1 {
		t.Errorf("SignCount = %d, want 1", a.SignCount)
	}
	if !a.Flags.UP || !a.Flags.UV {
		t.Errorf("Flags = %+v, want UP and UV", a.Flags)
	}
	if want := w.stmt.ExpiresAt.Add(30 * time.Second); !a.NonceRetention.Equal(want) {
		t.Errorf("NonceRetention = %v, want ExpiresAt + ClockSkew = %v", a.NonceRetention, want)
	}
	if a.Statement.Host != hostID || a.Statement.Proposal != "p_123" {
		t.Errorf("Statement = %+v", a.Statement)
	}
}

func TestVerify_ArgumentsAreHashedNotTrusted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r := w.receipt(t)
	tests := []struct {
		name     string
		giveArgs string
		wantOK   bool
	}{
		{"reordered members still pass", `{"patch":{"name":"Ana"},"contactId":"c_42"}`, true},
		{"whitespace still passes", ` { "contactId" : "c_42" , "patch" : { "name" : "Ana" } } `, true},
		{"escaped spelling of a letter still passes", `{"contactId":"c_4~u0032","patch":{"name":"Ana"}}`, true},
		{"one byte changed", `{"contactId":"c_43","patch":{"name":"Ana"}}`, false},
		{"one name changed", `{"contactId":"c_42","patch":{"nam":"Ana"}}`, false},
		{"an extra member", `{"contactId":"c_42","patch":{"name":"Ana"},"x":1}`, false},
		{"a missing member", `{"contactId":"c_42"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			want.Args = []byte(u(tt.giveArgs))
			_, err := w.v.Verify(r, want, w.m, w.now)
			if tt.wantOK {
				if err != nil {
					t.Fatalf("Verify error = %v, want accepted", err)
				}
				return
			}
			wantMismatch(t, err, "argsHash")
		})
	}
}

// attaBind sets the three members Atta binds together: the nonce it issued and the times of the
// statement, which are w's.
func attaBind(w *world, e *approvals.Expected, nonce []byte) {
	e.Nonce = nonce
	e.IssuedAt = w.stmt.IssuedAt
	e.ExpiresAt = w.stmt.ExpiresAt
}

func wantMismatch(t *testing.T, err error, field string) {
	t.Helper()
	if !fault.Is(err, approvals.ErrMismatch) {
		t.Fatalf("error = %v, want ErrMismatch field=%s", err, field)
	}
	if want := " field=" + field; !strings.HasSuffix(err.Error(), want) {
		t.Errorf("error = %q, want it to end with %q", err, want)
	}
}

// The caller's arguments are the caller's to fix: not JSON the strict reader accepts is
// ErrInvalidArgs, before the receipt is even read.
func TestVerify_UnacceptableArguments(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, tt := range []struct{ name, args string }{
		{"1.0 for 1", `{"contactId":"c_42","patch":{"n":1.0}}`},
		{"a case-colliding member", `{"contactId":"c_42","ContactId":"c_43","patch":{"name":"Ana"}}`},
		{"a duplicate member", `{"contactId":"c_42","contactId":"c_42"}`},
		{"empty", ``},
		{"not JSON", `contactId=c_42`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			want.Args = []byte(tt.args)
			_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
			if !fault.Is(err, approvals.ErrInvalidArgs) {
				t.Errorf("error = %v, want ErrInvalidArgs", err)
			}
			// Before the receipt is parsed: a garbage receipt reports the arguments first.
			_, err = w.v.Verify([]byte("garbage"), want, w.m, w.now)
			if !fault.Is(err, approvals.ErrInvalidArgs) {
				t.Errorf("with a garbage receipt, error = %v, want ErrInvalidArgs first", err)
			}
		})
	}
}

func TestVerify_Mismatch(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	tests := []struct {
		name      string
		mutate    func(*approvals.Expected)
		wantField string
	}{
		{"host", func(e *approvals.Expected) { e.Host = "host_02" }, "host"},
		{"proposal", func(e *approvals.Expected) { e.Proposal = "p_124" }, "proposal"},
		{"capability", func(e *approvals.Expected) { e.Capability = "crm.contacts.delete" }, "capability"},
		{"job version", func(e *approvals.Expected) { e.JobVersion = "8" }, "jobVersion"},
		{"evidence", func(e *approvals.Expected) { e.Evidence = []byte("other evidence") }, "evidenceHash"},
		{"nonce Atta issued", func(e *approvals.Expected) { attaBind(w, e, []byte("fedcba9876543210")) }, "nonce"},
		{"a longer nonce", func(e *approvals.Expected) { attaBind(w, e, append([]byte("0123456789abcdef"), 0)) }, "nonce"},
		{"an empty non-nil nonce", func(e *approvals.Expected) { attaBind(w, e, []byte{}) }, "nonce"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			tt.mutate(&want)
			_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
			wantMismatch(t, err, tt.wantField)
		})
	}
	t.Run("deployment", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["deployment"] = "mejia-test"
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now)
		wantMismatch(t, err, "deployment")
	})
	t.Run("Atta's own nonce, when equal, is accepted", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		attaBind(w, &want, []byte("0123456789abcdef"))
		if _, err := w.v.Verify(w.receipt(t), want, w.m, w.now); err != nil {
			t.Errorf("Verify error = %v, want accepted", err)
		}
	})
	// S1: Atta binds the lifetime it issued, as it binds the nonce (WebAuthn 13.4.3: the challenge must
	// match what was generated).
	t.Run("times Atta issued, when equal, are accepted", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Nonce = []byte("0123456789abcdef")
		want.IssuedAt = w.stmt.IssuedAt
		want.ExpiresAt = w.stmt.ExpiresAt
		if _, err := w.v.Verify(w.receipt(t), want, w.m, w.now); err != nil {
			t.Errorf("Verify error = %v, want accepted", err)
		}
	})
	t.Run("times are compared in whole seconds, as the statement holds them", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		attaBind(w, &want, []byte("0123456789abcdef"))
		want.IssuedAt = w.stmt.IssuedAt.Add(900 * time.Millisecond)
		want.ExpiresAt = w.stmt.ExpiresAt.Add(900 * time.Millisecond)
		if _, err := w.v.Verify(w.receipt(t), want, w.m, w.now); err != nil {
			t.Errorf("Verify error = %v, want accepted", err)
		}
	})
	t.Run("times left unset are not compared", func(t *testing.T) {
		t.Parallel()
		// 30 days after the head was issued: a world whose MaxManifestAge is 60 days (DEVOPS-562), so the
		// audit's 30-day shift still tests what it tested.
		w := newWorld(t, maxAge(60*day))
		doc := w.stmtDoc(t)
		doc["issuedAt"] = w.stmt.IssuedAt.Add(30 * 24 * time.Hour).Unix()
		doc["expiresAt"] = w.stmt.ExpiresAt.Add(30 * 24 * time.Hour).Unix()
		now := w.now.Add(30 * 24 * time.Hour)
		if _, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, now); err != nil {
			t.Errorf("Verify error = %v, want accepted as before: no time was bound", err)
		}
	})
	t.Run("a receipt shifted 30 days is refused when the issued times are bound", func(t *testing.T) {
		t.Parallel()
		// As above: MaxManifestAge of 60 days, so the 30-day shift is not "too old" (DEVOPS-562).
		w := newWorld(t, maxAge(60*day))
		doc := w.stmtDoc(t)
		doc["issuedAt"] = w.stmt.IssuedAt.Add(30 * 24 * time.Hour).Unix()
		doc["expiresAt"] = w.stmt.ExpiresAt.Add(30 * 24 * time.Hour).Unix()
		want := w.want()
		want.Nonce = []byte("0123456789abcdef")
		want.IssuedAt = w.stmt.IssuedAt
		want.ExpiresAt = w.stmt.ExpiresAt
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), want, w.m, w.now.Add(30*24*time.Hour))
		wantMismatch(t, err, "issuedAt")
	})
	t.Run("a lifetime stretched from 2 to 5 minutes is refused on expiresAt, with all three bound", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["expiresAt"] = w.stmt.IssuedAt.Add(5 * time.Minute).Unix()
		want := w.want()
		attaBind(w, &want, []byte("0123456789abcdef"))
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), want, w.m, w.now.Add(289*time.Second))
		wantMismatch(t, err, "expiresAt")
	})
	t.Run("issuedAt is reported before expiresAt, and after the nonce", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		attaBind(w, &want, []byte("0123456789abcdef"))
		want.IssuedAt = w.stmt.IssuedAt.Add(time.Second)
		want.ExpiresAt = w.stmt.ExpiresAt.Add(time.Second)
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		wantMismatch(t, err, "issuedAt")
		want.Nonce = []byte("fedcba9876543210")
		_, err = w.v.Verify(w.receipt(t), want, w.m, w.now)
		wantMismatch(t, err, "nonce")
	})
	t.Run("the first mismatch in the documented order is reported", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.JobVersion = "8"
		want.Proposal = "p_124"
		want.Host = "host_02"
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		wantMismatch(t, err, "host")
		want.Host = hostID
		_, err = w.v.Verify(w.receipt(t), want, w.m, w.now)
		wantMismatch(t, err, "proposal")
		want.Proposal = "p_123"
		_, err = w.v.Verify(w.receipt(t), want, w.m, w.now)
		wantMismatch(t, err, "jobVersion")
	})
	t.Run("the error never holds the values", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Host = "secret-host-42"
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		if err == nil || strings.Contains(err.Error(), "secret-host-42") || strings.Contains(err.Error(), hostID) {
			t.Errorf("error = %v, must name the field only", err)
		}
	})
}

func TestVerify_Time(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	issued, expires := w.stmt.IssuedAt, w.stmt.ExpiresAt
	tests := []struct {
		name string
		now  time.Time
		want fault.Code // the zero Code when accepted
	}{
		{name: "one second before expiry", now: expires.Add(-time.Second)},
		{name: "at the instant of expiry", now: expires, want: approvals.ErrExpired},
		{name: "after expiry", now: expires.Add(time.Hour), want: approvals.ErrExpired},
		{name: "exactly ClockSkew before issuance", now: issued.Add(-30 * time.Second)},
		{name: "one second beyond ClockSkew", now: issued.Add(-31 * time.Second), want: approvals.ErrNotYetValid},
		{name: "a day before", now: issued.Add(-24 * time.Hour), want: approvals.ErrNotYetValid},
		{name: "nanoseconds beyond ClockSkew", now: issued.Add(-30*time.Second - time.Nanosecond), want: approvals.ErrNotYetValid},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := w.v.Verify(w.receipt(t), w.want(), w.m, tt.now)
			if tt.want == (fault.Code{}) {
				if err != nil {
					t.Fatalf("Verify error = %v, want accepted", err)
				}
				return
			}
			if !fault.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
	t.Run("lifetime at MaxTTL", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["expiresAt"] = issued.Add(5 * time.Minute).Unix()
		if _, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now); err != nil {
			t.Errorf("Verify error = %v, want accepted", err)
		}
	})
	t.Run("lifetime above MaxTTL", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["expiresAt"] = issued.Add(5*time.Minute + time.Second).Unix()
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now)
		if !fault.Is(err, approvals.ErrTTLTooLong) {
			t.Fatalf("error = %v, want ErrTTLTooLong", err)
		}
		if strings.Contains(err.Error(), "300") || strings.Contains(err.Error(), "5m") {
			t.Errorf("error = %q, must not hold the setting's value", err)
		}
	})
	t.Run("a configured MaxTTL", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, func(c *approvals.Config) { c.MaxTTL = time.Minute })
		_, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now) // 2 minutes
		if !fault.Is(err, approvals.ErrTTLTooLong) {
			t.Errorf("error = %v, want ErrTTLTooLong", err)
		}
	})
	t.Run("a configured ClockSkew", func(t *testing.T) {
		t.Parallel()
		w := newWorld(t, func(c *approvals.Config) { c.ClockSkew = 2 * time.Minute })
		if _, err := w.v.Verify(w.receipt(t), w.want(), w.m, issued.Add(-2*time.Minute)); err != nil {
			t.Errorf("Verify error = %v, want accepted within the skew", err)
		}
		a, _ := w.v.Verify(w.receipt(t), w.want(), w.m, w.now)
		if want := expires.Add(2 * time.Minute); !a.NonceRetention.Equal(want) {
			t.Errorf("NonceRetention = %v, want %v", a.NonceRetention, want)
		}
	})
	for _, tt := range []struct {
		name string
		set  func(doc fixture.Doc)
	}{
		{"expiresAt equal to issuedAt", func(d fixture.Doc) { d["expiresAt"] = d["issuedAt"] }},
		{"expiresAt before issuedAt", func(d fixture.Doc) { d["expiresAt"] = int64(1764699000) }},
	} {
		t.Run(tt.name+" is malformed whatever the clock says", func(t *testing.T) {
			t.Parallel()
			doc := w.stmtDoc(t)
			tt.set(doc)
			r := receiptFor(doc, "k_p1", appr1)
			for _, now := range []time.Time{w.now, issued.Add(time.Hour), issued.Add(-time.Hour)} {
				_, err := w.v.Verify(r, w.want(), w.m, now)
				wantMalformed(t, err, "statement", "Lifetime not positive")
			}
		})
	}
}

func TestVerify_Key(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	t.Run("approver k_p2", func(t *testing.T) {
		t.Parallel()
		a, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_p2", appr2), w.want(), w.m, w.now)
		if err != nil || a.KeyID != "k_p2" {
			t.Errorf("Verify = %+v, %v, want accepted", a, err)
		}
	})
	t.Run("unknown key ID", func(t *testing.T) {
		t.Parallel()
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_nobody", appr1), w.want(), w.m, w.now)
		wantUnknownKey(t, err, "k_nobody")
	})
	t.Run("revoked key", func(t *testing.T) {
		t.Parallel()
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_old", oldKey), w.want(), w.m, w.now)
		wantKeyFault(t, err, approvals.ErrKeyRevoked, "k_old")
	})
	t.Run("admin-only key", func(t *testing.T) {
		t.Parallel()
		_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_a1", adm1), w.want(), w.m, w.now)
		wantKeyFault(t, err, approvals.ErrKeyNotAllowed, "k_a1")
		if !strings.Contains(err.Error(), " use=approve") {
			t.Errorf("error = %q, want the pair use=approve", err)
		}
	})
}

func wantKeyFault(t *testing.T, err error, code fault.Code, keyID string) {
	t.Helper()
	if !fault.Is(err, code) {
		t.Fatalf("error = %v, want %v", err, code)
	}
	if want := " keyId=" + keyID; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %q", err, want)
	}
}

// wantUnknownKey checks ErrUnknownKey and that the fault does not name keyID: the manifest never
// published it, so it is the sender's text and stays out of the fault.
func wantUnknownKey(t *testing.T, err error, keyID string) {
	t.Helper()
	if !fault.Is(err, approvals.ErrUnknownKey) {
		t.Fatalf("error = %v, want ErrUnknownKey", err)
	}
	for _, text := range []string{err.Error(), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err)} {
		if strings.Contains(text, "keyId") || strings.Contains(text, keyID) {
			t.Errorf("error %q holds the key ID of the receipt", text)
		}
	}
	for k, v := range fault.MetadataOf(err) {
		if k == "keyId" || strings.Contains(v, keyID) {
			t.Errorf("metadata %s=%q holds the key ID of the receipt", k, v)
		}
	}
}

// assertWith signs authData and clientData with key, as a hostile or odd authenticator would.
func assertWith(key *ecdsa.PrivateKey, ad, cd []byte) webauthn.Assertion {
	return webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
}

func TestVerify_Assertion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	stmt, _ := w.stmt.Bytes()
	ch := fixture.StatementChallenge(stmt)
	good := authn.UP | authn.UV
	cd := func(origin string) []byte { return authn.ClientData("webauthn.get", ch, origin, "") }
	tests := []struct {
		name      string
		give      webauthn.Assertion
		wantCheck string
	}{
		{"origin not listed", assertWith(appr1, authn.AuthData(fixture.RPID, good, 1), cd("https://evil.example")), "origin"},
		{"another RP ID", assertWith(appr1, authn.AuthData("other.example", good, 1), cd(fixture.Origin)), "rpIdHash"},
		{"UP off", assertWith(appr1, authn.AuthData(fixture.RPID, authn.UV, 1), cd(fixture.Origin)), "userPresent"},
		{"UV off", assertWith(appr1, authn.AuthData(fixture.RPID, authn.UP, 1), cd(fixture.Origin)), "userVerified"},
		{"AT set", assertWith(appr1, authn.AuthData(fixture.RPID, good|authn.AT, 1), cd(fixture.Origin)), "attestedData"},
		{"BS without BE", assertWith(appr1, authn.AuthData(fixture.RPID, good|authn.BS, 1), cd(fixture.Origin)), "backupState"},
		{"trailing bytes without ED", assertWith(appr1, authn.AuthData(fixture.RPID, good, 1, 0xa0), cd(fixture.Origin)), "extensions"},
		{"ED without bytes", assertWith(appr1, authn.AuthData(fixture.RPID, good|authn.ED, 1), cd(fixture.Origin)), "extensions"},
		{"a challenge of another statement", assertWith(appr1, authn.AuthData(fixture.RPID, good, 1),
			authn.ClientData("webauthn.get", fixture.StatementChallenge([]byte("other")), fixture.Origin, "")), "challenge"},
		{"a registration, not an assertion", assertWith(appr1, authn.AuthData(fixture.RPID, good, 1),
			authn.ClientData("webauthn.create", ch, fixture.Origin, "")), "type"},
		{"inside a cross-origin iframe", assertWith(appr1, authn.AuthData(fixture.RPID, good, 1),
			authn.ClientData("webauthn.get", ch, fixture.Origin, `,"topOrigin":"https://evil.example"`)), "topOrigin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := w.v.Verify(fixture.ReceiptJSON(stmt, "k_p1", tt.give), w.want(), w.m, w.now)
			if !fault.Is(err, approvals.ErrAssertion) {
				t.Fatalf("error = %v, want ErrAssertion", err)
			}
			if want := " check=" + tt.wantCheck; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %q, want it to end with %q", err, want)
			}
		})
	}
	t.Run("a valid UP+UV assertion with ED and extensions", func(t *testing.T) {
		t.Parallel()
		a := assertWith(appr1, authn.AuthData(fixture.RPID, good|authn.ED, 4, 0xa0), cd(fixture.Origin))
		got, err := w.v.Verify(fixture.ReceiptJSON(stmt, "k_p1", a), w.want(), w.m, w.now)
		if err != nil || got.SignCount != 4 || !got.Flags.ED {
			t.Errorf("Verify = %+v, %v", got, err)
		}
	})
}

// Host's credential alone must never approve. Its own key signs anything an ECDSA key can.
func TestVerify_HostCredentialAlone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	stmt, _ := w.stmt.Bytes()
	ch := fixture.StatementChallenge(stmt)
	t.Run("a well-formed envelope signed by a key not in the manifest", func(t *testing.T) {
		t.Parallel()
		r := fixture.SignReceipt(stmt, "k_host", hostCred, 1)
		_, err := w.v.Verify(r, w.want(), w.m, w.now)
		wantUnknownKey(t, err, "k_host")
	})
	t.Run("by a key listed with admin only", func(t *testing.T) {
		t.Parallel()
		r := fixture.SignReceipt(stmt, "k_a2", adm2, 1)
		_, err := w.v.Verify(r, w.want(), w.m, w.now)
		wantKeyFault(t, err, approvals.ErrKeyNotAllowed, "k_a2")
	})
	t.Run("a bare ECDSA signature over the challenge with no authenticator data", func(t *testing.T) {
		t.Parallel()
		sig := authn.Sign(hostCred, ch, nil)
		raw := marshal(map[string]any{"statement": json.RawMessage(stmt), "keyId": "k_p1", "signature": b64(sig)})
		_, err := w.v.Verify(raw, w.want(), w.m, w.now)
		if !fault.Is(err, approvals.ErrMalformed) {
			t.Errorf("error = %v, want ErrMalformed", err)
		}
		// The envelope present but empty of authenticator data is malformed too.
		d := receiptDoc(t, w)
		d["webauthn"] = map[string]any{"authenticatorData": "", "clientDataJSON": b64([]byte("{}")), "signature": b64(sig)}
		_, err = w.v.Verify(marshal(d), w.want(), w.m, w.now)
		wantMalformed(t, err, "webauthn", "Wrong length")
	})
	t.Run("a forged envelope with UV set, signed by Host's key, under an approver's key ID", func(t *testing.T) {
		t.Parallel()
		forged := assertWith(hostCred, authn.AuthData(fixture.RPID, authn.UP|authn.UV, 1), authn.ClientData("webauthn.get", ch, fixture.Origin, ""))
		_, err := w.v.Verify(fixture.ReceiptJSON(stmt, "k_p1", forged), w.want(), w.m, w.now)
		if !fault.Is(err, approvals.ErrSignature) {
			t.Fatalf("error = %v, want ErrSignature", err)
		}
		if !strings.Contains(err.Error(), " keyId=k_p1") {
			t.Errorf("error = %q, want the pair keyId=k_p1", err)
		}
	})
}

func TestVerify_SuiteAndFactors(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	t.Run("unknown suite", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["suite"] = "webauthn-es256+totp"
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now)
		if !fault.Is(err, approvals.ErrUnsupportedSuite) {
			t.Errorf("error = %v, want ErrUnsupportedSuite", err)
		}
	})
	t.Run("a factors member", func(t *testing.T) {
		t.Parallel()
		d := receiptDoc(t, w)
		d["factors"] = []any{map[string]any{"type": "totp"}}
		_, err := w.v.Verify(marshal(d), w.want(), w.m, w.now)
		wantMalformed(t, err, "receipt", "Invalid factors")
	})
	t.Run("the suite is checked before the statement matches", func(t *testing.T) {
		t.Parallel()
		doc := w.stmtDoc(t)
		doc["suite"] = "other"
		want := w.want()
		want.Host = "host_02"
		_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), want, w.m, w.now)
		if !fault.Is(err, approvals.ErrUnsupportedSuite) {
			t.Errorf("error = %v, want ErrUnsupportedSuite first", err)
		}
	})
}

// Replay protection is the caller's, keyed on the nonce: Verify returns it, the same for a receipt and
// for its signature's (r, n-s) twin, which is another valid encoding of the same approval.
func TestVerify_ReplayIsKeyedOnTheNonce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r := w.receipt(t)
	a1, err1 := w.v.Verify(r, w.want(), w.m, w.now)
	a2, err2 := w.v.Verify(r, w.want(), w.m, w.now)
	if err1 != nil || err2 != nil || !bytes.Equal(a1.Nonce, a2.Nonce) {
		t.Fatalf("two Verify calls: %v, %v, nonces %x %x", err1, err2, a1.Nonce, a2.Nonce)
	}
	parsed, err := approvals.ParseReceipt(r)
	if err != nil {
		t.Fatal(err)
	}
	twin := receiptDoc(t, w)
	twin["webauthn"].(map[string]any)["signature"] = b64(authn.Twin(parsed.WebAuthn.Signature))
	if twin["webauthn"].(map[string]any)["signature"] == b64(parsed.WebAuthn.Signature) {
		t.Fatal("the twin signature equals the signature")
	}
	a3, err := w.v.Verify(marshal(twin), w.want(), w.m, w.now)
	if err != nil {
		t.Fatalf("Verify of the twin error = %v, want accepted (malleability is not a refusal)", err)
	}
	if !bytes.Equal(a3.Nonce, a1.Nonce) {
		t.Errorf("twin nonce = %x, want the same nonce %x: replay must be keyed on it", a3.Nonce, a1.Nonce)
	}
}

func TestVerify_InvalidCall(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	tests := []struct {
		name         string
		verifier     *approvals.Verifier
		trust        *approvals.Manifest
		mutate       func(*approvals.Expected)
		now          time.Time
		wantArgument string
	}{
		{"nil verifier", nil, w.m, nil, w.now, "v"},
		{"nil trust", w.v, nil, nil, w.now, "trust"},
		{"zero now", w.v, w.m, nil, time.Time{}, "now"},
		{"no host", w.v, w.m, func(e *approvals.Expected) { e.Host = "" }, w.now, "want.Host"},
		{"no proposal", w.v, w.m, func(e *approvals.Expected) { e.Proposal = "" }, w.now, "want.Proposal"},
		{"no capability", w.v, w.m, func(e *approvals.Expected) { e.Capability = "" }, w.now, "want.Capability"},
		{"no job version", w.v, w.m, func(e *approvals.Expected) { e.JobVersion = "" }, w.now, "want.JobVersion"},
		{"nil evidence", w.v, w.m, func(e *approvals.Expected) { e.Evidence = nil }, w.now, "want.Evidence"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			if tt.mutate != nil {
				tt.mutate(&want)
			}
			_, err := tt.verifier.Verify(w.receipt(t), want, tt.trust, tt.now)
			if !fault.Is(err, approvals.ErrInvalidCall) {
				t.Fatalf("error = %v, want ErrInvalidCall", err)
			}
			if want := " argument=" + tt.wantArgument; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %q, want it to end with %q", err, want)
			}
		})
	}
}

// A manifest of another deployment is not this verifier's trust.
func TestVerify_TrustOfAnotherDeploymentIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	body := fixture.Canonical(fixture.BodyDoc("other-prod", 1, "", 2, genesisKeys()...))
	digest := fixture.BodyDigest(body)
	v2, err := approvals.NewVerifier(approvals.Config{
		Deployment: "other-prod", RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: b64(digest[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	m2, err := v2.OpenGenesis(fixture.Envelope(body, fixture.Signer{ID: "k_a1", Key: adm1}, fixture.Signer{ID: "k_a2", Key: adm2}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.v.Verify(w.receipt(t), w.want(), m2, w.now)
	if !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("error = %v, want ErrInvalidCall", err)
	}
}

// Atta's binding is all or none: a nonce without the times, or the times without the nonce, is a
// caller bug, refused before the receipt is read (S1: a nonce bound alone let a lifetime moved by
// 30 days through).
func TestVerify_AttaBindingIsAllOrNone(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	nonce := []byte("0123456789abcdef")
	issued, expires := w.stmt.IssuedAt, w.stmt.ExpiresAt
	tests := []struct {
		name         string
		mutate       func(*approvals.Expected)
		wantArgument string // empty: accepted
	}{
		{"none, as Host calls", func(*approvals.Expected) {}, ""},
		{"all three, as Atta calls", func(e *approvals.Expected) { e.Nonce, e.IssuedAt, e.ExpiresAt = nonce, issued, expires }, ""},
		{"nonce only", func(e *approvals.Expected) { e.Nonce = nonce }, "want.IssuedAt"},
		{"nonce and issuedAt", func(e *approvals.Expected) { e.Nonce, e.IssuedAt = nonce, issued }, "want.ExpiresAt"},
		{"an empty non-nil nonce only", func(e *approvals.Expected) { e.Nonce = []byte{} }, "want.IssuedAt"},
		{"times only", func(e *approvals.Expected) { e.IssuedAt, e.ExpiresAt = issued, expires }, "want.Nonce"},
		{"issuedAt only", func(e *approvals.Expected) { e.IssuedAt = issued }, "want.Nonce"},
		{"expiresAt only", func(e *approvals.Expected) { e.ExpiresAt = expires }, "want.Nonce"},
		{"nonce and expiresAt", func(e *approvals.Expected) { e.Nonce, e.ExpiresAt = nonce, expires }, "want.IssuedAt"},
		{"times only, set in the other order", func(e *approvals.Expected) { e.ExpiresAt = expires; e.IssuedAt = issued }, "want.Nonce"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			want := w.want()
			tt.mutate(&want)
			_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
			if tt.wantArgument == "" {
				if err != nil {
					t.Errorf("Verify error = %v, want accepted", err)
				}
				return
			}
			if !fault.Is(err, approvals.ErrInvalidCall) {
				t.Fatalf("error = %v, want ErrInvalidCall", err)
			}
			if want := " argument=" + tt.wantArgument; !strings.HasSuffix(err.Error(), want) {
				t.Errorf("error = %q, want it to end with %q", err, want)
			}
		})
	}
	t.Run("it is refused before the receipt is read", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Nonce = nonce
		_, err := w.v.Verify([]byte("garbage"), want, w.m, w.now)
		if !fault.Is(err, approvals.ErrInvalidCall) {
			t.Errorf("error = %v, want ErrInvalidCall", err)
		}
	})
	t.Run("it comes after the other input checks", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Nonce = nonce
		want.Host = ""
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		if !fault.Is(err, approvals.ErrInvalidCall) || !strings.HasSuffix(err.Error(), " argument=want.Host") {
			t.Errorf("error = %v, want ErrInvalidCall argument=want.Host", err)
		}
	})
	t.Run("it comes before the arguments are read", func(t *testing.T) {
		t.Parallel()
		want := w.want()
		want.Nonce = nonce
		want.Args = nil
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		if !fault.Is(err, approvals.ErrInvalidCall) || !strings.HasSuffix(err.Error(), " argument=want.IssuedAt") {
			t.Errorf("error = %v, want ErrInvalidCall argument=want.IssuedAt (before ErrInvalidArgs)", err)
		}
	})
}

// The order of the checks after the call, the head's age and the arguments: each earlier failure
// hides every later one. The key and the signature come before the statement is compared with want
// (DEVOPS-564, M-1), the comparison before the time.
func TestVerify_OrderOfChecks(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	stmt, _ := w.stmt.Bytes()
	// A receipt signed by an unknown key with a bad assertion, expired, for another host.
	bad := fixture.ReceiptJSON(stmt, "k_nobody", assertWith(hostCred, authn.AuthData("x", 0, 0), []byte("{}")))
	want := w.want()
	want.Host = "host_02"
	expired := w.stmt.ExpiresAt.Add(time.Hour)

	// The key comes first, whatever want and now say.
	for name, c := range map[string]struct {
		want approvals.Expected
		now  time.Time
	}{
		"another host, expired": {want, expired},
		"right action, expired": {w.want(), expired},
		"right action, in time": {w.want(), w.now},
	} {
		_, err := w.v.Verify(bad, c.want, w.m, c.now)
		if !fault.Is(err, approvals.ErrUnknownKey) {
			t.Errorf("unknown key, %s: error = %v, want ErrUnknownKey", name, err)
		}
	}
	// Under a listed key the assertion is next, before the comparison and the time.
	badListed := fixture.ReceiptJSON(stmt, "k_p1", assertWith(hostCred, authn.AuthData("x", 0, 0), []byte("{}")))
	_, err := w.v.Verify(badListed, want, w.m, expired)
	if !fault.Is(err, approvals.ErrAssertion) {
		t.Errorf("listed key, bad assertion, another host, expired: error = %v, want ErrAssertion", err)
	}
	// A valid signature for another host, expired: the comparison comes before the time.
	_, err = w.v.Verify(w.receipt(t), want, w.m, expired)
	wantMismatch(t, err, "host")
	// A valid signature, the right action, expired: the time.
	_, err = w.v.Verify(w.receipt(t), w.want(), w.m, expired)
	if !fault.Is(err, approvals.ErrExpired) {
		t.Errorf("error = %v, want ErrExpired", err)
	}
}

func TestVerify_ReceiptOverTheSizeLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	r := append(w.receipt(t), bytes.Repeat([]byte(" "), 16<<10)...)
	_, err := w.v.Verify(r, w.want(), w.m, w.now)
	wantMalformed(t, err, "json", "Too long")
}

// Nothing in an error of Verify holds a signature, a challenge, a nonce, arguments or evidence.
func TestVerify_ErrorsNeverHoldTheSecrets(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	stmt, _ := w.stmt.Bytes()
	parsed, _ := approvals.ParseReceipt(w.receipt(t))
	secrets := []string{
		b64(parsed.WebAuthn.Signature), b64(w.stmt.Nonce), b64(fixture.StatementChallenge(stmt)),
		string(w.args), "evidence", b64(w.stmt.ArgsHash[:]), "k_nobody",
	}
	forged := fixture.ReceiptJSON(stmt, "k_p1", assertWith(hostCred, authn.AuthData(fixture.RPID, authn.UP|authn.UV, 1), authn.ClientData("webauthn.get", fixture.StatementChallenge(stmt), fixture.Origin, "")))
	want := w.want()
	want.Args = []byte(`{"other":1}`)
	for name, call := range map[string]func() error{
		"signature": func() error { _, err := w.v.Verify(forged, w.want(), w.m, w.now); return err },
		"unknown key": func() error {
			_, err := w.v.Verify(receiptFor(w.stmtDoc(t), "k_nobody", appr1), w.want(), w.m, w.now)
			if !fault.Is(err, approvals.ErrUnknownKey) {
				t.Errorf("unknown key: error = %v, want ErrUnknownKey", err)
			}
			return err
		},
		"mismatch": func() error { _, err := w.v.Verify(w.receipt(t), want, w.m, w.now); return err },
		"expired":  func() error { _, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.stmt.ExpiresAt); return err },
	} {
		err := call()
		if err == nil {
			t.Fatalf("%s: accepted", name)
		}
		for _, s := range secrets {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%s: error %q holds %q", name, err, s)
			}
		}
	}
}

// What an empty want.Args and a nil want.Evidence do is documented in package approvals: empty
// arguments are not JSON (ErrInvalidArgs, before the receipt is read); nil evidence is a call bug (the
// caller forgot it), refused before the receipt is read, so no honest receipt is ever compared with it.
func TestVerify_EmptyArgsAndNilEvidence(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, args := range map[string][]byte{"nil": nil, "empty": {}, "blank": []byte("  ")} {
		want := w.want()
		want.Args = args
		_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
		if !fault.Is(err, approvals.ErrInvalidArgs) {
			t.Errorf("%s Args: error = %v, want ErrInvalidArgs", name, err)
		}
	}
	want := w.want()
	want.Evidence = nil
	_, err := w.v.Verify(w.receipt(t), want, w.m, w.now)
	if !fault.Is(err, approvals.ErrInvalidCall) || !strings.HasSuffix(err.Error(), " argument=want.Evidence") {
		t.Errorf("nil Evidence: error = %v, want ErrInvalidCall argument=want.Evidence", err)
	}
	// It is judged before the receipt is read: garbage with nil evidence is still the call bug.
	_, err = w.v.Verify([]byte("garbage"), want, w.m, w.now)
	if !fault.Is(err, approvals.ErrInvalidCall) {
		t.Errorf("nil Evidence with a garbage receipt: error = %v, want ErrInvalidCall", err)
	}
}

// Approval.Nonce and Approval.Statement.Nonce are two arrays: a caller that edits the one it records
// (a nonce set that pads or reuses the slice) does not change the statement it also keeps.
func TestVerify_ApprovalNonceIsACopy(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now)
	if err != nil {
		t.Fatal(err)
	}
	want := string(a.Statement.Nonce)
	a.Nonce[0] ^= 0xff
	if got := string(a.Statement.Nonce); got != want {
		t.Errorf("Statement.Nonce = %q after editing Nonce, want %q: the two share an array", got, want)
	}
}
