# password: design

Status: approved by the founder, 2026-11-30, in conversation: its own module, Argon2id, configurable,
the light profile by default, a cap on simultaneous hashes, and a `Config` that `config` parses. The
calls marked "lead engineer" are the lead engineer's.

## Intent

Passwords are stored as a slow, salted, memory-hard hash, so a stolen database is expensive to
attack. `password` gives that hash and its check to any G3deon program, as Argon2id (the winner of the
Password Hashing Competition, RFC 9106, first in OWASP's list), on `golang.org/x/crypto/argon2`. Its
settings are a struct with `env`, `yaml` and `default` tags, so `config` fills it with the rest of a
program's configuration and nothing is written twice.

**Goals:** `password.New(cfg.Password)` returns a `*Hasher` that hashes and verifies; the stored text
is the standard PHC string, so another tool can read it; a program can raise the cost later and find
which stored hashes are weaker than the current cost; at most `MaxConcurrent` hashes run at once, so a
burst of logins on hashes made with the current settings has a memory ceiling. (`Verify` follows the
parameters stored in a hash, up to the ranges below, so a stored hash of larger cost uses what it
asks for: whether `Verify` needs a tighter ceiling is open, for the founder.)
**Non-goals:** password rules (length, strength, breached lists: the domain's); Unicode
normalization (the caller normalizes, NFKC if it wants); a pepper (a program that wants one seals the
hash with `encryption`); verifying hashes of other algorithms (`bcrypt`, `scrypt`): a migration is a
later request; rate limiting login attempts (the edge's).
**Anti-goals:** a hash that quotes the password or itself in an error or a log; a comparison that
leaves early; a stored hash that can make the process allocate without bound; a global hasher.

## Approaches

| Approach | Cost per hash | Outcome |
|---|---|---|
| Argon2id, RFC 9106's second profile (64 MiB, t=3, p=4) | 64 MiB, tens of ms | Rejected as the default: a burst of logins multiplies the memory; kept as something `Config` can ask for |
| Argon2id, RFC 9106's first profile (2 GiB, t=1, p=4) | 2 GiB, seconds | Rejected: a normal server cannot afford it, and a few simultaneous logins would exhaust it |
| `bcrypt` | about 4 KiB, CPU only | Rejected: GPUs and ASICs accelerate it well, and it cuts passwords at 72 bytes. It stays possible as a migration source later |
| **Argon2id, OWASP's minimum profile (19 MiB, t=2, p=1) and at most 4 hashes at once** | 19 MiB each, 76 MiB at most for hashes made with these settings | **Chosen** (founder): low consumption, and stronger than `bcrypt` against specialized hardware |

Where it lives: its own module, `go.g3deon.com/pkgs/password`, not inside `encryption`. `encryption`
needs only the standard library, and `golang.org/x/crypto` would reach every program that only seals
data. (Founder's decision, after the lead engineer's proposal.)

## The API

Module `go.g3deon.com/pkgs/password`; `golang.org/x/crypto/argon2` and `go.g3deon.com/pkgs/fault`.

```go
// Config is the hasher's section of a program's configuration; config fills it. A field left zero
// takes the default in its tag when the struct is built by hand and passed to New.
type Config struct {
	Memory        uint32 `env:"PASSWORD_MEMORY_KIB"     yaml:"memoryKiB"     default:"19456"`
	Iterations    uint32 `env:"PASSWORD_ITERATIONS"     yaml:"iterations"    default:"2"`
	Threads       uint8  `env:"PASSWORD_THREADS"        yaml:"threads"       default:"1"`
	MaxConcurrent int    `env:"PASSWORD_MAX_CONCURRENT" yaml:"maxConcurrent" default:"4"`
}

func New(cfg Config) (*Hasher, error)

// Hash returns the PHC string of the password with a fresh random salt:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>  (standard base64, no padding).
func (h *Hasher) Hash(ctx context.Context, password string) (string, error)

// Verify is nil when the password made that hash, ErrMismatch when it did not.
func (h *Hasher) Verify(ctx context.Context, password, encoded string) error

// NeedsRehash is true when a hash parses and any of its memory, iterations or threads is lower than
// the hasher's: the program rehashes after a successful Verify, when it has the password.
func (h *Hasher) NeedsRehash(encoded string) bool
```

**Rules**
- `New` fills the zero fields with the defaults above, then refuses a setting out of range:
  `Threads` 1 to 255; `Iterations` 1 to 64; `Memory` from 8 × `Threads` KiB to 4 GiB (4194304 KiB);
  `MaxConcurrent` 1 to 1024. A negative `MaxConcurrent` is refused. The fault names the setting and
  the reason, never the value.
- Salt is 16 random bytes and the key 32 bytes; neither is configurable.
- A password over 1024 bytes is refused (`ErrPasswordTooLong`) before it takes a slot, so a client
  cannot make the process hash megabytes. The empty password is hashed like any other; refusing it is
  the domain's rule.
- At most `MaxConcurrent` hashes run at once in one `Hasher`, `Hash` and `Verify` together; the others
  wait their turn. A context that ends while waiting returns `ErrCanceled` or `ErrTimeout`, and
  nothing was hashed.
- `Verify` reads its parameters from the stored hash, so hashes made with older settings still work.
  It accepts only `$argon2id$`, version 19, the three parameters in the order `m,t,p`, and base64
  without padding, with the same ranges as `New` and a key of 16 to 64 bytes and a salt of 8 to 64
  bytes. Anything else is `ErrInvalidHash` with a `reason`; the text of the hash is never in the
  error. The key is compared in constant time.
- A `Hasher` is safe for concurrent use; its settings do not change after `New`.

**Faults** (module 906, in `docs/ERRORS.md`)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `90601` | `ErrInvalidConfig` | `InvalidArgument` | Invalid password hashing setting | `setting`, `reason` |
| `90602` | `ErrPasswordTooLong` | `InvalidArgument` | The password is too long | `maxBytes` |
| `90603` | `ErrMismatch` | `Unauthenticated` | The password does not match | |
| `90604` | `ErrInvalidHash` | `Internal` | The stored password hash is invalid | `reason` |
| `90605` | `ErrCanceled` | `Canceled` | Password hashing was canceled | wraps the context's error |
| `90606` | `ErrTimeout` | `DeadlineExceeded` | Password hashing timed out | wraps the context's error |

`90602` and `90603` can come from a client and reach it as they are; the rest are the program's.

## Tests

Under `tests/units/password` (its own module, standard `testing`): a known-answer check of the hash
format and of the key against an independent computation with `argon2.IDKey` (and the reference
vector of the Argon2 project if the builder can verify it against its source); round trips; the
salt differing between two hashes of one password; every malformed stored hash refused with
`ErrInvalidHash` and no text of it in the error; every `Config` boundary; the cap (no more than
`MaxConcurrent` running, observed through a hasher of `MaxConcurrent: 1` and contexts that end while
waiting); `NeedsRehash` for each parameter; concurrency under `-race`; `Example` functions, copied
into `doc.go`. A blind round follows, as for every package (`CLAUDE.md`). No benchmark: there is one
candidate.

## Left to the builder

File names and the internal split; the exact `reason` words (a small closed set, documented);
whether the PHC parser is a function or a small type; the semaphore (a buffered channel is enough).
Every other point above is decided.
