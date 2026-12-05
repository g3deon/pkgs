# approvals: security review before the merge (DEVOPS-504)

Date: 2026-12-05. Reviewer: Claude Fable 5.2, as the security review sub-agent (did not write the code,
the designs or the earlier reviews). Branch `feat/approvals`, reviewed at `9e80830`
(`9e808303e396c933f7b4a426537d7cd42839ab8a`). Scope: the module `approvals` (packages `approvals`,
`approvals/jcs` and `approvals/webauthn`), its tests in `tests/units/approvals`, its benchmarks in
`tests/bench/approvals`, its `go.mod` and `go.sum`, and the CI workflow that gates it. Read against
`approvals/doc.go` and `go doc -all` of the three packages, the two designs
(`2026-12-02-approvals-design.md`, `2026-12-04-approvals-round2-design.md`), the three earlier reviews
of `approvals` in this directory and `docs/superpowers/handoff/approvals.md` with its rulings of 2026-12-05.

While the review ran the branch moved to `638ae4d` (12 commits, the merge of
`fix/go127-json-v2-no-field`). `git diff 9e80830 638ae4d -- approvals tests/units/approvals
tests/bench/approvals .github` is empty, and so is the diff of the handoff: the code, the tests, the
benchmarks and the workflow reviewed here are byte for byte those of `638ae4d`, where the final
validation ran (section 8).

This review changed no code, test or design document; this file is its only write. Every probe,
proof of concept, mutant and fuzz run lived in two scratch worktrees outside the checkout, removed
afterwards. No real key or secret was used anywhere: every key is a test key of
`tests/units/approvals/internal/authn`.

## 1. Verdict

**Fix first: two small items, then ship.**

- **S2-1 (Medium)**: the package's documentation of the second factor does not say that a proof
  must be unguessable, or that attempts must be limited upstream; it says the opposite of the second
  ("`Check` should have no effect"). One stolen passkey signature can be presented with any number of
  proofs, so a caller that follows the documentation with a guessable proof has no second factor.
  The fix is text and one test.
- **S2-2 (Low)**: the committed fuzz target `FuzzClientData` fails within seconds of fuzzing, on
  both settings. The handoff reports it clean. It must pass, one way or the other, before the branch
  is merged; the fix is one loop in `checkClientData` or one line of the target's oracle.

Neither is a flaw in what `Verify`, `OpenGenesis` or `Next` accept. I found **no way to forge an
approval, to replay one past a caller that keeps its nonce record, to make the verifier and the
executor read one statement differently, to pass a manifest below its threshold, to roll a key set
back, or to skip or downgrade a required factor**. No finding is Critical or High. S2-3 to S2-8 are
Low or Info and can follow the merge; I would close S2-3 to S2-6 before the tag.

Counts, for the coordinator: 8 findings (1 Medium, 4 Low, 3 Info); 76 valid mutants of the round 2
code, 72 killed, 4 survived (3 equivalent today, 1 a weak mutant whose strong form is killed);
every committed fuzz target ran 10 minutes per setting with coverage guidance (93.5 million executions
under the default setting, 112.9 million under `nojsonv2`) with no failure, and an earlier unguided
pass (260 million executions) is what found S2-2.

## 2. Method

I worked as an attacker first and as an auditor second.

1. **Read** every file of the module (the root package, `jcs` and `webauthn`: 20 files, about 4,300
   lines with their docs), the tests' helpers, the designs and the earlier reviews, so that nothing
   fixed is reported again and every earlier fix is attacked again (section 9).
2. **Attacked** each surface the task names with probes and tables of attempts in a scratch
   worktree: section 5 is everything that held, with counts.
3. **Wrote a proof of concept** for every finding: a test that passes while the finding is open.
   Their text is in section 4; they use only the helpers the committed tests already have
   (`newWorld`, `factorWorld`, `fixture`, `authn`), so each can be dropped into
   `tests/units/approvals` (S2-2 into `tests/units/approvals/webauthn`) with its imports.
4. **Mutated** the security checks of the round 2 code, one mutant at a time, against the committed
   suite (section 6).
5. **Fuzzed** every committed target for 10 minutes under the default setting and under
   `GOEXPERIMENT=nojsonv2`, plus two targets of my own (section 7).
6. **Validated** both settings (section 8) and checked the dependency and the CI workflow
   (section 4, S2-8, and section 5.8).

Machine: Windows 11, amd64, Intel i7-8550U (8 threads), Go 1.27.4 with `GOTOOLCHAIN=local`. There is
no C compiler, so **`-race` was not run**; CI runs it.

## 3. Threat model, in short

What is defended: that an action runs only if a person who holds an approver passkey listed in the
deployment's current manifest approved exactly that action (deployment, Host, proposal, capability,
arguments, evidence, job version) within its lifetime, once; and that the list of keys changes only
by a threshold of its administrators.

| Actor | Has | Must not get |
|---|---|---|
| A sender with no key | the network: any receipt, any envelope, any number of them | an approval; a hint about a pending action; a crash or an exhausted verifier |
| A compromised Atta | the challenges it issues, every receipt and manifest in transit, the choice of what a person is shown | an approval for an action other than the one signed; a statement two parties read differently; a manifest it wrote |
| The holder of one stolen approver passkey | valid signatures of that key | an approval where the caller requires a second factor; an approval after the key is revoked (within the head's age) |
| One administrator (below the threshold), or the holder of a revoked key | valid signatures of that key | a new manifest; a key with both uses; a changed use; an older key set |
| A reader of logs and faults | every fault text and pair | a nonce, an argument, evidence, a proof, key material or a setting's value |
| The supply chain | the one dependency, the CI's actions | code in the build |

Trusted, and so outside this review: the passkey authenticators and the browser, Go's
`crypto/ecdsa`, `crypto/sha256` and `crypto/subtle`, the caller's nonce and counter records (the
package keeps no state and says so), the administrators' tool (not written yet) and the pin of the
genesis. The design's residual risks stay as written and are not findings here: the manifest
challenge signed as a "login" under a shared RP ID, the successor signed by since-revoked
administrators against a verifier that replays from the genesis, the fork that `Next` cannot see,
and the head's age as the only bound on a withheld manifest (`doc.go`, "The manifest").

## 4. Findings

| # | Severity | Finding | Fix |
|---|---|---|---|
| S2-1 | Medium | One assertion can be presented with any number of factor proofs; the docs do not require an unguessable proof or an attempt limit | docs and one test; before the merge |
| S2-2 | Low | `FuzzClientData` fails in seconds: a case variant of `crossOrigin` or `topOrigin` is accepted, and a reader without case reads it as cross-origin | one loop or one oracle line; before the merge |
| S2-3 | Low | A two-byte junk receipt costs the verifier about 200 times the size of the pending action's arguments | docs (or a reordering) |
| S2-4 | Low | `ReviewGenesis` reviews, and returns the pin for, a deployment name no `Verifier` can have | one check |
| S2-5 | Low | `Approval`, `Expected`, `Receipt` and `FactorInput` print the arguments, the evidence, the nonce and the proofs through `fmt` and `slog` | `Format` and `LogValue` |
| S2-6 | Info | The usage example's counter check accepts every count | the example |
| S2-7 | Info | "One key, one use" holds within one manifest chain, not across deployments that share an RP ID | one sentence |
| S2-8 | Info | CI runs three actions by movable tags, one a third party's, with the default token | pin and limit |

### S2-1 (Medium). One assertion, any number of proofs: the factor's contract does not say the proof must be unguessable

**What.** A receipt's factor proofs are outside the passkey's signature (by design: the signed
statement lists only the factor types), and `Verify` keeps no state. So whoever holds one valid
assertion for a statement that requires `otp` can send that same assertion again and again, each
time with another proof, and `Verify` calls the caller's `Check` each time (step 10 runs for every
approval that is "otherwise valid", and this one is). The actor is exactly the one the factor exists
for: the holder of a stolen approver passkey, who signs once.

The package's documentation of `FactorCheck` (`verify.go:47-58`, repeated in `doc.go:38-49` and
`96-104`) asks for a proof bound to the challenge, the type and the signer, and gives "a MAC or
signature by the system that checked the code" as an example. It never says that the proof must be
unguessable, that the code itself must not be the proof, that the comparison should be constant
time, or that attempts must be limited before a proof exists. It does say "`Check` should have no
effect: replay is refused by the caller's nonce record", which steers a caller away from counting
attempts inside `Check`, the one place where the package hands it every attempt. The round 2 design
lists "rate-limiting codes" among the caller's jobs (line 978); that sentence did not reach
`doc.go`, and it is about codes sent, not about proofs offered to `Verify`. D-1 and R2-7 of the
earlier reviews cover binding (a proof for another person or approval), not guessing.

A caller that makes the proof the code the person typed, or anything derived from it without a
secret (a hash of code and challenge, say), and whose `Check` follows the documentation to the
letter (bound to challenge, type and key ID, no effect) has a second factor that falls to a search:

```go
// S2-1. The factor proofs are outside the passkey's signature and Verify keeps no state, so one
// assertion can be submitted with any number of proofs. A Check that follows the doc ("should have
// no effect") and whose proof is guessable (here the six-digit code itself) is searched through
// Verify by the very actor the factor exists for: the holder of a stolen passkey.
func TestSecS2_1_OneAssertionManyProofs(t *testing.T) {
	w := factorWorld(t)
	const code = "731942" // what the calling system sent to the real approver's phone
	calls := 0
	check := func(in approvals.FactorInput) error {
		calls++
		// Bound to the challenge, the type and the signer, as the doc asks, and without effect.
		if in.Type != approvals.FactorOTP || in.KeyID != "k_p1" || !bytes.Equal(in.Challenge, w.challenge(t)) {
			return errors.New("another approval")
		}
		if string(in.Proof) != code {
			return errors.New("wrong code")
		}
		return nil
	}
	stmt, err := w.stmt.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	// The thief signs once.
	var d fixture.Doc
	if err := json.Unmarshal(fixture.SignFactorReceipt(stmt, "k_p1", appr1, 1, proofDoc("otp", []byte("000000"))), &d); err != nil {
		t.Fatal(err)
	}
	assertion := fmt.Sprint(d["webauthn"])
	start := time.Now()
	guesses, found := 0, ""
	for i := 730000; i < 733000 && found == ""; i++ { // a slice of the 10^6 codes, to keep the test short
		guess := fmt.Sprintf("%06d", i)
		d["factors"] = []fixture.Doc{proofDoc("otp", []byte(guess))}
		if fmt.Sprint(d["webauthn"]) != assertion {
			t.Fatal("the assertion changed")
		}
		_, err := w.v.Verify(marshal(d), otpWant(w, check), w.m, w.now)
		guesses++
		switch {
		case err == nil:
			found = guess
		case !fault.Is(err, approvals.ErrFactor):
			t.Fatalf("guess %s: %v", guess, err)
		}
	}
	per := time.Since(start) / time.Duration(guesses)
	if found != code || calls != guesses {
		t.Fatalf("found %q after %d guesses and %d calls of Check", found, guesses, calls)
	}
	t.Logf("one signature, %d proofs tried, Check called %d times, code found; %v per guess, so all 10^6 codes take %v on one core (MaxTTL is 5 to 15 minutes)",
		guesses, calls, per, per*1_000_000)
}
```

Output on this machine, idle: `one signature, 1943 proofs tried, Check
called 1943 times, code found; 113.964µs per guess, so all 10^6 codes take 1m53.964s on one core
(MaxTTL is 5 to 15 minutes)`. With two fuzz workers on the same machine it was 231 microseconds a guess,
still under four minutes for every code.

**Impact.** For such a caller the second factor adds nothing against a stolen passkey: every
six-digit code is tried inside the approval's lifetime, on one core, with one signature. Nothing is
logged by the package (each attempt is an `ErrFactor` fault, which the caller may or may not count).
The nonce record does not help: it is written only after `Verify` succeeds. A caller that already
uses a MAC of at least 128 bits minted by the system that checked the code, with that system
limiting attempts, is not affected. Medium because the package is safe only under a contract its
documentation does not state, on the one extension point whose whole purpose is this attacker.

**Recommended fix.** Text, in `FactorCheck`'s doc, in `doc.go` (both places) and in the design's
"What stays the caller's job":

1. say plainly that the proofs are not signed and `Verify` keeps no state, so the same assertion may
   arrive with any number of proofs and `Check` runs for each;
2. require that the proof be unguessable: a MAC or a signature of at least 128 bits, made by the
   system that checked the code, over the challenge, the type and the key ID, and **only after**
   that system verified the code under its own limit of attempts per challenge (a few tries, then
   the code is void); never the code, and nothing derived from the code without a secret;
3. require a constant-time comparison (`hmac.Equal`);
4. replace "`Check` should have no effect" with what is meant: `Check` needs no effect when the
   proof is such a MAC, and a `Check` that itself judges a guessable value must count attempts per
   challenge and void the code;
5. add the search above as a committed test beside
   `TestVerify_AProofForAnotherSignerIsRefusedByABindingCheck`, so the hazard is pinned next to the
   reference HMAC check.

Optional hardening, the founder's call because ruling 34 fixed "proofs of 1 to 1024 bytes": a
minimum proof length of 16 bytes would make "the proof is the code" impossible to write by accident.

### S2-2 (Low). `FuzzClientData` fails in seconds: a case variant of `crossOrigin` or `topOrigin` is accepted

**What.** `checkClientData` (`webauthn/client_data.go:41` and `:69`) looks `crossOrigin` and
`topOrigin` up by their exact names. Client data that says `"CrossOrigin":true`,
`"crossorigin":true`, `"TopOrigin":"https://evil.example"` or the name with U+017F for its `s` holds
no member of the exact name, so the member is an unknown one (tolerated, WebAuthn 5.8.1) and the
assertion is accepted. A reader that matches names without regard to case, as `encoding/json` does
when it fills a struct, reads the same signed bytes as a cross-origin assertion. That reader is the
oracle of the committed target `FuzzClientData` (`tests/units/approvals/webauthn/fuzz_test.go:50-66`:
`crossOrigin` is read through a struct, `topOrigin` through a map of exact names), so the target
fails as soon as the fuzzer flips the case of one letter of its own seed.

How it was found: my first fuzz pass ran, by my mistake, without coverage guidance (section 7). It
wrote this failing input
in under five seconds (four more unguided runs, two per setting, each failed within 3 to 9 seconds
on another spelling: `CrOssOrigin`, `CrossORigin`, `Crossorigin`):

```
go test fuzz v1
[]byte("{\"type\":\"webauthn.get\",\"challenge\":\"MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY\",\"origin\":\"https://example.org\",\"CrossOrigIn\":true}")
```

Saved as `tests/units/approvals/webauthn/testdata/fuzz/FuzzClientData/faedd43c7f8613e6` in a clean
tree at `9e80830`, `go test -run 'FuzzClientData/faedd43c7f8613e6' ./webauthn` fails on both settings
with `fuzz_test.go:65: accepted crossOrigin true in ...`.
The coverage-guided runs did not find it: 8,289,598 executions in 10 minutes under the default
setting and 10,259,277 under `nojsonv2`, both `PASS`.
The handoff reports this target clean after 2 minutes twice (lines 80 and 95) and after one hour and 40,497,092 executions on an idle
machine (line 620); those runs were coverage-guided, which explains them: guidance rewards inputs
that reach new code, and a flipped letter in a member name reaches none.

The same thing as a test:

```go
// S2-2. VerifyAssertion looks crossOrigin and topOrigin up by their exact names, so a case variant
// of either is an unknown member and the assertion is accepted; a reader that matches names without
// case (encoding/json into a struct, the oracle of the committed FuzzClientData) reads the same
// signed bytes as a cross-origin assertion. The committed fuzz target fails on such an input.
func TestSecS2_2_ACaseVariantOfCrossOriginIsAccepted(t *testing.T) {
	key := authn.Key(2)
	challenge := []byte("0123456789abcdef0123456789abcdef")
	b64 := base64.RawURLEncoding.EncodeToString(challenge)
	ad := authn.AuthData(rpID, authn.UP|authn.UV, 1)
	o := webauthn.Options{Challenge: challenge, RPID: rpID, Origins: []string{origin}, RequireUV: true}
	head := `{"type":"webauthn.get","challenge":"` + b64 + `","origin":"` + origin + `",`
	for _, c := range []struct {
		tail     string
		accepted bool
	}{
		{`"crossOrigin":true}`, false},
		{`"topOrigin":"https://evil.example"}`, false},
		{`"CrossOrigin":true}`, true},
		{`"crossorigin":true}`, true},
		{`"CrossOrigIn":true}`, true},      // the input the fuzzer wrote
		{`"cro\u017fsOrigin":true}`, true}, // U+017F (long s) folds to s
		{`"TopOrigin":"https://evil.example"}`, true},
		{`"TOPORIGIN":"https://evil.example"}`, true},
	} {
		cd := []byte(head + c.tail)
		a := webauthn.Assertion{AuthenticatorData: ad, ClientDataJSON: cd, Signature: authn.Sign(key, ad, cd)}
		_, err := webauthn.VerifyAssertion(a, &key.PublicKey, o)
		if (err == nil) != c.accepted {
			t.Fatalf("%s: VerifyAssertion error = %v, accepted want %v", c.tail, err, c.accepted)
		}
		// The other reading of the same signed bytes.
		var other struct {
			CrossOrigin *bool `json:"crossOrigin"`
			TopOrigin   *any  `json:"topOrigin"`
		}
		if err := json.Unmarshal(cd, &other); err != nil {
			t.Fatal(err)
		}
		if (other.CrossOrigin == nil || !*other.CrossOrigin) && other.TopOrigin == nil {
			t.Fatalf("%s: encoding/json reads neither member", c.tail)
		}
	}
}
```

**Impact.** No forgery and no bypass that I can build: the browser writes the client data, a
browser never writes these spellings, and a client that writes its own client data can leave the
member out. What is wrong is smaller and still worth closing before the merge:

- a committed test fails under the command the handoff documents, and the first engineer who
  commits the corpus file the fuzzer writes turns the unit suite red;
- an assertion the verifier accepted reads as cross-origin to an auditor who opens the stored
  receipt with an ordinary JSON library, which is the "two readings of one signed document" the
  package refuses everywhere else (I-1 gave `jcs.Decode` exact names for this reason);
- the fuzz evidence the handoff cites for this target was weaker than it looks.

**Recommended fix.** In `checkClientData`, after the parse, refuse (check `clientData`) any member
whose name equals `type`, `challenge`, `origin`, `crossOrigin` or `topOrigin` under Unicode simple
folding without being that name byte for byte: the rule `jcs/names.go` already applies to a decoded
struct. No client in use writes such a name, so nothing honest is refused, and the oracle then
agrees. Add the input above and a `TopOrigin` twin to the seeds, and a unit test with the eight
spellings of the proof of concept. If the founder rules instead that exact names are the contract,
change only the oracle (read `crossOrigin` from the map of exact names, as `topOrigin` already is)
and say so in `VerifyAssertion`'s doc. Either way, run the target again for an hour with and without
coverage guidance and correct the handoff's rows.

To see whether anything else hides behind this first failure I ran a copy of the target with the
exact-name oracle (`FuzzSecClientDataExact`):
10 minutes guided per setting (5,045,639 and 5,666,150 executions) and 5 minutes unguided per setting
(10,167,122 and 10,138,739), no failure. With names read exactly on both sides, the verifier and
`encoding/json` agree on everything this target can reach.

### S2-3 (Low). A junk receipt costs the verifier about 200 times the pending action's arguments

**What.** `Verify` canonicalizes and hashes `want.Args` (step 3, `verify.go:220`) before it reads
the receipt (step 4, `verify.go:227`). The arguments may be 256 KiB, and the strict reader allocates
about 200 bytes per byte of a dense document (the figure `doc.go` gives for a manifest; I measured
102.9 MiB allocated and 61.7 MiB of peak heap for a 512 KiB envelope with `TestEnvelopeMemory`, as
documented). So a sender with no key, who knows only the ID of a pending action whose arguments are
large, makes the verifier spend that work with a receipt of two bytes:

```go
// S2-3. Verify canonicalizes and hashes want.Args (up to 256 KiB) before it reads the receipt, so a
// sender with no key and a two-byte receipt makes the verifier allocate about 200 times the size of
// the pending action's arguments.
func TestSecS2_3_AJunkReceiptCostsTheArguments(t *testing.T) {
	w := newWorld(t)
	var sb strings.Builder
	sb.WriteString(`{"a":[`)
	for sb.Len() < 256<<10-8 {
		sb.WriteString("1,")
	}
	sb.WriteString("1]}")
	want := w.want()
	want.Args = []byte(sb.String())
	junk := []byte(`{}`)
	const n = 10
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	start := time.Now()
	for i := 0; i < n; i++ {
		if _, err := w.v.Verify(junk, want, w.m, w.now); !fault.Is(err, approvals.ErrMalformed) {
			t.Fatalf("Verify error = %v", err)
		}
	}
	per := time.Since(start) / n
	runtime.ReadMemStats(&m1)
	mib := float64(m1.TotalAlloc-m0.TotalAlloc) / n / (1 << 20)
	if mib < 20 {
		t.Fatalf("only %.1f MiB per junk receipt", mib)
	}
	t.Logf("arguments of %d bytes, receipt of %d bytes: %.1f MiB allocated and %v per refused receipt", len(want.Args), len(junk), mib, per)
}
```

Output: `arguments of 262139 bytes, receipt of 2 bytes: 52.3 MiB allocated and 26.1ms per refused
receipt`. For comparison, a 16 KiB junk receipt against small arguments allocates 2.6 MiB, and a
valid `Verify` 16.6 KiB in 104 microseconds (`BenchmarkVerify`).

**Impact.** Denial of service by amplification, bounded and conditional: it needs a pending action
with large arguments (a proposer can make one; 256 KiB is the cap) and an endpoint that calls
`Verify` for unauthenticated senders without a limit. Twenty such requests allocate about a
gigabyte between them. The memory figures for manifests are documented; this one is not, and the order
looks harmless ("the arguments are the caller's own").

**Recommended fix.** The cheap one: state the cost in `doc.go` next to the manifest's figures ("up
to about 52 MiB of allocation per call for 256 KiB of arguments, before the receipt is read") and
tell callers to bound concurrent `Verify` calls and, where they can, their own argument size. The
thorough one, the founder's call because the order of the eleven checks is documented and pinned by
`TestBlindVerifyCheckOrder`: have the caller canonicalize once when the action is created and pass
the canonical bytes or the hash, or move step 3 after the signature check so that only a holder of
an approver key reaches it.

### S2-4 (Low). `ReviewGenesis` returns the pin for a deployment name no `Verifier` can have

**What.** `ReviewGenesis(deployment, body)` (`review.go:114`) hands `deployment` to `readBody`,
which only compares it with the body's member. It never applies the text rule that `NewVerifier`
applies to `Config.Deployment`. So the administrators' tool can review a genesis for the deployment
`""`, `"mejia prod"`, a name with a zero-width space, a non-ASCII name, a 200-byte name or a name
with a line break, show a `Change`, and return the digest to pin; `NewVerifier` then refuses that
deployment as `ErrInvalidConfig`.

```go
// S2-4. ReviewGenesis takes the deployment as given and compares the body with it: it reviews, and
// returns the digest to pin for, a genesis that no Verifier can ever open.
func TestSecS2_4_ReviewGenesisAcceptsADeploymentNoVerifierCanHave(t *testing.T) {
	for _, dep := range []string{"", "mejia prod", "mejia-prod\u200b", "m\u00e9jia", strings.Repeat("a", 200), "line\nbreak"} {
		body := fixture.Canonical(fixture.BodyDoc(dep, 1, "", 2, genesisKeys()...))
		c, err := approvals.ReviewGenesis(dep, body)
		if err != nil {
			t.Fatalf("ReviewGenesis(%q) error = %v", dep, err)
		}
		_, err = approvals.NewVerifier(approvals.Config{
			Deployment: dep, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: b64(c.Digest[:]),
		})
		if !fault.Is(err, approvals.ErrInvalidConfig) {
			t.Fatalf("NewVerifier(%q) error = %v", dep, err)
		}
	}
	// The sibling: a zero Manifest, which only code can make, reviews a "successor" of nothing.
	zero := &approvals.Manifest{}
	c, err := zero.Review(fixture.Canonical(fixture.BodyDoc("", 1, b64(make([]byte, 32)), 2, genesisKeys()...)))
	if err != nil || c.ToVersion != 1 {
		t.Fatalf("Review on a zero Manifest: %+v, %v", c, err)
	}
}
```

**Impact.** No trust is gained by anyone: the failure is closed. But it lands at the worst moment,
after the genesis ceremony (every administrator gathered, fingerprints read aloud, the digest
pinned), and the name with a zero-width space shows that the reviewed `Change` can display a
deployment that is not the one the operators will configure. A ceremony that must be repeated is a
ceremony people shortcut.

A sibling, in the last lines of the test: a zero `Manifest` (`&approvals.Manifest{}`, which only
code can make) is not nil, so `Review` on it reviews a "version 1 successor" of nothing for the
deployment `""`. `Next` on the same value fails closed (`Signer not admin`), so again nothing is
trusted; the review just describes a change that can never be accepted.

**Recommended fix.** Apply the text rule of `Config.Deployment` to `deployment` in `ReviewGenesis`
and return `ErrInvalidCall`, argument `deployment`; make `Review` on a `Manifest` that no `Verifier`
opened `ErrInvalidCall`, argument `m`, as `Verify` and `Next` already treat one opened elsewhere;
add the six names and the zero value to the review tests.

### S2-5 (Low). The result and input types print arguments, evidence, nonce and proofs

**What.** The package keeps every value out of its faults, and holds that line well (section 5.6).
Its types do not: `Approval` (with `Args`, `Nonce`, `Statement`), `Expected` (`Args`, `Evidence`,
`Nonce`), `Receipt` (`Factors[i].Proof`) and `FactorInput` (`Proof`, `Challenge`) are plain structs
with no `Format` and no `LogValue`. One log line of an approval, the natural thing to write after
`Verify` succeeds, prints the action's arguments as text through `%s` and as base64 through `slog`'s
JSON handler; a `FactorInput` logged inside `Check` prints the proof.

```go
// S2-5. An Approval, an Expected, a Receipt and a FactorInput hold the arguments, the evidence, the
// nonce and the factor proofs as plain fields with no Format or LogValue: one log line prints them.
func TestSecS2_5_LoggingAnApprovalPrintsTheArguments(t *testing.T) {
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
	a, err := w.v.Verify(w.factorReceipt(t, "k_p1", appr1, proof), want, w.m, w.now)
	if err != nil {
		t.Fatal(err)
	}
	if s := fmt.Sprintf("%s", any(a)); !strings.Contains(s, "CANARY-ARGS") || !strings.Contains(s, "DO28BAGR") {
		t.Errorf("%%s of an Approval does not hold the arguments: %s", s)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("approved", "approval", a, "want", want.Evidence, "factor", seen)
	for name, secret := range map[string][]byte{"arguments": a.Args, "evidence": w.evidence, "proof": proof, "nonce": a.Nonce} {
		if !strings.Contains(buf.String(), base64.StdEncoding.EncodeToString(secret)) {
			t.Errorf("the JSON log line does not hold the %s", name)
		}
	}
	// The faults themselves stay clean.
	_, err = w.v.Verify(w.factorReceipt(t, "k_p1", appr1, []byte("PROOF-CANARY")), want, w.m, w.now)
	if err == nil || strings.Contains(err.Error(), "CANARY") {
		t.Errorf("fault = %v", err)
	}
}
```

**Impact.** Arguments and evidence are whatever the action carries (an IBAN in the test; personal
data in practice), and a proof is a credential for the approval's lifetime. They reach the log
store, which the threat model treats as readable by people who must not see them. It is the bug the
blind round found in `encryption` (a key printable through `%s`) and the one `permissions` closed
with `Format` and `LogValue`.

**Recommended fix.** Give `Approval`, `Expected`, `Receipt`, `FactorProof` and `FactorInput` a
`Format` and a `LogValue` that print the key ID, the proposal, the capability, the factor types and
the lengths, never the bytes of arguments, evidence, nonce, proof or challenge, with the test above
turned around. State the limits `permissions` states (`%p`, and a value nested in another struct
given to `slog`).

### S2-6 (Info). The usage example's counter check accepts every count

**What.** The example in `doc.go:416` and `tests/units/approvals/example_test.go:103` calls
`approvals.CheckCounter(0, false, a.SignCount)` and never stores the count. `known == false` accepts
any count, so the line is a no-op; the prose above it is right ("run `CheckCounter` with its stored
count for `Approval.KeyID` and store `Approval.SignCount`"), the code under it is what gets copied.
The same example's nonce is the text `0123456789abcdef` (with a comment that says "random in
practice") and its nonce set is a map.

```go
// S2-6. The usage example of doc.go and example_test.go calls CheckCounter(0, false, count) and
// never stores the count: copied as it is, the counter check accepts every count, a lower one too.
func TestSecS2_6_TheExamplesCounterCheckAcceptsEverything(t *testing.T) {
	for _, count := range []uint32{41, 40, 0, 40} { // a clone that counts backwards
		if err := approvals.CheckCounter(0, false, count); err != nil {
			t.Fatalf("CheckCounter(0, false, %d) = %v", count, err)
		}
	}
	if err := approvals.CheckCounter(41, true, 40); !fault.Is(err, approvals.ErrCounter) {
		t.Fatalf("the stored form: %v", err)
	}
}
```

**Impact.** A Host built from the example never notices a cloned authenticator that counts. The
counter is a weak signal by the package's own account, hence Info.

**Recommended fix.** Keep a `counts := map[string]uint32{}` in the example, call
`CheckCounter(stored, known, a.SignCount)` with what it holds and store the new count beside the
nonce, so the example shows the shape of the transaction the prose asks for.

### S2-7 (Info). "One key, one use" is a rule of one manifest chain

**What.** `Approve and admin` and `Uses changed` are checked within one deployment's chain. Two
deployments that share an RP ID can list the same credential, an approver in one and an
administrator in the other:

```go
// One credential under an RP ID that two deployments share can be an approver in one and an
// administrator in the other: "one key, one use" is a rule of one manifest chain (finding S2-7).
func TestSecS2_7_OneCredentialTwoUsesAcrossDeployments(t *testing.T) {
	shared := authn.Key(9)
	open := func(dep, use string) error {
		keys := with(genesisKeys(), fixture.KeyEntry("k_shared", shared, "active", use))
		body := fixture.Canonical(fixture.BodyDoc(dep, 1, "", 2, keys...))
		v, err := approvals.NewVerifier(approvals.Config{
			Deployment: dep, RPID: fixture.RPID, Origins: []string{fixture.Origin}, GenesisDigest: digestOf(body),
		})
		if err != nil {
			return err
		}
		_, err = v.OpenGenesis(fixture.Envelope(body, sign12...))
		return err
	}
	if err := open("tenant-a", "approve"); err != nil {
		t.Fatal(err)
	}
	if err := open("tenant-b", "admin"); err != nil {
		t.Fatal(err)
	}
}
```

**Impact.** None through the package: the domain tags and the deployment inside both the statement
and the manifest body keep the two signatures apart, and I could not carry one into the other
(section 5.1). What the rule exists for is the person: a passkey prompt that always means one kind
of act. That property is lost for the person whose credential is both, and the pilot checklist says
only that Host and deployment IDs are unique per RP ID.

**Recommended fix.** One sentence in `doc.go` and in the enrollment procedure: a credential is
enrolled in one deployment's manifest, or deployments do not share an RP ID.

### S2-8 (Info). CI runs three actions by movable tags, one a third party's, with the default token

**What.** `.github/workflows/ci.yml` gates every merge and uses `actions/checkout@v4`,
`actions/setup-go@v5` and `extractions/setup-just@v2`: tags their owners can move, the last one
outside GitHub's own organization. The workflow has no `permissions:` block, so the token has the
repository's default rights.

```go
// S2-8. The workflow that gates every merge runs three actions by a tag their owners can move (one
// of them a third party's), with the default token permissions.
func TestSecS2_8_CIRunsActionsByMovableTags(t *testing.T) {
	ci, err := os.ReadFile("../../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	uses := regexp.MustCompile(`uses:\s*(\S+)@(\S+)`).FindAllStringSubmatch(string(ci), -1)
	pinned := regexp.MustCompile(`^[0-9a-f]{40}$`)
	movable := map[string]bool{}
	for _, u := range uses {
		if !pinned.MatchString(u[2]) {
			movable[u[1]+"@"+u[2]] = true
		}
	}
	if len(uses) == 0 || len(movable) != 3 || !movable["extractions/setup-just@v2"] {
		t.Fatalf("actions by tag: %v", movable)
	}
	if strings.Contains(string(ci), "permissions:") {
		t.Fatal("the workflow now limits its token")
	}
	t.Logf("actions run by tag: %v; no permissions block", movable)
}
```

**Impact.** Whoever moves one of those tags runs code in the job that decides whether this package
merges, in a public repository. Nothing in the module itself is exposed: its build needs one
dependency, verified below. Info because it is the repository's, not this package's, and no secret
is in the job today.

**Recommended fix.** Pin the three actions by commit SHA (with the tag in a comment), add
`permissions: contents: read`, and consider installing `just` from a pinned release with its
checksum instead of a third-party action. Smaller, same subject: the handoff still describes a Go
1.26 job, a job named `approvals-go127` and a `go 1.26.0` directive (lines 236 and 775 to 781); on
this branch both jobs set `go-version: "1.27"` and `go.mod` says `go 1.27.0`. Correct those lines.

## 5. What I tried that held

Each line is an attack that failed. The tables of attempts are scratch tests (`TestSecHeld_*`); the
counts are subtests or inputs.

### 5.1 Forging or confusing a signature or a statement

- **The challenge.** SHA-256 over a tag and the canonical bytes; the five tags
  (`args`, `evidence`, `approval`, `manifest-body`, `manifest`) are distinct and end in a NUL, so
  none is a prefix of another's input. An approval assertion offered as a manifest signature, a
  manifest signature made over the body's digest instead of the manifest challenge, and a signature
  over another body are each `Invalid signature`.
- **One reading of the statement.** A receipt's statement re-spelled with escapes, whitespace or
  another member order verifies as the same statement (the verifier signs and compares the canonical
  form), and a statement whose capability differs only by case fails at the challenge. My target
  `FuzzSecOneReading` asserts that the fields the verifier compares, written back by
  `Statement.Bytes`, are byte for byte the canonical form of the receipt's `statement` member:
  4,443,337 executions under the default setting and 13,110,350 under `nojsonv2`, guided, no failure.
- **Client data**, 21 variants through `Verify`. Refused: two `origin` members, an `Origin` beside
  an `origin`, `crossOrigin` true, `crossOrigin` null, a `topOrigin` (even one equal to the origin),
  a padded challenge, the type `webauthn.create`, an origin with a trailing slash, with `:443` or in
  another case, an array at the root, two byte order marks. Accepted, each as the same values: a
  name or a challenge spelled with an escape, one leading byte order mark and whitespace around the
  object (what the UTF-8 decode and the JSON parse of 7.2 take), Chrome's extra member,
  `tokenBinding`. One thing to know: an unknown member whose value is not an integer (`"x":1.5`) is
  refused, because the reader is integers only; it fails closed, and it would stop approvals the day
  a browser adds such a member. (The one gap is S2-2.)
- **Authenticator data and flags.** A signature without user verification (mutant V16 is killed), on
  another origin or under another RP ID is refused in the manifest table of 5.4 and by the committed
  tests; the rest of 6.1 (user presence, the RP ID's hash, attested credential data, backup state
  without eligibility, extension data against its flag, the count) is what `FuzzAuthenticatorData`
  asserts against an independent reading, with no failure.
- **Times.** A time spelled as a fraction, an exponent, with a leading zero or a sign is refused by
  the reader; the boundaries of the lifetime are exact (mutants V20, V30 and V32 are killed); a
  head issued at 0 or at 2^53-1 and a `now` of 0, 2^53 or 2^62 seconds either way neither overflow
  nor approve.
- **Zero values.** A zero `Verifier` with a zero `Manifest` is `ErrManifestStale`; a zero one with a
  real one, either way round, is `ErrInvalidCall` (mutant V34 is killed); `OpenGenesis` on a zero
  `Verifier` is `Genesis digest mismatch` and `Next` on a zero `Manifest` is `Signer not admin`.
- **The counter.** `CheckCounter` refuses a count that does not grow once one is stored and accepts
  0 after 0, as 6.1.1 says; the limits of the signal are documented.

### 5.2 Canonicalization and the two readers

- **The reader's table**, 62 documents on both settings, each with the reason the doc lists: a
  duplicate name (plain, through an escape, in a nested object), names that differ by case (ASCII,
  the Kelvin sign, the long s, a pair new in Unicode 17), a lone, a reversed and a raw surrogate,
  overlong and truncated UTF-8, a code point above U+10FFFF, noncharacters, raw control characters,
  unknown escapes, a byte order mark, `-0`, `1.0`, `1e2`, `01`, `+1`, `0x10`, `NaN`, 2^53 and a
  number that wraps 64 bits, depth 33, single quotes, a trailing comma, a comment, two documents, a
  NUL after the value, a form feed or a no-break space as whitespace: all refused. 2^53-1, depth 32,
  an escaped NUL and a surrogate pair are read, `ß` and `ss` are two names, and every accepted
  document's canonical form is a fixed point. The size limit is exact and judged first.
- **Every fold pair of Unicode 17.** All 3,090 ordered pairs of distinct code points that
  `unicode.SimpleFold` joins, as two member names of one object: refused by `jcs.Parse` and by
  `jcs.Decode`, default and `nojsonv2`.
- **`jcs.Decode` on json v2 and json v1.** 106 documents decoded into a struct of 24 fields (times,
  durations, byte slices, numbers of every width, pointers, maps, slices, `any`, `json.RawMessage`,
  `*big.Int`, `netip.Addr`, `*url.URL`, an embedded struct): the same error or the same value under
  both settings, for every document. Two things an executor should know, neither a difference
  between the settings: a `time.Time` field takes what `encoding/json` takes (`T0:00:00Z`, a comma
  before the fraction, an offset of `+24:00`), and NFC and NFD spellings of a name are two names.
- `FuzzDecodeExactNames`, `FuzzDecodeAgreement`, `FuzzCanonicalize`, `FuzzCompareUTF16` and
  `FuzzParse`: no failure (section 7).

### 5.3 Replay and the nonce

`Verify` is stateless and says so; `ErrReplay` is the caller's. What the package owes the caller it
gives: `Approval.Nonce` is a copy, `NonceRetention` is the expiry plus the skew (mutant V35 is
killed), the nonce is 16 to 64 bytes, and replay is keyed on the nonce, never on the signature's
bytes, because ECDSA signatures are malleable. The duties are written out in `doc.go` ("What each
caller must also get right"), and S2-1 shows the one place where a second input rides beside the
nonce without being covered by it. One thing I would add to that text: the
consumed-nonce set belongs to a Host ID, so every process that answers to one Host ID shares it (the
text says "Atta and each Host keep their own set", which a Host of several replicas can misread).

### 5.4 The manifest

- **Threshold**, 13 attempts against a threshold of 2: one administrator, one administrator twice,
  an administrator with an approver, with a revoked key, with the very key the body adds, with
  another administrator's ID signed by a foreign key, with a signature over another body, over the
  body's digest, without user verification, on another origin, under another RP ID, with an approval
  of a statement in place of a signature, and three signatures of which one is junk: all refused,
  each with the reason expected.
- **Uses and key reuse**, 11 attempts: an approver promoted, an administrator demoted, a revoked key
  made an administrator, a key revoked and promoted at once, a key (active or revoked) given both
  uses, a new ID for an approver's or a revoked key's public key, a revoked key reactivated, an ID
  given another public key, a key removed: all refused (`Uses changed`, `Approve and admin`,
  `Duplicate public key`, `Key reactivated`, `Key changed`, `Key removed`).
- **Versions and rollback**: the genesis offered again to a version 2 head and version 2 offered
  again (`Version not greater`), a sibling of version 2 renumbered 3 (`Previous mismatch`) and a
  jump of 1001 (`Version jump too large`) are refused; a jump of exactly 1000 is accepted. A revoked
  approver is refused on the head that revokes it and still passes on the older head: that is the
  window the head's age bounds and the caller's record of its head closes, as documented.
- **Issue times**: a body whose `issuedAt` is negative, a string, a boolean, an array, an object,
  null, a fraction, an exponent, 2^53, `-0` or has a leading zero is refused; a head dated 31
  seconds ahead refuses every receipt until its time; a stale head is reported before a malformed
  receipt and before unacceptable arguments, so neither hides it. The boundaries are exact to the
  second (mutants V06 to V12, M04 to M07 and C01 to C07 are killed). A successor dated before its
  predecessor is accepted, which is ruling 28.
- `FuzzManifest` and `FuzzManifestReview` (`Review` and `Next` never disagree on a body): no failure.

### 5.5 The factor extension

Eleven attempts: a plain statement for a caller that requires the code, and a factor statement for a
caller that declares none (`ErrMismatch`, field `factors`, after the signature); the `factors`
member cut out of the signed statement, and the plain suite with the member kept (the signature no
longer verifies, or the reader refuses the pair); the proofs cut out, and an empty proof list
(`ErrMalformed`); a proof minted for another signer and one minted for another approval (refused by
a binding `Check`); `Check` is never called for a sender without the passkey, for an expired
approval or for a mismatching one; the `Check`'s error text and the proof stay out of the fault; a
panic in `Check` leaves `Verify` as a panic and never as an approval. The suite is part of the
signed statement, so there is no downgrade by suite. (What does not hold is S2-1, which needs no
flaw in any of this.)

### 5.6 Leaks in faults, and timing

- **Faults.** 440 refused inputs: a valid factor receipt with every member, at every depth, replaced
  by ten kinds of junk, removed, or joined by an unknown member, each through `Verify` (two callers,
  four times of day) and `ParseReceipt`; eleven wrong `Expected` values against a valid signature;
  a manifest body, a key entry, an envelope and a signature treated the same way through `Next`,
  `Review`, `ReviewGenesis` and `OpenGenesis`; eight bad settings through `NewVerifier`; and
  `jcs.Decode`. No fault's text, pairs or metadata held the nonce, an argument, the evidence, a
  hash, the challenge, the proof, the signature, the client data, the action's names, a public key
  or a setting's value. A key ID appears only when the manifest lists it (accepted in R2-7).
- **No oracle before the signature.** A sender with no key gets the same fault whichever field of
  its guess is wrong (`FuzzVerifyUnsigned`), and no timing either: over three rounds of 25-call
  batches in random order on the idle machine, a right guess and a wrong guess of the pending
  action took 80.2 microseconds each and differed by 64, 4 and 16 nanoseconds, the spread of a right
  guess against itself (-44, 4 and 12 nanoseconds). The challenge comparison is constant time.

### 5.7 Denial of service

Every input is bounded before it is parsed: a receipt 16 KiB, client data 4 KiB, authenticator data
1 KiB, a signature 72 bytes, a manifest 512 KiB with at most 16 signatures, arguments 256 KiB,
nesting 32. The worst cases
are the documented ones (102.9 MiB allocated and 61.7 MiB of peak heap for a 512 KiB manifest of
integers, measured again here) and S2-3. `Next` verifies the signatures before it reads the body, so
a junk envelope with no valid threshold costs the parse of the envelope and at most 16 ECDSA
verifications. No input made any function panic, loop or recurse beyond its limit, in probes or in
fuzzing.

### 5.8 The dependency

`go.mod` requires one module, `go.g3deon.com/pkgs/fault v0.1.0`, which needs only the standard
library. `go mod verify` says "all modules verified"; `go mod tidy -diff` is empty; a fresh module
with an empty module cache, the public proxy and the checksum database resolves `fault v0.1.0` to
the two hashes `go.sum` holds; the proxy's origin commit for that version is the repository's tag
`fault/v0.1.0`, and `git diff fault/v0.1.0 HEAD -- fault` is empty. There is no `replace`, no
`vendor` directory, no `go:generate`, no cgo, no `unsafe` and no `reflect` outside `jcs.Decode`'s
walk of the target type.

## 6. Mutation testing

83 mutants of the round 2 code (`verify.go`, `statement.go`, `receipt.go`, `manifest.go`,
`config.go`, `review.go`), each applied alone in a scratch worktree at `9e80830` and run against the
committed suite (`go test -count=1 . ./jcs ./webauthn` in `tests/units/approvals`, none of my scratch
tests present). Seven did not compile (a variable left unused) and were rewritten as `b` variants.
That leaves **76 valid mutants: 72 killed, 4 survived**. Three survivors are equivalent today and one
is a weak mutant, so no test gap protects a security check: 72 of 72 non-equivalent, non-weak
mutants are killed.

- **S10** (the list may hold 5 types instead of 4): equivalent. The only type is `otp` and a type
  may not repeat, so a list longer than one never reaches the bound.
- **R12** (a proof may hold a member `note`): weak. The committed tests refuse a proof with a member
  `extra` and one with `code`; my mutant allowed a name they do not use. Its strong form **R12b**
  (allow `extra` and `code`) is killed.
- **V37, V38** (`FactorInput.Challenge` and `Proof` are the slices themselves, not copies):
  equivalent today. Both slices are `Verify`'s own (the challenge it computed, the proof it decoded
  from the receipt), nothing reads either after the one `Check` runs, and
  `TestBlindR2FactorCheckInputsAreCopies` rightly passes: a `Check` that zeroes its input changes
  nothing the caller can see. It starts to matter the day a second factor type exists (a `Check`
  that edits the challenge would change what the next one is given). Worth one test then; not a
  finding.

| ID | File | Mutant | Result | Killed by (first failing test, failing lines) |
|---|---|---|---|---|
| V01 | `verify.go` | a nil `want.Evidence` is no longer a call bug | killed | `TestBlindR2StaleHeadBeforeReceipt` (8 failing) |
| V03 | `verify.go` | `want.Factors` is never validated | killed | `TestBlindR2StaleHeadBeforeReceipt` (16 failing) |
| V04 | `verify.go` | a nil `Check` is accepted | killed | `TestBlindR2WantFactorsInvalidCall` (4 failing) |
| V05 | `verify.go` | a factor type twice in `want.Factors` is accepted | did not compile |  |
| V06 | `verify.go` | the head's age never refuses in `Verify` | killed | `TestBlindR2ManifestAgeBoundaries` (34 failing) |
| V07 | `verify.go` | future issue time: skew plus one second | killed | `TestBlindR2ManifestAgeBoundaries` (9 failing) |
| V08 | `verify.go` | future issue time: no skew | killed | `TestBlindR2ManifestAgeBoundaries` (8 failing) |
| V09 | `verify.go` | age boundary: a head exactly `MaxManifestAge` old is accepted | killed | `TestBlindR2ManifestAgeBoundaries` (24 failing) |
| V10 | `verify.go` | age boundary: `MaxManifestAge` plus one second | killed | `TestBlindR2ManifestAgeBoundaries` (24 failing) |
| V11 | `verify.go` | a head issued in the future is never refused | killed | `TestBlindR2ManifestAgeBoundaries` (11 failing) |
| V12 | `verify.go` | `CheckFresh` always returns nil | killed | `TestBlindR2ManifestAgeBoundaries` (15 failing) |
| V13 | `verify.go` | the suite check is dropped | killed | `TestBlindVerifyCheckOrder` (8 failing) |
| V14 | `verify.go` | a revoked key is accepted | killed | `TestBlindR2FactorCheckOnlyForValidApproval` (11 failing) |
| V15 | `verify.go` | a key without the use `approve` is accepted | killed | `TestBlindR2FactorCheckOnlyForValidApproval` (10 failing) |
| V16 | `verify.go` | user verification is not required | killed | `TestBlindR2NoOracleBeforeSignature` (5 failing) |
| V17 | `verify.go` | `factors` is not compared with `want` | did not compile |  |
| V18 | `verify.go` | `evidenceHash` is not compared | did not compile |  |
| V19 | `verify.go` | `argsHash` is not compared | did not compile |  |
| V20 | `verify.go` | `expiresAt` at or before `issuedAt` is accepted | killed | `TestBlindR2OrderAfterSignature` (6 failing) |
| V21 | `verify.go` | the error of `Check` is ignored | killed | `TestBlindR2FactorProofBinding` (7 failing) |
| V22 | `verify.go` | `FactorInput.KeyID` is empty | killed | `TestBlindR2FactorAccepted` (6 failing) |
| V23 | `verify.go` | `FactorInput.Challenge` is nil | killed | `TestBlindR2FactorAccepted` (4 failing) |
| V24 | `verify.go` | `FactorInput.Proof` is nil | did not compile |  |
| V25 | `verify.go` | no `Check` is called | killed | `TestBlindR2FactorAccepted` (11 failing) |
| V26 | `verify.go` | the text of the `Check`'s error is put in the fault | killed | `TestBlindR2FactorErrorNotKept` (5 failing) |
| V28 | `verify.go` | `Approval.Args` holds the caller's bytes, not the canonical ones | did not compile |  |
| V29 | `verify.go` | `Approval.Factors` is nil | killed | `TestBlindR2FactorAccepted` (2 failing) |
| V30 | `verify.go` | expiry boundary: `now` equal to `expiresAt` is accepted | killed | `TestBlindR2FactorCheckOnlyForValidApproval` (7 failing) |
| V32 | `verify.go` | not yet valid: skew plus one second | killed | `TestBlindR2FactorCheckOnlyForValidApproval` (7 failing) |
| V33 | `verify.go` | `FactorInput.Type` is empty | killed | `TestBlindR2FactorAccepted` (6 failing) |
| V34 | `verify.go` | a manifest of another genesis is accepted as `trust` | killed | `TestBlindR2CheckFresh` (5 failing) |
| V35 | `verify.go` | `NonceRetention` leaves out the skew | killed | `TestBlindR2ApprovalArgs` (7 failing) |
| V36 | `verify.go` | the evidence hash is taken from the receipt instead of from `want.Evidence` | killed | `TestBlindR2OrderAfterSignature` (14 failing) |
| S01 | `statement.go` | an empty factor list is valid | killed | `TestBlindR2FactorSuiteCoupling` (8 failing) |
| S02 | `statement.go` | repeated or unsorted factor types are valid | did not compile |  |
| S03 | `statement.go` | unknown factor types are valid | killed | `TestBlindR2StatementBytesFactorRules` (11 failing) |
| S04 | `statement.go` | the suite and `factors` need not agree in `Statement.Bytes` | killed | `TestBlindR2StatementBytesFactorRules` (8 failing) |
| S05 | `statement.go` | `factors` is never written into the statement's bytes | killed | `TestBlindR2StatementBytesV1Unchanged` (67 failing) |
| S07 | `statement.go` | `Statement.Bytes` accepts a zero evidence hash | killed | `TestStatement_Refusals` (2 failing) |
| S08 | `statement.go` | the evidence is hashed under the arguments' tag | killed | `TestBlindR2Evidence` (6 failing) |
| S09 | `statement.go` | `Statement.Bytes` skips the factor list rule | killed | `TestBlindR2StatementBytesFactorRules` (9 failing) |
| S10 | `statement.go` | the factor list may hold 5 types instead of 4 | survived |  |
| R02 | `receipt.go` | fewer proofs than factors are accepted | killed | `TestBlindR2ReceiptFactorsRules` (4 failing) |
| R04 | `receipt.go` | an empty receipt `factors` is accepted | killed | `TestBlindParseReceiptRefusals` (7 failing) |
| R05 | `receipt.go` | an empty proof is accepted | killed | `TestBlindR2FactorCheckOnlyForValidApproval` (6 failing) |
| R06 | `receipt.go` | a proof of 1025 bytes is accepted | killed | `TestBlindR2ReceiptFactorsRules` (6 failing) |
| R07 | `receipt.go` | a proof of an unknown type is accepted | killed | `TestParseReceipt_ProofRulesTakePrecedence` (6 failing) |
| R08 | `receipt.go` | the plain suite with `factors` is accepted by the reader | killed | `TestBlindR2FactorSuiteCoupling` (6 failing) |
| R09 | `receipt.go` | the factor suite without `factors` is accepted by the reader | killed | `TestBlindR2FactorSuiteCoupling` (6 failing) |
| R10 | `receipt.go` | a zero hash is accepted by the reader | killed | `TestParseReceipt_Refusals` (3 failing) |
| R11 | `receipt.go` | the reader skips the factor list rule of the statement | killed | `TestBlindR2FactorSuiteCoupling` (15 failing) |
| R12 | `receipt.go` | a proof may hold a member `note` | survived |  |
| R13 | `receipt.go` | an invalid receipt `factors` is read as no proofs | killed | `TestBlindR2ReceiptFactorsRules` (30 failing) |
| M01 | `manifest.go` | a key with both uses is accepted | killed | `TestBlindR2DualUseKeyRefusedEverywhere` (39 failing) |
| M02 | `manifest.go` | a key's uses may change | killed | `TestBlindR2UsesFixedForLife` (13 failing) |
| M04 | `manifest.go` | a negative issue time is accepted | killed | `TestBlindR2InvalidIssueTime` (5 failing) |
| M05 | `manifest.go` | an issue time that is not an integer is not refused by its kind | killed | `TestBlindR2InvalidIssueTime` (8 failing) |
| M06 | `manifest.go` | `issuedAt` is optional in a body | killed | `TestBlindR2InvalidIssueTime` (7 failing) |
| M07 | `manifest.go` | every issue time is read as 0 | killed | `TestBlindR2ManifestAgeBoundaries` (273 failing) |
| M08 | `manifest.go` | a revoked key may be reactivated | killed | `TestBlindManifestNext` (7 failing) |
| M09 | `manifest.go` | a signer that is not an administrator counts | killed | `TestBlindManifestGenesisRefusals` (7 failing) |
| M10 | `manifest.go` | a revoked key's uses may change | killed | `TestBlindR2UsesFixedForLife` (5 failing) |
| M11 | `manifest.go` | a revoked key may hold both uses | killed | `TestBlindR2DualUseKeyRefusedEverywhere` (17 failing) |
| C01 | `config.go` | `MaxManifestAge` below one day is accepted | killed | `TestBlindR2MaxManifestAgeConfig` (5 failing) |
| C02 | `config.go` | `MaxManifestAge` above 90 days is accepted | killed | `TestBlindR2MaxManifestAgeConfig` (5 failing) |
| C03 | `config.go` | the default `MaxManifestAge` is 90 days | killed | `TestBlindR2ManifestAgeBoundaries` (13 failing) |
| C04 | `config.go` | a negative `MaxManifestAge` is accepted | killed | `TestBlindR2MaxManifestAgeConfig` (5 failing) |
| C05 | `config.go` | the setting is ignored (always 30 days) | killed | `TestBlindR2ManifestAgeBoundaries` (23 failing) |
| C06 | `config.go` | the minimum is 23 hours | killed | `TestBlindR2MaxManifestAgeConfig` (4 failing) |
| C07 | `config.go` | the maximum is 2161 hours | killed | `TestBlindR2MaxManifestAgeConfig` (4 failing) |
| RV1 | `review.go` | `Change.ToIssuedAt` is not set | killed | `TestBlindR2InvalidIssueTime` (15 failing) |
| RV2 | `review.go` | `Change.FromIssuedAt` is not set | killed | `TestBlindR2NoChangeRefresh` (12 failing) |
| RV3 | `review.go` | `Change` lists the approvers as administrators | killed | `TestBlindR2UsesFixedForLife` (6 failing) |
| V05b | `verify.go` | a factor type twice in `want.Factors` is accepted (compile-safe form of V05) | killed | `TestBlindR2WantFactorsInvalidCall` (4 failing) |
| V17b | `verify.go` | `factors` is not compared with `want` (compile-safe form of V17) | killed | `TestBlindR2OrderAfterSignature` (15 failing) |
| V18b | `verify.go` | `evidenceHash` is not compared (compile-safe form of V18) | killed | `TestBlindR2OrderAfterSignature` (14 failing) |
| V19b | `verify.go` | `argsHash` is not compared (compile-safe form of V19) | killed | `TestBlindR2OrderAfterSignature` (12 failing) |
| V24b | `verify.go` | `FactorInput.Proof` is empty (compile-safe form of V24) | killed | `TestBlindR2FactorAccepted` (6 failing) |
| V28b | `verify.go` | `Approval.Args` holds the caller's bytes (compile-safe form of V28) | killed | `TestBlindR2ApprovalArgs` (3 failing) |
| S02b | `statement.go` | repeated or unsorted factor types are valid (compile-safe form of S02) | killed | `TestBlindR2StatementBytesFactorRules` (8 failing) |
| R12b | `receipt.go` | a proof may hold a member `extra` or `code` (the names the tests use) | killed | `TestBlindR2ReceiptFactorsRules` (4 failing) |
| V37 | `verify.go` | `FactorInput.Challenge` is the slice itself, not a copy | survived |  |
| V38 | `verify.go` | `FactorInput.Proof` is the slice itself, not a copy | survived |  |

## 7. Fuzzing

Every committed target ran for 10 minutes under the default setting (json v2) and 10 minutes under
`GOEXPERIMENT=nojsonv2`, four targets at a time with two workers each, from binaries built with
`go test -c -fuzz=Fuzz` (coverage-guided: the engine reports "new interesting" inputs).

**A mistake of mine, kept because it found something.** My first pass over the default setting used
binaries built with plain `go test -c`, which carry no coverage instrumentation; the engine says so
in its first line ("fuzzing will run without coverage guidance"), and I read that line late. Those
13 runs are the "unguided" column: they are 10 minutes each of random mutation of the seeds, weaker
than a guided run for reaching new code and, as S2-2 shows, sometimes better at staying near a seed.
The guided columns are the runs the task asked for.

| Target | Package | Unguided, default: executions | Guided, default: executions | Guided, `nojsonv2`: executions | Result |
|---|---|---|---|---|---|
| `FuzzParseReceipt` | `approvals` | 41,188,129 | 12,530,935 | 14,128,123 | no failure |
| `FuzzVerify` | `approvals` | 18,620,783 | 7,542,835 | 8,481,428 | no failure |
| `FuzzVerifyFields` | `approvals` | 2,891,901 | 1,491,105 | 1,695,755 | no failure |
| `FuzzVerifyUnsigned` | `approvals` | 5,580,032 | 5,534,120 | 6,655,179 | no failure |
| `FuzzManifest` | `approvals` | 22,998,304 | 6,401,595 | 8,489,730 | no failure |
| `FuzzManifestReview` | `approvals` | 1,594,711 | 197,909 | 266,541 | no failure |
| `FuzzParse` | `jcs` | 36,680,483 | 11,855,887 | 14,645,617 | no failure |
| `FuzzCanonicalize` | `jcs` | 35,962,985 | 8,615,680 | 10,945,885 | no failure |
| `FuzzCompareUTF16` | `jcs` | 22,026,286 | 6,969,714 | 8,511,260 | no failure |
| `FuzzDecodeAgreement` | `jcs` | 35,643,563 | 10,093,614 | 11,968,584 | no failure |
| `FuzzDecodeExactNames` | `jcs` | 29,750,482 | 8,994,379 | 11,480,321 | no failure |
| `FuzzClientData` | `webauthn` | **fails** within 3 to 9 seconds (5 runs of 5, both settings) | 8,289,598 | 10,259,277 | **S2-2**: fails unguided; the guided runs pass |
| `FuzzAuthenticatorData` | `webauthn` | 7,297,447 | 4,976,616 | 5,340,568 | no failure |
| `FuzzSecOneReading` (mine) | `approvals` | - | 4,443,337 (one worker) | 13,110,350 | no failure |
| `FuzzSecClientDataExact` (mine) | `webauthn` | - | 5,045,639 | 5,666,150 | no failure |

Every guided run lasted its 10 minutes and ended `PASS`; none wrote a corpus file. Over the 13
committed targets that is 93,493,987 executions under the default setting and 112,868,268 under
`nojsonv2`; the unguided pass adds 260,235,106 over the 12 targets other than `FuzzClientData`, and
my two targets 28,265,476 guided. Three notes:

- `FuzzClientData` is the one disagreement between the columns, and it is S2-2: five unguided runs
  of five fail within seconds, and 18.5 million guided executions pass.
- `FuzzManifestReview` is slow (330 to 440 executions a second with guidance: every execution builds
  and signs manifests), so its counts are thin on both settings.
- The guided counts are lower than the unguided ones because an instrumented binary is slower and
  the engine spends time on its corpus; the two columns are not a measure of each other.

No scratch corpus was kept, and nothing was written under the checkout's `testdata`.

## 8. Validation

At `638ae4d` (and at `9e80830` before the review), on a clean tree, under the default setting and
again under `GOEXPERIMENT=nojsonv2` (Go 1.27.4, `GOTOOLCHAIN=local`):

- `gofmt -l` over `approvals`, `tests/units/approvals` and `tests/bench/approvals`: empty;
- `go vet ./...` in `approvals` and in `tests/units/approvals`: clean;
- `go test -count=1 -cpu 1,4 ./...` in `approvals` (no test files) and in `tests/units/approvals`
  (five packages): all pass;
- `go test -run TestEnvelopeMemory` and `-bench 'Verify|Next'` in `tests/bench/approvals` (default
  setting): pass, 104 microseconds and 16.6 KiB per `Verify`, 516 microseconds per `Next`, on the
  idle machine.

`-race` was not run (no C compiler here). With the corpus file of S2-2 present, the `webauthn`
package fails on both settings, as shown there.

## 9. Earlier findings, attacked again

| Earlier item | Its fix | Holds? |
|---|---|---|
| I-1, `jcs.Decode` read one name two ways | exact names in `Decode` (`jcs/names.go`) | Yes: all 3,090 fold pairs refused on both settings, `FuzzDecodeExactNames` clean. The same idea is missing in one place outside `Decode`: S2-2 |
| I-2, nothing defended what an administrator signs | `Manifest.Review`, `ReviewGenesis`, fingerprints | Yes for `Review` (it shares the body rules with `Next`; `FuzzManifestReview` clean; RV1 to RV3 killed). One gap in `ReviewGenesis`: S2-4 |
| M-1, a sender with no key learned which field was wrong | the signature is checked before the comparison | Yes: no fault and no timing difference before the signature (5.6), `FuzzVerifyUnsigned` clean |
| M-2, the evidence hash was the caller's word; nothing said what to execute | `Expected.Evidence` bytes, `Approval.Args` | Yes: V36 (hash taken from the receipt), V18b, V19b and V28b are killed |
| M-3, a stale manifest | `issuedAt`, `MaxManifestAge`, `CheckFresh` | Yes: boundaries exact to the second, 18 mutants killed (V06 to V12, M04 to M07, C01 to C07) |
| DEVOPS-561, one use per key | `Approve and admin`, `Uses changed` | Yes within a chain (11 attempts; M01, M02, M10 and M11 killed); across deployments see S2-7 |
| D-1, a proof must name the person | the binding rule in the docs, the reference HMAC test | Yes as far as it goes (a proof for another signer or approval is refused by a binding `Check`); guessing is S2-1 |
| R2-1, `want.Factors` read three times | `Verify` judges and copies the slice once | Yes by reading (`verify.go:208-213`: the slice is cloned once and the clone is judged and used); V03, V04 and V05b are killed |
| R2-3 and R2F-1, the reader's factor rules and their order not pinned | the blind tests of round 2 | Yes: every mutant of the reader's factor rules (R02 to R13) is killed, most of them by those tests; R12 is discussed in section 6 |

## 10. Limits of this review

- One machine, Windows, amd64; no `-race`; Go 1.27.4 only (the module's `go.mod` needs 1.27).
- Fuzzing was 10 minutes a target and setting. That is not enough to call any target exhausted;
  the handoff's hour-long guided runs stand beside these, and S2-2 shows that a guided run alone
  is not enough either.
- The timing test measures wall time on a laptop: it would show an oracle of a few hundred
  nanoseconds, not a smaller one. The comparisons that matter are constant time by reading.
- I did not review Atta, Host, the administrators' tool (not written), a real authenticator or a
  browser, nor Go's cryptography. The package's safety rests on the caller's duties in `doc.go`;
  S2-1, S2-3 and S2-6 are about how well that text carries them.
