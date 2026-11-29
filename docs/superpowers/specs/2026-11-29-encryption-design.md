# encryption: design

Status: approved by the founder, 2026-11-29. Sealed values are written by a `g3 seal` command in G3deon's tools repository, not by `pkgs` (founder).

## Intent

Personal data that identifies a person beyond name and email (national ID, phone, birth date) is
sealed at rest, and a repository finds a row by such a value without opening every row. G3deon's
guide (`g3deon-architecture`, `references/persistence.md`, personal data) fixes the shape:
`<field>_sealed` columns, a blind index `<field>_index` for uniqueness, only the repository seals and
opens. `encryption` gives it the two primitives: an AES-256-GCM **seal** (authenticated, random nonce,
a versioned text format naming its key so keys rotate) and an HMAC-SHA256 **blind index** (equal
values give equal indexes, nothing else is learned). `config`, built next, uses the same seal to open
secrets written sealed in a stage's YAML file. Written from scratch on the standard library
(`CLAUDE.md`).

**Goals:** one way to seal and open a value and to index it for equality; keys that rotate without
downtime and without rewriting old rows first; a sealed value that cannot be moved to another column
or setting and still open; nothing in an error, a log line or a `%v` that shows a key or a plaintext.
**Non-goals:** where keys live and how they reach the process (the program's configuration, as every
secret; `config`'s own variable is `config`'s design); a tool that seals values for YAML files
(question 1); normalizing values before indexing (the domain decides that `+1 809-555-0100` and
`18095550100` are the same phone).
**Anti-goals:** a key or plaintext in a fault, a log line or formatted output; a nonce chosen by the
caller; two ways to seal; a dependency outside the standard library and `fault`.

### Out of scope

- **KMS and envelope encryption** (AWS KMS, GCP KMS, Vault transit; a data key per record wrapped by a
  master key). A project that needs them gets a design of its own; nothing here precludes a future
  `encryption/kms` module that yields a `Keyring`.
- **Keys derived from passwords** (scrypt, Argon2, PBKDF2). Keys are 32 random bytes, generated
  outside the program (`openssl rand -base64 32`), never typed by a person.
- Searching beyond equality (prefix, range, fuzzy), deterministic encryption, tokenization.
- Files and streams (a value is a string held in memory), and clearing plaintext from memory (Go
  strings cannot be wiped, and the plaintext came from a request that already held it).
- A key-generation helper or command: `openssl` does it, and the package stays a library.
- Hiding a value's length: a sealed text is as long as its plaintext plus 28 bytes, before base64
  (no padding). A column whose lengths tell values apart pads them in the domain.
- A benchmark: the standard library is the only candidate (package table), so there is none.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| A `Keyring` of AES-256-GCM keys by ID (the first seals, all open) with a sealed **text** that names its key and binds a purpose; a separate `Index` with its own HMAC key | Rotation is adding a key; the text fits a TEXT column, an env value and an unquoted YAML scalar; two key settings instead of one | **Recommended** |
| One key, no ID in the sealed value | Smallest API; rotating means re-sealing every row while no reader can open both, so downtime or a dual-key code path written by each project | Rejected: rotation is a goal |
| Deterministic encryption (AES-SIV) so the sealed value is its own index | One column instead of two; not in the standard library, and every row leaks equality with every other row under every key, and the index changes when the key rotates | Rejected: the guide names a blind index; a dependency for less safety |

## The API

Module `go.g3deon.com/pkgs/encryption`; standard library and `go.g3deon.com/pkgs/fault`.

```go
// Keyring seals with its active key and opens with any of its keys. Safe for concurrent use.
type Keyring struct{ /* unexported: active key ID, AEAD per key ID */ }

// NewKeyring parses "<id>:<base64 key>[,<id>:<base64 key>...]"; the first entry is the active key.
func NewKeyring(keys string) (*Keyring, error)

func (r *Keyring) Seal(plaintext, purpose string) string
func (r *Keyring) Open(sealed, purpose string) (string, error)

// IsSealed reports whether s is meant to be a sealed value (starts with "enc:"); it does not check it.
func IsSealed(s string) bool

// Index computes blind indexes with one HMAC key. Safe for concurrent use.
type Index struct{ /* unexported: the key */ }

// NewIndex parses "<base64 key>".
func NewIndex(key string) (*Index, error)

func (x *Index) Of(value, purpose string) string
func (x *Index) Matches(index, value, purpose string) bool   // constant time

// Both types implement fmt.Formatter (value receiver) so no verb prints a key.
func (r Keyring) Format(f fmt.State, verb rune)   // encryption.Keyring{active: k2, keys: [k2 k1]}
func (x Index) Format(f fmt.State, verb rune)     // encryption.Index{}
```

### Keys

- A key is **32 bytes** (AES-256; HMAC-SHA256 with a key the size of its output), written in
  standard base64 with padding: 44 characters, what `openssl rand -base64 32` prints. Anything that
  does not decode, or decodes to another length, is `ErrInvalidKey`.
- A **key ID** is 1 to 16 lowercase letters or digits (`k1`, `k202611`). It is not secret: it is in
  every sealed value so an operator and a query can see which key sealed it. The restricted alphabet
  keeps it free of `:` and safe in every place the sealed text goes.
- `NewKeyring`: entries separated by `,`; surrounding spaces of each entry are ignored; an empty text,
  an empty entry, an entry without `:`, an invalid ID, a repeated ID or an invalid key is
  `ErrInvalidKey` with `entry` (its 1-based position) and a fixed `reason` (`empty`, `no key ID`,
  `invalid key ID`, `repeated key ID`, `not base64`, `not 32 bytes`). Never the entry's text: a
  key pasted in the wrong place must not land in a log.
- `NewIndex`: the same key rules, no ID (an index key does not rotate by ID, below);
  `ErrInvalidKey` with `reason` only.
- The keyring's keys and the index key must be different keys; the package cannot check it across two
  constructors, so the doc says it.

### Sealed text (format `v1`)

```text
enc:v1:<keyID>:<base64url, no padding, of nonce(12) ‖ ciphertext ‖ tag(16)>
enc:v1:k2:3q2-7wAAAAAAAAAA...
```

- Algorithm: AES-256-GCM through `cipher.NewGCMWithRandomNonce` (Go 1.24+): it draws a fresh 96-bit
  nonce from `crypto/rand` for every `Seal`, prepends it and strips it in `Open`, so the package never
  handles or chooses a nonce. The tag is GCM's full 16 bytes.
- **Additional data** (authenticated, not stored): the header followed by the purpose,
  `"enc:v1:" + keyID + ":" + purpose`. Injective because a key ID cannot contain `:` and the purpose
  is last. It binds the version, the key ID and the purpose, so a value opens only where it was
  sealed for.
- **Purpose** names where the value lives: `users.national_id` for a column, a setting's path for
  `config`. It may carry a row ID (`users.national_id:42`) to stop a value being copied between rows,
  when the ID is known before the insert (Snowflakes are). It is not secret and never carries personal
  data, since faults carry it as context. Any string, including empty, is accepted.
- The text uses only `a-z 0-9 : - _ A-Z`: one line, no quoting in YAML (a plain scalar may hold `:`
  not followed by a space), no escaping in an env value or a TEXT column.
- `Seal` cannot fail (`crypto/rand` never returns an error; GCM's limit of 64 GiB per value is beyond
  any column), so it returns only the string. The same plaintext sealed twice gives two different
  texts.
- `Open` steps, each failure a fault with no cause attached (a standard library error is never
  wrapped, so no parse error can echo the input):
  1. not `enc:` + `v1:` + valid key ID + `:` → `ErrMalformed` (`reason`: `not sealed`,
     `unknown version`, `invalid key ID`);
  2. the rest not base64url, or shorter than 28 bytes → `ErrMalformed` (`not base64`, `too short`);
  3. key ID not in the keyring → `ErrUnknownKey` (`keyID`, `purpose`);
  4. GCM refuses it (another key with that ID, a changed byte, another purpose) → `ErrOpen`
     (`keyID`, `purpose`).
  Every fault carries `purpose` and, from step 3, `keyID`; never the sealed text or any part of the
  plaintext.

### Blind index (format `v1`)

```text
index = base64url, no padding, of HMAC-SHA256(indexKey, be32(len(purpose)) ‖ purpose ‖ value)   // 43 characters
```

- The length prefix makes `(purpose, value)` injective with any bytes in either. The purpose keeps
  the same phone in two columns from giving the same index, so two tables cannot be joined on it.
- The full 32-byte MAC is kept: the guide puts a unique index on `<field>_index`, so a truncated MAC
  would turn a rare collision into a false "already exists".
- The index hashes the bytes it is given. Normalizing (trim, case, phone format) is the domain's job,
  before both the index and the seal.
- `Matches` recomputes `Of(value, purpose)` and compares with `crypto/subtle.ConstantTimeCompare`.
- `Of` builds a fresh `hmac.New` per call (an HMAC's state is not safe for concurrent use).

### What `config` calls

`encryption` never reads the environment: it is built before `autoenv` and `config`. `config` reads
its keyring text from the variable its own design names, then, for every string it loads from a stage
file:

```go
ring, err := encryption.NewKeyring(keysText) // keysText: the variable config's design names
                                             // err: fault 90901 ErrInvalidKey → startup stops
if encryption.IsSealed(value) {
	plain, err := ring.Open(value, purpose)   // purpose: config's design fixes it (below)
	// err: 90902 ErrMalformed, 90903 ErrUnknownKey, 90904 ErrOpen → startup stops, naming the key path
}
```

- `IsSealed` is a prefix check on purpose: a value that starts with `enc:` and is broken must stop
  startup through `Open`, never pass through as plaintext. A plain setting cannot start with `enc:`.
- The purpose is `config`'s to fix, and whatever seals values for YAML (question 1) must use the same
  bytes. The recommendation: the setting's dotted YAML path (`database.url`), so a sealed secret moved
  to another key (one an attacker can read back, such as a URL that is logged) does not open there.
- `config` keeps the keyring only while loading; the opened values live in the program's config
  struct like any secret from the environment.

### Rotation

- **Seal keys, by ID.** Rolling out a new key `k2` over several instances:
  1. `k1:<old>,k2:<new>`: every instance can open `k2`, all still seal with `k1`;
  2. once every instance runs step 1, `k2:<new>,k1:<old>`: new seals use `k2`, old values open with
     `k1`;
  3. optionally re-seal old rows (the program's job: `Open`, then `Seal`); rows still on `k1` are
     found with `WHERE national_id_sealed LIKE 'enc:v1:k1:%'`;
  4. when none is left, drop `k1`.
  Skipping step 1 makes an instance still on `k1` alone fail `ErrUnknownKey` on the new rows.
- **Limit per key.** With random 96-bit nonces a key must seal fewer than 2^32 values (the standard
  library's own warning). Rotate the active key well before that (yearly, or every few hundred million
  seals); the package does not count, since a count in one process means nothing across instances.
- **Index key: no rotation by ID.** An index with a key ID would give one value two indexes, and the
  unique index on `<field>_index` would no longer stop a duplicate. Changing an index key is a
  backfill: a new column (or a migration) recomputed from the opened values, then a switch. The
  index key is as secret as the seal keys: with it and the index column, an attacker can try every
  phone, national ID or birth date offline (their value spaces are small) and recover the values, so
  a leaked index key means that backfill at once.

### Comparisons in constant time

- GCM's tag is checked in constant time inside the standard library.
- `Index.Matches` is the one comparison the package makes, through `crypto/subtle`.
- Lookups by index in SQL (`WHERE national_id_index = ?`) compare keyed hashes, which leak nothing an
  attacker can use; key IDs are public and compared normally.

### Printing and logging

`Keyring` and `Index` implement `fmt.Formatter` on the value, so every verb (`%v`, `%+v`, `%#v`, `%s`,
`%d`, `%x`, `%q`) on the value or the pointer prints only `encryption.Keyring{active: k2, keys: [k2 k1]}`
or `encryption.Index{}`; `slog`'s text handler goes through it, the JSON handler sees no exported field
(`{}`). `fmt` cannot call a method on a value it reaches through an unexported struct field, so
neither type holds key bytes directly: the keyring's keys live inside the GCM values (pointers) and the
index's key behind a pointer, and such a struct prints an address. Plaintexts are never in a fault;
purposes and key IDs are.

## Fault codes

Module `909`.

| Code | Var | Kind | Message | Context |
|---|---|---|---|---|
| `90901` | `ErrInvalidKey` | `InvalidArgument` | Invalid encryption key | `entry` (keyring only), `reason` |
| `90902` | `ErrMalformed` | `Internal` | The sealed value is malformed | `purpose`, `reason` |
| `90903` | `ErrUnknownKey` | `Internal` | The sealed value names an unknown key | `keyID`, `purpose` |
| `90904` | `ErrOpen` | `Internal` | Cannot open the sealed value | `keyID`, `purpose` |

`ErrInvalidKey` comes from a constructor at startup (as `logger`'s invalid settings are
`InvalidArgument`). The three others can happen inside a request (a damaged row), so they are
failures: through `httpserver` a client sees `12 Internal server error` and nothing else.

## Files

```text
encryption/go.mod            module go.g3deon.com/pkgs/encryption, go 1.26.0;
                             require go.g3deon.com/pkgs/fault v0.0.0, replace => ../fault
encryption/doc.go            the package's doc comment: what to seal, the two keys, generating one
encryption/faults.go         the four codes (module 909)
encryption/key.go            parsing one base64 key and a key ID (shared by both constructors)
encryption/keyring.go        Keyring, NewKeyring, Seal, Open, IsSealed, Format
encryption/index.go          Index, NewIndex, Of, Matches, Format
tests/units/encryption/      its own module (package encryption_test): keyring_test.go,
                             seal_test.go, index_test.go, format_test.go, example_test.go,
                             keys_test.go (the test keys and constructor helpers)
docs/ERRORS.md               the 909 section and its four codes
```

No `fxencryption` or `otelencryption`: Atta uses neither, and there is nothing to wire or trace.

## Calls made by the lead engineer

- Text in, text out (`string` plaintexts and sealed values): every caller holds strings (columns,
  settings); `[]byte` would only add conversions.
- The sealed format `enc:v1:<keyID>:<base64url>`, the `enc:` prefix as the "is sealed" mark, and
  additional data = header + purpose.
- A required `purpose` argument on `Seal`, `Open`, `Of` and `Matches`, any string; recommended
  `<table>.<column>` and, for `config`, the YAML path.
- `cipher.NewGCMWithRandomNonce` instead of drawing nonces ourselves.
- Keys as standard padded base64 (what `openssl` prints); key IDs `[a-z0-9]{1,16}`; the keyring as one
  text, first entry active.
- One index key with no ID; changing it is a backfill. Full 32-byte MAC, base64url, length-prefixed
  purpose.
- `Index.Matches` exported, the package's one comparison, so a program comparing an index in memory
  never uses `==`.
- Errors: four codes, `ErrInvalidKey` as `InvalidArgument`, the rest `Internal`; faults made with
  `fault.New` and fixed reasons, never wrapping a standard library error.
- `fmt.Formatter` on both types; no `LogValue` (the JSON handler already prints `{}`).
- No `Config` struct (unlike `logger`): a program may hold two keyrings (personal data and `config`'s
  secrets) under names of its own, so the variable names belong to the program's config section.
- No key generator, no re-sealing helper, no seal counter.

## Questions for the founder

1. **Who writes sealed values into YAML files?** A person needs a tool that runs `Seal` with the
   stage's key and the right purpose. `pkgs` keeps no `cmd/` in a package's folder, so it is either a
   `g3 seal` command in G3deon's CLI (`tools/cmd/g3`; recommended), or a program in `config`'s
   design. Its answer is also where the purpose rule for `config` must be written once.

## Concerns

- **For `config`'s design:** the guide says a secret has an `env` tag and no `yaml` tag (only the
  environment gives it), while `CLAUDE.md` says `config` opens sealed secrets in YAML. Both can hold
  (a sealed value in YAML is safe to commit), but the guide's rule changes with it; it does not change
  this package.
