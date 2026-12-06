# objectstore: design

Status: proposed by the designer, 2026-12-01; built on the defaults. Every point below was ruled by
the lead engineer on the founder's delegation, 2026-12-06: each stands on the default shown (item 1, `s3` not checking `a` against
`a/b`, stays documented: an S3 bucket allows both and checking would cost a `List` per `Put`).

## Open for the founder

Each line is a real choice; the build follows the default until the founder rules otherwise.

1. **Keys that are a parent and a child (`a` and `a/b`).** Default: `memory` and `local` refuse the
   second one (`ErrKeyConflict`); `s3` does not check (one more request per `Put`, and racy). AWS S3
   keeps both; MinIO keeps both but its listing hides `a/b` while `a` exists (probed, below). The
   package doc tells programs never to rely on it.
2. **Keys in error pairs.** Default: a valid key appears in pairs (`key`) because debugging needs it,
   so the package doc rules that a key never holds personal data (an email, a name, a user's file
   name): use IDs. A key that fails validation never appears.
3. **`local`'s file format.** Default: one file per object, a 512-byte header (ETag, content type),
   then the bytes, named by an escaped form of each key segment (below). The files are not raw
   copies, so a static server cannot serve the directory. Alternative: raw files plus a sidecar file
   per object, which loses atomic replacement of content and metadata together.
4. **Left out of v1, each addable later without breaking the interface:** copy (server-side), byte
   ranges on `Get`, presigned URLs (an `s3`-only method later, never in `Store`), conditional create
   (`If-None-Match: *`), user metadata and `Cache-Control`/`Content-Disposition`, delimiter
   ("folder") listing, listing from a key (`StartAfter`), a size cap per `Put` (callers wrap their
   reader, e.g. `http.MaxBytesReader`). Default: none in v1.
5. **S3 credentials.** Default: static keys only (`AccessKeyID`, `SecretAccessKey`). IAM roles
   (EC2/ECS/EKS) need `aws-sdk-go-v2/config` and its ~8 modules (or minio-go's IAM provider); not in v1.
6. **Plain `http://` endpoints.** Default: accepted (MinIO inside a private network); `s3` cannot know
   the stage. Alternative: accept `http://` only for a loopback host.
7. **Interrupted uploads.** An unknown-length `Put` of more than one part is a multipart upload (a body
   that ends within `PartSizeMiB` is one plain `PUT`, below); a crash or a canceled
   context may leave an incomplete upload on the server, which AWS bills for. Default: the `s3` doc
   asks for a bucket lifecycle rule (`AbortIncompleteMultipartUpload`, 1 day); the driver aborts
   with a fresh context when it can (minio-go gives the abort one minute of its own, so a canceled `Put` against a hung store can return up to a minute after its deadline).
8. **Memory per `Put` on `s3`.** Default `PartSizeMiB` 8 and `Concurrency` 2: parts of 8 MiB, two
   in flight, objects of unknown length up to 78 GiB (10 000 parts). The peak live heap per upload is
   measured by the benchmark (Results, "Shipped path, re-measured": 16.4 MiB for a 64 MiB body, sampled
   after a collection), not assumed. For a moment after the first part is copied into the upload's
   buffers it is still in memory with them, so a large `Put` holds up to `Concurrency`+1 parts (24 MiB
   with the defaults; sampled without a collection: 24.0 MiB) and `Concurrency` parts after it.
   `PartSizeMiB` x `Concurrency` is at most 256 MiB (below). Larger objects need a larger part size.
9. **`memory` has no size limit.** Default: none; it is for tests and single-process programs.
10. **MinIO for tests.** The official MinIO images are no longer published on Docker Hub or quay.io
    (pulls are denied). Default: Chainguard's image pinned by digest,
    `cgr.dev/chainguard/minio@sha256:fdbc0d5b977a24ad86a8525f49c6bec64fe869742f92b9009957e67f80729ae4`
    (MinIO RELEASE.2026-11-23, amd64 + arm64).
11. **What `s3` is tested against.** Only MinIO (no AWS or R2 credentials here). Default: the doc
    names AWS S3 and Cloudflare R2 as untested targets, never as supported ones.
12. **Setting names.** Default: `OBJECTSTORE_S3_*` and `OBJECTSTORE_LOCAL_ROOT`. A program with two
    buckets cannot load two `s3.Config` sections from the environment (the tags are fixed), as with
    every `pkgs` `Config`.
13. **The units module layout** (a deviation from "each its own module"). Default: one module,
    `tests/units/objectstore`, with three packages (`.`, `local/`, `s3/`): `just progress` reads
    `tests/units/*/` one level deep, so nested modules would never be drawn, and this gives three boxes
    named `objectstore`, `objectstore/local` and `objectstore/s3`.
14. **The S3 library.** The AWS SDK scored faster (median ratio 0.757 over 3 noisy runs) but failed
    the memory gate by 8 MiB; default minio-go, by the rule; the founder may overrule. (The gate: peak
    40.1 MiB against 32 MiB; transfermanager v0.6.0 reads the first chunk unpooled up to its 16 MiB
    threshold, plus `Concurrency`+1 pooled parts.)
15. **`local` depends on `golang.org/x/sys/unix`** (`Unlinkat`, `Openat`: `os.Root` has no rmdir-only
    removal and no open that refuses a final link). Linux and macOS only, which the doc already states.
16. **A foreign object in an S3 bucket.** Another writer may put a key `ValidateKey` refuses (the AWS
    console's "Create folder" writes a zero-byte `dir/`; MinIO takes it). Default (final review,
    2026-12-01): `s3`'s `List` skips such an object, as `local` skips a file no key escapes to, so every
    key `List` yields is one `Get`, `Stat` and `Delete` accept and a program that deletes what it lists
    never fails on a marker; the objects stay in the bucket and the doc says so. Alternative: yield
    them and loosen `s3`'s key rule for reading, which would make `s3` accept keys `memory` and
    `local` refuse.
17. **`Secret` is a struct, not a string type.** Default (final review, 2026-12-01): `type Secret
    struct{ v *string }`, built with `NewSecret`, read with `Reveal`, filled by `config` through
    `UnmarshalText`. A `string` type with `String`/`Format` prints its text when its `Config` sits in
    an unexported field of a program's struct (`type server struct{ cfg Config }`: fmt cannot call a
    method there, and slog's text handler formats such a struct with `%+v`); a pointer inside prints
    as an address. The price: `config`'s sealed-text check cannot see into a type that reads itself
    from text (it is opaque to it, by `config/secrets.go`), so `Secret.UnmarshalText` refuses a text
    holding `enc:` itself, as `config` refuses one in a string field; and a `Config` literal uses
    `s3.NewSecret("...")`. Alternative: keep the `string` type and document that a `Config` must not
    sit in an unexported field that is printed.
18. **`Open`'s context.** `s3.Open` takes a context (it makes a request), `local.Open` does not (its
    I/O is local and short), and `memory` has no `Close`; so do `Close`'s after-effects differ (`local`:
    later calls fail with `Closed`; `s3`: later calls still work). A program that picks a driver by
    stage writes one branch per driver. Default: as built, each driver's `Open` is what its I/O
    needs. Alternative: `local.Open(ctx, cfg, logger)` with the context unused, uniform with
    `database/sqlite.Open`.
19. **What `s3` retries.** minio-go retries a fixed list of S3 codes (`RequestError`, `RequestTimeout`,
    `Throttling`, `ThrottlingException`, `RequestLimitExceeded`, `RequestThrottled`, `InternalError`,
    `ExpiredToken`, `ExpiredTokenException`, `SlowDown`, `SlowDownWrite`, `SlowDownRead`) and statuses
    (408, 429, 499, 5xx, 520), 3 attempts in all, backoff capped at 1 s; the library offers no hook
    to change the list. The design first said only 5xx, `SlowDown`, `RequestTimeout` and connection
    failures; a blind test found `ExpiredToken` tried 3 times (it ends as `ErrAccessDenied`, and with the
    static keys this driver uses it cannot come back). Default (the blind round, 2026-12-01): accept
    minio-go's rule and document it exactly (`s3/doc.go` "Retries"); the blind test's `ExpiredToken`
    case was edited to expect 3 tries accordingly. Alternative: wrap our own retry (`MaxRetries` 1 in
    minio-go, a loop in the driver over the original list), which costs code the library already has
    and a second place where a retry can be wrong.

## Intent

Programs keep files (uploads, exports, generated documents) as **bytes under a key**, and the place
changes with the stage: memory in tests, a directory on a developer's machine or a single server, an
S3-compatible bucket in production. `objectstore` gives them one interface, `Store`, so a repository
or use case depends on the port and never on a library. Written from scratch (`CLAUDE.md`).

**Goals:** one interface for memory, a directory and any S3-compatible store; streaming in both
directions (a `Put` of unknown length, a `Get` that is a reader), never a whole object in memory
outside `memory`; one key rule enforced the same way everywhere; every failure a `914` fault; one
conformance suite every driver passes; a directory store that cannot be made to touch anything
outside its root.
**Non-goals:** the features in "Open for the founder" item 4; bucket administration; versioning;
encryption at rest beyond what the store offers (a program seals with `encryption` first);
Windows for `local`.
**Anti-goals:** a driver library in the core's `go.sum`; a secret in an error, a pair, a log line or
`%v` of a config; a `Get` that returns a reader before it knows the object exists; a reader that sees
half of a replaced object; a path built from a key that escapes the directory.

## Modules

| Module | Contents | Requires |
|---|---|---|
| `go.g3deon.com/pkgs/objectstore` | `Store`, `Info`, `PutOptions`, key and content-type rules, faults (package `objectstore`); `objectstore/memory`; `objectstore/objectstoretest` (the conformance suite) | standard library, `fault` |
| `go.g3deon.com/pkgs/objectstore/local` | a directory on disk | `objectstore`, `fault` |
| `go.g3deon.com/pkgs/objectstore/s3` | any S3-compatible store | `objectstore`, `fault`, the benchmark's winner |

Nothing is shared through an `internal` package: a driver's tag would then depend on the core's
internals across separately tagged modules. What drivers share is exported API that callers can use
too (`ValidateKey`, `ValidatePrefix`, `ValidateContentType`, `DefaultContentType`, the faults); the
few lines each driver needs beyond that (mapping a context's error, counting a body) are written in
each driver.

**Versions.** `fault` is `v0.1.0`: every module requires it at `v0.1.0` with no `replace`.
`objectstore` is untagged while it is built, so `objectstore/local` and `objectstore/s3` require
`go.g3deon.com/pkgs/objectstore v0.0.0` with `replace go.g3deon.com/pkgs/objectstore => ..` (the
precedent of `database/sqlite` before commit `8815085`). Tag order after merge: `objectstore/v0.1.0`;
then in `local` and `s3` the `require` becomes `v0.1.0`, the `replace` is removed and `go mod tidy`
writes the hash; then `objectstore/local/v0.1.0` and `objectstore/s3/v0.1.0`. Test and benchmark
modules keep their `replace` lines. Never `go.work`.

## The API

```go
package objectstore

// DefaultContentType is stored when a Put names none.
const DefaultContentType = "application/octet-stream"

const (
	MaxKeyBytes         = 1024 // S3's limit
	MaxSegmentBytes     = 255  // MinIO's limit, and most file systems'
	MaxContentTypeBytes = 255
)

// Store is bytes under a key. Every implementation is safe for concurrent use.
type Store interface {
	// Put stores body under key, reading it to the end, and replaces what the key held. Readers see
	// the old object or the new one, never part of either. On failure the key holds what it held.
	Put(ctx context.Context, key string, body io.Reader, opts PutOptions) (Info, error)
	// Get returns the object's bytes and its Info. ErrNotFound comes from Get itself, never from the
	// first Read. The caller closes the reader; a second Close returns nil in every driver.
	Get(ctx context.Context, key string) (io.ReadCloser, Info, error)
	// Stat is Get without the bytes.
	Stat(ctx context.Context, key string) (Info, error)
	// Delete removes the object; deleting a key that holds nothing is not an error.
	Delete(ctx context.Context, key string) error
	// List yields every object whose key starts with prefix ("" is every object), in byte order of
	// the keys, at any depth. After an error it yields nothing more. A driver skips objects whose
	// keys its rules refuse.
	List(ctx context.Context, prefix string) iter.Seq2[Info, error]
}

type PutOptions struct {
	ContentType string // "" stores DefaultContentType
}

type Info struct {
	Key         string
	Size        int64     // bytes
	ContentType string    // as given to Put, or DefaultContentType
	ETag        string    // opaque, without quotes
	Modified    time.Time // UTC; when the store finished the Put
}

func ValidateKey(key string) error
func ValidatePrefix(prefix string) error
func ValidateContentType(contentType string) error
```

**Which fields each call fills** (the same in every driver):

| Call | Key | Size | ContentType | ETag | Modified |
|---|---|---|---|---|---|
| `Put` | yes | bytes read | yes | yes | **zero**: S3 does not return it without another request |
| `Get`, `Stat` | yes | yes | yes | yes | yes |
| `List` | yes | yes | **""** | **""** | yes |

`ListObjectsV2` returns no content type; listing without the header of every object keeps `local`'s
`List` a directory walk.

**ETag** is opaque: non-empty, without quotes; it changes when the content changes and may change when
it does not. `s3` returns the store's (an MD5 for a single-part upload, `<md5>-<parts>` for a multipart
one). `memory` and `local` make 16 random bytes in lowercase hex at each `Put` (cheaper than hashing,
and nothing promises a content hash).

**Modified** is UTC; S3 keeps seconds, so a program must not compare it below a second. `s3`'s `Get` and
`Stat` give the whole second of the `Last-Modified` header and its `List` cuts the listing's timestamp
(MinIO's carries milliseconds) to the second too, so one object reports the same `Modified` in every call.

**Iteration.** `List` is `iter.Seq2[Info, error]`, so `for info, err := range store.List(ctx, p)`
pages under the hood (S3 returns 1000 keys a page). An invalid prefix or a context already done
yields one error. Breaking out of the loop stops the listing and frees what it held. Changing the
store while listing is allowed: a key deleted or added during the loop may or may not be yielded,
every key that stays is yielded once.

**Order of checks.** The same in every driver: a call validates its arguments first (the key or
prefix, then the content type) and only then checks the context, so an invalid key with a canceled
context is `ErrInvalidKey`, and a valid one is `ErrCanceled`.

**Context.** A context that ends during a call returns
`ErrCanceled` (`context.Canceled`) or `ErrTimeout` (`context.DeadlineExceeded`), wrapping the
context's error, whatever the driver's library said. The reader `Get` returns stays bound to the
context: a `Read` after it ends returns the same faults.

**Errors while reading.** A `Get` reader returns `io.EOF` unchanged at the end; any other failure of
`Read` is a 914 fault with `op` `Read`.

**The body of a `Put`.** Every driver reads the body through a reader that checks the context before
each `Read`, so a body that never ends cannot hold a `Put` past its deadline. The order of results is
the same in every driver: the context first, then the body's error, then the store's. Once the context
has ended, `Put` returns `ErrCanceled` or `ErrTimeout` (wrapping the context's error) even if the body
itself failed too, as a body bound to a request's context does when the client goes away. Otherwise,
when `body` itself fails, `Put` returns `ErrBodyRead` wrapping the reader's error (so `errors.As` finds
an `*http.MaxBytesError`), and nothing is stored.

### Key rules

One function, `ValidateKey`, used by every driver (the order of checks is under "Context" above). A key is refused with
`ErrInvalidKey`, pairs `argument` (`key`) and `reason`, never the key itself; the first rule broken,
in this order, is the reason:

| Rule | `reason` |
|---|---|
| not empty | `Empty` |
| at most 1024 bytes | `Too long` |
| valid UTF-8 | `Invalid UTF-8` |
| no control character (`unicode.IsControl`: U+0000–U+001F, U+007F, U+0080–U+009F) | `Control character` |
| no backslash | `Backslash` |
| does not start with `/` | `Leading slash` |
| does not end with `/` | `Trailing slash` |
| no empty segment (`//`) | `Empty segment` |
| no segment `.` or `..` | `Dot segment` |
| every segment at most 255 bytes | `Segment too long` |

Everything else is allowed: spaces, `%`, `#`, `?`, `~`, uppercase, any Unicode. Keys are compared as
bytes: `A` and `a` are two keys, and so are `é` written NFC and NFD (MinIO kept all four, probed).

**Prefixes.** `ValidatePrefix` takes `""` (everything) and a prefix ending in `/`; otherwise the same
rules, with `argument` `prefix`, except that the last segment may be partial: it is not checked for
`.`/`..` (`a/.` lists `a/.hidden`), and `Trailing slash` and `Empty` do not apply. A prefix matches
keys by bytes (`a/b` matches `a/bc`).

**Probed against MinIO** (2026-12-01, the pinned image): refuses `a//b` and `.`/`..` segments (400),
a segment of 256 bytes (400; 255 is accepted), a key over 1024 bytes (the client refuses it first);
accepts a 1024-byte key of 256 segments, `trail/`, control bytes, `\`, `%41`, `.hidden`. The table
above is stricter than MinIO on every point probed; the suite's `Keys/Accepted` against MinIO
confirms that no key we accept is refused.

### Content types

`""` stores `DefaultContentType`. Anything else must be at most 255 bytes of printable ASCII
(0x20–0x7E), not start or end with a space, and parse with `mime.ParseMediaType` to a `type/subtype` (one `/`, both sides non-empty).
It is stored and returned **as given** (MinIO and S3 keep the text verbatim, probed:
`text/plain; charset=utf-8`). A first or last space is refused (`Not a media type`) because HTTP
trims a header value's ends (`net/http` does before writing), so over `s3` it would come back
different; a tab there is already `Not printable ASCII`. Every driver therefore returns exactly what
was stored. No sniffing: guessing a type from uploaded bytes is how HTML ends up
served from an upload. A refusal is `ErrInvalidContentType` with `reason` `Too long`,
`Not printable ASCII` or `Not a media type`, never the value.

## Faults (module 914)

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91401` | `ErrInvalidKey` | `InvalidArgument` | Invalid object key | `argument` (`key`, `prefix`), `reason` (the closed sets above, plus `Segment too long for a directory` from `local` and `Refused by the store` from `s3`); never the key |
| `91402` | `ErrInvalidContentType` | `InvalidArgument` | Invalid content type | `reason`: `Too long`, `Not printable ASCII`, `Not a media type`; never the value |
| `91403` | `ErrNotFound` | `NotFound` | Object not found | `key` |
| `91404` | `ErrKeyConflict` | `FailedPrecondition` | The key is a parent or a child of another key | `key` |
| `91405` | `ErrBodyRead` | `InvalidArgument` | Cannot read the content to store | `key`; wraps the reader's error |
| `91406` | `ErrCanceled` | `Canceled` | The object store call was canceled | `op`, `key` or `prefix`; wraps the context's error |
| `91407` | `ErrTimeout` | `DeadlineExceeded` | The object store call timed out | `op`, `key` or `prefix`; wraps the context's error |
| `91408` | `ErrUnavailable` | `Unavailable` | The object store is unavailable | `op`, `key` or `prefix`, `errorCode` and `status` when the server answered; wraps |
| `91409` | `ErrAccessDenied` | `Internal` | The object store refused access | `op`, `key` or `prefix`, `errorCode`, `status`; wraps |
| `91410` | `ErrStorage` | `Internal` | Object store failure | `op`, `key` or `prefix`, and `reason` (`local`) or `errorCode`/`status` (`s3`); wraps |
| `91411` | `ErrInvalidConfig` | `InvalidArgument` | Invalid object store setting | `setting` (the Go field name), `reason`; never the value |
| `91412` | `ErrOpen` | `Internal` | Cannot open the object store | `local`: `root`, `reason`; `s3`: `bucket`, `host`; wraps |

`op` is one of `Put`, `Get`, `Stat`, `Delete`, `List`, `Read`, or `Open` (the failures inside `ErrOpen`).
The `s3` pair is named `errorCode`, not `code`, because `fault` reserves `code` (with `message`, `metadata`
and `cause`) for its own number and would store the pair as `!code`; it is the server's code, and absent
when the answer had none or was not an S3 error document (the cause is then a fixed text, never the
body, which a proxy's page may fill with request headers). `91401`–`91405` can come from a
client's input and may reach it as they are; `91406` and `91407` come from the caller's own context;
`91411` and `91412` stop startup and never reach a client; `91408`, `91409` and `91410` are the
program's and reach clients as `Unavailable` (10) or `Internal` (12). `ErrAccessDenied` is `Internal`
on purpose: refused credentials are the program's misconfiguration, never a client's 403.

**What never appears in a pair, an error's text or a log line:** a secret (`SecretAccessKey`), the
access key ID, object contents, a content type that was refused, a key that was refused. A valid key
does appear (Open item 2). `host` is the endpoint's host only; an endpoint with credentials in it is
refused before anything is logged.

## `memory`

```go
package memory // go.g3deon.com/pkgs/objectstore/memory

func New() *Store // an empty store; implements objectstore.Store
```

For tests (a program's own tests use it as the fake of its `Store` port) and single-process programs
whose objects may vanish at exit. It holds every object in RAM with no limit (Open item 9). `Put`
reads the body into a new byte slice (it is the one driver that buffers); an object's slice is never
changed after it is stored, so `Get` returns a reader over it without copying, and a reader keeps the
version it opened. A map plus a sorted key slice under one `sync.RWMutex`; `List` takes the lock per
key (it finds the next key after the last one yielded), so a loop may call `Put` or `Delete`. It
refuses parent/child keys with `ErrKeyConflict` (as `local` must), so a program tested on `memory`
does not come to rely on them. Its readers check the context on every `Read`. No logger.

## `local`

```go
package local // go.g3deon.com/pkgs/objectstore/local

type Config struct {
	Root string `env:"OBJECTSTORE_LOCAL_ROOT" yaml:"root" required:"true"`
}

// Open opens the directory cfg.Root as a store. It must exist and be a writable directory. A nil
// logger panics.
func Open(cfg Config, logger *slog.Logger) (*Store, error)

func (s *Store) Close() error // releases the directory; calls after it fail with ErrStorage
```

Linux and macOS (it uses `os.Root`, whose guarantees hold there; Windows is a non-goal).

### Containment

`Open` opens the root with `os.OpenRoot` and every later access goes through that `*os.Root`
(Go 1.24+; the repository is on 1.26). Probed on macOS (2026-12-01): a symlink inside the root that
points outside, absolute or relative, makes `Open`, `MkdirAll` and `Rename` through it fail with
"path escapes from parent", and nothing outside is touched; a relative link that stays inside is
followed, an absolute one is refused even when it points inside the root (probed again by the blind
round, 2026-12-01); a `..` path is refused. The rules, each with a named test:

- The root may itself be a symlink: it is resolved once, at `Open`, and the store keeps the
  directory even if it is moved.
- A symlink is never an object. `List` skips symlinks and anything that is not a regular file or a
  directory, and never follows a link. `Get`, `Stat` and `Delete` check the last component with
  `fstatat(AT_SYMLINK_NOFOLLOW)` first: anything but a regular file or a directory (a link, a FIFO, a
  socket, a device) is `ErrStorage` (`reason` `Not an object file`) and is never opened. Neither the
  last name nor the directory that holds it is ever followed (both are opened on their holder's
  descriptor with `O_NOFOLLOW`, so a swap during the call is refused too). A link further up the
  path is followed only when it is relative and stays in the root (`os.Root`'s rule); one that leads
  out, and any absolute one, fails with `ErrStorage` wrapping the `os` error.
- `Put` follows no link: it makes and opens the key's directories one name at a time from the root's
  descriptor (`mkdirat`, `openat(O_DIRECTORY|O_NOFOLLOW)`; `os.Root.MkdirAll` and `Rename` follow a
  link that stays inside the root) and renames the temporary file with `renameat` from `.tmp`'s
  descriptor into the last directory. A link anywhere in the key's directories, inside the root or
  leading out, is `ErrStorage` (`reason` `Not an object file`): nothing is written through it, not
  even a directory beyond it, and the temporary file is removed.
- `Put` over a key whose file is a symlink replaces the link (a rename replaces a directory entry and
  never follows it); the target is untouched.
- Files are created `0600` and directories `0700` (the service's user only; files are not servable
  as they are, so no group access is needed); the process's umask may narrow them further.

### On disk

- **Names.** Each key segment becomes one directory or file name by an escape that is safe on
  case-insensitive and normalization-insensitive file systems (APFS by default on the founder's Mac):
  the bytes `a`–`z`, `0`–`9`, `-` and `_` stay; `.` stays except as the first byte; every other byte
  (uppercase, space, `%`, every byte of a non-ASCII character) becomes `%` and two lowercase hex
  digits. `users/123/avatar.png` stays readable; `A` is `%41` and `a` is `a`, so they never collide.
  No name starts with `.`, so `.tmp` is the store's own. A name that does not decode, or decodes to an
  invalid segment, is not an object (`List` skips it).
- **The local limit.** An escaped segment over 255 bytes is `ErrInvalidKey` with `reason`
  `Segment too long for a directory`: a 255-byte segment of lowercase ASCII fits, one of 255
  uppercase letters does not (each takes three bytes). The only key `local` refuses that the others
  accept; its doc says so.
- **One file per object:** a 512-byte header, then the bytes. The header is the line
  `objectstore/local 1`, the ETag line (32 hex), the content-type line, then `\n` padding to 512
  bytes. `Size` is the file's size minus 512; `Modified` its modification time in UTC. A header that
  does not parse, or a file under 512 bytes, is `ErrStorage` with `reason` `Corrupt object file`.
- **Atomic `Put`:** a temporary file in `<root>/.tmp/` (random name, `O_EXCL`) gets a zero header,
  the body copied with a 32 KiB buffer (the context checked at each read), then the header written at
  offset 0, `Sync`, close; then the key's directories are made and opened name by name (`mkdirat` +
  `openat(O_NOFOLLOW)`) and the file is `renameat`ed into place, and a `Sync` of that directory. Any failure removes the temporary file. The body is never held in memory.
  A reader that opened the old file keeps reading it whole.
- **Parent and child keys.** The walk failing with `ENOTDIR` (a file is where a directory must be)
  and `Rename` failing because the target is a non-empty directory are `ErrKeyConflict`. A target
  that is an empty directory (left by a crash or a race) is removed and the rename retried; a
  directory holding anything, even only empty directories, is a conflict. Directories are removed
  only by `unlinkat(..., AT_REMOVEDIR)` on the parent opened through the root, never by
  `os.Root.Remove` (which unlinks a file first, so a file that a concurrent `Put` renamed into place
  where the directory was could be lost); `EISDIR` from the rename (a directory a `Delete` removed
  meanwhile) is retried like `EEXIST`.
- **Empty directories.** `Delete` removes the file, then each parent directory that became empty, up
  to the root (stopping at the first that is not). `Put` retries the walk + `renameat` when a
  concurrent `Delete` removed the directory in between (`ENOENT`), until the context ends (at most
  100 times without a deadline, then `ErrStorage`). `List` skips a directory that vanishes while it
  walks.
- **Leftovers.** `Open` removes files in `.tmp` older than one hour (a crashed `Put`), and logs
  `objectstore.tempFiles.removed` (debug, `count`) when there were any. Several processes may share
  a root: renames are atomic, and an hour is far past any `Put`.
- **`List`** walks the tree in order without reading it all: in each directory it sorts the decoded
  names, a directory's as `name/`, which is byte order of the full keys (`a-b` < `a.b` < `a/b`
  because `-` < `.` < `/`). It descends only into the directories the prefix allows, and reads no
  header. It never goes through a link, not even among the prefix's directories (each is `Lstat`ed,
  once per listing). It opens the start directory once (through the root) and every subdirectory on
  its parent's descriptor with `unix.Openat(parent, name, O_DIRECTORY|O_NOFOLLOW)` (`os.Root.OpenFile`
  ignores `O_NOFOLLOW`), so a FIFO is never waited on and a link swapped in later is skipped. It reads
  a directory's names only (`Readdirnames`) and takes each candidate's kind, size and time with one
  `fstatat(AT_SYMLINK_NOFOLLOW)` on that descriptor, so an object costs the same at any depth
  (measured by the final review: 500 objects 8 levels down took 17 times as long as at the root when
  each was `Lstat`ed by its whole path through `os.Root`), and a file system that reports no entry
  types (`DT_UNKNOWN`: XFS without `ftype`, some FUSE and network file systems) lists as any other,
  where `os.File.ReadDir` would look each entry up from the working directory and drop it. A directory
  is closed as soon as its last subdirectory is open (the entries were all stat-ed up front), so a
  chain of single-child directories holds one descriptor, not one per level; the price is that a loop
  that breaks early has stat-ed its whole directory. The stale-file cleanup of `Open` does the same.
- **Opening files.** `Get` and `Stat` open the object through its parent directory: `fstatat(
  AT_SYMLINK_NOFOLLOW)` first (a link, FIFO, socket or device is `Not an object file` and never
  opened; a directory is `ErrNotFound`), then `openat(O_RDONLY|O_NOFOLLOW|O_NONBLOCK)` and `fstat` on
  the opened file, which has the last word.
- **`Delete` of the file** is `unlinkat(parent, name, 0)`: a directory that a concurrent `Put` of a
  child put there (`EISDIR`, `EPERM` on macOS) means the key is absent, so `Delete` is nil.
- **`.tmp`.** `Open` refuses a `.tmp` that is a file or a symlink (`ErrOpen`, `reason` `Temporary
  directory is not a directory`), and proves the root writable by renaming a probe file from `.tmp`
  into the root and removing it. Stale cleanup removes only regular files directly in `.tmp`, and `.probe-*` regular files in the root
  (a crash between the probe's rename and its removal), in both cases only when older than an hour.
- **A dependency.** `local` requires `golang.org/x/sys` (`unix.Unlinkat`, `Openat`): `os.Root` has no
  rmdir-only removal and no open that refuses a link at the end. Linux and macOS only, as the doc
  already states.

### Errors and logs

`ENOENT` and `ENOTDIR` on a read path, and a directory where the file should be, are `ErrNotFound`
(`Delete`: nil). `EACCES`/`EPERM` are `ErrAccessDenied`. Anything else (disk full, a link out of the
root, a closed store) is `ErrStorage` wrapping the `os` error. `Open` fails with `ErrOpen` (`root`,
`reason`: `Not a directory`, `Does not exist`, `Not writable` (only for EACCES, EPERM, EROFS),
`Temporary directory is not a directory`; wraps, with no `reason` for any other failure). Logs: `objectstore.opened`
(info: `driver` `local`, `root`: the given root made absolute and cleaned with `filepath.Abs`; no symlink
in it is resolved); `objectstore.cleanup.failed` (warn: `op`,
`key`, `error`) when a temporary file or an empty directory cannot be removed after the call's result
is already decided; nothing per call (the edge logs failures once).

## `s3`

```go
package s3 // go.g3deon.com/pkgs/objectstore/s3

type Config struct {
	Endpoint        string `env:"OBJECTSTORE_S3_ENDPOINT"          yaml:"endpoint"`
	Region          string `env:"OBJECTSTORE_S3_REGION"            yaml:"region"          default:"us-east-1"`
	Bucket          string `env:"OBJECTSTORE_S3_BUCKET"            yaml:"bucket"          required:"true"`
	AccessKeyID     string `env:"OBJECTSTORE_S3_ACCESS_KEY_ID"     yaml:"accessKeyID"     required:"true"`
	SecretAccessKey Secret `env:"OBJECTSTORE_S3_SECRET_ACCESS_KEY" yaml:"secretAccessKey" required:"true"`
	PathStyle       bool   `env:"OBJECTSTORE_S3_PATH_STYLE"        yaml:"pathStyle"       default:"false"`
	PartSizeMiB     int    `env:"OBJECTSTORE_S3_PART_SIZE_MIB"     yaml:"partSizeMiB"     default:"8"`
	Concurrency     int    `env:"OBJECTSTORE_S3_CONCURRENCY"       yaml:"concurrency"     default:"2"`
}

// Secret never prints: every fmt verb except %p (which fmt handles before Format and prints only an
// address), String, MarshalText (so encoding/json too) and LogValue give "[REDACTED]", also behind an unexported field. It is a struct around a pointer to the text, so fmt
// there prints an address; config fills it through UnmarshalText.
type Secret struct{ v *string }

func NewSecret(text string) Secret
func (s *Secret) UnmarshalText(text []byte) error // refuses a text holding "enc:": ErrInvalidConfig, reason "Sealed text"
func (s Secret) Reveal() string                  // for the driver; "" for the zero Secret

// Open validates cfg, builds the client and checks the bucket with one HEAD request. A nil logger
// panics.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Store, error)
```

`SecretAccessKey` comes from the environment or **sealed** in a stage file (`enc:v1:...`); config
opens it. Probed (2026-12-01) with the real `config.Load`: a type that implements
`encoding.TextUnmarshaler` loads from the environment and from a sealed YAML value (`config` replaces
the sealed scalar with its plaintext before `autoenv` fills the struct), and the enclosing struct prints
`[REDACTED]` through `%v`, `%+v`, `%#v`, `%s`, `%q`, `%x` (every verb but `%p`, which fmt takes before `Format` and prints only an address), `json.Marshal`, slog JSON and slog text when
the `Config` sits in an exported field. Behind an unexported field (`type server struct{ cfg Config }`)
a `string` type printed its text (final review, probed), which is why `Secret` is a struct around a
pointer: there fmt prints an address (`{storage:{SecretAccessKey:{v:0x...}}}`) and `encoding/json`
skips the field. `config`'s check that no sealed text reaches a field from the environment does not
see inside a type that reads itself from text, so `UnmarshalText` makes the same check (Open item 17),
and refuses with `ErrInvalidConfig` (pairs `setting` `SecretAccessKey`, `reason` `Sealed text`) rather
than a plain error, so no error that leaves an exported method is outside a fault.

**Validation** (`ErrInvalidConfig`, `setting` the field name, never the value; zero numbers and an
empty `Region` take the defaults first, as `password` does):

| Setting | Rule | `reason` |
|---|---|---|
| `Endpoint` | `""` (AWS for the region), or a URL with scheme `http`/`https`, a host, no user info, no path but `/`, no query or fragment | `Not a URL`, `Not http or https`, `Has credentials`, `Has a path` |
| `Region` | `[a-z0-9-]`, 1–32 bytes | `Not a region` |
| `Bucket` | S3's naming: 3–63 bytes of `[a-z0-9.-]`, starting and ending with a letter or digit | `Empty`, `Not a bucket name` |
| `AccessKeyID` | 1–128 bytes of printable ASCII | `Empty`, `Too long`, `Not printable ASCII` |
| `SecretAccessKey` | not empty; a text holding `enc:` is refused by `Secret.UnmarshalText` (a sealed value reaching it from the environment unopened), never the text; `Open` repeats the check for a `Secret` built with `NewSecret` (a text holding `enc:` is refused before any request) | `Empty`, `Sealed text` |
| `PartSizeMiB` | 5–5120 (S3's part limits) | `below the minimum`, `above the maximum` |
| `Concurrency` | 1–64 | `below the minimum`, `above the maximum` |
| `PartSizeMiB` x `Concurrency` | at most 256 (minio-go allocates that many bytes in one piece at the start of every large `Put`; checked last, so the setting named is `Concurrency` whichever of the two is too large) | `Part size times concurrency above 256 MiB` |

**Behaviour.** The driver is built on minio-go (the benchmark's winner, Results). `Put` takes one of
two paths by the size of the body, which it does not know in advance:

- **Small object.** The body is read into a buffer that starts at 32 KiB and doubles, but never past
  one part (never a whole part allocated up front; a `bytes.Buffer` would double past the part), up to
  `PartSizeMiB`. If the body ends within it, one `PutObject` with the known size makes
  a single `PUT` (multipart disabled), with an MD5 ETag.
- **Large object.** Otherwise `PutObject` with size -1 and `io.MultiReader(buffered, rest)`, `PartSize`
  `PartSizeMiB`, `NumThreads` `Concurrency`, `ConcurrentStreamParts` true: a multipart upload, a few
  parts in memory, never the object.

- **`List`** pages `ListObjectsV2` in the caller's goroutine (`ListObjectsIter`) and skips an object
  whose key `ValidateKey` refuses (Open item 16), so a "folder" marker or a key with `//` that another
  writer put is never yielded.

minio-go with size -1 alone always makes three requests (initiate, one part, complete) and allocates
about 17 MiB, even for one byte (measured: 4.35 ms and 17 MiB for 1 KiB against 1.46 ms for a known
size); the buffer keeps the usual small upload to one request. The peak is measured (Results). The
body is wrapped to count bytes (`Size`) and to record its own errors (`ErrBodyRead`), also while it
is being buffered. `Get` is one GET
through `minio.Core.GetObject`, whose answer holds both the `Info` and the body of the same version and
fails before it returns when the key is missing (minio-go's `Client.GetObject` is lazy: the probe got
`NoSuchKey` only from the first `Read`; its `Object` stats with a HEAD first and pins the GET to that
ETag, so a `Put` that replaces the key in between fails the `Read`). `List` pages through
`ListObjectsV2` with `ListObjectsIter`, in the caller's goroutine, so breaking out of the loop stops the
paging and leaves no goroutine (the channel form, `ListObjects`, leaks one per early break); the
library ends a listing silently when the context ends between two pages, so `List` checks the context
after the loop and yields its fault. `PathStyle` true puts the bucket in the path; false is minio-go's
automatic lookup (`BucketLookupAuto`): the bucket in the host name for AWS, Google and Aliyun, except a
dotted bucket over https, and in the path anywhere else. minio-go's default sends no
trailing checksum headers (`Options.TrailingHeaders` stays false: probed, MinIO accepts both; the AWS
SDK's default since 2025 adds trailing checksums that some S3-compatible stores have refused, and TLS
protects the bytes).
**Retries:** 3 attempts in all, backoff capped at 1 s. What is tried again is minio-go's own rule, which
the driver does not change (Open item 19): statuses 408, 429, 499, 500, 502,
503, 504 and 520; codes `RequestError`, `RequestTimeout`, `Throttling`, `ThrottlingException`,
`RequestLimitExceeded`, `RequestThrottled`, `InternalError`, `ExpiredToken`, `ExpiredTokenException`,
`SlowDown`, `SlowDownWrite` and `SlowDownRead`; a request that failed before an answer (unless the
caller's context ended). `ExpiredToken` is retried although it maps to `ErrAccessDenied`. A request
whose body cannot be rewound is sent once. minio-go's `Options.MaxRetries` counts attempts, not retries (probed: with 3, a
store that always answers 503 gets exactly 3 requests), so the driver sets `MaxRetries: 3`; its
backoff cap, `minio.DefaultRetryCap`, is already 1 s. (minio-go defaults to 10 attempts with a 1 s
cap, the AWS SDK to 3 attempts with up to 20 s backoff.) A store that is down answers
`ErrUnavailable` in seconds, and the caller's context bounds it anyway. `Open` logs `objectstore.opened` (info:
`driver` `s3`, `bucket`, `host`); nothing per call.

**Error mapping** (the context's error first, then the body's error as `ErrBodyRead`, then the table; as above):

| From the store | Fault |
|---|---|
| `NoSuchKey`, `NotFound`, 404 on a key | `ErrNotFound` |
| `AccessDenied`, `SignatureDoesNotMatch`, `InvalidAccessKeyId`, `ExpiredToken`, `InvalidToken`, any 401/403 | `ErrAccessDenied` |
| `SlowDown`, `ServiceUnavailable`, `InternalError`, `RequestTimeout`, any 500/502/503/504; a `net.Error`, a refused connection, `io.ErrUnexpectedEOF` | `ErrUnavailable` |
| `KeyTooLongError`, `InvalidObjectName`, `XMinioInvalidObjectName`, `XMinioInvalidResourceName` | `ErrInvalidKey`, `reason` `Refused by the store` |
| anything else (`NoSuchBucket` after `Open`, `EntityTooLarge`...) | `ErrStorage` with `errorCode`, `status` |

**HEAD answers** (`Stat`, and `Open`'s check of the bucket) have no body, and minio-go invents a code
and a message for one (`AccessDenied` for a 403, `Conflict` with "Bucket not empty" for a 409...). The
driver drops them: the fault has `status` and no `errorCode`, a fixed cause, and is mapped by status
alone (404 `ErrNotFound` for `Stat`, a missing bucket `ErrStorage` for `Open`; 401/403 `ErrAccessDenied`;
500/502/503/504 `ErrUnavailable`; anything else `ErrStorage`).

**`List`** with a prefix whose last segment is `.` or `..` (`ValidatePrefix` allows it: `a/.` lists
`a/.hidden`): MinIO refuses such a prefix, so the driver lists from the prefix cut at its last `/`
(MinIO refuses a `StartAfter` with a dot segment too) and keeps only the keys that have the whole
prefix, stopping at the first one that follows the run; the same keys in the same order as any other prefix.

`Open`'s HEAD: 404, 401/403 and network failures are `ErrOpen` wrapping the mapped fault. Probed: neither library's error text holds the secret (a wrong secret gives
`SignatureDoesNotMatch` with the server's sentence; the AWS SDK's text carries request IDs only).

**Targets.** Tested against MinIO (the pinned image). AWS S3 and Cloudflare R2 (`Region` `auto`,
`Endpoint` `https://<account>.r2.cloudflarestorage.com`) are the protocol's other targets and are
untested (Open item 11).

## The conformance suite

```go
package objectstoretest // go.g3deon.com/pkgs/objectstore/objectstoretest

type Options struct {
	KeyConflicts bool  // the store refuses parent/child keys (memory, local); false skips that test
	BuffersPuts  bool  // Put holds the whole object (memory); the Put streaming check is skipped
	MaxBuffered  int64 // the most a Put or Get may add to the live heap while streaming; 0 means 8 MiB
	LargeObject  int64 // size of the streaming object; 0 means 64 MiB; must be larger than MaxBuffered (Run stops otherwise)
	ManyObjects  int   // objects for the paging test (s3: 1005, past a 1000-key page); 0 skips it
}

// Run runs every conformance test; each subtest gets a new, empty store from newStore. Run must not
// be called from a parallel test: its streaming check measures the heap and runs first, alone.
func Run(t *testing.T, newStore func(t *testing.T) objectstore.Store, opts Options)
```

A driver marks what it documents it cannot do; the bar is never lowered for all. The valid-key set
holds only keys every driver accepts (`local`'s escaped-length limit is tested in `local`'s own
tests).

**Streaming, measured soundly.** A generating reader of unknown length (no `Len`, `Seek` or `WriteTo`;
deterministic pseudo-random bytes, hashed as produced) feeds `Put`. Every 8 MiB it produces, it calls
`runtime.GC()` and reads `HeapAlloc`, so the samples are the **live** heap, not garbage waiting for
a collection. The largest sample minus the baseline (taken after a GC before `Put`) must be at most
`MaxBuffered`: a driver that buffers shows at least the bytes produced so far (56 MiB at the
56 MiB sample of a 64 MiB object). `Get` is checked the same way with a counting writer, and the
bytes read back must hash to the bytes written. The heap is also sampled once at the end (and, for
`Get`, after the first `Read`), so an object smaller than 8 MiB is still looked at; `LargeObject` must
be larger than `MaxBuffered`, or a buffer of the whole object could not be told from a stream, and `Run`
stops with a message when it is not.

`Modified` is checked to be set, UTC and within ten minutes of the test machine's clock: S3 keeps
seconds, a Docker VM's clock can drift by minutes after the host sleeps, ten minutes is under S3's
15 of tolerated skew and under any non-zero UTC offset (a local time labelled UTC is still caught).
The suite also checks the order of checks above (`Stress/ValidationBeforeContext`), that breaking out
of `List` leaves the store writable, and that a listing under concurrent writes yields every key that
stays exactly once and in order (untouched keys `r/*` and `t/*` on both sides of the directory where
other keys come and go).

## Benchmark: choosing the S3 library

Module `tests/bench/objectstore` (`benchkit/`, `pkgs/`, `awssdk/`, `miniogo/`; each candidate its own
test binary, as `tests/bench/snowflake`). Names parse in `tools/benchtable` (`BenchmarkPutUnknown/1MiB-10`
→ `PutUnknown/1MiB`); `tools/` has no list of packages to change.

**What the package's own API costs** (`pkgs/`, no server): `memory` and `local` `Put`, `Get` at
1 KiB, 1 MiB and 32 MiB, `Stat`, `List100`. `local`'s `Put` includes two `fsync`s (on macOS
`F_FULLFSYNC`), which dominate it; that is the price of durability, recorded.

**Candidates** (checked 2026-12-01, both Apache-2.0, neither needs cgo):

| | AWS SDK for Go v2 | `minio-go` |
|---|---|---|
| Modules | `service/s3` v1.117.1, `aws-sdk-go-v2` v1.49.0, `feature/s3/transfermanager` v0.6.0 (v0.6.1 exists): 12 linked | `minio-go/v7` v7.4.1: 19 linked (`klauspost/*`, `x/net`, `x/crypto`, `yaml`, `ini`...) |
| Unknown length | `transfermanager.UploadObject` (parts of `PartSizeBytes`, `Concurrency`; a body up to its 16 MiB threshold is one `PUT`, not multipart); `PutObject` with a non-seekable body over plain HTTP fails ("request stream is not seekable", probed, even with `ContentLength`) | `PutObject(size -1)` with `PartSize` set (without it: 537 MiB parts); `ConcurrentStreamParts` + `NumThreads` for parallel parts |
| Missing key | `GetObject` fails at once (`NoSuchKey`); `HeadObject` gives `NotFound` | `GetObject` is lazy: the error comes from `Read` or `Stat` |

Both adapters, as scored, send an unknown-length `Put` straight through the library's upload path
with `PartSize` 8 MiB and `Concurrency` 2, path-style, 3 attempts, plain HTTP to MinIO. The runs then
showed that minio-go's own path is poor for small bodies, so the driver puts a small-object path in
front of it (the `s3` section); the minio-go adapter was changed to that path afterwards and
re-measured ("Shipped path, re-measured"), while the scores below are the library's own path.

**Gates** (printed `gate <candidate> <name>: pass|FAIL <why>` by `TestGates`; never fail the run):
`roundtrip` (1 KiB, 1 MiB, 32 MiB: bytes, size and content type back intact); `streams` (a 64 MiB
unknown-length `Put` keeps the live heap growth under half the object, 32 MiB, measured as the suite
does; the peak itself is recorded as a finding and sets the integration test's bound);
`not_found` (a missing key is recognised from `Get`, after the driver's forcing, and from `Stat`);
`no_secret` (with a wrong secret, the error's text and its `%+v` hold no byte of the secret).

**Scored benchmarks** (against the throwaway MinIO; named `S3/...` in each candidate's package):
`S3/PutUnknown/1KiB`, `/1MiB`, `/32MiB`; `S3/Get/1KiB`, `/1MiB`, `/32MiB` (read to the end); `S3/Stat`;
`S3/List100` (one page). **Findings**, recorded and not scored: the `streams` peak, `S3/PutKnown/*` (each library's native known-length path: the AWS SDK's `PutObject`
with a seekable body, minio-go's `PutObject` with the size), B/op and allocs/op, a probe binary's
size per library, the module count.

**The rule, written before any number exists.** A candidate that fails a gate loses. Score = the
geometric mean of the median `ns/op` (`-count 5`) of the eight scored benchmarks. Three runs one after
another (`just bench objectstore` with MinIO up). **The AWS SDK wins when the median over the three
runs of score(AWS) ÷ score(minio-go) is at most 1.10**: fewer modules (12 against 19), and the
protocol owner's SDK, which is the one AWS S3 itself is tested with; otherwise minio-go wins. The
MinIO container runs in Docker's VM (Kiri on the founder's Mac: 2 CPUs, 4 GiB), so these numbers are
comparable only with each other, never with `memory`'s or `local`'s. The candidates live only in the
benchmark module's `go.sum`; the winner alone goes into `objectstore/s3`'s. Replacing it later needs a
benchmark that shows the gain; the API does not change.

**MinIO in benchmarks.** Every benchmark that needs a server skips when `OBJECTSTORE_S3_TEST_URL` is
unset, and the first one to skip prints `--- SKIP: <name>: needs OBJECTSTORE_S3_TEST_URL` itself:
`go test -bench` prints nothing for a skipped benchmark, and `tools/benchtable` refuses a package
that printed neither a result nor a skip line (`ErrNoBenchmarks`); probed, the printed line makes it
accept the package.

### Results

Run on 2026-12-01 by the orchestrator (Task 9), nothing else on the machine, three runs one after
another (`-count 5` each; the raw output of the runs is in `.superpowers/objectstore/bench/`, ignored, not in
the repository).

**Machine.** Apple M5, 10 cores, 16 GiB, macOS; MinIO in Docker's VM (Kiri: 2 CPUs, 4 GiB), image
`cgr.dev/chainguard/minio` as pinned (Open item 10). Go 1.26.0. `aws-sdk-go-v2` v1.49.0,
`service/s3` v1.117.1, `feature/s3/transfermanager` v0.6.0 (v0.6.1 exists, not used), `minio-go/v7`
v7.4.1. The numbers compare the two libraries with each other, never with `memory` or `local`.

**Gates**, the same lines in the three runs:

```
gate awssdk roundtrip: pass
finding awssdk streams_peak: 40.1 MiB          (40.2 MiB in run 2)
gate awssdk streams: FAIL the live heap grew 40 MiB, limit 32 MiB
gate awssdk not_found: pass
gate awssdk no_secret: pass
gate miniogo roundtrip: pass
finding miniogo streams_peak: 16.4 MiB
gate miniogo streams: pass
gate miniogo not_found: pass
gate miniogo no_secret: pass
```

With the upload threshold set equal to the part size, the AWS SDK still grew the heap by 32.1 MiB
(not under the limit). The cause is transfermanager v0.6.0: it reads the first chunk unpooled, up to
its 16 MiB threshold, and holds `Concurrency`+1 pooled parts besides.

**Probes** (Task 8):

- (a) A 0-byte and a 1-byte upload work on both libraries (no special case for an empty body).
- (b) Checksums: the AWS SDK works against MinIO with `WhenRequired` and with its default; minio-go
  works with its default and with `TrailingHeaders`.
- (c) Peak live-heap growth of a 64 MiB unknown-length upload: AWS SDK 40.1 MiB; minio-go 16.4 MiB
  (8.1 MiB without `ConcurrentStreamParts`, one part buffer, parts one after the other).
- (d) Requests for a body under one part: the AWS SDK sends one `PUT` up to its 16 MiB threshold;
  minio-go with size -1 always makes three requests (initiate, one part, complete), even for one byte.
- (e) Retries: defaults are 3 attempts with a 20 s backoff cap (AWS SDK) and 10 attempts with a 1 s
  cap (minio-go); both accept 3 attempts and a 1 s cap; minio-go's `MaxRetries` counts attempts, not
  retries. Against a store that always answers 503 both make exactly 3 requests. Against a closed
  port, `Stat` fails in 88 ms (AWS SDK) and 988 ms (minio-go).
- Modules linked: AWS SDK 12, minio-go 19.
- Binary of a probe program doing one Put/Get/Stat/List, `CGO_ENABLED=0`: AWS SDK 11.7 MB (8.1 MB
  stripped), minio-go 10.8 MB (7.4 MB stripped); an empty `main` is 2.4 MB.

**Median table**, the median over the three runs of each run's median of five.
`PutKnown` rows are findings, not scored; the eight scored benchmarks are `PutUnknown`, `Get` (each
at three sizes), `Stat` and `List100`.

| Benchmark | AWS SDK (ns/op · B/op · allocs/op) | minio-go (ns/op · B/op · allocs/op) |
|---|---|---|
| `S3/Get/1KiB` | 604,554 · 32,954 · 486 | 396,317 · 32,213 · 406 |
| `S3/Get/1MiB` | 1,472,996 · 33,104 · 486 | 1,097,566 · 33,214 · 407 |
| `S3/Get/32MiB` | 11,056,603 · 32,849 · 485 | 12,132,582 · 31,114 · 404 |
| `S3/List100` | 1,696,036 · 256,468 · 6,041 | 3,288,877 · 501,884 · 8,601 |
| `S3/PutKnown/1KiB` | 2,142,587 · 40,159 · 508 | 1,462,046 · 96,830 · 316 |
| `S3/PutKnown/1MiB` | 8,002,305 · 73,834 · 509 | 6,206,226 · 418,712 · 1,041 |
| `S3/PutKnown/32MiB` | 113,292,433 · 78,626 · 521 | 112,137,233 · 20,931,829 · 26,252 |
| `S3/PutUnknown/1KiB` | 2,212,316 · 44,198 · 536 | 4,350,785 · 17,031,067 · 927 |
| `S3/PutUnknown/1MiB` | 8,216,955 · 2,331,649 · 571 | 7,705,724 · 17,304,575 · 1,638 |
| `S3/PutUnknown/32MiB` | 122,250,004 · 61,878,384 · 3,329 | 65,054,669 · 20,934,404 · 26,253 |
| `S3/Stat` | 232,223 · 35,664 · 467 | 275,831 · 13,972 · 185 |
`memory` and `local` (no server; their own API, Task 7, same medians):

| Benchmark | ns/op · B/op · allocs/op |
|---|---|
| `LocalGet/1KiB` | 28,715 · 1,244 · 18 |
| `LocalGet/1MiB` | 123,553 · 1,244 · 18 |
| `LocalGet/32MiB` | 3,139,368 · 1,287 · 18 |
| `LocalList100` | 1,003,235 · 46,712 · 1,129 |
| `LocalPut/1KiB` | 8,881,001 · 33,632 · 26 |
| `LocalPut/1MiB` | 9,600,850 · 33,632 · 26 |
| `LocalPut/32MiB` | 41,736,247 · 33,632 · 26 |
| `LocalStat` | 21,979 · 1,192 · 17 |
| `MemoryGet/1KiB` | 92 · 96 · 2 |
| `MemoryGet/1MiB` | 16,262 · 96 · 2 |
| `MemoryGet/32MiB` | 589,600 · 100 · 2 |
| `MemoryList100` | 3,488 · 96 · 3 |
| `MemoryPut/1KiB` | 763 · 2,400 · 9 |
| `MemoryPut/1MiB` | 129,105 · 2,228,212 · 29 |
| `MemoryPut/32MiB` | 2,130,120 · 77,250,552 · 38 |
| `MemoryStat` | 36 · 0 · 0 |
**Scores** (geometric mean of the eight scored medians, per run):

| Run | AWS SDK | minio-go | AWS ÷ minio-go |
|---|---|---|---|
| 1 | 5.219 ms | 7.481 ms | 0.698 |
| 2 | 3.071 ms | 2.977 ms | 1.032 |
| 3 | 2.203 ms | 2.912 ms | 0.757 |
| median | | | **0.757** |

Run 1's absolute scores are about twice the other two, so the runs are noisy. As a cross-check, the
score of the median table above gives 3.104 ms (AWS SDK) and 3.179 ms (minio-go), ratio 0.976.

**Winner: minio-go, chosen by the gate, not by speed.** The AWS SDK fails the `streams` gate in all
three runs (peak 40.1 MiB against 32 MiB), and the rule says a candidate that fails a gate loses
whatever its score. By speed alone the AWS SDK would have won (ratio 0.757, under 1.10; but run 2
has it at 1.032 and run 1 at 0.698, so the speed difference is small next to the noise). The AWS SDK
failed by 8 MiB; the founder may overrule (Open item 14).

### Shipped path, re-measured

The scored `PutUnknown` of minio-go is the library's own size -1 path, which costs three requests and
about 17 MiB allocated even for 1 KiB (4.35 ms, against 1.46 ms for `PutKnown`). The driver ships a
small-object path instead (the `s3` section): read the body into a buffer that grows by doubling up to
one part (`PartSizeMiB`);
if it ends there, one `PutObject` with the known size (a single `PUT`); otherwise `PutObject` with
size -1 on `io.MultiReader(buffered, rest)`, `PartSize` 8 MiB, `NumThreads` 2,
`ConcurrentStreamParts` true. The benchmark adapter was changed to exactly that path and measured on
the same machine and MinIO (2026-12-01, `-count 5`, medians):

| `S3/PutUnknown` | library's own path (before) | shipped path (after) |
|---|---|---|
| 1 KiB | 4,350,785 ns · 17,031,067 B · 927 allocs | 2,134,600 ns · 100,265 B · 323 allocs |
| 1 MiB | 7,705,724 ns · 17,304,575 B · 1,638 allocs | 5,873,723 ns · 4,666,317 B · 1,075 allocs |
| 32 MiB | 65,054,669 ns · 20,934,404 B · 26,253 allocs | 73,944,898 ns · 54,558,752 B · 26,293 allocs |

- **Requests** (probe): 0 B, 1 B, 1 KiB and 7 MiB bodies are one `PUT`; 8 MiB is multipart with one
  part (a body of exactly one part cannot be told from a longer one until the buffer is full), 8 MiB
  + 1 has two parts, 17 MiB three.
- **Memory:** `streams_peak` 16.4 MiB, the same in all six runs of the gate (one `TestGates`, then
  five more); the `streams` gate passes (under 32 MiB). This is the shipped path.
- **Cost:** a small object is twice as fast and allocates 170 times less; the 32 MiB object is slower
  (the five runs ranged 67.0 to 83.5 ms against 65.1 ms before, and allocate 54.6 MB against 20.9 MB)
  because the buffer grows by doubling to hold the first 8 MiB before the upload starts.
- **Capped growth** (final review, 2026-12-01). The first version used a `bytes.Buffer`, which doubles
  past the part, and measured as above (54.6 MB for 32 MiB). The shipped `fill` grows its own buffer
  and stops at one part: the driver's own `Put/32MiB` benchmark (five runs of ten, median) is 59.2 ms
  and 37.7 MB allocated (26,290 allocs), against 54.6 MB with `bytes.Buffer`; the 8 MiB buffer still
  costs the doublings before it (about 16 MiB allocated) that the library's own path does not.
- With these `PutUnknown` medians in the score, minio-go's score is 2.857 ms and the ratio AWS ÷
  minio-go 1.086 on the median table; informational, it changes no decision.
- **`MaxBuffered` for Task 12:** the peak rounded up to a MiB (17), plus 8 MiB: **25 MiB**.

## Tests

| Where | Module | What |
|---|---|---|
| `tests/units/objectstore/` | `go.g3deon.com/pkgs/tests/units/objectstore` (one module, three packages; Open item 13) | key and content-type rules, faults, `memory`, the suite against `memory` |
| `tests/units/objectstore/local/` | same | names, header, `Open`, containment and symlinks, leftovers, the suite against `local` in `t.TempDir()` |
| `tests/units/objectstore/s3/` | same | settings, `Secret` (also behind unexported fields), `config.Load` with a sealed secret, error mapping through a fake S3 server (`net/http/httptest`, in a `_test.go` file), the secret never in a request, an error or a log |
| `tests/integration/s3/` | `go.g3deon.com/pkgs/tests/integration/s3`, `//go:build integration` | the suite against MinIO (a bucket per subtest, `ManyObjects` 1005), `Open` failures, a wrong secret |
| `tests/bench/objectstore/` | `go.g3deon.com/pkgs/tests/bench/objectstore` | the benchmark above |

Tests needing MinIO read `OBJECTSTORE_S3_TEST_URL` (`http://<user>:<password>@127.0.0.1:<port>`) and
**skip** when it is unset: `just integration` and `just bench-readme` run every module after merge.
A script (in the plan, kept in `.superpowers/objectstore/with-minio.sh`) starts the pinned MinIO on a
random local port, waits for `/minio/health/ready`, exports the variable, runs the command it is
given and always removes the container. Blind tests come later (`CLAUDE.md`): the doc comments state
every rule above.

## Files

```text
objectstore/go.mod, doc.go, store.go (Store, Info, PutOptions), key.go, content_type.go, faults.go
objectstore/memory/memory.go
objectstore/objectstoretest/suite.go, basic.go, list.go, keys.go, stress.go, streaming.go
objectstore/local/go.mod, doc.go, config.go, store.go, names.go, header.go, put.go, read.go, list.go
objectstore/s3/go.mod, doc.go, config.go, secret.go, store.go, errors.go
tests/units/objectstore/..., tests/integration/s3/..., tests/bench/objectstore/...
```

## Shared files

Not edited on this branch (five packages are built at once). The handoff
(`docs/superpowers/handoff/objectstore.md`) carries the text for the founder to add after merging:
the 914 table for `docs/ERRORS.md`, the README row, `CLAUDE.md`'s lines, the `justfile` changes
(`integration` skipping `tests/integration/s3` without the variable, an `integration-s3` recipe,
MinIO for `bench-readme`), and when to redraw `docs/progress.svg` and `docs/bench/`.

## Approaches

| Question | Options | Chosen |
|---|---|---|
| `local`'s layout | (a) raw files, sidecar metadata; (b) **path layout, escaped names, header in the file**; (c) flat hashed names, key in the header; (d) xattrs | (b): atomic replacement of bytes and metadata in one rename, case- and normalization-safe, `List` by prefix is a walk. (a) can tear bytes and metadata; (c) makes `List` read every object's header; (d) is not on every file system (tmpfs, some containers) |
| Content type in `local` | keep it, guess from the extension (`mime` reads the OS's tables, differs by machine), refuse it | keep it, in the header |
| `List`'s shape | **`iter.Seq2[Info, error]`**; a page/cursor API; a channel | the iterator: ranges like a slice, pages hidden, stops cleanly; a cursor is Open item 4 |
| `Get`'s shape | **`(io.ReadCloser, Info, error)`**; an `Object` struct; a reader with an `Info()` method | three results: what `os.Open` + `Stat` give in one call, nothing new to learn |
| ETag in `memory`/`local` | a content hash; **random per `Put`**; none | random: opaque by contract, free |
| Parent/child keys | allow everywhere; **refuse where a directory must** | refuse in `memory` and `local` |

## Calls made by the designer

- Packages `objectstore/memory` and `objectstore/objectstoretest` inside the core module (the
  architecture design's `kvstore/memory`, `kvstore/kvstoretest`).
- No `internal` package shared across modules; the helpers drivers share are exported.
- `Put` returns no `Modified`; `List` returns no content type or ETag (one rule for all drivers).
- `ErrBodyRead` is `InvalidArgument` (a broken or oversized upload is the client's); `ErrAccessDenied`
  is `Internal`.
- `local`: `fsync` of the file and of its directory on every `Put`, permissions `0600`/`0700`, no
  setting for either; temporary files older than an hour removed at `Open`.
- `s3`: checksums when required; 3 attempts with backoff capped at 1 s; the bucket is checked at
  `Open`; static credentials.
- MinIO tests skip without the variable (the brief; PostgreSQL's integration module fails instead).

## Founder decisions

None yet.
