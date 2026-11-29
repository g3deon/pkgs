# autoenv: design

Status: approved by the founder, 2026-11-29. `Export` is dropped (founder): where this document
describes `Export`, `Variable` or `export.go`, they are not built.

## Intent

`autoenv` fills a Go struct with settings: from environment variables named by the struct's `env`
tags (or derived from its `json` tags and field names in SNAKE_CASE), from a `.env` file's variables,
from a decoded document (the stage's YAML file, by its `yaml` tags), and from `default` tags; and it
refuses a missing required setting, a value that does not parse, a value outside its options and a
document key nothing reads, naming the variable. It is the engine under `config`, which owns where
files are and which stage applies.

It is a rewrite from scratch, in `pkgs`' style, of G3deon's `go.g3deon.com/autoenv` v1.1.0, keeping
what it does (founder). Its behaviors were learned from v1.1.0's README, doc and tests; no code is
copied. What is kept, dropped and changed is listed below.

**Goals:** one call that fills a struct from layered sources in a fixed order; a failure that names
the setting and its source, never its value; no global state, so loads can run in parallel and tests
need no `t.Setenv`.
**Non-goals:** decoding YAML or JSON (the caller decodes and passes a `map[string]any`, so the module
stays standard-library only); finding files or picking a stage (`config`); secrets (`config` with
`encryption`); watching for changes.
**Anti-goals:** a setting's value in an error or a log; a `.env` file that overwrites the process
environment; two ways to name a variable for the same field.

## Approaches

| Approach | Trade-off | Outcome |
|---|---|---|
| One function `Load(target, ...Option)`, sources as options, the process environment the default top layer | Small API; each call states its sources; no state to share | **Recommended** |
| A `Loader` value built once (`NewLoader(opts).Load(&cfg)`), as v1.1.0 | Reusable, but nothing is worth reusing between loads, and a package-level loader is global state | Rejected |
| A `Source` interface (environment, file, document as values) | Extensible to any source, but more types than the four sources need | Rejected (YAGNI) |

## The API

Module `go.g3deon.com/pkgs/autoenv`: standard library and `fault`.

```go
func Load(target any, opts ...Option) error
func Export(target any, opts ...Option) ([]Variable, error)
func ReadFile(path string) (map[string]string, error)

type Option func(*options)

func WithEnvironment(vars map[string]string) Option      // replaces the process environment (top layer)
func WithVariables(vars map[string]string) Option        // a layer below the environment; several: later wins
func WithDocument(document map[string]any, tag string) Option // a layer below the variables, keyed by `tag`
func WithStrictDocument() Option                         // a document key no field reads is refused
func WithPrefix(prefix string) Option                    // prepended to derived names only
func WithEnvTagsOnly() Option                            // only `env` tags name variables

type Variable struct {
	Name  string // the variable, e.g. HTTP_PORT
	Value string // as a variable carries it; a list joined by commas
	Key   string // its key in the document, e.g. http.port
}
```

### Where a value comes from

For each field, in this order, the first non-empty value wins:

1. the environment: the process's (`os.Environ`, read once per `Load`), or `WithEnvironment`'s map
   instead (a nil map is an empty environment, not the process's);
2. the variables: the maps given with `WithVariables`, a later map winning over an earlier one;
3. the document given with `WithDocument`, at the field's key;
4. the field's `default` tag.

An empty value counts as unset at every layer (v1.1.0's rule; platforms often set a variable to `""`
to mean "not set"). A field no layer gives keeps the value it had before `Load`.

### Names and keys

- **Variable name.** An `env` tag is the variable's whole name, wherever the field is nested: no
  prefix, no parent, no case change. Without an `env` tag, the name is derived: the `json` tag's name
  (what precedes a comma) or else the field's name, converted to SNAKE_CASE, joined to its parents'
  names with `_`, and preceded by `WithPrefix`'s prefix and `_`, all uppercased (`WithPrefix("app")` gives `APP_PORT`). With `WithEnvTagsOnly`, a
  field without an `env` tag has no variable (it can still have a document key).
- **SNAKE_CASE.** A word starts at an uppercase letter that follows a lowercase letter or a digit
  (`maxRetries` → `MAX_RETRIES`) and at the last letter of an uppercase run followed by a lowercase
  letter (`HTTPServer` → `HTTP_SERVER`), except when that lowercase letter is directly followed by a
  digit (`IPv4Config` → `IPV4_CONFIG`). `.` and `-` become `_`; anything else is kept.
- **Nested structs** are walked (a struct whose pointer implements `encoding.TextUnmarshaler`, such as
  `time.Time`, is a value, not walked); a struct field's own `env` tag, `json` tag or name is the parent name
  of its fields' derived names (`Database struct{ Host string }` → `DATABASE_HOST`). An embedded
  struct, exported or not, adds no parent name: its exported fields are walked as the parent's own,
  as in `encoding/json`, unless its `env` or `json` tag names it, which makes it a named field like
  any other (``Base `env:"DB"` `` gives `DB_REGION`). A `*struct` field is allocated only when one of
  its fields gets a value.
- **One home.** Two fields that name the same variable (derived or by `env` tag; `struct{ Base; Region string }`
  where `Base` has a `Region`, both `REGION`) are refused with `ErrUnsupportedType` (pairs `field`, the second
  field's Go path, and `variable`): a setting has one home. So do document keys: two leaf fields on one key,
  or a leaf on a key that is another field's section (`http` as a leaf and `http.port`), are refused the same way (pairs `field` and `key`).
- **Document key.** The tag named in `WithDocument` (the part before a comma) is the field's key; a
  struct field's key nests its fields' keys (`yaml:"http"` holding `yaml:"port"` is `http.port`); a
  struct field without that tag adds no level, and one tagged `-` leaves its fields without keys. A
  field without the tag, or tagged `-`, has no document key (`-,` is the key `-`, as in `yaml`).
- `env:"-"` or `json:"-"` (without an `env` tag) leaves a field out entirely; unexported fields are
  left out. A field with neither a variable nor a document key is left out.

### Types

`string`, `bool` (`strconv.ParseBool`), `int`…`int64` and `uint`…`uint64` (base 10, refused when out
of the type's range), `float32`, `float64`, `time.Duration` (`time.ParseDuration`), any type whose
pointer implements `encoding.TextUnmarshaler` (`time.Time` as RFC 3339, `slog.Level`, `netip.Addr`),
a slice of any of these (comma-separated, each item trimmed of spaces), and a pointer to any of these
(allocated when a value is given). Any other type on a field that has a variable or a document key
(a map, an array, a channel, an interface, a slice of slices or of pointers, a `[]byte`, whose text would be
ambiguous between numbers and characters) is refused by every `Load`, given a
value or not, because it is a bug in the struct. So is a struct type that contains itself, directly
or through pointers (`ErrUnsupportedType`): it has no finite set of variables.

A document value is turned into text as a variable would carry it: a string as is, a list as its
items joined by commas, a `float64` without an exponent (`1000000`, not `1e+06`, since JSON decodes
every number as one), a `time.Time` as RFC 3339 with its fractional seconds, anything else with
`fmt.Sprint`. A null, an empty list or a map (`map[string]any` or `map[any]any`) counts as unset.
Joining must not corrupt: a list item that holds a comma or is not a scalar (a null, a map, a list),
and a list given to a field that is not a slice, are refused with `ErrInvalidValue` (pairs as for any
value, with `source=document`).

### Tags

- `default:"8080"`: the value when no layer gives one; parsed and checked like any other.
- `required:"true"`: no layer and no default gives a non-empty value → `ErrMissing`.
- `options:"development,test,production"`: the value (each item, for a slice) must be one of them →
  `ErrNotAnOption`. The tag's items are trimmed of spaces, as values are (`options:"a, b"` accepts `b`).

### Failures

With `WithStrictDocument`, a document key no field reads is refused, and so is a section (a key whose
fields sit below it) that holds anything but a map or null (`http: 8080`), which would otherwise leave
every field under it on its default. A non-empty map under a field's own key is refused as the unknown key
`<key>.<first sorted subkey>` (`http.port.timeout`), since it would be unset without a word. A `map[any]any`
section is read like a `map[string]any` when all its keys are strings, else refused with `ErrInvalidValue`
(pairs `key`, the first non-string key under its section, and `source`).

`Load` checks, and returns the first failure, in this order: the target (a non-nil pointer to a
struct); every field's type, in field order; every field's value, in field order; then, with
`WithStrictDocument`, the document's keys in sorted order. A target may be partly filled when `Load`
fails; a program stops at that point anyway.

No error carries a setting's value, since an error is logged and a value may be a secret: a parser's
error (which quotes its input) is never wrapped. The pairs say where to look instead.

### The `.env` file

`ReadFile(path)` reads a file's variables without touching the process environment; `config` passes
them with `WithVariables`. A missing file is an empty map and no error (production has no `.env`).
Lines: blank, a comment (`#` first), or `KEY=value`, optionally after `export `. Spaces around the key
and the value are trimmed; a value in matching `'…'` or `"…"` is taken verbatim without its quotes; a
`#` preceded by a space or tab, outside quotes, starts a comment. A key is `[A-Za-z_][A-Za-z0-9_]*`. A
later line wins over an earlier one with the same key. A `\r` at a line's end is dropped. Any other
line (no `=`, a bad key, an unclosed quote, anything but a comment after a closing quote) is refused with its line
number, never its text.

### `Export`

`Export(target, opts...)` turns the document `WithDocument` gives into the variables that would give
the same settings, in field order, for a platform that takes variables only. It leaves out fields
without a variable name and keys the document does not set; with `WithStrictDocument` it refuses an
unknown key. It reads no environment, no variables and no defaults, and fills nothing.

### What `config` calls

`config` (module `911`) owns the stage and the files; `autoenv` owns the struct. For
`config.Load("api", &cfg)`:

```go
env := environment()                                      // os.Environ() as a map; unsealed by config
dotenv, err := autoenv.ReadFile(filepath.Join(dir, ".env")) // the nearest .env; unsealed by config
stage := env["APP_ENV"]                                   // else dotenv["APP_ENV"]: picks <stage>.yml
var document map[string]any                               // yaml.Unmarshal of configs/<service>/<stage>.yml
err = autoenv.Load(&cfg,
	autoenv.WithEnvTagsOnly(),
	autoenv.WithEnvironment(env),
	autoenv.WithVariables(dotenv),
	autoenv.WithDocument(document, "yaml"),
	autoenv.WithStrictDocument(),
)
```

`config.LoadPart` passes only its section of the document (`document["database"]`) and the part's
struct, so strictness covers that section and other sections' keys are not refused. `config` wraps
`autoenv`'s fault in its own (`fault.Wrap(err, ErrConfig...)`) or returns it as is; `fault.Is` finds
`autoenv`'s code either way. Sealed secrets are `config`'s: it unseals the two maps before `Load`
(secrets are `env`-only, so they reach a field only through them), and `autoenv` never knows.

## Fault codes (module `915`)

`915` is the next free module (architecture design). Pairs are given in this order, each only when
the field has it; values never appear.

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91501` | `ErrInvalidTarget` | `Internal` | The target is not a pointer to a struct | `type` (`%T`) |
| `91502` | `ErrUnsupportedType` | `Internal` | A field's type cannot be loaded | `field`, `type` (`variable` instead of `type`, for two fields on one variable; `key` instead, for two on one key) |
| `91503` | `ErrMissing` | `InvalidArgument` | A required setting is missing | `variable`, `key`, `field` |
| `91504` | `ErrInvalidValue` | `InvalidArgument` | A setting's value does not parse as its type | `variable`, `key`, `field`, `source`, `type` (only `key` and `source`, for a `map[any]any` with a non-string key) |
| `91505` | `ErrNotAnOption` | `InvalidArgument` | A setting's value is not one of its options | `variable`, `key`, `field`, `source`, `options` |
| `91506` | `ErrUnknownKey` | `InvalidArgument` | A document key is not read by any field | `key` |
| `91507` | `ErrUnreadableFile` | `Internal` | Cannot read the variables file | `path`; wraps the `os` error |
| `91508` | `ErrInvalidFile` | `InvalidArgument` | A line of the variables file is not a variable | `path`, `line` |

`field` is the Go path (`HTTP.Port`); `key` the document path (`http.port`); `source` one of
`environment`, `variables`, `document`, `default`; `type` the Go type (`int`, `[]time.Duration`). The
kinds say who fixes it: a setting is the operator's input (`InvalidArgument`); a bad target or field
type is the program's bug (`Internal`).

## Kept, dropped and changed from v1.1.0

| v1.1.0 | Here | Why |
|---|---|---|
| `env` tag exact only with `WithExactEnvTags`; otherwise prefixed, parent-joined and case-converted (`HTTP_HTTP_PORT`) | **Changed:** an `env` tag is always the whole name; `WithExactEnvTags` is gone | The README promised exact names; one rule instead of two |
| `WithOnlyEnvTag` (drops untagged fields, also from the document) + `WithExactEnvTags` (untagged fields read the document only) | **Changed:** one option, `WithEnvTagsOnly`, with the second meaning | `config` needs exactly that; the first meaning hid document fields |
| `json` tag names, SNAKE_CASE, nested names, `WithPrefix` | Kept; prefix only on derived names; `json:"x,omitempty"` now drops `,omitempty`; `OAuth2Token` gives `O_AUTH2_TOKEN` (was `OA_UTH2_TOKEN`) | The core of the library; the rest were bugs |
| Embedded struct named after its type (`BASE_X`) | **Changed:** no parent name | As `encoding/json`; an embedded struct is a mixin |
| Nested `*struct` | **Changed:** allocated when a field inside gets a value (v1.1.0 panicked on a nil one) | A bug |
| Types: scalars, `time.Duration`, `time.Time`, slices, pointers | Kept; **added** `encoding.TextUnmarshaler`, which also covers `time.Time` | `slog.Level` and `netip.Addr` settings without custom code |
| Integers parsed as 64-bit and truncated into `int8`… | **Changed:** out of range is `ErrInvalidValue` | A bug |
| Unsupported type fails only when a value arrives | **Changed:** fails on every `Load` | A struct bug should not wait for production's variables |
| Non-pointer target loads nothing, silently | **Changed:** `ErrInvalidTarget` | A bug |
| `default`, `required`, `options` tags | Kept; `options` checks each item of a slice (was the raw text) | A bug |
| Layers: environment, `WithVariables`, `WithDocument`, default; empty is unset | Kept; several `WithVariables`, later wins; **added** `WithEnvironment` | Tests without `t.Setenv`; `config` can unseal the environment first |
| `WithDocument`, `WithStrictDocument`, lists joined by commas, `Export`, `Variable` | Kept; floats without exponent | JSON's `1e+06` broke an `int` |
| `WithFiles`, `WithPath`, `WithPaths` (`.env`, `.env.local` via `os.Setenv`, failures only logged) | **Dropped** for `ReadFile` + `WithVariables` | A file overwrote the real environment, against the stated order; a failure must stop the load |
| `ParseEnvFile(io.Reader)` | **Changed:** `ReadFile(path)`; a missing file is empty | `config` reads a path; one way to read a file |
| `.env`: malformed lines skipped; `#` anywhere outside quotes cuts the value | **Changed:** malformed lines refused; `#` starts a comment only after a space | `PASSWORD=abc#123` lost `#123`; a pasted multi-line secret passed silently |
| `WithIgnores`, field paths to skip | **Dropped** for `env:"-"` | One way to leave a field out |
| `Logger` interface, `WithLogger`, `WithVerbose`, printing to stdout | **Dropped** | Nothing to log: failures are returned; `config` logs |
| Package-level `Load` over a global loader, `NewLoader`, `Loader` | **Changed:** `Load(target, ...Option)`, no global | No global state |
| `errors.New` sentinels, `*FieldError`, `IsUnsupportedKindError`, `ErrNilLoader`, `ErrNilInput` | **Changed:** faults `91501`–`91508`; `fault.Is` | `pkgs`' errors |
| Errors quote the value (`PORT="eighty": …`) | **Changed:** never | A value may be a secret |
| Tests next to the code, on unexported helpers | **Changed:** `tests/units/autoenv`, through the public API only | `pkgs`' layout |

## Files

```text
autoenv/go.mod        module go.g3deon.com/pkgs/autoenv; requires fault v0.0.0 (replace ../fault)
autoenv/doc.go        the package's doc comment
autoenv/errors.go     the eight codes
autoenv/options.go    Option and the With functions
autoenv/load.go       Load: the target, the layers, tags, failures
autoenv/fields.go     the struct walk: names, keys, types
autoenv/snake_case.go SNAKE_CASE
autoenv/value.go      text into a field's type
autoenv/document.go   document lookup, text of a document value, unknown keys
autoenv/export.go     Export, Variable
autoenv/dotenv.go     ReadFile
tests/units/autoenv/  its own module (package autoenv_test): load_test.go, names_test.go,
                      types_test.go, document_test.go, dotenv_test.go, example_test.go
docs/ERRORS.md        the 915 module and its codes
```

No benchmark (standard library only, no candidates). No opt-in modules: `autoenv` uses neither fx nor
OpenTelemetry.

## Calls made by the lead engineer

The function API without a `Loader`; `WithEnvironment`; several `WithVariables` with the later
winning; `env` tags always exact and the prefix only on derived names; `WithEnvTagsOnly`'s meaning;
embedded structs without a parent name; `encoding.TextUnmarshaler`; unsupported types refused on
every load; the first failure only, in the stated order; no value in any error; the pairs and kinds
of `91501`–`91508`; `.env` rules (malformed lines refused, `#` after a space, missing file empty);
a strict document refusing a scalar where a section is read; dropping files-as-options, ignores, the logger and verbose mode; keeping `Export`.

## Questions for the founder

1. **`Export`**: v1.1.0 has it "for a platform that takes variables only", but the guide ships
   `configs/` in the image and no G3deon program is known to call it. Keep it (planned, about 30
   lines and two tests) or drop it? Dropping it removes `export.go`, `Variable`, `TestExport`,
   `TestExport_StrictUnknownKey` and `ExampleExport` from the plan, nothing else.
