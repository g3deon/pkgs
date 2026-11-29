# encryption Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build `go.g3deon.com/pkgs/encryption`: AES-256-GCM seals in a versioned text format with key rotation by ID, and HMAC-SHA256 blind indexes.

**Architecture:** One Go module at `encryption/` (standard library and `fault`) and one test module at `tests/units/encryption/` that requires both through `replace`. A `Keyring` maps key IDs to GCM values (first entry seals, all open); an `Index` holds one HMAC key. Both are immutable after construction and safe for concurrent use.

**Tech Stack:** Go 1.26 standard library (`crypto/aes`, `crypto/cipher`, `crypto/hmac`, `crypto/sha256`, `crypto/subtle`, `encoding/base64`, `encoding/binary`, `fmt`, `strings`), `go.g3deon.com/pkgs/fault`, standard `testing`.

**Spec:** `docs/superpowers/specs/2026-11-29-encryption-design.md` (and `docs/superpowers/specs/2026-11-29-pkgs-architecture-design.md` for the layout, `docs/superpowers/specs/2026-11-29-fault-design.md` for faults).

## Global Constraints

- Precondition: `fault` Tasks 1–2 are on the branch (`fault.Define`, `New`, `Is`, `CodeOf`). Never modify `fault/` or `tests/units/fault/`.
- `encryption/go.mod`: `module go.g3deon.com/pkgs/encryption`, `go 1.26.0`, no `toolchain` line, `require go.g3deon.com/pkgs/fault v0.0.0`, `replace go.g3deon.com/pkgs/fault => ../fault`.
- `tests/units/encryption/go.mod`: `module go.g3deon.com/pkgs/tests/units/encryption`, `go 1.26.0`, no `toolchain` line, `require` both `go.g3deon.com/pkgs/encryption v0.0.0` and `go.g3deon.com/pkgs/fault v0.0.0`, `replace go.g3deon.com/pkgs/encryption => ../../../encryption` and `replace go.g3deon.com/pkgs/fault => ../../../fault`. No `go.work`.
- Standard library and `fault` only, in the package and in the tests: no testify, no mocks, no `golang.org/x/crypto`.
- Tests never live in `encryption/`; all are in `tests/units/encryption/`, `package encryption_test`. Tests never call `fault.Define` (the 909 numbers are the package's; the registry is process-wide).
- Every error leaving a function is `fault.New(<code>, pairs...)` with the pairs in the order the spec's table gives; a standard library error is never wrapped or passed as a value (its text could echo input). No `fmt.Errorf`/`errors.New`.
- Never a key, an entry of the keyring text, a sealed text or a plaintext in a fault, a log line or formatted output.
- Files `snake_case.go`; comments say why, never what; no README outside the root and `docs/`; English.
- Every test run uses `-race`. `just check` (from the repository root) must pass at the end of each task.

Test keys: `tests/units/encryption/keys_test.go` (Task 1) defines `type key struct{ raw []byte; text string }` and `func testKey(seed byte) key`: `raw[i] = seed + byte(i)` for 32 bytes, `text = base64.StdEncoding.EncodeToString(raw)`; package variables `A = testKey(0x00)` and `B = testKey(0x40)` are used throughout, and `ringOf(t *testing.T, s string) *encryption.Keyring` calls `NewKeyring` and `t.Fatal`s on error. Task 3 adds `indexOf(t *testing.T, s string) *encryption.Index` to `index_test.go` the same way.

## Review Focus

- Key bytes printed by any verb, by `slog`'s text or JSON handler, or through an unexported struct field holding a `Keyring`/`Index` value: never appear (Task 1 `TestKeyring_Format_NeverShowsKey`, Task 3 `TestIndex_Format_NeverShowsKey`).
- An error from `NewKeyring` or `Open` whose input carries a marker string: neither `err.Error()` nor its slog JSON contains the marker (Task 1 `TestNewKeyring_Invalid_ErrorHidesInput`, Task 2 `TestOpen_Errors_HideInput`).
- A rolling rotation: a ring `k1:A,k2:B` opens what `k2:B,k1:A` sealed and vice versa; a ring without the sealing key answers `ErrUnknownKey`, a ring with the same ID but another key `ErrOpen` (Task 2 `TestOpen_RotatedRings_OpenEachOther`, `TestOpen_KeyNotInRing_ErrUnknownKey`, `TestOpen_SameIDOtherKey_ErrOpen`).
- The byte layout pinned by a vector built by hand with `crypto/cipher` and `crypto/hmac`, so a refactor cannot change the stored format unnoticed (Task 2 `TestOpen_HandBuiltV1_Opens`, `TestSeal_Output_V1Layout`; Task 3 `TestIndex_Of_HandBuiltV1`).
- Shared `Keyring` and `Index` used from 50 goroutines under `-race` (Task 2 `TestKeyring_Concurrent_SealOpen`, Task 3 `TestIndex_Concurrent_Of`).

---

### Task 1: Module, faults, keys and the keyring

**Files:**
- Create: `encryption/go.mod`, `encryption/doc.go`, `encryption/faults.go`, `encryption/key.go`, `encryption/keyring.go`
- Create: `tests/units/encryption/go.mod`, `tests/units/encryption/keys_test.go`, `tests/units/encryption/keyring_test.go`, `tests/units/encryption/format_test.go`
- Modify: `docs/ERRORS.md` (only the `### 909 encryption` section)

**Interfaces:**
- Produces: `var ErrInvalidKey, ErrMalformed, ErrUnknownKey, ErrOpen fault.Code` (spec table); `type Keyring struct` (unexported: `active string`, `ids []string` in entry order, `aeads map[string]cipher.AEAD`); `func NewKeyring(keys string) (*Keyring, error)`; `func (r Keyring) Format(f fmt.State, verb rune)`; unexported `parseKey(text string) ([]byte, string)` returning the 32 bytes or the fixed `reason` (`empty`, `not base64`, `not 32 bytes`), and `validKeyID(id string) bool` (`[a-z0-9]{1,16}`). Task 2 adds `Seal`/`Open` to `Keyring`; Task 3 reuses `parseKey`.

- [ ] **Step 1: Create both `go.mod` files** exactly as in Global Constraints, and `encryption/doc.go`: the package doc (what is sealed and why, the two kinds of key and that they must differ, keys made with `openssl rand -base64 32`, rotation's order in one sentence).

- [ ] **Step 2: Write the failing tests**

`keys_test.go`: `key`, `testKey`, `A`, `B`, `ringOf` as in Global Constraints.

`keyring_test.go`:

```go
func TestFaults_Codes(t *testing.T)
// table giveCode / wantNumber / wantKind / wantMessage:
//   ErrInvalidKey 90901 fault.InvalidArgument "Invalid encryption key"
//   ErrMalformed  90902 fault.Internal "The sealed value is malformed"
//   ErrUnknownKey 90903 fault.Internal "The sealed value names an unknown key"
//   ErrOpen       90904 fault.Internal "Cannot open the sealed value"

func TestNewKeyring_Valid(t *testing.T)
// table giveKeys / wantText (fmt.Sprint of the ring):
//   "k1:"+A.text → "encryption.Keyring{active: k1, keys: [k1]}"
//   "  k2:"+B.text+" , k1:"+A.text+" " → "encryption.Keyring{active: k2, keys: [k2 k1]}"
//   "k202611:"+A.text → "encryption.Keyring{active: k202611, keys: [k202611]}"

func TestNewKeyring_Invalid(t *testing.T)
// table giveKeys / wantError (err.Error()); each also fault.Is(err, encryption.ErrInvalidKey):
//   ""                         → "90901 Invalid encryption key entry=1 reason=empty"
//   "k1:"+A.text+","           → "... entry=2 reason=empty"
//   A.text                     → "... entry=1 reason=no key ID"
//   "K1:"+A.text               → "... entry=1 reason=invalid key ID"
//   ":"+A.text                 → "... entry=1 reason=invalid key ID"
//   "abcdefghijklmnopq:"+A.text → "... entry=1 reason=invalid key ID"   (17 characters)
//   "k1:"+A.text+",k1:"+B.text → "... entry=2 reason=repeated key ID"
//   "k1:"                      → "... entry=1 reason=empty"
//   "k1:not*base64"            → "... entry=1 reason=not base64"
//   "k1:"+base64.RawStdEncoding.EncodeToString(A.raw) → "... entry=1 reason=not base64" (no padding)
//   "k1:"+base64.StdEncoding.EncodeToString(make([]byte, 16)) → "... entry=1 reason=not 32 bytes"

func TestNewKeyring_Invalid_ErrorHidesInput(t *testing.T)
// for give in {"MARKERSECRET", "k1:MARKERSECRET", "k1:"+A.text+",MARKERSECRET:"+B.text}:
// err != nil; err.Error() and the slog JSON line of slog.Any("err", err) do not contain "MARKERSECRET"
```

`format_test.go`:

```go
func TestKeyring_Format_NeverShowsKey(t *testing.T)
// ring := ringOf(t, "k2:"+B.text+",k1:"+A.text); want := "encryption.Keyring{active: k2, keys: [k2 k1]}"
// for verb in {"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"}: fmt.Sprintf(verb, ring) == want and
//   fmt.Sprintf(verb, *ring) == want
// s := fmt.Sprintf("%+v", struct{ r encryption.Keyring }{*ring}) and fmt.Sprintf("%d", same):
//   neither contains A.text, B.text, fmt.Sprint(A.raw)[1:20], hex.EncodeToString(A.raw)
// slog.NewTextHandler and slog.NewJSONHandler lines of slog.Any("ring", ring): no A.text, B.text,
//   hex.EncodeToString(A.raw), hex.EncodeToString(B.raw)
```

- [ ] **Step 3: Run and see them fail**

Run: `cd tests/units/encryption && go test -race ./...`
Expected: FAIL (undefined `encryption.NewKeyring`, ...).

- [ ] **Step 4: Implement `faults.go`, `key.go`, `keyring.go`**

`faults.go`: the four `fault.Define` calls with the spec's numbers, kinds and messages. `key.go`: `parseKey` (`strings.TrimSpace`; empty → `empty`; `base64.StdEncoding.DecodeString` fails → `not base64`; length ≠ 32 → `not 32 bytes`) and `validKeyID`. `keyring.go`: `NewKeyring` splits on `,`, trims each entry, checks in this order: empty entry → `empty`; no `:` → `no key ID`; ID invalid → `invalid key ID`; key (via `parseKey`) → its reason; ID seen before → `repeated key ID`; error is `fault.New(ErrInvalidKey, "entry", i, "reason", reason)` with `i` 1-based. Each key becomes `cipher.NewGCMWithRandomNonce(aes.NewCipher(key))` (both cannot fail for 32 bytes; if they do, return `ErrInvalidKey` with reason `not 32 bytes`). Raw key bytes are not kept. `Format` writes `encryption.Keyring{active: <id>, keys: [<ids space-separated>]}` for every verb.

- [ ] **Step 5: Run and see them pass**

Run: `cd tests/units/encryption && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 6: Fill `### 909 encryption` in `docs/ERRORS.md`**

Replace "To be filled." with the spec's table of the four codes (code, var, kind, message, context). Touch nothing else in the file.

- [ ] **Step 7: `just check` from the repository root passes; commit**

```bash
git add encryption tests/units/encryption docs/ERRORS.md
git commit -m "feat(encryption): faults, keys and the keyring"
```

---

### Task 2: Seal and open

**Files:**
- Modify: `encryption/keyring.go`
- Create: `tests/units/encryption/seal_test.go`

**Interfaces:**
- Consumes: `Keyring`, `NewKeyring`, `validKeyID`, the four codes (Task 1); `testKey`, `ringOf`, keys `A`, `B` (Task 1 tests; `A.raw`, `A.text`).
- Produces: `func (r *Keyring) Seal(plaintext, purpose string) string`, `func (r *Keyring) Open(sealed, purpose string) (string, error)`, `func IsSealed(s string) bool`.

Shared in the tests: `const purpose = "users.national_id"`, `const id = "001-1234567-8"`, and `aad(keyID, purpose string) []byte` returning `[]byte("enc:v1:" + keyID + ":" + purpose)`.

- [ ] **Step 1: Write the failing tests in `seal_test.go`**

```go
func TestSealOpen_RoundTrip(t *testing.T)
// table givePlaintext: "", id, "José Núñez", strings.Repeat("x", 4096);
// ring "k1:"+A.text: Open(Seal(p, purpose), purpose) == p, err == nil

func TestSeal_SameInputTwice_DifferentText(t *testing.T)
// two Seal(id, purpose) on one ring differ; both open to id

func TestSeal_Output_V1Layout(t *testing.T)
// s := ringOf("k1:"+A.text).Seal(id, purpose)
// regexp `^enc:v1:k1:[A-Za-z0-9_-]+$` matches s; payload := RawURLEncoding.DecodeString(s[len("enc:v1:k1:"):])
// len(payload) == 12+len(id)+16; with gcm := cipher.NewGCM(aes.NewCipher(A.raw)):
// gcm.Open(nil, payload[:12], payload[12:], aad("k1", purpose)) == id

func TestOpen_HandBuiltV1_Opens(t *testing.T)
// nonce := []byte{1,2,3,4,5,6,7,8,9,10,11,12}; ct := cipher.NewGCM(aes.NewCipher(A.raw)).Seal(nil, nonce, []byte(id), aad("k1", purpose))
// sealed := "enc:v1:k1:" + base64.RawURLEncoding.EncodeToString(append(nonce, ct...))
// ringOf("k1:"+A.text).Open(sealed, purpose) == id

func TestSeal_ActiveKeyIsFirst(t *testing.T)
// strings.HasPrefix(ringOf("k2:"+B.text+",k1:"+A.text).Seal(id, purpose), "enc:v1:k2:")

func TestOpen_RotatedRings_OpenEachOther(t *testing.T)
// old := ringOf("k1:"+A.text); staging := ringOf("k1:"+A.text+",k2:"+B.text); rotated := ringOf("k2:"+B.text+",k1:"+A.text)
// rotated.Open(old.Seal(id, purpose)) == id; staging.Open(rotated.Seal(id, purpose)) == id;
// rotated.Open(staging.Seal(id, purpose)) == id

func TestOpen_KeyNotInRing_ErrUnknownKey(t *testing.T)
// err from ringOf("k2:"+B.text).Open(ringOf("k1:"+A.text).Seal(id, purpose), purpose):
// fault.Is(err, ErrUnknownKey); err.Error() == "90903 The sealed value names an unknown key keyID=k1 purpose=users.national_id"

func TestOpen_SameIDOtherKey_ErrOpen(t *testing.T)
// ringOf("k1:"+B.text).Open(ringOf("k1:"+A.text).Seal(id, purpose), purpose):
// err.Error() == "90904 Cannot open the sealed value keyID=k1 purpose=users.national_id"; plaintext == ""

func TestOpen_OtherPurpose_ErrOpen(t *testing.T)
// ring.Open(ring.Seal(id, "users.national_id"), "clients.national_id"): fault.Is(err, ErrOpen)

func TestOpen_Tampered_ErrOpen(t *testing.T)
// table giveByte: 0 (nonce), 12 (ciphertext), -1 (last byte, the tag): decode the payload of a Seal,
// flip that byte (^= 0x01), re-encode with the same header; Open → fault.Is(err, ErrOpen)

func TestOpen_Malformed(t *testing.T)
// ring "k1:"+A.text, Open(giveSealed, "p"); each: fault.Is(err, ErrMalformed) and
// err.Error() == "90902 The sealed value is malformed purpose=p reason=" + wantReason
//   "" / "not sealed";  "plain" / "not sealed";  "ENC:v1:k1:AAAA" / "not sealed"
//   "enc:v2:k1:AAAA" / "unknown version";  "enc:" / "unknown version"
//   "enc:v1:K1:AAAA" / "invalid key ID";  "enc:v1::AAAA" / "invalid key ID";  "enc:v1:k1" / "invalid key ID"
//   "enc:v1:abcdefghijklmnopq:AAAA" / "invalid key ID"
//   "enc:v1:k1:!!!!" / "not base64";  "enc:v1:k1:AAAA==" / "not base64"
//   "enc:v1:k1:" + RawURLEncoding(27 zero bytes) / "too short"

func TestOpen_Errors_HideInput(t *testing.T)
// for give in {"enc:v1:k1:MARKERSECRET!", "enc:v9:MARKERSECRET", "MARKERSECRET",
//              a Seal of "MARKERSECRET" opened with purpose "other", a Seal of it opened by ring "k1:"+B.text}:
// err != nil; neither err.Error() nor the slog JSON line of slog.Any("err", err) contains "MARKERSECRET"

func TestIsSealed(t *testing.T)
// table: "enc:v1:k1:AAAA" true; "enc:" true; "enc:garbage" true; "" false; "plain" false;
//        "ENC:v1:k1:AAAA" false; " enc:v1:k1:AAAA" false

func TestKeyring_Concurrent_SealOpen(t *testing.T)
// one ring; 50 goroutines each Seal(fmt.Sprint(i), purpose) then Open it; every Open returns
// fmt.Sprint(i) with nil error (collect failures through a channel or t.Error)
```

- [ ] **Step 2: Run and see them fail**

Run: `cd tests/units/encryption && go test -race ./...`
Expected: FAIL (undefined `Keyring.Seal`, `Keyring.Open`, `encryption.IsSealed`).

- [ ] **Step 3: Implement `Seal`, `Open`, `IsSealed` in `encryption/keyring.go`**

`Seal`: header `"enc:v1:" + r.active + ":"`; `r.aeads[r.active].Seal(nil, nil, []byte(plaintext), []byte(header+purpose))`; return header + `base64.RawURLEncoding` of it. `IsSealed`: `strings.HasPrefix(s, "enc:")`. `Open` checks in the spec's order: no `enc:` prefix → `not sealed`; then no `v1:` → `unknown version`; then the key ID up to the next `:` (none, or `!validKeyID`) → `invalid key ID`; `RawURLEncoding.DecodeString` fails → `not base64`; fewer than 28 bytes → `too short` (all `fault.New(ErrMalformed, "purpose", purpose, "reason", r)`); ID not in `aeads` → `fault.New(ErrUnknownKey, "keyID", id, "purpose", purpose)`; AEAD `Open` fails → `fault.New(ErrOpen, "keyID", id, "purpose", purpose)` and `""`.

- [ ] **Step 4: Run and see them pass**

Run: `cd tests/units/encryption && go test -race -count=1 ./...`
Expected: PASS.

- [ ] **Step 5: `just check` passes; commit**

```bash
git add encryption tests/units/encryption
git commit -m "feat(encryption): seal and open, versioned and bound to a purpose"
```

---

### Task 3: Blind index and examples

**Files:**
- Create: `encryption/index.go`
- Create: `tests/units/encryption/index_test.go`, `tests/units/encryption/example_test.go`
- Modify: `tests/units/encryption/format_test.go`

**Interfaces:**
- Consumes: `parseKey`, `ErrInvalidKey` (Task 1); `Keyring`, `Seal`, `Open`, `IsSealed` (Tasks 1–2); test keys and helpers (Task 1 tests).
- Produces: `type Index struct` (unexported `key *[32]byte`, behind a pointer so a struct holding an `Index` value prints an address); `func NewIndex(key string) (*Index, error)`; `func (x *Index) Of(value, purpose string) string`; `func (x *Index) Matches(index, value, purpose string) bool`; `func (x Index) Format(f fmt.State, verb rune)`.

- [ ] **Step 1: Write the failing tests**

`index_test.go` (starts with the `indexOf` helper of Global Constraints):

```go
func TestNewIndex_Invalid(t *testing.T)
// table giveKey / wantError, each fault.Is(err, ErrInvalidKey):
//   "" → "90901 Invalid encryption key reason=empty"
//   "not*base64" → "... reason=not base64"
//   base64.StdEncoding.EncodeToString(make([]byte, 16)) → "... reason=not 32 bytes"
//   "k1:"+A.text → "... reason=not base64"   (an index key has no ID)

func TestIndex_Of_HandBuiltV1(t *testing.T)
// m := hmac.New(sha256.New, A.raw); m.Write(binary.BigEndian.AppendUint32(nil, uint32(len("users.phone"))));
// m.Write([]byte("users.phone")); m.Write([]byte("18095550100"))
// indexOf(A.text).Of("18095550100", "users.phone") == base64.RawURLEncoding.EncodeToString(m.Sum(nil)); its len == 43

func TestIndex_Of_SameInput_SameIndex(t *testing.T)
// x.Of(v, p) twice equal; indexOf(A.text) and a second indexOf(A.text) give equal Of(v, p)

func TestIndex_Of_Distinguishes(t *testing.T)
// each pair gives different indexes:
//   ("18095550100","users.phone") vs ("18095550100","clients.phone")
//   ("ab","c") vs ("b","ca")          (the length prefix)
//   ("a","") vs ("","a")
//   same args under indexOf(A.text) vs indexOf(B.text)

func TestIndex_Matches(t *testing.T)
// idx := x.Of("18095550100", "users.phone"); table giveIndex/giveValue/givePurpose/want:
//   idx / "18095550100" / "users.phone" / true
//   idx / "18095550101" / "users.phone" / false
//   idx / "18095550100" / "clients.phone" / false
//   indexOf(B.text).Of("18095550100","users.phone") / "18095550100" / "users.phone" / false
//   "" / "18095550100" / "users.phone" / false
//   idx[:42] / "18095550100" / "users.phone" / false

func TestIndex_Concurrent_Of(t *testing.T)
// one Index; 50 goroutines each compare x.Of(fmt.Sprint(i%5), "p") with a value computed before
// starting; all equal
```

Add to `format_test.go`:

```go
func TestIndex_Format_NeverShowsKey(t *testing.T)
// x := indexOf(t, A.text); for each verb of TestKeyring_Format_NeverShowsKey: fmt.Sprintf(verb, x) and
// fmt.Sprintf(verb, *x) == "encryption.Index{}"; fmt.Sprintf("%+v"/"%d", struct{ x encryption.Index }{*x})
// and slog text/JSON lines of slog.Any("index", x) contain neither A.text, hex.EncodeToString(A.raw)
// nor fmt.Sprint(A.raw)[1:20]
```

`example_test.go`, runnable with `// Output:` (keys from `testKey`, same package):
`Example` (seal `id` for `users.national_id`, print `encryption.IsSealed(sealed)` and the opened text: `true` / `001-1234567-8`), `Example_rotation` (seal with `k1:A`, open with `k2:B,k1:A`, print the opened text and whether a new seal starts with `enc:v1:k2:`: `001-1234567-8` / `true`), `Example_index` (print `x.Of(v, p) == x.Of(v, p)` and `x.Matches(x.Of(v, p), v, p)`: `true` / `true`).

- [ ] **Step 2: Run and see them fail**

Run: `cd tests/units/encryption && go test -race ./...`
Expected: FAIL (undefined `encryption.NewIndex`, ...).

- [ ] **Step 3: Implement `encryption/index.go`**

`NewIndex`: `parseKey` (its reason → `fault.New(ErrInvalidKey, "reason", reason)`), key copied into a new `[32]byte`. `Of`: a fresh `hmac.New(sha256.New, x.key[:])` per call, writes `binary.BigEndian.AppendUint32(nil, uint32(len(purpose)))`, the purpose, the value; returns `base64.RawURLEncoding` of the sum. `Matches`: `subtle.ConstantTimeCompare([]byte(x.Of(value, purpose)), []byte(index)) == 1`. `Format` writes `encryption.Index{}` for every verb.

- [ ] **Step 4: Run and see them pass**

Run: `cd tests/units/encryption && go test -race -count=1 ./...`
Expected: PASS, examples included.

- [ ] **Step 5: `just check` passes; commit**

```bash
git add encryption tests/units/encryption
git commit -m "feat(encryption): blind indexes; runnable examples"
```
