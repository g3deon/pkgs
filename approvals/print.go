package approvals

import (
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"
)

// An approval's arguments and evidence are the action's data (an IBAN, personal data), a nonce is the
// record that stops a replay and a factor proof is a credential for the approval's lifetime; none of
// them belongs in a log. No fault carries one, and none of the six types that hold one prints it: Approval,
// Expected, Receipt, FactorProof, FactorInput and Statement print the names of the action (key ID,
// deployment, host, proposal, capability, job version), the factor types and the lengths of the byte
// fields, never their bytes, through every fmt verb (Format) and through log/slog (LogValue). Format
// writes the same text for every verb and every flag, so %v, %+v, %#v, %s, %q, %x and Sprintln all give
// it, and a width or precision is ignored; LogValue is that text as a string. Methods are on values,
// because Verify returns an Approval by value, and so a pointer prints the same.
//
// What a method cannot reach stays with the caller, and doc.go says so: fmt handles %p, %T and %w
// before it looks for a Formatter, and slog's JSON handler writes a value nested in another value
// through its fields. The hashes of the arguments and of the evidence, the signature, the client
// data and the authenticator data are not printed either: a hash of a guessable value is a way to
// guess it. webauthn.Assertion and webauthn.Options have no Format: they print the client data, the
// signature and the challenge, so log neither. A nil pointer to one of the six prints <nil> through
// fmt, but slog calls its LogValue anyway and writes "LogValue panicked" with a stack (no byte of
// the value, which does not exist): log a pointer only when it is not nil.

// text quotes a string, so a line break in a hand-built value cannot split a log line.
func quoted(s string) string { return strconv.Quote(s) }

// size is how a byte field prints: its length, never its bytes.
func size(b []byte) string { return strconv.Itoa(len(b)) + " bytes" }

// seconds is a time in UTC, whole seconds.
func seconds(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// token is a factor type as it prints in a list: bare when it follows the text rule (the known types
// do), quoted otherwise, so a hand-built value cannot split a log line.
func token(s string) string {
	if validText(s) {
		return s
	}
	return quoted(s)
}

// types is a list of factor types, in the order given.
func types(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = token(s)
	}
	return "[" + strings.Join(out, ", ") + "]"
}

// describe is what a Statement prints: the names of the action, the factor types and the length of
// the nonce; never the nonce or the two hashes.
func (s Statement) describe() string {
	out := "approvals.Statement{suite: " + quoted(s.Suite) +
		", deployment: " + quoted(s.Deployment) + ", host: " + quoted(s.Host) +
		", proposal: " + quoted(s.Proposal) + ", capability: " + quoted(s.Capability) +
		", jobVersion: " + quoted(s.JobVersion)
	if len(s.Factors) > 0 {
		out += ", factors: " + types(s.Factors)
	}
	return out + ", nonce: " + size(s.Nonce) +
		", issuedAt: " + seconds(s.IssuedAt) + ", expiresAt: " + seconds(s.ExpiresAt) + "}"
}

// describe is what a FactorProof prints: its type and the length of the proof.
func (p FactorProof) describe() string {
	return "approvals.FactorProof{type: " + quoted(p.Type) + ", proof: " + size(p.Proof) + "}"
}

// describe is what a FactorInput prints: the type, the key ID, and the lengths of the proof and of
// the challenge.
func (in FactorInput) describe() string {
	return "approvals.FactorInput{type: " + quoted(in.Type) + ", keyId: " + quoted(in.KeyID) +
		", proof: " + size(in.Proof) + ", challenge: " + size(in.Challenge) + "}"
}

// describe is what a Receipt prints: the key ID, its statement as Statement prints it, the lengths
// of the assertion's three parts and, for each factor, its type and the length of its proof.
func (r Receipt) describe() string {
	out := "approvals.Receipt{keyId: " + quoted(r.KeyID) + ", statement: " + r.Statement.describe() +
		", webauthn: {authenticatorData: " + size(r.WebAuthn.AuthenticatorData) +
		", clientDataJSON: " + size(r.WebAuthn.ClientDataJSON) +
		", signature: " + size(r.WebAuthn.Signature) + "}"
	if len(r.Factors) > 0 {
		parts := make([]string, len(r.Factors))
		for i, f := range r.Factors {
			parts[i] = token(f.Type) + ": " + size(f.Proof)
		}
		out += ", factors: [" + strings.Join(parts, ", ") + "]"
	}
	return out + "}"
}

// describe is what an Approval prints: the key ID, the names of the action, the new counter, the
// factors that passed, the lengths of the arguments and of the nonce and when the nonce may be
// dropped; never the arguments, the nonce or the statement's hashes.
func (a Approval) describe() string {
	out := "approvals.Approval{keyId: " + quoted(a.KeyID) +
		", deployment: " + quoted(a.Statement.Deployment) + ", host: " + quoted(a.Statement.Host) +
		", proposal: " + quoted(a.Statement.Proposal) + ", capability: " + quoted(a.Statement.Capability) +
		", jobVersion: " + quoted(a.Statement.JobVersion) +
		", signCount: " + strconv.FormatUint(uint64(a.SignCount), 10)
	if len(a.Factors) > 0 {
		out += ", factors: " + types(a.Factors)
	}
	return out + ", args: " + size(a.Args) + ", nonce: " + size(a.Nonce) +
		", nonceRetention: " + seconds(a.NonceRetention) + "}"
}

// describe is what an Expected prints: the names of the action, the lengths of the arguments, the
// evidence (a nil one is "none", as Verify tells it from an empty one) and the nonce, the times when
// the binding is set, and the types of the declared factors; never the bytes, and never a Check.
func (e Expected) describe() string {
	out := "approvals.Expected{host: " + quoted(e.Host) + ", proposal: " + quoted(e.Proposal) +
		", capability: " + quoted(e.Capability) + ", jobVersion: " + quoted(e.JobVersion) +
		", args: " + size(e.Args)
	if e.Evidence == nil {
		out += ", evidence: none"
	} else {
		out += ", evidence: " + size(e.Evidence)
	}
	if e.Nonce != nil {
		out += ", nonce: " + size(e.Nonce)
	}
	if !e.IssuedAt.IsZero() {
		out += ", issuedAt: " + seconds(e.IssuedAt)
	}
	if !e.ExpiresAt.IsZero() {
		out += ", expiresAt: " + seconds(e.ExpiresAt)
	}
	if len(e.Factors) > 0 {
		names := make([]string, len(e.Factors))
		for i, f := range e.Factors {
			names[i] = f.Type
		}
		out += ", factors: " + types(names)
	}
	return out + "}"
}

// Format writes the statement's text for every verb and flag: the names of the action and the
// length of the nonce, never the nonce or a hash.
func (s Statement) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.describe()) }

// LogValue is the statement's text, for log/slog.
func (s Statement) LogValue() slog.Value { return slog.StringValue(s.describe()) }

// Format writes the proof's text for every verb and flag: its type and length, never its bytes.
func (p FactorProof) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, p.describe()) }

// LogValue is the proof's text, for log/slog.
func (p FactorProof) LogValue() slog.Value { return slog.StringValue(p.describe()) }

// Format writes the input's text for every verb and flag: the type, the key ID and the lengths of the
// proof and the challenge, never their bytes.
func (in FactorInput) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, in.describe()) }

// LogValue is the input's text, for log/slog.
func (in FactorInput) LogValue() slog.Value { return slog.StringValue(in.describe()) }

// Format writes the receipt's text for every verb and flag: the key ID, the statement's names and the
// lengths of the assertion and of each factor's proof, never their bytes.
func (r Receipt) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, r.describe()) }

// LogValue is the receipt's text, for log/slog.
func (r Receipt) LogValue() slog.Value { return slog.StringValue(r.describe()) }

// Format writes the approval's text for every verb and flag: the key ID and the names of the action,
// never the arguments or the nonce.
func (a Approval) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, a.describe()) }

// LogValue is the approval's text, for log/slog.
func (a Approval) LogValue() slog.Value { return slog.StringValue(a.describe()) }

// Format writes the request's text for every verb and flag: the names of the action and the lengths
// of its arguments and evidence, never their bytes.
func (e Expected) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, e.describe()) }

// LogValue is the request's text, for log/slog.
func (e Expected) LogValue() slog.Value { return slog.StringValue(e.describe()) }
