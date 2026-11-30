# config: design

Status: approved by the founder, 2026-11-29. Stage and directory only from `APP_ENV` and `CONFIG_DIR`; a plain secret in a stage file is forbidden by a written rule, not enforced in v1 (founder).

## Intent

A G3deon program loads its whole configuration once, in `cmd/<program>`, with one call:
`config.Load("api", &cfg)`. `config` finds the files and the stage. It reads the process environment,
the nearest `.env` file and the stage's YAML file (`configs/<service>/<stage>.yml`, where `APP_ENV`
picks the stage), opens the sealed secrets that file holds, and hands everything to `autoenv`, which
fills the struct and refuses bad settings. Nothing else in the program reads the environment
(`g3deon-architecture`, `references/config-and-logging.md`). Written from scratch on `autoenv`,
`encryption`, `fault` and `go.yaml.in/yaml/v3` (`CLAUDE.md`).

**Goals:** one call that loads a program's settings from the four layers the guide names; a stage
file that can hold secrets sealed (`enc:v1:…`, written by `g3 seal`) and safe to commit; a purpose
rule simple enough that `g3 seal` computes it from the file and the key alone; failures that name
the variable, the key, the field or the file, never a value.
**Non-goals:** filling the struct or checking values (`autoenv`'s job); writing sealed values (`g3 seal`, in
G3deon's tools repository); reloading while the program runs; JSON or TOML stage files; settings for
web apps (`@<org>/configs`, the TypeScript twin).
**Anti-goals:** a sealed text reaching a field as ciphertext; a setting's value, a key or a
plaintext in an error; the keyring in a file; a second reader of the environment in the program; a
program silently loading the wrong stage or no stage file.

## Approaches

The approaches differ in how the YAML file becomes the `map[string]any` that `autoenv.WithDocument` takes.

| Approach | Trade-off | Outcome |
|---|---|---|
| Decode into a `yaml.Node` tree and convert it ourselves: each scalar as the text written in the file, null as unset, lists and mappings as they are. Refuse what a settings file must not hold, and open sealed values at their path along the way | About 150 lines of our own. A string setting gets exactly what the file says (`version: 1.10` stays `1.10`). Each refusal has a fixed reason and a line, and no error from the library is ever wrapped. Duplicate keys and aliases are caught. | **Recommended** |
| `yaml.Unmarshal` into `map[string]any`, then walk it | Less code. But the decoder converts text: `1.10` becomes the float `1.1` and `0755` the integer `493` (checked on v3.0.6), and a string field reads `1.1` or `493`. Its errors quote keys and scalars (`resolve.go:151`, `decode.go:362`, `decode.go:845` in v3.0.6), so they cannot be wrapped and their line is lost. Aliases are expanded unseen. Non-string keys give a `map[any]any` that every later step must handle. | Rejected |
| Decode the file straight into the target with `yaml` tags, and the environment with `autoenv` separately | No conversion at all. But it makes two loaders with two sets of rules, and the layer order (environment over file) and strict keys would have to be rebuilt on top. | Rejected |

`go.yaml.in/yaml/v3` is the only candidate in the package table, so there is no benchmark. It is
pinned at `v3.0.6` (2026-10-13), the module the YAML organization maintains (`gopkg.in/yaml.v3`'s
successor). It has no dependencies of its own.

## The API

Module `go.g3deon.com/pkgs/config`: `autoenv`, `encryption`, `fault`, `go.yaml.in/yaml/v3`.

```go
// Load fills target, a pointer to a struct, from the environment, the nearest .env, the stage's
// file and the fields' defaults, in that order.
func Load(service string, target any, opts ...Option) error

// LoadPart is Load for one top-level section of the stage's file, for a command that reads only
// part of the configuration (cmd/migrate reads "database").
func LoadPart(service, section string, target any, opts ...Option) error

// Purpose is the purpose a sealed setting is sealed and opened with: "config:" + key, where key is
// the setting's dotted path from the file's root ("database.url"). g3 seal calls it.
func Purpose(key string) string

type Option func(*options)

func WithEnvironment(vars map[string]string) Option // replaces the process environment; nil is empty
func WithWorkingDir(dir string) Option              // where the search for configs/<service> starts
func WithKeysVariable(name string) Option           // the keyring's variable; default "CONFIG_KEYS"
```

Atta's server, installed under `/etc/atta`:

```go
var cfg app.Config // Log logger.Config `yaml:"log"`; Database sqlite.Config `yaml:"database"`; ...
err := config.Load("atta", &cfg)
// its systemd unit sets APP_ENV=production and CONFIG_DIR=/etc/atta: it reads /etc/atta/prod.yml
// (on macOS, CONFIG_DIR="/Library/Application Support/Atta"). Secrets such as a Hugging Face token
// come from the unit's environment.
```

A G3deon service in its repository runs `config.Load("api", &cfg)` from anywhere below the root.
`config` reads `<root>/configs/api/dev.yml` and `<root>/.env`. The image carries
`/app/configs/api/prod.yml`, sets `APP_ENV=production`, and has no `.env`.

### Where the files are

- **Service name:** 1 or more of `a-z`, `0-9`, `-`, `_`, starting with a letter or a digit. It
  becomes a path segment, so anything else (`""`, `../api`, `a/b`, `API`) is `ErrInvalidCall`.
- **The stage directory:** `CONFIG_DIR` from the environment when it is non-empty. A relative value
  is resolved against the working directory. Otherwise `config` looks for `configs/<service>`, a
  directory, in the working directory (`WithWorkingDir`'s, else the process's) and then in each
  parent up to the filesystem root. The first directory that holds it is the **root**. Found nowhere:
  `ErrNoConfigDir`. Symbolic links are not resolved: paths in errors are built from the working
  directory as given.
- **The `.env` file:** `<root>/.env`, read with `autoenv.ReadFile`. A missing file is empty, and its
  faults (`91507`, `91508`) are returned as they are. With `CONFIG_DIR`, no `.env` is read. That
  case is an image or an installed program, whose environment comes from the platform, and a `.env`
  in some parent directory of the working directory must not reach it.
- **The stage:** `APP_ENV` from the environment, else from `.env`, with spaces around it trimmed.
  `development` reads `dev.yml`, `test` reads `test.yml`, `production` reads `prod.yml`, in the
  stage directory. Unset, empty or anything else is `ErrStage`: there is no default stage, since a
  production process that lost its `APP_ENV` must not load `dev.yml`.
- **The stage file** must exist. A missing one is `ErrMissingFile`, because a wrong working
  directory or a forgotten file would otherwise leave every setting on its default. Another read
  failure is `ErrUnreadableFile`. A file that is empty or holds only comments is an empty document.
- `CONFIG_DIR` and the keyring variable are read from the environment only (a `CONFIG_DIR` in `.env`
  is ignored, since `.env` is found through it); `APP_ENV` from the environment or `.env`.

### The stage file

The file is decoded into a `yaml.Node` tree, and the tree is converted into a `map[string]any` for
`autoenv`. A scalar becomes the text as written (`node.Value`). A null (`~`, `null`, nothing) becomes
`nil`, which `autoenv` treats as unset. A sequence becomes `[]any`, and a mapping becomes
`map[string]any`. These are refused, each as `ErrInvalidFile` with a fixed `reason`:

| Reason | What | `key` | `line` |
|---|---|---|---|
| `syntax` | the parser refused the text; its message is dropped | — | when the parser gave one (`yaml: line N:`) |
| `several documents` | a second document (`---`), checked before the first is converted | — | the second document's |
| `not a mapping` | the document is a list or a scalar (decided before its items are converted, so `- !!binary aGk=` is this and not `unsupported tag`) | — | the value's |
| `invalid key` | a key that is not a non-empty plain string scalar without a `.`, whitespace, a control character or `enc:` anywhere in it: `1:`, `true:`, `"":`, `a.b:`, `a b:`, a complex `? [a]`, the merge key `<<` | the parent's path, when not the root | the key's |
| `duplicate key` | the same key twice in one mapping | the key's path | the second key's |
| `alias` | an alias (`*name`) anywhere | the path where it sits | the alias's |
| `sealed text not alone` | a scalar that holds `enc:` anywhere but is not exactly a sealed text once trimmed with `strings.TrimSpace` | the scalar's path (a list item's is its list's) | the scalar's |
| `unsupported tag` | a node whose tag is not `!!str`, `!!int`, `!!float`, `!!bool`, `!!null`, `!!timestamp`, `!!map` or `!!seq` (`!!binary`, `!custom`), or a tag that contradicts its node: a non-empty scalar tagged `!!null` (`!!null 5`), a scalar tagged `!!map` or `!!seq`, a mapping or a sequence under any other tag, so a written value never vanishes | the path where it sits | the node's |
| `not a section` | `LoadPart`'s section holds a scalar or a list | the section | the value's |

The tree is walked in document order, a key before its value, and the first refusal is returned. A
key's text never appears in an error unless the key is valid (an invalid key may be a pasted
secret). A scalar's text never appears in any error.

The keys go to `autoenv` with `WithEnvTagsOnly`, `WithEnvironment`, `WithVariables` (the `.env`
map), `WithDocument(document, "yaml")` and `WithStrictDocument`. A key that no field reads is
`autoenv`'s `ErrUnknownKey`, which is how a plain secret pasted into a stage file is caught when its
field has no `yaml` tag.

### Sealed settings

- **Where:** only in the stage file. A scalar is sealed when its text, with surrounding spaces and
  line breaks trimmed (`strings.TrimSpace` and nothing else), passes `encryption.IsSealed` (it starts with `enc:`). A scalar that holds `enc:` anywhere and is not exactly a sealed text in that sense (`"\u034fenc:v1:…"`, `see enc:v1 docs`) is refused as `sealed text not alone`, because a list of invisible characters can never be complete: the rule is the substring. The walk below applies the same substring rule to values. The trimmed text is
  opened, so `"  enc:v1:…"` and a block literal (`|`) are opened and never passed through. The
  plaintext replaces the scalar as it is. Any scalar can be sealed (`port: enc:v1:…` opens to
  `9090`). Keys are never sealed.
- **The purpose rule** (shared with `g3 seal`): `Purpose(key)` = `"config:" + key`, where `key` is
  the dotted path of the setting from the **file's root**: `database.url` for
  `database:\n  url: enc:…`. A list item's key is its list's path (`http.origins`), so items move
  within their list but not out of it; a mapping inside a list takes the list's path and its own keys, with no index (`a: [{b: enc:…}]` is `a.b`). The path is made of YAML keys, not Go field or variable names. The path does not depend on `LoadPart`, the service, the
  stage or the directory, so `g3 seal configs/api/prod.yml database.url` needs nothing but the file
  and the key. It is unambiguous because a key with a `.` is refused. The `config:` prefix keeps a
  setting's purpose from ever equaling a column's (`users.national_id`) if a project reused a key
  across keyrings. `Purpose` is exported so `g3 seal` calls it instead of copying the rule.
- **The keyring:** the text of the environment variable named by `WithKeysVariable`, by default
  `CONFIG_KEYS`, in `encryption.NewKeyring`'s format (`k2:<base64>,k1:<base64>`). It comes from the
  process environment, or `WithEnvironment`'s map, and never from a file. If `.env` holds it with a
  non-empty value, that is `ErrKeysInFile`, even when nothing is sealed. When set (non-empty), it is
  parsed on every load, even when nothing is sealed, so a broken keyring the operator set fails
  now, not on the day a sealed value is added: `ErrInvalidKeys` wraps `90901`. When unset, a load
  with nothing sealed succeeds, and the first sealed value is `ErrNoKeys`. The keyring is dropped
  when the load returns.
- **Opening:** sealed values are opened in document order, and the first failure (`90902`,
  `90903`, `90904`) is wrapped in `ErrOpen` with the stage file's path, the key and the line. Those
  faults carry the purpose and key ID, never the text. `LoadPart` opens only the sealed values in its
  section, so a command that reads `database` needs no keyring for another section's secrets.
- **Anywhere else, a sealed text is refused.** After `autoenv.Load` succeeds, `config` walks the
  filled target's values. It visits exported fields and embedded structs, follows non-nil pointers,
  enters nested structs that do not read themselves from text, and checks string-kind values and
  slices of them. The first value that holds `enc:` anywhere is `ErrSealedOutsideFile`,
  naming its Go `field`. That value came from the environment, `.env` or a `default` tag, where
  nothing opens it, and a field must never hold ciphertext. This walk reads values, not names: it
  does not repeat `autoenv`'s naming rules. A plain setting cannot hold `enc:`
  (`encryption`'s design), so a plaintext that does is refused too. Fields `autoenv` never fills
  (`env:"-"`, `json:"-"` without an env tag, unexported) are skipped. A string type that reads itself
  from text (`type Secret string` with `UnmarshalText`) is still a string and is checked. **Limit:**
  a *struct* type that reads itself from text (its pointer implements `encoding.TextUnmarshaler`) is
  opaque. `config` cannot see what it kept, so it is not checked. Such a type that holds secrets
  must refuse `enc:` text in its own `UnmarshalText`. Reaching into its unexported fields would mean
  walking the standard library's internals (`time.Time`, `netip.Addr`).
- **Sealed secrets and the guide.** A sealed setting has a `yaml` tag, or strict keys would refuse
  it, and that same tag would accept a plain value. Whether `config` should refuse a plain value
  there is question 1. Until it is answered, the rule is written, not enforced. The guide's sentence
  becomes, verbatim (the `g3deon-architecture` skill is updated in its own repository, not here):

  > **A secret has an `env` tag, and a `yaml` tag only when a stage file holds it sealed**
  > (`enc:v1:…`, written by `g3 seal` with `config.Purpose`): the environment or `.env` give it in
  > plain text, a stage file only sealed. `.env` holds only `APP_ENV` and secrets; the keyring that
  > opens sealed settings (`CONFIG_KEYS`) comes from the environment alone.

### `LoadPart`

`section` is a top-level key: non-empty, without a `.`, or it is `ErrInvalidCall`. The whole file
is read and checked, so a syntax error anywhere still stops the command. Only the section's mapping
goes to `autoenv`, so strict keys cover that section and other sections' keys are not refused. An
absent or null section is an empty document, and the part loads from the environment, `.env` and
defaults. A scalar or list is `ErrInvalidFile` `not a section`. Every other key the file holds is a
string (non-string keys are refused for the whole file), so `autoenv` never sees a `map[any]any`.
**`autoenv`'s faults name keys relative to the section** (`key=pool`, not `database.pool`), as the
part's struct sees them. They are returned as they are, like `Load`'s, and the doc says so. `config`'s
own faults always name full paths.

### Order of checks

`Load` and `LoadPart` return the first failure, in this order:

1. the service name, then the section name (`ErrInvalidCall`);
2. the environment, read once (`os.Environ`, or `WithEnvironment`'s map);
3. the stage directory (`ErrNoConfigDir`);
4. `.env` (`autoenv` `91507`/`91508`; skipped with `CONFIG_DIR`);
5. the keyring variable in `.env` (`ErrKeysInFile`), then the keyring, when set (`ErrInvalidKeys`);
6. the stage (`ErrStage`);
7. the stage file (`ErrMissingFile`, `ErrUnreadableFile`), then its decoding and conversion
   (`ErrInvalidFile`), then `LoadPart`'s section shape;
8. the sealed values, in document order (`ErrNoKeys`, `ErrOpen`);
9. `autoenv.Load` (its faults, `91501`–`91506`, returned as they are, so `fault.CodeOf` is
   `autoenv`'s code);
10. the filled target's values (`ErrSealedOutsideFile`).

A target may be partly filled when a load fails, as with `autoenv`; the program stops anyway. No
global state is read twice or written, so loads can run in parallel. No `*slog.Logger` is injected:
`config` runs before the logger exists (the logger's `Config` comes from it), and every failure is
returned for `cmd/<program>` to report as `app.startFailed`.

## Fault codes (module `911`)

`config`'s pairs never hold a setting's value, a key or a plaintext. A **file path** is not a value
and is named (`path`, `from`), as `autoenv` does, even when `CONFIG_DIR`'s text is part of it. The
values of `APP_ENV` and `CONFIG_DIR` themselves are never named. `key` is a dotted path from the
file's root, and `field` is a Go path (`Database.URL`).

| Code | Var | Kind | Message | Pairs |
|---|---|---|---|---|
| `91101` | `ErrInvalidCall` | `Internal` | Invalid call to config | `service`, `section`, or `option` (`WithKeysVariable`, given an empty name) |
| `91102` | `ErrStage` | `InvalidArgument` | APP_ENV does not name a stage | `variable` (`APP_ENV`), `options` (`development,test,production`) |
| `91103` | `ErrNoConfigDir` | `FailedPrecondition` | No configuration directory for the service | `service`, `from` (the working directory: the one the search started from, or the one `WithWorkingDir` gave when it cannot be made absolute; absent when the process's own cannot be read). The working directory is resolved only when `CONFIG_DIR` is relative or empty; when it cannot be, the fault wraps the `os` error |
| `91104` | `ErrMissingFile` | `FailedPrecondition` | The stage's settings file is missing | `path` |
| `91105` | `ErrUnreadableFile` | `Internal` | Cannot read the stage's settings file | `path`; wraps the `os` error |
| `91106` | `ErrInvalidFile` | `InvalidArgument` | The stage's settings file is invalid | `path`, `reason`, `key` (when known), `line` (when known) |
| `91107` | `ErrInvalidKeys` | `InvalidArgument` | The configuration keyring is invalid | `variable`; wraps `encryption`'s `90901` |
| `91108` | `ErrKeysInFile` | `InvalidArgument` | The configuration keyring is in a file | `variable`, `path` (the `.env`) |
| `91109` | `ErrNoKeys` | `InvalidArgument` | A sealed setting needs the configuration keyring | `variable`, `key`, `line` |
| `91110` | `ErrOpen` | `InvalidArgument` | Cannot open a sealed setting | `path`, `key`, `line`; wraps `90902`, `90903` or `90904` |
| `91111` | `ErrSealedOutsideFile` | `InvalidArgument` | A sealed value came from outside the stage's file | `field` |

The kinds say who fixes it. A bad call is the program's bug (`Internal`). A missing directory or
file is the deployment's state (`FailedPrecondition`). Settings, keys and sealed values are the
operator's input (`InvalidArgument`), so `ErrOpen` is `InvalidArgument` even though the
`encryption` fault it wraps is `Internal`: at startup, a seal that will not open means the wrong key
or a value moved to another key. `fault.Is` finds the wrapped `encryption` code. The YAML library's
errors are never wrapped (they quote content); the `os` error is (it names the path only).

## Files

```text
config/go.mod         module go.g3deon.com/pkgs/config, go 1.26.0; requires autoenv, encryption,
                      fault v0.0.0 (replace ../<sibling>) and go.yaml.in/yaml/v3 v3.0.6
config/doc.go         the package's doc comment: the layers, the files, sealed settings, Purpose
config/faults.go      the eleven codes
config/options.go     Option, WithEnvironment, WithWorkingDir, WithKeysVariable
config/load.go        Load, LoadPart: the order of checks, the call to autoenv
config/locate.go      the service name, the stage directory, .env, the stage and its file
config/document.go    the YAML tree into a map: the refusals, the sealed values' paths and lines
config/secrets.go     Purpose, the keyring, opening sealed values, the walk for sealed values
tests/units/config/   its own module (package config_test): helpers_test.go, locate_test.go,
                      load_test.go, document_test.go, part_test.go, secrets_test.go, example_test.go
docs/ERRORS.md        the 911 section and its codes
```

No benchmark: there is one candidate. No `fxconfig` or `otelconfig`: Atta uses neither, and loading
happens before an fx graph or a tracer exists.

## Calls made by the lead engineer

- **Sealed settings only in the stage file.** `autoenv`'s design sketched `config` unsealing the
  environment and `.env` maps. `config` cannot tell from `autoenv`'s API which variables the struct
  reads, and the process environment may hold another program's `enc:` text. So a sealed text that
  arrives any other way is refused after the load (`ErrSealedOutsideFile`), by a walk over values,
  not names. The environment and `.env` already hold secrets in plain text, so sealing there adds
  nothing. The walk does not enter a struct that reads itself from text (the stated limit).
- The purpose `"config:" + <dotted path from the file's root>`, a list item taking its list's path,
  and `Purpose` exported for `g3 seal`.
- The keyring variable `CONFIG_KEYS` by default, renamed with `WithKeysVariable` (the founder said
  "a variable the caller names"; the default keeps `config.Load("api", &cfg)` the whole call). Read
  from the environment only, refused in `.env`, parsed whenever set.
- Scalars passed as the text written in the file, not as the decoder's types; YAML decoded through
  `yaml.Node` with the eight refusals above (aliases, merge keys, custom tags, duplicate keys,
  several documents, and dotted keys refused).
- No default stage (`APP_ENV` unset is `ErrStage`); a missing stage file and a missing
  `configs/<service>` are failures; `APP_ENV` trimmed.
- The root is the first parent holding `configs/<service>`, and `.env` is read there only; with
  `CONFIG_DIR`, no `.env`.
- `WithWorkingDir` as the seam that tests, and a program with an unusual layout, use.
- `LoadPart`: a top-level section only; the whole file checked; `autoenv`'s faults with keys
  relative to the section, returned unwrapped like `Load`'s.
- `autoenv`'s faults returned as they are (not wrapped in a `911` code), so `fault.CodeOf` names the
  setting's real failure.
- The eleven codes, their kinds (`ErrOpen` as `InvalidArgument`), and file paths named in pairs.
- No logger injected; no fx or OpenTelemetry modules; no benchmark.

## Questions for the founder

1. **May a stage file hold a secret in plain text under a `yaml` tag?** A sealed setting needs a
   `yaml` tag, and that tag also lets a plain value through, which the guide's "secrets are
   env-only" used to stop.
   - **(a) Recommended for v1:** the written rule above, checked in review. It costs nothing, and
     Atta keeps every secret in its environment, so it uses no sealed setting.
   - **(b)** A `secret:"true"` tag that `config` enforces: a plain value at a secret field's key is
     refused. `config` must then know each field's YAML path, and only `autoenv`'s walk knows it.
     That needs either an exported `autoenv` function that names the fields carrying a tag (a
     change to a merged, untagged module) or a copy of `autoenv`'s key rules inside `config`, which
     would drift.

   If (b) is chosen, the plan gains one task, and `autoenv` gains that function first.

2. **Must code be able to name the stage and the directory?** The design takes `APP_ENV` and
   `CONFIG_DIR` from the environment only. That fits Atta's server if every process that reads
   settings starts under its systemd or launchd unit. But Atta's `init`, `start`, `stop` and
   `doctor` are not clients of the server (Atta's server design, §1). If one of them reads the
   settings from an operator's shell, it gets `ErrStage`. Code cannot help there: `WithEnvironment`
   replaces the whole environment, and `WithWorkingDir` expects a `configs/<service>` tree.
   - **Recommended:** nothing more in v1. Such a command reads the unit's environment file, or asks
     the running server.
   - **Otherwise:** add `WithDir(dir)` and `WithStage(stage)` as fallbacks used when the
     environment gives none. That is two more options and four more tests.
