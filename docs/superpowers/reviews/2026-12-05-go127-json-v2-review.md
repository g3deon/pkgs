# Review: the Go 1.27 json v2 changes to `messaging` and `currency`

- **Reviewer:** an independent Opus reviewer who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** the diff `c8729cc..1fccada` on `ci/go-1.27`: commit `417a37d` (`messaging/json.go`, `messaging/json_field_v1.go`, `messaging/json_field_v2.go`, `tests/units/messaging/json_path_test.go`, and the `currency` comments and tests) and commit `1fccada` (the currency design doc). `.github/` was not reviewed.
- **Toolchain:** Go 1.27.4 (`windows/amd64`, `GOTOOLCHAIN=local`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race` and no cgo on this machine; the coordinator's `just check -race` run on macOS is not repeated here.
- **Sources read:** `go doc -all` of both packages (before and after), `docs/ERRORS.md`, `docs/CONVENTIONS.md`, the diff, and Go 1.27.4's `src/encoding/json`: `v2_inject.go` (`transformUnmarshalError`), `v2_decode.go`, `v2_options.go`, `v2/errors.go`, `v2/fields.go`, `v2/fold.go`, `jsontext/state.go`, and the json v1 `decode.go` (`addErrorContext`, `object`).

## Verdict

**Ready after the listed fixes.** J-1 (Blocker) and J-2 to J-4 (Important) must be fixed before `messaging` is tagged from this branch. J-8 (Important) lies outside this diff and needs its own ticket (`httpserver`). The Minor findings are recommended. The `currency` half is ready as it is (J-9 is a Minor robustness nit); its one behaviour change is already flagged in the design doc as open for the founder.

The privacy rule holds on json v2. Under every input I tried (a 59-case parity corpus, two coverage-guided fuzz targets, hostile paths), `field` is always a sequence of the type's own names. The walker can only emit names it reads from `T`'s struct tags or Go names, so it never leaks a map key, an index or a payload value. The defect is that it can name the **wrong** field, and an attacker or an ordinary type can trigger it:

- a nested type with its own `UnmarshalJSON`, such as `currency.Amount` or the common "alias" idiom (J-1);
- a map key that contains a dot (J-2).

## What json v2 really reports (Go 1.27.4)

In v2 mode, `encoding/json.Unmarshal` runs `encoding/json/v2` with `DefaultOptionsV1()` and legacy error semantics. `transformUnmarshalError` (`src/encoding/json/v2_inject.go:69`) turns the `*jsonv2.SemanticError` into an `UnmarshalTypeError` like this:

- `Field` is the error's `JSONPointer` with the leading `/` removed and every `/` replaced by `.`. The tokens keep their JSON Pointer escapes, so `"a/b"` becomes `a~1b` and `"x~y"` becomes `x~0y`.
- The tokens are the **payload's** member names as they were spelled in the body. They include every array index and every map key.
- `Struct` is the root type's name, not the innermost struct's.
- An error returned by a v1-style `UnmarshalJSON`/`UnmarshalText` method is passed on verbatim ("Historically, errors from Unmarshal methods were never wrapped…"). So when a method returns an `UnmarshalTypeError` of its own, its `Field` is relative to the method's type, and nothing records where that type sits in the body.
- With `ReportErrorsWithLegacySemantics(false)`, the same failure comes back as a `*jsonv2.SemanticError` whose `JSONPointer` is the **outer** path (`/total`) and whose `Err` is the method's own `*json.UnmarshalTypeError` (Field `currency`). I checked this on Go 1.27.4; the fix for J-1 relies on it.
- Case-insensitive matching in v1 mode uses `strings.EqualFold` (`MatchCaseSensitiveDelimiter` is on), so dashes and underscores are not ignored. The walker's fold pass agrees with that.

## Findings

### J-1 — Blocker — a nested `UnmarshalJSON` makes `field` name a wrong field under json v2

`messaging/json_field_v2.go:23` (`typeFieldPath`) and `messaging/json.go:44`.

The implementer accepted that "a nested type with its own `UnmarshalJSON` leaves `field` out under v2". That is only true when the method's relative path matches none of `T`'s root fields. When it does match one, the walker reports that root field, which is a different field from the one at fault.

Reproduction (Go 1.27.4, default setting; a probe program in the scratch worktree):

```go
type Payment struct {
	Currency string          `json:"currency"`
	Total    currency.Amount `json:"total"`
}
// body {"total":{"amountMinor":5,"currency":214}}
// json v2: UnmarshalTypeError.Field = "currency"  ->  ErrDecode field=currency   (wrong: Payment.Currency is fine)
// json v1: Field = "total.currency"               ->  ErrDecode field=total.currency

type Line struct{ ID, Qty int } // tags "id", "qty"
func (l *Line) UnmarshalJSON(b []byte) error { type alias Line; a := alias{Qty: 1}; if err := json.Unmarshal(b, &a); err != nil { return err }; *l = Line(a); return nil }
type Order struct {
	ID    string `json:"id"`
	Lines []Line `json:"lines"`
}
// body {"id":"o1","lines":[{"id":"x"}]}
// json v2: field=id          json v1: field=lines.id
```

`currency.Amount` comes from this very repository, and the alias pattern is the usual way to give a struct defaults. Both are likely in event types. The doc (`doc.go:133`) promises "the path from the body to the value", so a dead-letter that points at a sound field sends whoever reads it the wrong way.

**Required fix:** on json v2, take the outer path from json v2's non-legacy error instead of the dotted legacy `Field`. Only on the failure path, once `json.Unmarshal` has returned an `*UnmarshalTypeError`, so the success path and the "Wrong type" / "Malformed JSON" choice stay exactly as they are:

1. Decode again into a fresh `T` with `jsonv2.Unmarshal(body, &v, json.DefaultOptionsV1(), json.ReportErrorsWithLegacySemantics(false))`. `encoding/json/v2` can be imported in the `goexperiment.jsonv2` file.
2. Walk the `SemanticError.JSONPointer` **token by token**: split on `/` and unescape `~1` and `~0`. The tokens are unambiguous, so a dotted key no longer needs any guessing.
3. If `errors.As(se.Err, &inner)` finds a method's `*json.UnmarshalTypeError`, continue from the type the pointer reached with the inner `Field`, using the current dot-splitting walk. Stop at the outer path if that part does not match uniquely (see J-2).

This also removes the first accepted limit: `{"total":"x"}` becomes `total`, and `{"total":{…"currency":214}}` becomes `total.currency`, as on v1.

If the re-decode is not wanted, the minimum safe change is to leave `field` out whenever the error may come from a method. I could find no reliable test for that on the legacy error: `Struct` holds the method's inner root name, but it is empty for unnamed types. So the re-decode is the recommended fix.

Tests to add: both reproductions above, in `tests/units/messaging/json_path_test.go`, expecting `total.currency` and `lines.id` (or no pair, if the fallback is chosen), and never `currency` or `id`.

### J-2 — Important — a dotted map key steers the walk to a wrong field

`messaging/json_field_v2.go:85-94` (the map case tries the shortest key first and returns the first full match).

json v2 joins the tokens with `.`, so a key with a dot in it is ambiguous. The walker settles that by taking the first split that matches all the way, and that split can name another field:

```go
type ambLeaf  struct{ N int `json:"n"` }
type ambInner struct {
	A ambLeaf `json:"a"`
	N int     `json:"n"`
}
type Amb struct{ M map[string]ambInner `json:"m"` }
// body {"m":{"x.a":{"n":"s"}}}       (the wrong value is Inner.N)
// json v2: Field "m.x.a.n"  ->  field=m.a.n   (wrong)
// json v1:                       field=m.n
```

The sender picks the map key, so the sender can pick which of the type's fields the refusal names. No payload leaves the process, but the pair stops being evidence.

**Required fix:** J-1's token walk removes the ambiguity for every path the decoder builds. Whatever dotted part is still walked (the method's inner `Field`) should be accepted only if it is unique: compute the set of name sequences that match fully (memoise successes as well as failures, and stop at two distinct results) and leave `field` out when there are two. Also check that the walk ends on the type in `UnmarshalTypeError.Type`, after dereferencing pointers on both sides. That check alone drops the variant where `ambLeaf.N` is a `string`.

Test to add: the `Amb` case above, expecting `m.n` (with the token walk) or no pair. It must never be `m.a.n`.

### J-3 — Important — the documented contract does not say what changed under json v2

`messaging/doc.go:128-140`, the `JSON` comment at `messaging/json.go:18-25`.

`currency`'s doc was updated for json v2; `messaging`'s was not. Today the doc says the pair is left out only "when the wrong type is the body itself". On Go 1.27 it is also left out:

- inside a type with its own `UnmarshalJSON` (until J-1 is fixed);
- for `json.Number` (`{"num":{}}` gives `num` on v1 and nothing on v2);
- for a decoder path longer than 1,024 bytes, such as a legitimate 1.1 KB map key;
- for a case fold that changes the UTF-8 length (J-5).

On top of that:

- An embedded struct's fields are named `id` on v2 but `Base.id` on v1. v1 also adds an unexported embedded type's name (`inner2.Deep.id`).
- The *reason* changes between settings: a bad `,string` value or a number into a `time.Time` is `Wrong type` with a field on v2, and `Malformed JSON` on v1.

**Required fix:** after J-1 and J-2, write in `doc.go` (and in short in `JSON`'s comment) the cases where the pair is left out, the embedded-struct naming on each setting, and the reasons that differ by setting. Say that the pair is built from the type and is never the decoder's own text.

### J-4 — Important — the new tests leave most of the walker unchecked (33% of `json_field_v2.go`'s non-equivalent mutants killed)

`tests/units/messaging/json_path_test.go`.

18 of the 36 non-equivalent mutants survive, all of them in `json_field_v2.go` (see the mutation table). The tests that would kill them are cheap:

| Survivor(s) | Test to add (json v2; v1 noted where it differs) |
|---|---|
| M08, M21 (fold before exact) | `struct{A int "json:\"name\""; B string "json:\"NAME\""}` with `{"NAME":5}` gives `NAME`, not `name` |
| M14 (no empty key) | `{"byKey":{"":{"qty":"s"}}}` gives `byKey.qty` |
| M15 (a key cannot end the path) | `struct{MV map[string]int "json:\"mv\""}` with `{"mv":{"secret":"s"}}` gives `mv` |
| M13 (a key may end anywhere) | `Amb` with `{"m":{"za":{"n":"s"}}}` gives `m.n` |
| M19 (a name matches as a prefix) | `struct{A leaf "json:\"a\""; AB int "json:\"ab\""}` with `{"ab":"x"}` gives `ab` |
| M20, M22 (no JSON Pointer escaping) | a tag `json:"x~y"` with `{"x~y":"s"}` gives `x~y`, and `json:"a/b"` with `{"a/b":"s"}` gives `a/b` |
| M26 (unexported fields listed) | `struct{ x leaf; X int }` with `{"x":"s"}` gives `X` |
| M33 (`seen` never grows) | `type Node struct{ *Node; V int "json:\"v\"" }` with `{"v":"x"}` gives `v` and returns |
| M24, M32 (no promotion) | an embedded `Base{ID int "json:\"id\""}` with `{"id":"x"}` gives `id` on v2 and `Base.id` on v1 (constant per build tag, as in `currency`) |
| M27, M28 (tag options) | `Qty int "json:\"qty,omitempty\""` and `Q int "json:\",omitempty\""` give `qty` and `Q` |
| M29 (digit 9) | `{"lines":[{},{},{},{},{},{},{},{},{},{"qty":"s"}]}` gives `lines.qty` |
| M01 (cap) | a map key of 500 bytes still gives `m.qty`, and one of 1,100 bytes gives no pair (the documented cap) |
| M07, M16 (memo off) | a time bound (say 1 s) on a path that is exponential without the memo. Without the memo, `strings.Repeat("p.", 511)+"q"` over a recursive `P *T` field did not finish in 120 s, where the memo takes 2.6 ms. Through `JSON`: a type `rec{ M map[string]rec "json:\"m\""; N int "json:\"n\"" }` with a key of `"m."` × 300 + `"z"` |

M02, M03, M11, M12, M23 and M25 are equivalent: no path the decoder builds tells them apart (details in the table).

### J-5 — Minor — case folds that change the UTF-8 length are not matched

`messaging/json_field_v2.go:108-118` (`segmentLen` slices `rest[:len(name)]`).

`{"Kelvin":"x"}` with `K` = U+212A KELVIN SIGN (3 bytes), into `json:"kelvin"`, matches under json, which uses `strings.EqualFold`. v1 reports `kelvin`; the walker compares a 6-byte head with an 8-byte segment and leaves the pair out. The same goes for `ſ` (U+017F) against `s`. The result is safe but differs from v1.

**Fix:** find each candidate segment end (a `.` or the end of the path) and compare the whole candidate with `strings.EqualFold`, instead of slicing by the name's byte length.

### J-6 — Minor — `walk` loops forever on a self-referential pointer type

`messaging/json_field_v2.go:50-52`.

For `type P *P`, `t.Elem() == t`, so `for t.Kind() == reflect.Pointer { t = t.Elem() }` never ends. `typeFieldPath(reflect.TypeFor[struct{ X P "json:\"x\"" }](), "x")` did not return in 3 s (checked). JSON cannot reach it today, because `encoding/json` itself overflows the stack on such a type on both settings. It is still a latent hang in a function that now runs on every refusal.

**Fix:** stop when `t.Elem() == t`, or bound the loop.

### J-7 — Minor — the build tag names the experiment, not the behaviour

`messaging/json_field_v1.go:1`, `messaging/json_field_v2.go:1`.

When Go retires the `jsonv2` experiment, the `goexperiment.jsonv2` tag will no longer be set, as happened with `rangefunc`. The identity file would then build and pass json v2's raw path (map keys, indices) into the pair. `json_path_test.go` would fail at that toolchain bump, so it would not go unnoticed.

**Fix (recommended):** a single file with no build tags that always walks. Teach the walker v1's embedded Go-name segments, so a v1 path such as `Base.id` also matches, or decide to emit `id` on both settings. That would also make the "built from the type" sentence true on both.

### J-8 — Important (follow-up, outside this diff) — `httpserver` passes json v2's raw path to clients

`httpserver/decode.go:101`: `invalidField(cut(fieldOrBody(typeErr.Field), maxFieldBytes), "Wrong type")`.

`httpserver` is also published and was not adapted. On Go 1.27 its client-visible `Fields` key for a wrong type is now the payload's path, with indices, map keys and the payload's spelling (`lines.3.qty`, `byKey.k1.qty`, `ORDERID`). For an `Amount` it is the relative path, which can be wrong (`currency` instead of `premium.currency`; the currency design doc records only the `amountMinor` side). `docs/ERRORS.md:61` points at a "Bodies" section that does not exist.

**Fix:** a ticket of its own: reuse J-1's type walk, or document the new keys. Not a blocker for this commit, but the founder's Go 1.27 ruling covers every module.

### J-9 — Minor — the currency probe's error has a nil `Type`

`tests/units/currency/outer_path_test.go:30`.

`&json.UnmarshalTypeError{Value: "string", Field: "inner"}` has `Type == nil`, and `UnmarshalTypeError.Error()` calls `e.Type.String()` on both settings. A toolchain that formats the error while passing it on would panic in the probe instead of failing it.

**Fix:** set `Type: reflect.TypeFor[string]()`.

### J-10 — Minor — the v1 file's comment overstates what json v1 reports

`messaging/json_field_v1.go:7-8` says that v1 "already reports the path of the type's own JSON names". It does not quite: v1 puts the embedded field's Go name (`Base.id`) and an unexported embedded type's name (`inner2.Deep.id`) in the path (`decode.go:731`). These are Go names, never payload, so the privacy rule holds. But "the path from the body" (`doc.go:133`) does not hold on v1 either.

**Fix:** say so in the comment and in J-3's doc text.

## `currency`

- **The edited blind test (`TestBlindAmtUnmarshalJSONFieldPath`) is legitimate.** The v0.1.0 doc header the blind tester saw attributed the prefix to "the outer decoder", which is `encoding/json`'s behaviour, and said the errors are "returned as they are". The package cannot add the outer path on json v2 without new API: `UnmarshalJSONFrom` with a `jsontext.Decoder`, which would be an exported method. So the test was asserting json v1's internals, not the package's design. The edit keeps every case and tightens the assertion (`te.Field != want` as well as the text), and the `// edited:` comment gives the reason.
- That said, the documented behaviour of a tagged module does change: `httpserver` now answers `Fields{"amountMinor": …}` where it answered `premium.amountMinor`. The design doc marks it "Open for the founder", which is the right place. The founder should rule before `currency` is released from this branch.
- **The probe does pin the toolchain.** Flipping `outerDecoderPrefixes` in `outer_path_v2_test.go` (default build) fails `TestOuterDecoderPrefixesAsTheBuildSettingSays`, `TestBlindAmtUnmarshalJSONFieldPath` and nine subtests of `TestAmount_JSON_Unmarshal`. Flipping it in `outer_path_v1_test.go` under `nojsonv2` fails the same tests. The probe reproduces the mechanism `Amount` relies on: a method's `UnmarshalTypeError` with its own `Field`.
- The `amount_text.go` and `doc.go` comments are accurate against `v2_inject.go`.

## Style, conventions and API

- **API:** `go doc -all` of `messaging` is byte-identical at `c8729cc` and at HEAD. `currency` differs only in the two doc paragraphs above, and no exported identifier changed.
- **File names:** `json_field_v1.go`, `json_field_v2.go`, `outer_path_v1_test.go`, `outer_path_v2_test.go` and `json_path_test.go` are snake_case.
- **Build tags:** each pair covers both settings exactly once. `go vet` is clean on both settings for `messaging`, `tests/units/messaging` and `tests/units/currency`. `gofmt -l` lists nothing.
- **Comments:** they say why (the cap, the memo, the `seen` list, why a missing pair is safe).
- **Fault pairs:** unchanged in shape (`topic`, `type`, `reason`, and `field` only when non-empty).
- **Examples rule (`CONVENTIONS.md`):** not affected.

## Parity table (json v1 `nojsonv2` against json v2 default, Go 1.27.4)

Only the rows that differ, plus representative equal rows. The full 59-row output came from a probe program in the scratch worktree (removed); every row can be rebuilt from the body and type shown. "raw" is `UnmarshalTypeError.Field`; "pair" is the `field` of `ErrDecode`.

| Case | Body | v1 pair | v2 raw | v2 pair | Verdict |
|---|---|---|---|---|---|
| Amount inner field, clashing root name | `{"total":{"amountMinor":5,"currency":214}}` | `total.currency` | `currency` | `currency` | **Bug (J-1)**: wrong field |
| alias `UnmarshalJSON`, clashing root name | `{"id":"o1","lines":[{"id":"x"}]}` | `lines.id` | `id` | `id` | **Bug (J-1)**: wrong field |
| dotted map key | `{"m":{"x.a":{"n":"s"}}}` | `m.n` | `m.x.a.n` | `m.a.n` | **Bug (J-2)**: wrong field |
| Amount inner field, no clash | `{"total":{"amountMinor":"5",…}}` | `total.amountMinor` | `amountMinor` | none | Accepted limit 1; J-1's fix removes it |
| Amount not an object | `{"total":"x"}` | `total` | `""` | none | Accepted limit 1 |
| alias, element not an object | `{"lines":[5]}` | `lines` | `""` | none | Accepted limit 1 |
| embedded promoted | `{"id":"x"}` | `Base.id` | `id` | `id` | Accepted limit 2; v2 matches the doc better (J-3, J-10) |
| embedded pointer | `{"id":"x"}` | `Base.id` | `id` | `id` | Accepted limit 2 |
| unexported embedded, nested | `{"Deep":{"id":"x"}}` | `inner2.Deep.id` | `Deep.id` | `Deep.id` | Accepted limit 2 |
| `,string`, not a number | `{"q":"abc"}` | none, **Malformed JSON** | `q` | `q`, Wrong type | Acceptable; document (J-3) |
| `,string`, not a string | `{"q":5}` | none, **Malformed JSON** | `q` | `q`, Wrong type | Acceptable; document |
| number into `time.Time` | `{"t":5}` | none, **Malformed JSON** | `t` | `t`, Wrong type | Acceptable; document |
| bad `json.Number` | `{"num":"abc"}` | none, **Malformed JSON** | `""` | none, Wrong type | Acceptable; document |
| object into `json.Number` | `{"num":{}}` | `num` | `""` | none | Safe loss; document (J-3) |
| map key of 1,100 bytes | `{"m":{"k…k":{"qty":"s"}}}` | `m.qty` | 1,108 bytes | none | Safe (cap); document |
| Kelvin-sign fold | `{"Kelvin":"x"}` | `kelvin` | `Kelvin` | none | Minor (J-5) |
| payload spelling | `{"oi":"x"}`, `{"A/B":"x"}`, `{"ÉTÉ":"x"}` | `OI`, `a/b`, `été` | `oi`, `A~1B`, `ÉTÉ` | `OI`, `a/b`, `été` | Equal |
| escapes | `{"a/b":…}`, `{"x~y":…}` | `a/b`, `x~y` | `a~1b`, `x~0y` | `a/b`, `x~y` | Equal |
| tag with a dot, and `a`→`b` | `{"a.b":{"qty":"x"}}`, `{"a":{"b":{"qty":"x"}}}` | `a.b.qty` | `a.b.qty` | `a.b.qty` | Equal (the string is the same either way) |
| case collision | `{"NAME":5}`, `{"name":"x"}`, `{"Name":"x"}` | `NAME`, `name`, `name` | same spelling | `NAME`, `name`, `name` | Equal |
| maps (dots, `/`, `~0`/`~1`, empty, unicode keys) | `{"m":{"a.qty.b":…}}` and others | `m.qty` | key included | `m.qty` | Equal; no key leaks |
| map value wrong (empty key too) | `{"mv":{"secret":"s"}}` | `mv` | `mv.secret` | `mv` | Equal |
| slices, arrays, top-level slice/map | `{"cplx":{"x":[{"k.1/~":[{"qty":"s"}]}]}}`, `[{"qty":1},{"qty":"s"}]` | `cplx.x.qty`, `qty` | indices and keys included | same as v1 | Equal |
| non-empty interface, `net.IP`, `Duration`, `Currency` | | `n`, `ip`, `Dur`, `cur` | same | same | Equal |
| body itself | `"x"`, `[1]` | none | `""` | none | Equal |

## Mutation table

Mutants of `messaging/json_field_v2.go` (M), `messaging/json.go` (J) and `messaging/json_field_v1.go` (V), each run against `go test -count=1 ./...` in `tests/units/messaging`. J07, V01 and V02 ran under `GOEXPERIMENT=nojsonv2`; the rest ran on the default setting.

| ID | File | Mutation | Result | Killed by / note |
|---|---|---|---|---|
| M01 | v2 | `maxFieldPath` 1024 → 64 | **Survived** | real: no test with a legitimate path over 64 bytes |
| M02 | v2 | no early return for an empty `field` | Survived | equivalent: `walk` of `""` gives `""` |
| M03 | v2 | ignore `walk`'s `ok` | Survived | equivalent: a failed walk returns nil names |
| M04 | v2 | join with `/` | Killed | `TestJSON_FieldPairNeverFollowsThePayloadPath`, `TestBlindJSONRefusals` |
| M05 | v2 | no pointer dereference in `walk` | Killed | `TestJSON_FieldPairNeverFollowsThePayloadPath` |
| M06 | v2 | end of path is a failure | Killed | `TestJSON_WrongType`, `TestBlindJSONRefusals` |
| M07 | v2 | memo never read | **Survived** | real: the 511-deep recursive path then runs over 120 s |
| M08 | v2 | fold pass only | **Survived** | real: no case-collision test |
| M09 | v2 | exact pass only | Killed | `TestJSON_FieldPairIsTheTypesJSONName` |
| M10 | v2 | drop struct names | Killed | `TestJSON_WrongType` and three more |
| M11 | v2 | an index may be empty | Survived | equivalent for the paths the decoder builds |
| M12 | v2 | an index may be followed by anything | Survived | equivalent for the paths the decoder builds |
| M13 | v2 | a map key may end anywhere, not only at a dot | **Survived** | real |
| M14 | v2 | no empty map key | **Survived** | real |
| M15 | v2 | a map key cannot end the path | **Survived** | real |
| M16 | v2 | memo never written | **Survived** | real (as M07) |
| M17 | v2 | `skipDot` does not skip | Killed | `TestJSON_WrongTypeInASliceNeverHoldsTheIndex` and three more |
| M18 | v2 | segment boundary inverted | Killed | `TestJSON_FieldPairIsTheTypesJSONName` and three more |
| M19 | v2 | a name matches as a prefix | **Survived** | real |
| M20 | v2 | names not escaped as JSON Pointer tokens | **Survived** | real: no tag holds `/` or `~` |
| M21 | v2 | exact flag inverted (fold first) | **Survived** | real (as M08) |
| M22 | v2 | `~` not escaped | **Survived** | real |
| M23 | v2 | `json:"-"` not skipped | Survived | equivalent: a skipped member never errs, and a `-,` field has the same name |
| M24 | v2 | embedded structs not promoted | **Survived** | real: no embedded-struct test |
| M25 | v2 | `seen` bypassed for 64 levels | Survived | equivalent (only slower on a self-embedding type) |
| M26 | v2 | unexported fields listed | **Survived** | real: `struct{ x leaf; X int }` with `{"x":"s"}` would name `x` |
| M27 | v2 | `json:",omitempty"` keeps an empty name | **Survived** | real |
| M28 | v2 | tag options not cut | **Survived** | real |
| M29 | v2 | digit `9` not an index | **Survived** | real |
| M30 | v2 | index added to the names | Killed | `TestJSON_WrongTypeInASliceNeverHoldsTheIndex` and three more |
| M31 | v2 | map key added to the names | Killed | `TestBlindJSONFieldNeverHoldsMapKey` and three more |
| M32 | v2 | embedded struct treated as a named field | **Survived** | real (as M24) |
| M33 | v2 | `seen` never grows | **Survived** | real: a self-embedding `*Node` would overflow the stack |
| J01 | json.go | use the decoder's raw `Field` | Killed | `TestBlindJSONFieldNeverHoldsMapKey` and three more |
| J02 | json.go | always add `field`, even empty | Killed | `TestJSON_WrongTypeAtTheRoot` and two more |
| J03 | json.go | never a type error | Killed | four tests |
| J04 | json.go | `TypeFor[*T]` | Killed | `TestJSON_TypePair`, `TestJSON_Malformed` |
| J05 | json.go | pair from `typeErr.Field` | Killed | four tests |
| J06 | json.go | `typ.Name()` for `type` | Killed | `TestJSON_TypePair`, `TestJSON_Malformed` |
| J07 | json.go (v1) | always add `field` | Killed | three tests |
| V01 | v1 file | return `""` | Killed | four tests |
| V02 | v1 file | lowercase | Killed | four tests |

**Score:** 42 mutants (one more, M34, did not compile and is not counted).

| | Total | Killed | Equivalent | Real survivors | Score (killed of non-equivalent) |
|---|---|---|---|---|---|
| All | 42 | 18 | 6 | 18 | 50% |
| `json.go` and `json_field_v1.go` | 9 | 9 | 0 | 0 | 100% |
| `json_field_v2.go` | 33 | 9 | 6 | 18 | 33% |

## Fuzz and validation results

- **Fuzz targets** (in the scratch worktree, `messaging/zz_review_test.go`, removed afterwards):
  - `FuzzReviewDecodeField` decodes random bytes into `fzRoot`, `[]fzRoot` and `map[string]fzRoot`. The root type has an embedded struct, slices, arrays, a recursive pointer, `map[string]map[string][]*leaf`, tags with `.`, `/` and `~`, `,string`, `any`, and a pair of case-colliding names. It asserts no panic, and that `field`, when set, is a path of the type's names (JSON names; embedded Go names for v1; slices, maps and pointers add nothing). Since output names come only from the type, this also covers "never a key or an index".
  - `FuzzReviewWalkField` feeds random path text straight to `typeFieldPath` (v2 file) over the same three types and asserts the same.
- **Results:** no failure, 5 minutes each, on Go 1.27.4.

  | Target | Setting | Mode | Executions | New interesting inputs |
  |---|---|---|---|---|
  | `FuzzReviewDecodeField` | json v2 (default) | coverage-guided (`go test -fuzz`, 2 workers) | 4,200,235 | 505 |
  | `FuzzReviewDecodeField` | json v1 (`nojsonv2`) | coverage-guided, 2 workers | 5,667,874 | 323 |
  | `FuzzReviewWalkField` | json v2 | coverage-guided, 2 workers | 1,366,909 | 105 |
  | `FuzzReviewDecodeField` | json v2 | not coverage-guided (`go test -c` binary), 3 workers | 16,266,373 | n/a |
  | `FuzzReviewDecodeField` | json v1 | not coverage-guided, 2 workers | 12,766,307 | n/a |

  One early run of `FuzzReviewWalkField` failed on its own seed. That was a bug in my oracle (a depth cap of 64 against a 511-deep seed), not in the walker; I fixed it and re-ran.
- **Hostile paths** (`TestReviewHostileTiming`): 1,021-byte paths of dots or `a.` over five nested maps, a 511-deep recursive pointer, and a 300-field struct with dotted names each took at most 2.6 ms. The memo is per call (a local `map[walkState]struct{}`), bounded by (types reachable) × 1,024 offsets. There is no package-level state, so no data race is possible. `TestReviewConcurrent` (16 goroutines × 500 decodes on one handler) passed.
- **Unit suites:** `go test -count=1 -cpu 1,4 ./...` passes on `tests/units/messaging` (17.9 s v2, 15.8 s v1) and `tests/units/currency`, on both settings.
- **Accuracy limits of these runs:** no `-race` (Windows without gcc). The type-safety argument does not need it: the walker shares nothing. Wrong-field cases (J-1, J-2) cannot be caught by the fuzz oracle, because a wrong field is still a valid path. They were found by reading `v2_inject.go` and confirmed by the probes.

## Re-check of the fixes

- **Re-checker:** an independent Opus re-checker who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** `789551f` (messaging), `3bc64cb` (httpserver) and `b861607` (currency) on `ci/go-1.27`, against J-1 to J-10 and the coordinator's rulings. `.github/` was not read.
- **Toolchain:** Go 1.27.4 (`windows/amd64`, `GOTOOLCHAIN=local`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race`, no cgo, no Go 1.26 toolchain on this machine.
- **Sources read:** the three diffs, `go doc -all` of the three packages at `c8729cc` and at `b861607`, and Go 1.27.4's `encoding/json/v2/arshal.go`, `arshal_default.go`, `arshal_methods.go`, `errors.go` and `encoding/json/v2_inject.go`.

### Verdict

**Not closed.** One new Important finding (JF-1) breaks the rule the coordinator set for J-1, J-2 and J-8: the pair (messaging) and the `Fields` key (httpserver) can still name a **wrong field** on json v2, and the sender can choose it. The fix is one guard of about ten lines in each package, given below; with it applied in a scratch tree, both unit suites pass except one test whose v2 expectation must change, and 10 minutes of fuzzing per package (5 per setting) found nothing more. Everything else is closed or Minor:

| Finding | Status |
|---|---|
| J-1 | Fixed for `currency.Amount` and the alias idiom (tests pin `total`, `lines.id`), but the re-decode it adds is trusted without a check: **JF-1**. |
| J-2 | Closed: the pointer is walked token by token, and a method's dotted `Field` is kept only when it reads one way and ends on its `Type`. JF-1 is a new route to the same harm. |
| J-3 | Closed (`doc.go`, `JSON`'s comment, `Ctx.Decode`'s doc). One sentence overstates json v1: JF-4. |
| J-4 | Mostly: 6 real survivors remain of 41 mutants (JF-3, tests given). |
| J-5 | Closed (`Kelvin` and `ſ` tests pass on both settings). |
| J-6 | Code fixed (`maxDeref`), but nothing pins it: a test **is** possible under `tests/` through the exported API (JF-3). |
| J-7, J-10 | Closed as documentation and a test tripwire. The three build-tagged files partition {jsonv2, !jsonv2} × {go1.27, !go1.27} exactly once (read, not run: no Go 1.26 here). |
| J-8 | Fixed as J-1, so JF-1 applies to the client-visible key too. JF-2 is a `go.mod` nit in the same commit. |
| J-9 | Closed. |

The privacy half holds: under every input tried (probes, 41 mutants, about 20 million fuzz executions) neither `field` nor the `Fields` key ever held a map key, a slice index, a value or the payload's spelling. The walker can only emit names it reads from the type.

### JF-1 — Important — the re-decode can stop on another member, so the pair names a wrong field (messaging and httpserver)

`messaging/json_field_v2.go:45-63`, `httpserver/decode_field_v2.go:47-68`. The first decode's error (`typeErr`) is ignored (`_ *json.UnmarshalTypeError`).

The fix assumes that `jsonv2.Unmarshal(…, DefaultOptionsV1(), ReportErrorsWithLegacySemantics(false))` fails on the same member as `json.Unmarshal`. It does not always. Without legacy semantics json v2 stops at the first member it refuses, and it refuses things that json v1's options let pass (`arshal_default.go`: `numMatch > 1` → `errAmbiguousName` at line 1339; `errInvalidStringTag` for `,string` on an interface at 1862 and on `**T` at 1765, and on structs, slices, maps and arrays elsewhere). Under legacy semantics the first decode skips those members and fails later, on the real fault. The walker then walks the **re-decode's** pointer, a different member. A type's `UnmarshalJSON` that answers differently the second time (a replay guard, a counter) does the same.

Reproductions (Go 1.27.4, default setting, through the exported API; json v1 gives the right field for each):

```go
type Twins struct {
	A   int `json:"name"`
	B   int `json:"NAME"`
	Qty int `json:"qty"`
}
// {"Name":1,"qty":"s"}  messaging: field=name    httpserver: Fields{"name": "Wrong type"}   (v1: qty)

type Link struct {
	URL  string `json:"url"`
	Link string `json:"URL"`
	Qty  int    `json:"qty"`
}
// {"Url":"x","qty":"s"}  httpserver: Fields{"url": "Wrong type"}                            (v1: qty)

type StrAny struct {
	A   any `json:"a,string"`
	Qty int `json:"qty"`
}
// {"a":1,"qty":"s"}      field=a / Fields{"a": …}                                          (v1: qty)

type EmbName struct{ A int `json:"name"` }
type EmbTwin struct {
	EmbName
	B string `json:"NAME"`
}
// {"Name":5}  legacy json v2 puts 5 into B (string) and fails there; the walker takes the first
//             declared fold, A: field=name, while the fault is NAME.                     (v1: no error)

type Nonce string // UnmarshalJSON refuses a value it has already seen, as a replay guard does
type Signed struct {
	Nonce Nonce `json:"nonce"`
	Qty   int   `json:"qty"`
}
// {"nonce":"n-1","qty":"s"}  field=nonce (the re-decode fails on the replay)              (v1: qty)
```

Any type with two names that differ only in case lets the sender pick which one the refusal names, by spelling the member in a third case. In `httpserver` that key goes back to the client. The fuzz target below finds the first three seeds of this kind at once on the committed code.

**Fix (both packages, verified in a scratch tree):** pass `typeErr` in and drop the pair unless the re-decode stopped on the same fault.

```go
	se, ok := err.(*jsonv2.SemanticError)
	if !ok || !sameFault(se, typeErr) {
		return ""
	}

// sameFault reports whether the re-decode stopped on the fault the first decode reported. Without
// legacy semantics json v2 also stops on what json v1's options let pass (a member name that folds to
// two fields, a `string` option on a type that cannot take it), and a type's UnmarshalJSON may answer
// differently the second time, so the re-decode can stop earlier, on another member.
func sameFault(se *jsonv2.SemanticError, typeErr *json.UnmarshalTypeError) bool {
	if inner, ok := errors.AsType[*json.UnmarshalTypeError](se.Err); ok {
		// json v1's options pass a method's error on as it is: it is typeErr itself.
		return inner.Field == typeErr.Field && inner.Type == typeErr.Type && inner.Value == typeErr.Value
	}
	if se.GoType != typeErr.Type {
		return false
	}
	// The legacy Field is this pointer with "/" turned into "."; a method that returns json v2's own
	// SemanticError has a pointer relative to itself there and an absolute one here, so the legacy Field
	// is a suffix. A json.Number reports no Field under legacy semantics.
	path := strings.ReplaceAll(strings.TrimPrefix(string(se.JSONPointer), "/"), "/", ".")
	return typeErr.Field == "" || path == typeErr.Field || strings.HasSuffix(path, "."+typeErr.Field)
}
```

With the guard, every reproduction above gives no pair (`body` in httpserver). The J-1 cases, the json v2 method case (`jsonv2.Unmarshal` inside `UnmarshalJSON`, which gives `lines.id`) and `json.Number` keep their pairs. One existing test changes: `TestJSON_FieldPairIsBuiltFromTheTypesNames/a_folded_name_takes_the_first_declared` (`wTwins`, `{"Name":"x"}`) expects `name`. json v2 itself calls that name ambiguous, and the `EmbTwin` case shows that json's choice (breadth-first) is not the walker's (first declared), so on json v2 the safe answer is no pair; it stays `name` on json v1. Residual risk: a divergence that also has the same Go type and a Field that is a dot-suffix of the re-decode's path. I could not build one.

**Tests to add** (in `tests/units/messaging` and `tests/units/httpserver`, v2 expectation first): `Twins` `{"Name":1,"qty":"s"}` → no pair / `body` (v1 `qty`); `Link` `{"Url":"x","qty":"s"}` → same; `StrAny` `{"a":1,"qty":"s"}` → same; `EmbTwin` `{"Name":5}` → no pair (v1: accepted); `Signed` with a replay-guard `Nonce` → no pair (v1 `qty`). Each must never be `name`, `url`, `a` or `nonce`.

### JF-2 — Minor — `tests/units/httpserver/go.mod` requires `currency` twice

`3bc64cb` adds `go.g3deon.com/pkgs/currency v0.0.0` to both `require` blocks. Go accepts it, and `just check` has no tidy step, but `go mod tidy -diff` fails on it. **Fix:** `go mod tidy` in that module (it drops the second line).

Possible follow-up (not done, by ruling): a `go mod tidy -diff` step in `just check` (and in CI) would catch this kind of drift; it is left out here so `.github/` and the recipe stay as they are.

### JF-3 — Minor — six real mutation survivors, J-6 among them

See the table below. Each test was written in the scratch tree, passes on both settings on `b861607`, and kills its mutant (W28 in httpserver by analogy with messaging's `wHidden` case, which kills its twin W28m).

**J-6, through the exported API.** `encoding/json` never builds the struct arshaler of a type with its own `UnmarshalJSON`, so a field of a self-referring pointer type can sit inside it, and the method's own `Field` makes the dotted walk cross it:

```go
// rcSelf is a pointer type that refers to itself: no number of dereferences reaches a non-pointer.
type rcSelf *rcSelf

// rcSelfHolder decodes itself and fails with a Field that crosses the pointer type that refers to
// itself, so the walk over the method's Field has to end on it.
type rcSelfHolder struct {
	X rcSelf `json:"x"`
}

func (*rcSelfHolder) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "number", Type: reflect.TypeFor[int](), Field: "x.q"}
}

type rcSelfRoot struct {
	In rcSelfHolder `json:"in"`
}

func TestJSON_FieldPairEndsOnAPointerTypeThatRefersToItself(t *testing.T) {
	t.Parallel()
	want := "in.x.q" // json v1 prefixes the method's Field with the holder's path
	if jsonV2 {
		want = "in" // the method's Field cannot be read over the type, so the pair stops at its holder
	}
	done := make(chan error, 1)
	go func() { done <- refuse[rcSelfRoot](`{"in":{}}`) }()
	select {
	case err := <-done:
		requireField(t, err, want)
	case <-time.After(10 * time.Second):
		t.Fatal("JSON did not return: the walk follows a pointer type that refers to itself forever")
	}
}
```

The httpserver twin is the same with `refuseInto[rcSelfRoot](t, `{"in":{}}`)` and the key `in` (v2) or `in.x.q` (v1). Both kill the unbounded-`deref` mutants (W07, W22) by the time bound. Without the bound the test fails instead of hanging the suite.

**The other survivors:**

| Mutant | Test (both packages; same answer on both settings) |
|---|---|
| W03 (unescape `~0` before `~1`) | `struct{ T int "json:\"x~1y\"" }` with `{"x~1y":"s"}` → `x~1y` |
| W24, W24m (the fold pass also runs after an exact match in the dotted walk) | an alias-idiom `UnmarshalJSON` on `struct{ A int "json:\"name\""; B int "json:\"NAME\"" }`, held as `Lines []T "json:\"lines\""`, with `{"lines":[{"NAME":"x"}]}` → `lines.NAME` |
| W28 (httpserver: unexported fields listed) | messaging's `wHidden` case, `struct{ x leaf; X int }` with `{"x":"s"}` → `X` |

### JF-4 — Minor — "built from the type, never copied from the decoder's own text" is true on json v2 only

`messaging/doc.go` (the paragraph on "Wrong type"). On json v1 the pair **is** `UnmarshalTypeError.Field` as it is, including a type's own `UnmarshalJSON` `Field`, which json v1 prefixes and passes on without a check. encoding/json's own path holds only the type's names, so the rule holds for every decoder-built path. But a hand-written method can put any text in its `Field`, and on json v1 nothing reads it over the type. This predates the diff (v0.1.0). **Fix:** say "on json v2" in that sentence (and in `Ctx.Decode`'s doc), or apply the dotted check to a method's `Field` on json v1 as well.

### The three open items

1. **`currency.Amount` is named by its holder (`total`) on json v2.** This is the right default. `Amount`'s members (`amountMinor`, `currency`) are not fields of the Go type, so nothing lets the walker tell its `Field` from a guess, and J-1 showed what a guess costs. The founder's options are:
   - (a) Keep it (recommended). It is documented in both packages.
   - (b) An opt-in proof a type can give, such as a method that lists its JSON members, checked by the walker. That is a new exported method on `currency.Amount`, so not under the "no exported API change" ruling.
   - (c) Make `Amount` decode through json v2's `UnmarshalJSONFrom`, whose errors carry the absolute pointer (`/total/currency`). That is also a new exported method, and the walker would still have to accept a member that is no struct field.

   Either way, `httpserver`'s client-visible key changes on Go 1.27 from v0.1.0's `premium.amountMinor` to `premium`. That behaviour change in a tagged module is already the founder's open item in the currency design doc.
2. **`UnmarshalJSON` runs twice on a failing body.** This is acceptable, and documented in `doc.go` and `Ctx.Decode`. It happens only on the failure path, and a handler is never called. The cost is bounded by the body: on a 1 MB body that fails at its end, `messaging.JSON` took 33 ms on json v2 against 32 ms on json v1, with twice the allocation (8.2 MB against 4.1 MB). When it fails at the start it took 18 ms against 30 ms, because the non-legacy re-decode stops at the first error and skips legacy's up-front validation. So no amplification beyond about 2× memory. The real risk was correctness, not cost: a stateful method makes the re-decode fail elsewhere, which JF-1's guard turns into "no pair". The founder's options are:
   - (a) Keep it, with the guard (recommended).
   - (b) Skip the re-decode when the legacy `Field` is already exact (no map, no slice and no method on the path). That means more code and more mutants for a small saving.
   - (c) Drop the pair on json v2 whenever the path crosses a method. That gives back J-1's gains.
3. **Go 1.26 with `GOEXPERIMENT=jsonv2` leaves the pair out** (`*_v2_old.go`). This is right. It is an opt-in experiment with Go 1.26's experimental API, and a missing pair is safe where the raw path would leak keys. The founder's options are:
   - (a) Keep it (recommended).
   - (b) Raise the modules' `go` directive to 1.27 and delete the old files. That forces every consumer onto Go 1.27.
   - (c) Port the re-decode to Go 1.26's experiment after testing it there. Not checked here: no Go 1.26 toolchain on this machine.

### Mutation table

41 mutants of the new walker and its callers, run against the six-module unit suites on the default setting (`go test -count=1 ./...` in `tests/units/messaging` or `tests/units/httpserver`). Mutants in httpserver are named W19 to W33, C01, C03 and C04, and their twins in messaging carry an `m` suffix. Not counted: two first attempts that did not compile (W01 and W18 left a variable unused) and one that did not apply. W01 was rewritten and counted.

| ID | Pkg | Mutation | Result | Killed by / note |
|---|---|---|---|---|
| W01 | m | never append a method's `Field` | Killed | `TestJSON_FieldPairInsideATypeWithItsOwnUnmarshalJSON` and two more |
| W02 | m | pointer tokens not unescaped | Killed | `TestJSON_FieldPairIsBuiltFromTheTypesNames` |
| W03 | m | unescape `~0` before `~1` | **Survived** | real (JF-3) |
| W04 | m | token walk: exact pass only | Killed | three tests |
| W05 | m | token walk: fold pass only | Killed | `TestJSON_FieldPairIsBuiltFromTheTypesNames` |
| W06 | m | a map key must be digits | Killed | three tests |
| W07 | m | `deref` unbounded (J-6) | **Survived** | real (JF-3) |
| W08 | m | `deref` follows no pointer | Killed | three tests |
| W09 | m | no `want == nil` guard | Killed | `TestJSON_FieldPairKeepsAMethodsFieldOnlyWhenItReadsOneWay` (nil-`Type` method error panics) |
| W10 | m | `maxFieldPath` 1024 → 8 | Killed | same |
| W11 | m | an ambiguous reading is kept | Killed | two tests |
| W12 | m | no end-type check | Killed | two tests |
| W13 | m | `readings` keeps one | Killed | two tests |
| W14 | m | `readings` keeps duplicates | Killed | one test |
| W15 | m | a name segment may be empty | Survived | equivalent: no field name is empty |
| W16 | m | the payload's spelling instead of the field's name | Killed | three tests |
| W17 | m | a map key added to the names | Killed | four tests, `TestBlindJSONFieldNeverHoldsMapKey` among them |
| W20m | m | slice token need not be an index | Survived | equivalent: an array token the decoder builds is always an index |
| W21m | m | `dead` never written | Survived | equivalent for decoder-built pointers (they always match; performance only) |
| W24m | m | dotted fold pass after an exact match | **Survived** | real (JF-3) |
| W28m | m | unexported fields listed | Killed | `TestJSON_FieldPairIsBuiltFromTheTypesNames` |
| W33m | m | an empty index accepted in a dotted path | Survived | equivalent: no decoder-built path has an empty index |
| C02 | m (`json.go`) | always add `field` | Killed | three tests |
| W19 | h | no `typ == nil` guard | Survived | equivalent: `typ` is nil only for the `RawMessage` decode, which raises no type error |
| W20 | h | slice token need not be an index | Survived | equivalent (as W20m) |
| W21 | h | `dead` never written | Survived | equivalent (as W21m) |
| W22 | h | `deref` unbounded (J-6) | **Survived** | real (JF-3) |
| W23 | h | memo never read | Killed | `TestDecode_WrongTypeOfAPathOfDotsIsQuick` |
| W24 | h | dotted fold pass after an exact match | **Survived** | real (JF-3) |
| W25 | h | a segment cannot end at the end of the path | Killed | three tests |
| W26 | h | names not escaped as pointer tokens | Killed | `TestDecode_WrongTypeKeepsAMethodsFieldOnlyWhenItReadsOneWay` |
| W27 | h | embedded structs not promoted | Killed | `TestDecode_WrongTypeKeyIsBuiltFromTheType` |
| W28 | h | unexported fields listed | **Survived** | real (JF-3) |
| W29 | h | `seen` ignored | Killed | stack overflow |
| W30 | h | tag options not cut | Killed | one test |
| W31 | h | a map key added to the names | Killed | `TestDecode_WrongTypeKeyIsBuiltFromTheType` |
| W32 | h | inner `Field != ""` dropped | Survived | equivalent: an empty path reads as no names |
| W33 | h | an empty index accepted in a dotted path | Survived | equivalent (as W33m) |
| C01 | h (`decode.go`) | use the decoder's raw `Field` | Killed | four tests |
| C03 | h | re-decode with legacy semantics | Killed | four tests |
| C04 | h (`decode.go`) | pass `*T` instead of `T` | Survived | equivalent: the walk dereferences it |

| | Mutants | Killed | Equivalent | Real survivors | Score (killed of non-equivalent) | With JF-3's tests |
|---|---|---|---|---|---|---|
| messaging | 23 | 16 | 4 | 3 | 84% | 100% |
| httpserver | 18 | 9 | 6 | 3 | 75% | 100% |
| All | 41 | 25 | 10 | 6 | 81% | 100% |

### Fuzz results

The targets were in a scratch worktree (removed): `FuzzRecheckMessaging` (through `messaging.JSON`) and `FuzzRecheckHTTPServer` (through `Ctx.Decode` on a real `httpserver.Server`, via `srv.Test`).

- **Types fuzzed:** `fzRoot`, `[]fzRoot`, `map[string]fzRoot` and `fzTwins`. `fzRoot` has:
  - an embedded struct and an embedded exported pointer struct;
  - slices, arrays, `map[string]map[string][]*leaf`, and a self-referring pointer type with a map of itself;
  - `currency.Amount` and `*currency.Amount`, and an alias-idiom `UnmarshalJSON`;
  - case-fold twins of different types, and an embedded fold twin;
  - tags `a.b` and `x~y/z`, `any`, `json.Number`, `,string` and `time.Time`;
  - root members named `currency` and `amountMinor`, which clash with `Amount`'s.
- **Oracle:**
  - no panic;
  - the pair is absent (`body`), or a path of the type's own names (embedded Go type names allowed for json v1, anything after a type that decodes itself allowed for json v1's method path, a cut last segment allowed at 64 bytes);
  - the path ends on a type that holds the first decode's `UnmarshalTypeError.Type` through pointers, slices, arrays and maps only, or on a type that decodes itself. This end-type check is what makes a wrong field visible, where the original review's oracle could not see one.
- **Committed code, json v2:** both targets fail on their seeds at once, on JF-1 (`tw.name`, `et.name` and `name` while the error's `Type` is `bool` or `string`).
- **5-minute runs**, coverage-guided, `-parallel 4`. The json v2 runs carry JF-1's guard, so the fuzzer can look past JF-1. The json v1 runs are the committed code. Part of the time the runs shared the machine with the mutation runs.

  | Target | Setting | Code | Executions | New interesting | Result |
  |---|---|---|---|---|---|
  | `FuzzRecheckMessaging` | json v2 | `b861607` + guard | 7,453,429 | 473 | no failure |
  | `FuzzRecheckMessaging` | json v1 | `b861607` | 9,918,417 | 128 | no failure |
  | `FuzzRecheckHTTPServer` | json v2 | `b861607` + guard | 1,466,613 | 319 | no failure |
  | `FuzzRecheckHTTPServer` | json v1 | `b861607` | 1,460,857 | 206 | no failure |

  The first httpserver runs stopped on a bug in my oracle, not in the package: it called `json.Valid` on the whole body, but `Decode` reads the first value and reports its type error before it looks at what follows (`{"Al":""}0`). I fixed the oracle and ran both settings again; the rows above are the rerun.

### Validation (on `b861607`, both settings)

- `gofmt -l` over the six modules: empty.
- `go vet ./...`: clean in `messaging`, `httpserver`, `currency`, `tests/units/messaging`, `tests/units/httpserver` and `tests/units/currency`, on both settings.
- `go test -count=1 -cpu 1,4 ./...`: all pass:

  | Module | json v2 | json v1 |
  |---|---|---|
  | `tests/units/messaging` | 14.9 s | 14.6 s |
  | `tests/units/httpserver` | 10.0 s | 9.9 s |
  | `tests/units/currency` | 2.0 s | 2.1 s |

  The three package modules have no test files of their own.
- `go doc -all` against `c8729cc`: no exported identifier, signature or type changed in `messaging`, `httpserver` or `currency`, on either setting. Only doc text differs: messaging's package doc and `JSON` (J-3), httpserver's `Ctx.Decode` (J-8), and currency's `UnmarshalJSON` and header (from `1fccada`, already reviewed).
- **Not run here:** `-race` (no gcc on Windows) and Go 1.26 with `GOEXPERIMENT=jsonv2`. The walker keeps no package-level mutable state; `pointerEscaper` is a read-only `strings.Replacer`, which is safe for concurrent use.

## Final check

- **Checker:** an independent Opus final checker who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** `59dd6b3..7a36368` on `ci/go-1.27` (`1db751e` messaging, `7a36368` httpserver), against JF-1 to JF-4, plus the `sameFault` guard itself. `.github/` was not read.
- **Toolchain:** Go 1.27.4 (`windows/amd64`, `GOTOOLCHAIN=local`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race`, no cgo.
- **Sources read:** the diff, Go 1.27.4's `encoding/json/v2/arshal_default.go` (every branch gated on `ReportErrorsWithLegacySemantics`), `v2/errors.go`, `v2/fields.go` (`makeStructFields`) and `encoding/json/v2_inject.go`.

### Verdict

**Not closed.** JF-2, JF-3 and JF-4 are closed, and every JF-1 reproduction now gives no pair (`body` in httpserver) on json v2 and `qty` on json v1. But `sameFault` accepts a re-decode that stopped on **another** member when that member has the same Go type and its payload path **ends with** the fault's path (the suffix rule meant for a method's own `SemanticError`). That is JF-1 again, one level deeper: **JX-1 (Important)**, in both packages, and the sender chooses it. A fix of about 20 lines per package is given below; with it, both unit suites (and the new fuzz targets) pass on both settings. JX-2 (Minor) lists the guard's untested branches (12 of 24 new mutants survive).

| Finding | Status |
|---|---|
| JF-1 | The five reproductions are closed on both settings (table below). The guard has a hole: **JX-1**. |
| JF-2 | Closed: `go mod tidy -diff` is empty in the six modules. |
| JF-3 | Closed: the six survivors (W03, W07, W24m, W22, W24, W28) are all killed now, J-6 by a time bound. |
| JF-4 | Closed: `doc.go` and `Ctx.Decode` now say that the pair is built from the type on json v2 and is the decoder's `Field` as it is on json v1. One sentence added in the same commits overstates the guard ("the same Go type, at the same path"): part of JX-1. |

The privacy half still holds on both settings: under every input tried (probes, 30 mutants, the two new fuzz targets) neither `field` nor the `Fields` key ever held a map key, a slice index, a value or the payload's spelling. The walker only emits the type's names. JX-1 names a wrong **field of the type**, not payload.

### JF-1's reproductions, re-run through the exported API

| Type | Body | json v2 `field` / `Fields` | json v1 `field` / `Fields` |
|---|---|---|---|
| `Twins` | `{"Name":1,"qty":"s"}` | none / `body` | `qty` / `qty` |
| `Link` | `{"Url":"x","qty":"s"}` | none / `body` | `qty` / `qty` |
| `StrAny` | `{"a":1,"qty":"s"}` | none / `body` | `qty` / `qty` |
| `EmbTwin` | `{"Name":5}` | none (the committed test) | accepted |
| `Signed` (replay guard) | `{"nonce":"n-…","qty":"s"}` | none / `body` | `qty` / `qty` |

Legitimate pairs survive the guard on json v2 (json v1 in brackets where it differs): `lines.id` (alias idiom, `{"lines":[{},{"id":"x"}]}`), `total` for an `Amount` (`total.currency`), `by.qty` for a dotted map key, `ptr.qty`, `deep.l.qty` (a slice of structs in a nested struct), `arr.id` (an array of pointers), `id`, `lines` (`{"lines":5}` and `{"lines":[5]}`), `deep` (`{"deep":[]}`), and `n` for a `json.Number`. So the guard is not too strict for decoder-built paths. What it drops on purpose is a folded twin (`{"Name":"x"}` into `name`/`NAME`), documented.

### JX-1 — Important — the suffix rule of `sameFault` lets a deeper member of the same type through, so the pair names a wrong field (messaging and httpserver)

`messaging/json_field_v2.go:73-86`, `httpserver/decode_field_v2.go:78-91`.

```go
path := strings.ReplaceAll(strings.TrimPrefix(string(se.JSONPointer), "/"), "/", ".")
return typeErr.Field == "" || path == typeErr.Field || strings.HasSuffix(path, "."+typeErr.Field)
```

The suffix is there for a method that returns json v2's own `SemanticError`, whose legacy `Field` is relative to the method's type. But the rule does not check that a method is there. Without legacy semantics, json v2 stops on the first member it refuses where json v1's options let it pass. The legacy decode skips that member and fails later, on the real fault. When the early member has the fault's Go type and its path ends with the fault's path, `sameFault` says yes, and the walker names the early member. json v2 refuses several things that json v1's options let pass, so this is easy to reach:

| Early stop (json v2 only) | `SemanticError.GoType` | Source |
|---|---|---|
| a member name that folds to two fields | the struct that holds them | `arshal_default.go:1339` (`errAmbiguousName`) |
| a `string` option on a slice, array, map, struct, interface or `**T` | that type | `arshal_default.go:1291`, `1543`, `1655`, `1765`, `1863` (`errInvalidStringTag`) |
| an object into a struct with fields but no exported one and no `json` tag (`atomic.Int64`, any opaque struct) | that struct | `fields.go:281` (`errNoExportedFields`), `arshal_default.go:1311` |

Reproductions (Go 1.27.4, default setting, through `messaging.JSON` and `Ctx.Decode`; json v1 gives the right field for each):

```go
type pTw struct {
	A int `json:"name"`
	B int `json:"NAME"`
}
type pTwRoot struct {
	In  pTw `json:"in"`
	Who pTw `json:"name"`
}
// {"in":{"Name":1},"Name":5}         v2: field=in.name, Fields{"in.name": …}      v1: name

type pFilter struct {
	IDs []int64 `json:"ids,string"` // a common slip: json v1 ignores `string` on a slice
}
type pQuery struct {
	Filter pFilter `json:"filter"`
	IDs    []int64 `json:"ids"`
}
// {"filter":{"ids":[1]},"ids":"x"}   v2: field=filter.ids, Fields{"filter.ids": …} v1: ids

type pOpaque struct{ v int }
type pOpIn struct {
	Tok pOpaque `json:"tok"`
}
type pOpRoot struct {
	In  pOpIn   `json:"in"`
	Tok pOpaque `json:"tok"`
}
// {"in":{"tok":{}},"tok":5}          v2: field=in.tok, Fields{"in.tok": …}       v1: tok

type pCnt struct {
	N atomic.Int64 `json:"n"`
}
type pCntRoot struct {
	A pCnt         `json:"a"`
	N atomic.Int64 `json:"n"`
}
// {"a":{"n":{}},"n":5}               v2: field=a.n, Fields{"a.n": …}             v1: n
```

A type that refers to itself needs no second type at all. With `Self *fzRoot` and `SL []int "json:\"sl,string\""` in one struct, `{"self":{"sl":[1]},"sl":"x"}` gives `self.sl` for the root's `sl`. A tree whose node holds a field json v2 refuses (a `string` option on a slice, a case twin, an opaque struct) is therefore enough, and the sender picks the depth that the refusal names. In httpserver that key goes back to the client. The fuzz targets below fail on these shapes at once (`tw.name`, `self.sl`, `self.op`, `kids.sl`).

**Fix (both packages, verified in a scratch tree):** keep the exact match. Accept a shorter legacy `Field` (a suffix, or `""`) only when the part of the pointer in front of it ends on a type that decodes itself, which is the only place a relative `Field` comes from. Keep the `json.Number` exception explicit. The walker is built before the guard:

```go
	se, ok := err.(*jsonv2.SemanticError)
	w := &walker{fieldsOf: map[reflect.Type][]jsonField{}}
	if !ok || !sameFault(w, typ, se, typeErr) {
		return ""
	}

func sameFault(w *walker, typ reflect.Type, se *jsonv2.SemanticError, typeErr *json.UnmarshalTypeError) bool {
	if inner, ok := errors.AsType[*json.UnmarshalTypeError](se.Err); ok {
		// json v1's options pass a method's error on as it is: it is typeErr itself.
		return inner.Field == typeErr.Field && inner.Type == typeErr.Type && inner.Value == typeErr.Value
	}
	if se.GoType != typeErr.Type {
		return false
	}
	pointer := string(se.JSONPointer)
	path := strings.ReplaceAll(strings.TrimPrefix(pointer, "/"), "/", ".")
	var prefix string
	switch {
	case path == typeErr.Field:
		return true
	case typeErr.Field == "" && se.GoType == numberType:
		return true // a json.Number reports no Field under legacy semantics
	case typeErr.Field == "":
		prefix = pointer
	case strings.HasSuffix(path, "."+typeErr.Field):
		prefix = pointer[:len(path)-len(typeErr.Field)]
	default:
		return false
	}
	// A legacy Field shorter than the pointer comes from a method's own SemanticError, relative to the
	// method's type: the part of the pointer in front of it must end on a type that decodes itself.
	_, end, ok := w.tokens(typ, pointerTokens(prefix))
	return ok && decodesItself(end)
}

var numberType = reflect.TypeFor[json.Number]()

func decodesItself(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	return p.Implements(reflect.TypeFor[json.Unmarshaler]()) ||
		p.Implements(reflect.TypeFor[jsonv2.UnmarshalerFrom]()) ||
		p.Implements(reflect.TypeFor[encoding.TextUnmarshaler]())
}
```

(`prefix` is cut from the escaped pointer: turning `/` into `.` keeps the length, so the byte count of `path` minus the `Field` and its dot, plus the leading `/`, is the pointer of the holder.) With this change applied to both packages, every reproduction above gives no pair (`body`), and every legitimate pair in the table above is unchanged. All of `tests/units/messaging` and `tests/units/httpserver`, the new fuzz targets included, passes on both settings.

Also, in `doc.go` and in `Ctx.Decode`, "(the same Go type, at the same path)" should say "at the same path, or inside a type that decodes itself".

**Tests to add** (json v2 expectation first, json v1 in brackets): the four reproductions above → no pair / `body` (`name`, `ids`, `tok`, `n`), and `{"self":{"sl":[1]},"sl":"x"}` on a type that refers to itself → no pair (`sl`). The committed fuzz seeds already hold the twin, `self.sl`, `self.op` and `kids.sl` shapes, so **`FuzzJSONFieldPair` and `FuzzDecodeFieldsKey` fail on json v2 until this fix lands** (seeds 11 to 14). That is deliberate: they are this finding's failing tests.

### JX-2 — Minor — most of `sameFault`'s branches are untested (10 of 22 non-equivalent mutants killed)

The mutation table below lists 12 survivors. They come down to four missing tests (both packages unless noted):

| Survivors | Test to add |
|---|---|
| S02–S05, S18, S20 (the method branch: any of `Field`, `Type`, `Value` not compared, or always true) | a type whose `UnmarshalJSON` returns a `*json.UnmarshalTypeError` on its second call (a replay guard that answers with a type error), with three bodies that differ from the first decode's error only in `Field`, only in `Type`, and only in `Value` → no pair / `body` each time |
| S08, S17 (no suffix branch), S09, S24 (a suffix without its dot) | a type whose `UnmarshalJSON` calls `jsonv2.Unmarshal` and returns its `SemanticError` (`lines.id`, the re-check's own case, which no committed test holds), and JX-1's `self.sl` with a sibling named `xsl` → `lines.id`, and no pair |
| S13 (`Kind` instead of the type) | a JX-1 shape whose early member and fault are two struct types → no pair |
| S16 (httpserver: no `json.Number` exception) | `{"num":{}}` into a `json.Number` field → `num` (messaging already pins it in `TestJSON_ReasonsThatDifferByJSONSetting`) |

With JX-1's fix, the suffix and the empty-`Field` branches gain a check, so these tests are what pins it.

### Residual risk

- The method branch trusts a method's second answer whenever it equals the first one field by field. A stateful method that fails the same way on another member could still steer the pair. That needs a method written to do it, not a sender, and I found no standard type that does.
- The `json.Number` exception trusts any re-decode that stops on a `json.Number`. I could not make json v2 stop early on one: its arshaler takes a `string` option under `StringifyWithLegacySemantics`, and `**json.Number` reports `**json.Number`.

### Mutation table

30 mutants, each run on the default setting (json v2: `sameFault` exists only there) against the committed unit suite of its module (`go test -count=1 ./...` in `tests/units/messaging` or `tests/units/httpserver`, at `7a36368`, before the fuzz targets were added). `m` is messaging, `h` is httpserver. Not counted: first versions of S05 and S20 (`return true` in the method branch) that did not compile (`inner` left unused). Both were rewritten as `return inner != nil` and counted.

**The re-check's six real survivors:**

| ID | Pkg | Mutation | Result | Killed by |
|---|---|---|---|---|
| W03 | m | unescape `~0` before `~1` | Killed | `TestJSON_FieldPairOfANameThatHoldsAnEscape` |
| W07 | m | `deref` unbounded (J-6) | Killed | `TestJSON_FieldPairEndsOnAPointerTypeThatRefersToItself` (time bound, no hang) |
| W24m | m | dotted fold pass after an exact match | Killed | `TestJSON_FieldPairOfAMethodsFieldThatIsAnExactTwin` |
| W22 | h | `deref` unbounded (J-6) | Killed | `TestDecode_WrongTypeKeyEndsOnAPointerTypeThatRefersToItself` (time bound) |
| W24 | h | dotted fold pass after an exact match | Killed | `TestDecode_WrongTypeKeyOfAMethodsFieldThatIsAnExactTwin` |
| W28 | h | unexported fields listed | Killed | `TestDecode_WrongTypeKeyIgnoresAnUnexportedField` |

**New mutants of `sameFault` and its callers:**

| ID | Pkg | Mutation | Result | Killed by / note |
|---|---|---|---|---|
| S01 | m | `sameFault` always true | Killed | `TestJSON_FieldPairIsLeftOutWhenTheSecondDecodeStopsElsewhere` and two more |
| S02 | m | method branch: `Field` not compared | **Survived** | real (JX-2) |
| S03 | m | method branch: `Type` not compared | **Survived** | real (JX-2) |
| S04 | m | method branch: `Value` not compared | **Survived** | real (JX-2) |
| S05 | m | method branch: always true | **Survived** | real (JX-2): no test has a method that answers differently the second time with a type error |
| S06 | m | no `GoType` check | Killed | `TestJSON_FieldPairIsBuiltFromTheTypesNames`, `TestJSON_FieldPairOfAnEmbeddedStructWithACaseTwin` |
| S07 | m | no `Field == ""` exception | Killed | `TestJSON_ReasonsThatDifferByJSONSetting` (`json.Number`) |
| S08 | m | no suffix branch | **Survived** | real (JX-2): no test has a method that returns json v2's own `SemanticError` |
| S09 | m | suffix without its dot | **Survived** | real (JX-2) |
| S10 | m | pointer's leading `/` kept | Survived | equivalent: `.a.b` is then always a dot-suffix match of `a.b`, the outcome is the same |
| S11 | m | exact path compared with `EqualFold` | Survived | equivalent in practice: two pointers that differ only in case need two members of one object that fold together; json v2 then stops with the struct's type, which is the fault's Type only if the struct holds itself under that name, and then the walk names the same folded field |
| S12 | m (`json.go`) | caller passes an empty `UnmarshalTypeError` | Killed | 16 tests |
| S13 | m | `GoType` compared by `Kind` | **Survived** | real (JX-2) |
| S14 | h | `sameFault` always true | Killed | `TestDecode_WrongTypeKeyIsLeftOutWhenTheSecondDecodeStopsElsewhere` and one more |
| S15 | h | no `GoType` check | Killed | `TestDecode_WrongTypeKeyOfAnEmbeddedStructWithACaseTwin` |
| S16 | h | no `Field == ""` exception | **Survived** | real (JX-2): no `json.Number` test in httpserver |
| S17 | h | no suffix branch | **Survived** | real (JX-2) |
| S18 | h | method branch: `Field` not compared | **Survived** | real (JX-2) |
| S19 | h (`decode.go`) | caller passes an empty `UnmarshalTypeError` | Killed | 10 tests |
| S20 | h | method branch: always true | **Survived** | real (JX-2) |
| S21 | m | method branch never taken | Killed | `TestJSON_FieldPairInsideATypeWithItsOwnUnmarshalJSON` and five more |
| S22 | h | method branch never taken | Killed | `TestDecode_WrongTypeKeepsAMethodsFieldOnlyWhenItReadsOneWay` and five more |
| S23 | h | caller ignores `sameFault` | Killed | `TestDecode_WrongTypeKeyIsLeftOutWhenTheSecondDecodeStopsElsewhere` and one more |
| S24 | h | suffix without its dot | **Survived** | real (JX-2) |

| | Mutants | Killed | Equivalent | Real survivors | Score (killed of non-equivalent) |
|---|---|---|---|---|---|
| The re-check's survivors | 6 | 6 | 0 | 0 | 100% |
| New, messaging | 14 | 5 | 2 | 7 | 42% |
| New, httpserver | 10 | 5 | 0 | 5 | 50% |
| All | 30 | 16 | 2 | 12 | 57% |

Every survivor makes the guard **looser** except S08 and S17, which drop a pair. S02 to S05, S13, S18 and S20 need a stateful method or a JX-1 shape to show. JX-1's tests and JX-2's table kill them.

### Fuzz results

The targets are committed: `FuzzJSONFieldPair` in `tests/units/messaging/json_fuzz_test.go` (through `messaging.JSON`) and `FuzzDecodeFieldsKey` in `tests/units/httpserver/decode_fuzz_test.go` (through `Ctx.Decode` on one real `httpserver.Server`, via `srv.Test`).

- **Input:** a byte that picks the root type and the body.
- **Roots:** `fzRoot`, `[]fzRoot`, `map[string]fzRoot`, `*fzRoot` and `fzTwins`.
- **What `fzRoot` holds:**
  - an embedded struct and an embedded exported pointer struct;
  - slices, an array of pointers, and `map[string]map[string][]*fzLeaf`;
  - `Self *fzRoot` and `map[string]*fzRoot`, so the type refers to itself;
  - an alias-idiom `UnmarshalJSON`, `currency.Amount` and `*currency.Amount`, and root members named `currency` and `amountMinor`;
  - case twins (`name`/`NAME`), held both as `tw` and as `name`;
  - `string` options on an int, on `any` and on a slice;
  - an opaque struct with no exported field;
  - tags `a.b` and `x~y/z`;
  - `any`, `json.Number`, `time.Time` and `fmt.Stringer`;
  - an untagged field, a `json:"-"` field and an unexported field.
- **Seeds:** the review's reproductions (J-1, J-2, JF-1, JX-1) and the parity table's shapes.
- **Oracle:**
  - no panic, and a body that decodes is accepted;
  - a non-type error gives no pair (`Malformed JSON`), and a type error gives `Wrong type`;
  - the pair or key is absent (`body`), or a path of the type's own names (json v1 adds an embedded struct's Go name and `Amount`'s two members), with no all-digit segment;
  - it ends on a field that holds the first decode's `Type` through pointers, slices, arrays and maps, or on a type that decodes itself;
  - when no type that decodes itself is on the path, its names are, ignoring case, members of the first decode's own `Field`, in order. This is what tells `self.sl` from `sl`;
  - in httpserver, a key of exactly 64 bytes may end on a prefix of a name.

| Target | Setting | Code | Executions | New interesting | Result |
|---|---|---|---|---|---|
| `FuzzJSONFieldPair` | json v2 | committed | (seeds only) | n/a | **fails on seeds 11–14: JX-1** (`tw.name`, `self.sl`, `self.op`, `kids.sl`) |
| `FuzzDecodeFieldsKey` | json v2 | committed | (seeds only) | n/a | **fails on seeds 11–14: JX-1** |
| `FuzzJSONFieldPair` | json v2 | `7a36368` + JX-1's fix | 3,979,415 | 465 | no failure, 5 min |
| `FuzzJSONFieldPair` | json v1 | `7a36368` | 5,069,627 | 299 | no failure, 5 min |
| `FuzzDecodeFieldsKey` | json v2 | `7a36368` + JX-1's fix | 564,764 | 304 | no failure, 5 min |
| `FuzzDecodeFieldsKey` | json v1 | `7a36368` | 628,982 | 224 | no failure, 5 min |

These were coverage-guided runs (`go test -fuzz`, `-parallel 2`), four at once on 8 CPUs. Like the re-check, the json v2 runs carry the proposed fix, so the fuzzer can look past the known finding. No crashing input was found beyond JX-1's seeds, so nothing was added under `testdata/fuzz`. The JX-1 seeds are the crashing inputs, and they are committed with JX-1's fix proposal.

### Validation (at `7a36368` with the two fuzz files)

- `gofmt -l` over the six modules: empty. The new files use LF line endings.
- `go vet ./...`: clean in `messaging`, `httpserver`, `currency`, `tests/units/messaging`, `tests/units/httpserver` and `tests/units/currency`, on both settings.
- `go test -count=1 -cpu 1,4 ./...`:

  | Module | json v2 | json v1 |
  |---|---|---|
  | `tests/units/messaging` | **FAIL**: `FuzzJSONFieldPair` seeds 11–14 (JX-1); everything else passes (`-skip '^Fuzz'`: ok, 15.4 s) | ok, 15.4 s |
  | `tests/units/httpserver` | **FAIL**: `FuzzDecodeFieldsKey` seeds 11–14 (JX-1); everything else passes (`-skip '^Fuzz'`: ok, 8.2 s) | ok, 13.7 s |
  | `tests/units/currency` | ok, 2.2 s | ok, 0.8 s |
  | with JX-1's fix (scratch), `tests/units/messaging` | ok, 15.6 s | ok, 15.5 s |
  | with JX-1's fix (scratch), `tests/units/httpserver` | ok, 8.0 s | ok, 12.3 s |

  The three package modules have no test files of their own.
- `go mod tidy -diff`: empty in all six modules (JF-2 closed).
- `go doc -all` against `c8729cc`, on both settings: no exported identifier, signature, type or field changed in `messaging`, `httpserver` or `currency`. Only doc prose differs: messaging's package doc and `JSON`, httpserver's `Ctx.Decode`, and currency's `Amount` and `UnmarshalJSON` text.
- **Not run here:** `-race` (no gcc on Windows) and Go 1.26 with `GOEXPERIMENT=jsonv2`.

## Last check

- **Checker:** an independent Opus checker who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** `ad259c1` on `ci/go-1.27` (`9e01e40` messaging, `ad259c1` httpserver), the fixes of JX-1 and JX-2, and the whole `sameFault` guard. `.github/` was not read.
- **Toolchain:** Go 1.27.4 (`windows/amd64`, `GOTOOLCHAIN=local`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race`, no cgo.
- **Sources read:** `messaging/json_field_v2.go`, `httpserver/decode_field_v2.go` (identical code apart from comments and a nil check), their callers and docs, and Go 1.27.4's `encoding/json/v2_inject.go` (`transformUnmarshalError`), `v2_decode.go` (`Number.UnmarshalJSONFrom`), `v2_options.go` (`ReportErrorsWithLegacySemantics`), `v2/arshal.go`, `v2/arshal_default.go`, `v2/arshal_methods.go` and `v2/errors.go` (`isFatalError`, `newSemanticErrorWithPosition`, `collapseSemanticErrors`).
- **How:** every probe goes through the exported API (`messaging.JSON`'s handler, and `Ctx.Decode` on a real `httpserver.Server`), on both settings, in a scratch worktree that is now removed.

### Verdict

**Not closed. The approach still leaks, and I recommend replacing it on json v2** (see "Recommendation").

JX-1's five reproductions and JX-2's tests hold: the suffix and empty-`Field` branches are now guarded. But two of `sameFault`'s other branches still accept a second decode that stopped on **another** member, and both pairs (messaging's `field` and httpserver's client-visible `Fields` key) then name a wrong field of the type on json v2, while json v1 names the right one:

| Finding | Severity | Branch | Who chooses the wrong field |
|---|---|---|---|
| **JY-1** | Important | `path == typeErr.Field` | the sender: a dot in a map key (or a tag with a dot) makes two different pointers give the same dotted path |
| **JY-3** | Important | `path == typeErr.Field` | the sender: a type that decodes itself through json v2 (`UnmarshalJSONFrom`, `UnmarshalText`) returns an error whose pointer is relative to the type, which the walk then reads over the root |
| **JY-2** | Minor | the method branch | the sender, given a stateful method (a replay or uniqueness check): the same error at another member is accepted |
| **JY-4** | Minor | tests | the fuzz oracle passes a wrong field when its names are a subsequence of the fault's `Field`, so the fuzzers cannot report JY-1 |
| **JY-5** | Minor | docs | json v2 reports a nil embedded pointer to an unexported struct as `Wrong type` with a pair, and refuses every body for a struct with a `,format:` tag; json v1 reports `Malformed JSON` and accepts. The docs list neither |

This is the fourth round that finds a new way to name a wrong field. Each fix has closed one shape of "the second decode stopped elsewhere" and left the others: the second decode has different semantics from the first by design, and the only link between the two is a dotted string that json v2 itself calls ambiguous (`v2_inject.go`: "This may be ambiguous, but the prior representation was always ambiguous as well. Users that care about precise positions should use v2 errors"). A guard that compares that string cannot be exact.

The privacy half still holds on both settings: under every probe, every mutant and the four fuzz runs, neither pair ever held a map key, a slice index, a value or the payload's spelling. The walker only emits the type's own names. Every finding below names a wrong **field of the type**, never payload.

### JY-1 — Important — two pointers that differ only by a dot pass `sameFault`'s exact branch, so the pair names a wrong field (messaging and httpserver)

`sameFault` accepts `path == typeErr.Field`, where `path` is the second decode's JSON Pointer with every `/` turned into `.`. The first decode's `Field` is built the same way by `transformUnmarshalError`. Both are lossy: the pointers `/m/k.n.z/b` and `/m/k/n/z.b` both become `m.k.n.z.b`. When the second decode stops early (any of json v2's early-stop causes: a `string` option on a slice, case twins, an opaque struct, an `atomic` type) on a member of the fault's Go type whose pointer joins to the fault's `Field`, the check passes. The pair is then built from the second decode's pointer, so it names the early member.

The sender writes the map key. No tag with a dot is needed, though one works too.

```go
type p1Inner struct {
	B []int            `json:"b,string"` // json v1 ignores the option; json v2 refuses it
	N map[string][]int `json:"n"`
}
type p1Root struct {
	M map[string]p1Inner `json:"m"`
}
// {"m":{"k.n.z":{"b":[1]},"k":{"n":{"z.b":"x"}}}}
//   first decode (legacy): b is fine, the fault is /m/k/n/z.b: []int ← "x", Field "m.k.n.z.b"
//   second decode: stops at /m/k.n.z/b ([]int with a string option), path "m.k.n.z.b"
```

| Probe (body abridged) | Shape | json v1 | json v2 (messaging `field`, httpserver key) |
|---|---|---|---|
| P1 / H1 | `string` option on a slice, a map key with dots | `m.n` | **`m.b`** |
| P2 / H2 | case twins in a type that refers to itself through a map | `m.n` | **`m.name`** |
| P4 / H4 | an opaque struct, a map key with dots | `m.n` | **`m.op`** |
| P5 / H5 | `atomic.Int64`, a map key with dots | `m.n` | **`m.c`** |
| P6 / H6 | a tag with a dot (`json:"a.x"`) and a map `a` | `a` | **`a.x.b`** |
| `fzRoot` (the fuzz target's own type) | `{"kids":{"x.self":{"sl":[1]},"x":{"self":{"sl":"s"}}}}` | `kids.self.sl` | **`kids.sl`** |

In httpserver the wrong key goes back to the client in `Fields`. The doc's own words, "the same Go type, at the same path", are not what is checked: the same *dotted* path is.

**Fix within this approach:** compare pointers, not dotted strings. The first decode only gives a dotted string, so the exact branch would have to be dropped, or allowed only when no token of the second decode's pointer holds a `.` and the dotted `Field` has a single reading over the type. That is the walk the recommendation below already does, without a second decode.

### JY-3 — Important — a type that decodes itself through json v2 returns a relative pointer that equals the fault's `Field`, and the walk reads it over the root (messaging and httpserver)

json v2 positions a method's `*SemanticError` only when its `JSONPointer` is empty (`newSemanticErrorWithPosition`). An `UnmarshalText` that returns a semantic error is not positioned at all (`arshal_methods.go`). Only `UnmarshalJSON`'s error is prefixed (`collapseSemanticErrors`). So a type whose `UnmarshalJSONFrom` or `UnmarshalText` decodes its value with `jsonv2.Unmarshal` (the json v2 idiom) returns an error whose pointer is relative, `/q`, on **both** decodes. The first decode's `Field` is then `q`, the second decode's path is `q`, the exact branch passes, and `w.tokens(typ, ["q"])` walks it over the **root** type. If the root has a member `q` of the same Go type, the pair names it.

```go
type p20From struct{ Q int }
func (f *p20From) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	v, err := dec.ReadValue()
	if err != nil { return err }
	var x struct{ Q int `json:"q"` }
	if err := jsonv2.Unmarshal(v, &x); err != nil { return err }
	f.Q = x.Q
	return nil
}
type p20Root struct {
	O p20From `json:"o"`
	Q int     `json:"q"`
}
// {"o":{"q":"s"}} → messaging field=q, httpserver Fields {"q":"Wrong type"}; the fault is inside o
```

The same happens with an `UnmarshalText` that returns `jsonv2.Unmarshal`'s error: `{"t":"{\"q\":\"s\"}"}` gives `q` in both packages. json v1 cannot build these types (no `encoding/json/v2`), so the comparison is with the right answer: `o` (or no pair), never `q`. The committed test `TestJSON_FieldPairOfATypeThatDecodesItselfWithARelativePointer` covers only a root with no member that the relative pointer matches. Its comment ("never names a member that the pointer happens to match") is what this probe disproves.

### JY-2 — Minor — the method branch has no place in it, so a stateful method steers the pair (messaging and httpserver)

When the second decode's error wraps a `*json.UnmarshalTypeError`, `sameFault` compares only `Field`, `Type` and `Value`, not where the error happened. A method that fails on its second call for the same input passes that check at an earlier member:

```go
type p3Uniq string // a uniqueness (replay) check: the second time it sees a value it refuses it
func (u *p3Uniq) UnmarshalJSON(b []byte) error {
	if _, again := seen.LoadOrStore(string(b), true); again {
		return &json.UnmarshalTypeError{Value: "string", Type: reflect.TypeFor[p3Uniq]()}
	}
	*u = p3Uniq(b)
	return nil
}
type p3Root struct{ X, Y p3Uniq } // tags "x", "y"
// {"x":"id1","y":"id1"}: first decode fails at y; the second decode fails at x (already seen).
// json v1: field=y. json v2: field=x, Fields {"x":"Wrong type"}.
```

Both docs say that a stateful `UnmarshalJSON` that answers differently the second time leaves the pair out ("and then the key is \"body\""). Here the method answers *the same way* at another member, and the pair is wrong. The final check named this a residual risk that "needs a method written to do it, not a sender". A replay or uniqueness guard is an ordinary method, and the sender picks which member repeats the value. It is Minor because it needs such a method on the type.

### JY-4 — Minor — the fuzz oracle cannot see JY-1

`fzCheckPath` accepts a pair whose names are, ignoring case, members of the first decode's `Field` **in order**. `kids.sl` is a subsequence of `kids.x.self.sl`, so the oracle passes JY-1's wrong pair for `fzRoot` (checked: the body above, added as a seed in scratch, passes `FuzzJSONFieldPair` on json v2). Both targets hold every ingredient of JY-1 (`Self`, `Kids`, `M`, the `sl,string` slice, the opaque struct, the twins). The fuzzer can generate the input and cannot report it. An exact oracle would compare with the unique reading of the first decode's own `Field` (see the recommendation): absent, or equal to it.

### JY-5 — Minor — two undocumented differences between the settings

**A nil embedded pointer to an unexported struct** (this code passes it on):

```go
type p16emb struct{ E int `json:"e"` }
type p16Root struct {
	*p16emb
	M map[string]map[string]int `json:"m"`
}
// {"e":1}: json v1 → reason=Malformed JSON; json v2 → reason=Wrong type field=e
```

json v2's legacy transform turns every `SemanticError`, `errNilField` included, into a `*json.UnmarshalTypeError` (here with the root's type). The pair `e` is the member json could not set, so it is not a wrong field.

**A struct with a `,format:` tag option** (encoding/json's own behaviour, outside this diff): ``struct{ T time.Time `json:"t"`; TF time.Time `json:"tf,format:'2006-01-02'"` }`` is refused on json v2 for **every** body, `{}` and a valid RFC 3339 time included, as `Wrong type` with no pair. json v1 ignores the option and accepts them. The cause is `errUnsupportedFormat`, which is not gated on legacy semantics (`arshal_default.go`).

The package docs list the reasons that differ between settings (`,string`, a number for a `time.Time`, a string for a `json.Number`) but neither of these. Only the documented parity is incomplete.

### Probe list

Each probe ran through `messaging.JSON` on both settings. P1 to P6 and the JY-3 pair also ran through `Ctx.Decode` (`H1`–`H8`, `H20`, `H21`). "—" is no pair (`body` in httpserver).

| # | Early-stop cause or feature | Body | json v1 | json v2 | Verdict |
|---|---|---|---|---|---|
| P1 | `string` option on a slice + dotted map key | `{"m":{"k.n.z":{"b":[1]},"k":{"n":{"z.b":"x"}}}}` | `m.n` | **`m.b`** | JY-1 |
| P1b | the same fault alone | `{"m":{"k":{"n":{"z.b":"x"}}}}` | `m.n` | `m.n` | ok |
| P2 | case twins + self through a map + dotted key | `{"m":{"k.n.z":{"Name":1},"k":{"n":{"z.Name":5}}}}` | `m.n` | **`m.name`** | JY-1 |
| P3 | stateful `UnmarshalJSON` | `{"x":"idN","y":"idN"}` | `y` | **`x`** | JY-2 |
| P4 | opaque struct + dotted key | `{"m":{"k.n.z":{"op":{}},"k":{"n":{"z.op":5}}}}` | `m.n` | **`m.op`** | JY-1 |
| P5 | `atomic.Int64` + dotted key | `{"m":{"k.n.z":{"c":{}},"k":{"n":{"z.c":"s"}}}}` | `m.n` | **`m.c`** | JY-1 |
| P6 | tag with a dot + `string` option on a slice | `{"a.x":{"b":[1]},"a":{"x.b":"s"}}` | `a` | **`a.x.b`** | JY-1 |
| P7 | `string` option on `any` + dotted key | `{"m":{"k.n.z":{"sa":1},"k":{"n":{"z.sa":1},"i":"s"}}}` | `m.i` | — | safe (Go types differ) |
| P8 | two `json.Number`s | `{"a":"1","b":"x"}` / `{"a":1,"b":{}}` | Malformed / `b` | `b` / `b` | ok (documented reason) |
| P9 | `time.Time` alone: a number, a date without a time | `{"t":5}`, `{"t":"2020-01-01"}` | Malformed, Malformed | `t`, Malformed | ok (documented reason) |
| P9b | a struct with a `,format:` tag | `{"tf":5}`, `{"t":"2020-01-01T00:00:00Z"}`, `{}` | Malformed, accepted, accepted | refused, `Wrong type` and no pair, all three | JY-5 (encoding/json's own) |
| P10 | `,inline` map (not honoured under v1 options) | `{"x":"s","y":1}` | `x` | `x` | ok |
| P10c | `,unknown` `jsontext.Value` + dotted key (v2 only) | `{"z":1,"m":{"a.b":{"c":"s"}}}` | n/a | `m` | ok |
| P11 | `TextUnmarshaler` given an object / its own type error | `{"t":{"inner":1},"inner":"s"}`, `{"t":"bad"}`, `{"s":["ok","bad"]}` | `t`, `t.inner`, `s.inner` | same | ok |
| P12 | generic `UnmarshalJSONFrom` that inherits the outer options (`jsonv2.UnmarshalDecode`) + twins | four bodies | n/a | — | safe |
| P13 | `RawMessage`, `any`, `fmt.Stringer` | `{"r":1,"any":{"a":[1]},"st":5}`, `{"st":{}}` | `st` | `st` | ok |
| P14 | `UnmarshalJSON` returning `jsonv2.Unmarshal`'s error (prefixed) | `{"l":{"q":"s"}}`, with a map twin | n/a | — | safe |
| P15 | alias-idiom `UnmarshalJSON` in a field, a map, a self map, a dotted key | four bodies | `l.qty`, `lm.qty`, `kids.l.qty`, `kids.qty` | same | ok |
| P16 | nil embedded pointer to an unexported struct | `{"e":1,...}`, `{"e":"s"}` | Malformed | `e` | JY-5 |
| P17 | depth > 10000 in `any` | `{"any":[[[…,"q":"s"}` | Malformed | Malformed | ok |
| P18 | invalid UTF-8 in a map key | `{"m":{"k\xff":{"n":{"a":"s"}}}}` | `m.n` | `m.n` | ok |
| P19 | duplicate names | `{"m":{…[1]},"m":{…"s"}}` | `m.n` | `m.n` | ok |
| P20 | `UnmarshalJSONFrom` returning `jsonv2.Unmarshal`'s error (relative pointer) | `{"o":{"q":"s"}}` | n/a | **`q`** | JY-3 |
| P21 | `UnmarshalText` returning `jsonv2.Unmarshal`'s error | `{"t":"{\"q\":\"s\"}"}` | n/a | **`q`** | JY-3 |
| H7, H8 | httpserver: unknown member before / after the fault (first decode rejects unknown members, the second does not) | `{"zz":1,"m":…}`, `{"m":…,"zz":1}` | `body: Unknown field`, `m.n` | same | ok |

Size: P17 hits json's depth limit before any type error on both settings. httpserver's body limit cuts first and is reported as `Too large` (unchanged).

### Mutation table

The fixer's six "equivalent in practice" survivors (M02, M03, M04, M05, M10, M11) are not defined in the repository or in the two commit messages, so I could not mutate them by name. I mutated every operator of the code that `9e01e40` and `ad259c1` added or changed instead (the four-way `switch`, the prefix cut, `decodesItself` and its three interfaces, the `json.Number` exception, and the method and `GoType` checks). Any one-operator mutant of that code is among the 19 below.

Each mutant ran on the default setting (json v2: `sameFault` exists only there) against its module's committed unit suite (`go test -count=1 ./...` in `tests/units/messaging` or `tests/units/httpserver`, fuzz seeds included), in a scratch worktree at `ad259c1`. The same mutant was applied to both packages. "+K" marks a mutant re-run with my scratch kill tests added (not committed). G16 was not defined.

| ID | Mutation | messaging | httpserver | Note |
|---|---|---|---|---|
| G01 | `decodesItself` without `json.Unmarshaler` | Killed (`…OwnError`, `…OwnErrorWithNoField`) | Killed (same twins) | |
| G02 | `decodesItself` without `jsonv2.UnmarshalerFrom` | **Survived**; +K Killed | **Survived** | **real**: an `UnmarshalJSONFrom`-only type whose error has no pointer (`jsonv2.Unmarshal(raw, &n)` on `{}`) must give the holder (`o`); the mutant gives no pair. No committed test has such a type except `json.Number`, which the explicit exception hides |
| G03 | `decodesItself` without `encoding.TextUnmarshaler` | Survived; +K Survived | Survived | equivalent: json v2 never positions an `UnmarshalText` error (it returns a semantic error as it is, and wraps anything else), so the suffix and empty-`Field` branches never end on a type that only has `UnmarshalText` |
| G04 | `decodesItself(t)` checks `t`, not `*t` | Killed | Killed | |
| G05 | empty `Field` (not a `json.Number`) → `return true` | **Survived**; +K Killed | **Survived** | **real**: a method whose error has no pointer and the `GoType` of a struct, after an earlier case-twin member of that struct (`{"tw":{"Name":1},"u":5}`): the mutant names `tw.name`. The input is crafted, but the branch has no test of its refusal |
| G06 | `return ok` (no `decodesItself`) | build failure, then G06b `|| end != nil`: Killed (`…EarlierMemberOfTheSameTypeIsRefused`, fuzz seeds) | Killed (same) | JX-1's tests |
| G07 | prefix cut one byte longer | Killed (`…OwnError`) | Killed | |
| G08 | prefix cut one byte shorter | Killed (`…OwnError`) | Killed | |
| G09 | no `json.Number` exception | Survived | Survived | equivalent: `*json.Number` has `UnmarshalJSONFrom`, so `decodesItself` accepts it anyway. G09+G02 together: Killed in both (`TestJSON_FieldPairOfAJSONNumber`, `TestDecode_WrongTypeKeyOfAJSONNumber`) |
| G10 | exact branch with `strings.EqualFold` | **Survived**; +K Killed | **Survived** | **real, not equivalent**: two tags that differ only in case (`json:"b,string"` on a slice, `json:"B"`), `{"m":{"x":{"b":[1],"B":"s"}}}`. json v2 stops on `b`, the fault is `B`, and the mutant names `m.b`. The final check's S11 ("equivalent in practice") missed tags that differ in case |
| G11 | suffix without its dot | Survived | Survived | equivalent in practice: no input found. The cut must land inside a token and walk to a type that decodes itself, at a place where the second decode stopped without a deeper pointer |
| G12 | method branch: `return inner != nil` | Killed (`…AnswersDifferentlyTheSecondTime`) | Killed (same) | |
| G13 | no `GoType` check | Killed | Killed | |
| G14 | `decodesItself` always true | Killed (`…EarlierMemberOfTheSameTypeIsRefused`, fuzz seeds) | Killed (same) | |
| G15 | exact branch removed | Killed (12+ tests) | Killed (12+ tests) | |
| G17 | `decodesItself(reflect.PointerTo(end))` | Killed | Killed | |
| G18 | empty `Field`: prefix `""` (the root) | Killed (`…OwnErrorWithNoField`) | Killed | |
| G19 | suffix branch never taken | Killed (`…OwnError`) | Killed | |

| | Mutants (per package) | Killed by the committed suite | Equivalent | Real survivors | Score (killed of non-equivalent) |
|---|---|---|---|---|---|
| messaging | 18 | 12 | 3 (G03, G09, G11) | 3 (G02, G05, G10) | 80% |
| httpserver | 18 | 12 | 3 | 3 | 80% |

All three real survivors make the guard looser or drop a pair, and each is killed by a scratch test of a few lines. None is the size of JY-1 to JY-3, which no mutant needs: they are holes in the unmutated code.

### Fuzz results

The committed targets ran at `ad259c1` with no change, four at once (`go test -fuzz`, `-parallel 2`, `-fuzztime 10m`) on 8 CPUs, the json v1 runs with their own `GOCACHE`. A mutation batch ran at the same time, so the rates are low.

| Target | Setting | Executions | New interesting | Result |
|---|---|---|---|---|
| `FuzzJSONFieldPair` | json v2 | 7,537,141 | 84 (corpus 924) | no failure, 10 min |
| `FuzzJSONFieldPair` | json v1 | 8,877,285 | 355 (corpus 384) | no failure, 10 min |
| `FuzzDecodeFieldsKey` | json v2 | 1,197,946 | 201 (corpus 725) | no failure, 10 min |
| `FuzzDecodeFieldsKey` | json v1 | 2,053,297 | 307 (corpus 336) | no failure, 10 min |

No failing input was written under `testdata/fuzz`. That is **not** evidence against JY-1 to JY-3. JY-1's input for `fzRoot` passes the oracle (JY-4). JY-2 and JY-3 need a stateful method or a json v2 method that neither target's types hold.

### Validation (at `ad259c1`, both settings, in a clean checkout)

- `gofmt -l`: empty in `messaging`, `httpserver`, `currency`, `tests/units/messaging`, `tests/units/httpserver` and `tests/units/currency`.
- `go vet ./...`: clean in the six modules, on both settings.
- `go test -count=1 -cpu 1,4 ./...`:

  | Module | json v2 | json v1 |
  |---|---|---|
  | `tests/units/messaging` | ok, 13.5 s | ok, 13.5 s |
  | `tests/units/httpserver` | ok, 7.3 s | ok, 7.9 s |
  | `tests/units/currency` | ok, 0.5 s | ok, 0.5 s |
  | `messaging`, `httpserver`, `currency` | no test files | no test files |

- `go mod tidy -diff`: empty in all six modules, on both settings.
- `go doc -all` against `c8729cc`, on both settings: every exported declaration of `messaging` (17), `httpserver` (42) and `currency` (32) is unchanged. Only doc prose differs: messaging's package doc and `JSON`, httpserver's `Ctx.Decode`, and currency's `Amount` text.
- **Not run here:** `-race` (no gcc on Windows) and Go 1.26 with `GOEXPERIMENT=jsonv2`.

### Recommendation

**Replace the approach on json v2.** Do not try to patch `sameFault` a fifth time. It ties two decodes with different semantics through a string json v2 itself calls ambiguous, and each round has found another branch where the tie is loose: the suffix (JX-1), the exact dotted string (JY-1), relative pointers (JY-3) and the method branch (JY-2). The rest of the machinery is sound: the walker, the exact/fold matching, the cache, and the privacy property.

**The simplest exact rule, by construction:** on json v2, build the pair from the **first** decode's own error only, and keep it only when:

1. **No type that decodes itself is reachable from `T`.** Walk `T`'s type graph (struct fields as `jsonFields` lists them, pointers, slices, arrays, map values) and refuse if any type, or a pointer to it, implements `json.Unmarshaler`, `jsonv2.UnmarshalerFrom` or `encoding.TextUnmarshaler`. This includes `json.Number` and `currency.Amount`. `time.Time` has `UnmarshalJSON` too, but json v2 decodes it with its own arshaler, so it could be exempted once a test pins that its errors carry json's own pointer. The answer depends only on `T`, so it can be cached per type. Then every `*json.UnmarshalTypeError` the first decode returns is json's own, and its `Field` is exactly json's pointer joined with dots. No method can hand over a relative or invented `Field` (J-1, JY-3), and none can answer differently (JY-2).
2. **That `Field` reads over `T` in exactly one way and the reading ends on the error's `Type`.** This is `w.dotted(T, typeErr.Field, typeErr.Type)` as it stands: every split of the dots, names matched as json matches them (exact, then folded), map keys and indices of any content. The real pointer is always one reading. If it is the only one, its names are the fault's names. If a dot in a key or a tag makes a second reading (JY-1's shape), the pair is left out.

Otherwise there is no pair (`body` in httpserver). This removes the second decode, `sameFault`, `decodesItself`'s role in it, `pointerTokens` and `w.tokens` (about 120 lines per package). `Unmarshal` also stops running twice, and a type's `UnmarshalJSON` stops being called twice. The rule needs no assumption about which early stops json v2 adds, now or in a later Go release.

**What it gives up, on json v2 only:** a pair for a fault inside, or held by, a type that decodes itself. `premium` for a `currency.Amount` becomes no pair (`body`), and so do `lines.id` for a method's own error and `num` for a `json.Number` (and `when` for a `time.Time`, unless it is exempted), in any type that holds such a field. json v1 is unchanged. The tests that pin those pairs on json v2 (`TestJSON_FieldPairInsideATypeWithItsOwnUnmarshalJSON`, the `*OwnError*` and `JSONNumber` tests, currency's outer-path probe, and their httpserver twins) would change to expect no pair, and the docs would say so. If the founder wants those pairs back, the only exact route I see is a pair that stops at the holder, built from a decode the package controls (`jsonv2.Unmarshal` with `DefaultOptionsV1()`, legacy semantics kept, and `WithUnmarshalers` hooks that record the pointer where each self-decoding type starts). That is a design change, not a guard, and should not block this branch.

**For the fuzz targets:** with the rule above, the exact oracle is simple: the pair is absent, or equal to the unique reading of the first decode's `Field` (JY-4).

## Exact-rule check

- **Reviewer:** an independent, adversarial Opus reviewer who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** `534b673` (messaging) and `815ecfb` (httpserver) on `ci/go-1.27`, on top of `7fb3edd`. These commits implement the "exact rule" recommended at the end of the last check. `.github/` was not read.
- **Toolchain:** Go 1.27.4 (`windows/amd64`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race` and no cgo on this machine.
- **Sources read:** `messaging/json_field_v2.go`, `messaging/json.go`, `httpserver/decode_field_v2.go` (the same code apart from comments and `typ == nil`), `httpserver/decode.go`, the v1 and `_old` files, the fuzz oracle, and Go 1.27.4's `encoding/json/v2_inject.go` (`transformUnmarshalError`), `v2/fields.go` (`makeStructFields`, `parseFieldOptions`, `matchFoldedName`), `v2/fold.go` and `v2/arshal_default.go` (struct member lookup).
- **How:** every probe went through the exported API (`messaging.JSON`'s handler, and `Ctx.Decode` on a real `httpserver.Server`) on both settings. It ran in scratch worktrees and a scratch module, all now removed. For each case I also logged the raw `*json.UnmarshalTypeError` and checked which Go field json actually filled (by decoding a valid value of the same body).

### Verdict

**Fix first.** On json v2 the rule still names a **wrong field** in both packages. The worst case needs no unusual type. A struct holding a `map[int]S`, where `S` has an `int` field, gets the pair `m.a` for `{"m":{"x.a":1}}`, although the fault is the **key** of `m` (JZ-1). The sender chooses the key, so the sender chooses the wrong field. That is the client-visible `Fields` key in httpserver, and the `field` pair in messaging.

The rule rests on two assumptions:

- **(A)** The decoder's `Field` is the path to a value whose Go type is `Type`.
- **(B)** The walker lists the struct members that json v2 matches, in the way json v2 matches them.

Neither holds:

- (A) is false for a map key that does not decode (JZ-1) and for a nil embedded pointer to an unexported struct (JZ-5).
- (B) is false for single-quoted and malformed tag names (JZ-2), for names that Go's dominance rule drops (JZ-3), and for exact-before-fold matching across splits (JZ-4).
- httpserver alone also reads a `Field` that a method of a **dynamic** type wrote (JZ-6). `decodesAny` sees only the static type.

Condition (1) works as designed for static types. The cache is race-free. json v1 is unchanged, the exported API is unchanged, and no probe, mutant or fuzz run put a map key, a slice index, a value or the payload's spelling into a pair. Every wrong pair is a sequence of the type's own names, so privacy holds and exactness does not.

| Finding | Severity | Package | Who triggers it | Needs an unusual type? |
|---|---|---|---|---|
| **JZ-1** | **Important** | both | the sender (a dot in a non-string map key) | no: `map[int]S` with an `int` in `S` |
| **JZ-2** | Important | both | the sender (picks the spelling) | yes: a single-quoted or malformed `json` tag name, plus a case twin |
| **JZ-3** | Important | both | the sender (picks the spelling) | yes: two fields with the same name at one depth, plus a case twin |
| **JZ-4** | Important | both | the sender (picks the spelling) | yes: a tag name with a dot, plus a case twin |
| **JZ-5** | Important | both | the sender | yes: a nil embedded pointer to an unexported struct, plus a case twin of the holder's own type |
| **JZ-6** | Important | httpserver | the sender, given a pre-set interface field | yes: `Decode` into a value whose `any` field is pre-set to a type with `UnmarshalJSON` |
| **JZ-7** | Minor | tests | none | the fuzz oracle re-implements the walker's model, so it cannot see JZ-1 to JZ-6 |
| **JZ-8** | Minor | tests | none | real mutation survivors, among them an unguarded stack overflow in httpserver's tests |
| **JZ-9** | Minor | both | the sender | cost: the 1024-byte limit is justified, but a 1 KB body still buys about 30–40 ms of CPU |
| **JZ-10** | Nit | httpserver | none | a stray `/` in a doc comment |

### JZ-1 — Important — a map key that does not decode reads as a member of the value (messaging and httpserver)

```go
type S struct{ A int `json:"a"` }
type T struct{ M map[int]S `json:"m"` }
```

| Body | json v2 raw error | json v1 pair | json v2 pair | Truth |
|---|---|---|---|---|
| `{"m":{"x.a":1}}` | `Field=m.x.a Type=int`, "cannot unmarshal number x.a" (the key) | `m` | **`m.a`** | `m` (its key) |
| `{"m":{"x":{"a":1}}}` | `Field=m.x Type=int` | `m` | none | `m` |
| `map[int8]S`-style `{"m":{"300.a":{}}}` (`A int8`) | `Field=m.300.a Type=int8` | `m` | **`m.a`** | `m` |
| `map[int][]S`: `{"m":{"x.0.a":[]}}` | `Field=m.x.0.a Type=int` | `m` | **`m.a`** | `m` |
| `map[uint]map[string]S` (`A uint`): `{"m":{"-1.z.a":{}}}` | `Field=m.-1.z.a Type=uint` | `m` | **`m.a`** | `m` |

The same bodies give `Fields{"m.a": "Wrong type"}` through `Ctx.Decode`.

**Cause.** When json v2 cannot decode a map key, its pointer ends at the **key**, and `Type` is the key's type. The walker always reads a map step as "a key, then a value of the element type". It splits `x.a` into the key `x` and the member `a`, and that member's type equals the key's type, so the false reading is the only one.

**Expected:** `m`, or no pair. **Actual:** `m.a`, a member that was never refused.

`map[time.Time]S` is not affected, because a bad time key is "Malformed JSON" on both settings.

**Fix direction.** In the map branch, for a key kind other than string:

- accept a key segment only when it parses as the key kind (json could not have gone past it otherwise);
- add a reading that ends **at the key** when the remaining path is one key that does not parse and the key's type is `want`.

Or simply refuse the pair whenever a map with a non-string key is reachable from `T`.

### JZ-2 — Important — the walker parses `json` tag names differently from json v2 (messaging and httpserver)

json v2 (`v2/fields.go`, `parseFieldOptions`) honours a **single-quoted** name, `json:"'Q'"` → `Q`, even under v1 options. A name holding `\`, `"`, `'` or `` ` `` that is not a valid quoted name falls back to the **Go field name**. `jsonFields` takes the text before the first comma (`'Q'`, `a\b`). The true reading then disappears, and a case twin supplies a unique false reading.

| Type | Body | Go field json v2 fills | json v1 pair | json v2 pair |
|---|---|---|---|---|
| ``struct{ X int `json:"'Q'"`; Y int `json:"q"` }`` | `{"Q":"s"}` | `X` (name `Q`) | `q` (correct on v1: v1 reads the name `'Q'` literally) | **`q`** (wrong) |
| ``struct{ X int `json:"a\\b"`; Y int `json:"x"` }`` | `{"X":"s"}` | `X` | `X` | **`x`** (wrong) |
| ``struct{ X int `json:"a\"b"`; Y int `json:"x"` }`` | `{"X":"s"}` | `X` | `X` | **`x`** (wrong) |

**Expected:** `Q` / `X`, or no pair. **Actual:** the case twin.

**Fix direction.** Refuse the pair when any reachable tag name starts with `'` or holds one of `` \ " ' ` ``. Re-implementing json v2's parser is the other option, but it is the kind of drift that produced J-1 to JY-3.

### JZ-3 — Important — a name that Go's dominance rule drops is still walked (messaging and httpserver)

```go
type T struct {
	A int `json:"x"`
	B int `json:"x"` // same name, same depth: json drops both A and B
	C int `json:"X"`
}
```

Body `{"x":"s"}`. json v2 has no exact `x`, so it folds to `C` (decoding `{"x":5}` sets `C`). The error is `Field=x Type=int`. The walker still lists `A` and `B` and tries exact names first, so it finds `x` and stops before trying the fold. Pair: **`x`**. json v1 says `X`, which is correct.

Two embedded structs that each carry the same tagged name at the same depth behave the same way. **Expected:** `X`, or no pair. **Actual:** `x`.

**Fix direction.** Refuse the pair when a struct reachable from `T` has two fields with the same name at the same depth (after embedding), or apply Go's dominance rule as `makeStructFields` does.

### JZ-4 — Important — exact-before-fold is decided per struct, not per segment (messaging and httpserver)

json v2 tries the exact name and then a folded one **for the member name it read**. `dottedWalk.walk` runs the exact pass over **every split** of the rest of the path, and skips the fold pass whenever any split matched exactly. A tag with a dot gives a second split, which then hides the true, folded reading:

| Type | Body | Go field json v2 fills | json v1 pair | json v2 pair |
|---|---|---|---|---|
| ``struct{ X int `json:"a.b"`; Y struct{ B int `json:"b"` } `json:"A"` }`` | `{"a":{"b":"s"}}` | `Y.B` | `A.b` | **`a.b`** (`X`) |
| ``struct{ M map[string]int `json:"a"`; Z int `json:"A.B"` }`` | `{"a.b":"s"}` | `Z` | `A.B` | **`a`** (`M`) |

**Fix direction.** Decide exact-or-fold for each candidate segment, `seg := rest[:end]`: fold only when no field matches `seg` exactly. Or refuse the pair when a reachable tag name holds a dot. The last check's P6 already treated dotted tags as in scope.

### JZ-5 — Important — json v2's error for a nil embedded pointer has the holder's type, not the value's (messaging and httpserver)

```go
type inner struct{ E int `json:"e"` }
type T struct {
	*inner                 // nil, unexported: json cannot allocate it
	Self *T `json:"E"`
}
```

Body `{"e":1}`. json v2 reports `Field=e Type=T` ("cannot set embedded pointer to unexported struct type"). The walker reads `e` exactly, which ends on `int`, not `T`, so it falls back to the fold. `E` (`*T`) ends on `T`, so the only reading is `E`. Pair: **`E`**. The fault is the member `e` of the embedded struct. json v1 reports "Malformed JSON". This breaks assumption (A): the `Type` is not the type of the value at `Field`.

**Fix direction.** Refuse the pair when `want` is a struct that embeds a pointer to an unexported struct. That is cheap, and can be cached with `decodesAny`.

### JZ-6 — Important — httpserver: a pre-set interface field hides a type that decodes itself

`Ctx.Decode(v)` decodes into the caller's value, which may already hold dynamic types. A pre-set interface field is the usual way to decode a polymorphic member. `decodesAny` walks only the static type, and an interface ends that walk:

```go
type custom struct{}
func (*custom) UnmarshalJSON([]byte) error {
	return &json.UnmarshalTypeError{Value: "x", Type: reflect.TypeFor[int](), Field: "q"}
}
type T struct {
	P any `json:"p"`
	Q int `json:"q"`
}
// handler: v := &T{P: &custom{}}; c.Decode(v)
```

Body `{"p":{}}`. json v2 passes the method's `Field` (`q`) on unchanged, and the walker reads it over `T`. Fields: **`{"q": "Wrong type"}`**. The fault is in `p`, and json v1 gives `p.q` (the method's text after the holder, which is documented).

messaging is not affected: `JSON` decodes into a zero `T`, so every interface is nil and json fills it with plain maps and slices.

**Fix direction.** In httpserver, refuse the key when an interface type is reachable from the body's type. Or walk the value (`reflect.ValueOf(v)`) instead of the type when an interface is non-nil.

### JZ-7 — Minor — the fuzz oracle shares the walker's model, so it cannot see JZ-1 to JZ-6

`fzExpectedPair` and `fzRead` in both fuzz files re-implement the same model:

- the same tag parsing (`strings.Cut(tag, ",")`);
- no dominance rule;
- exact-first per struct;
- the assumption that `Field` ends on a value of `Type`.

The fuzz types (`fzRoot`, `fzSelfRoot`) have no map with a non-string key, no quoted, malformed or duplicate tag names, and no case twin next to a dotted tag. Forty minutes of fuzzing found nothing, which says nothing about JZ-1 to JZ-6.

A sound oracle has to know the true path independently. For example, the target can build the payload from a typed tree, put the one bad value at a path it chose, and assert that the pair is absent or equal to that path.

### JZ-8 — Minor — mutation survivors

Details are in the mutation table below. Two survivors are real gaps in the tests:

- **httpserver K27:** `jsonFields` without its `seen` guard overflows the stack on an embedded self-pointer. messaging has a test that kills this mutant; httpserver has none.
- **httpserver K25:** a tag with options and no name (`json:",omitempty"`) would be named `""`. That only drops a key, but nothing in httpserver pins it.

Two more survivors are untested strictness that can only drop a pair, never name a wrong one:

- **K15, both packages:** a slice index must be all digits.
- **K03, both packages:** the `want == nil` guard. No committed test reaches a nil `Type`.

### JZ-9 — Minor — the 1024-byte `Field` limit is justified, but it still buys about 30–40 ms per request

The walk is memoised on `(type, offset)`, but every place in the path tries every later dot as the end of a map key or a dotted name. Its cost grows with the square of the `Field`'s length. Measured on an idle machine, through the walker alone or through `Ctx.Decode`, for a self-referential map type whose key is all dots:

| `Field` length | Time |
|---|---|
| 1 KB, `Ctx.Decode`, `map[string]*Self` | 32 ms |
| 1 KB, walker, the same type plus a dotted tag | 42 ms |
| 2 KB, walker | 148 ms |
| 16 KB, walker (contended machine) | 39 s |
| 64 KB, walker (contended machine) | 8 min 24 s |

httpserver's default body limit is 1 MiB, far above 1 KB. Without the limit, one request could pin a core for minutes. **Keep the limit.** A key of about 1015 bytes or more loses its pair, which is safe, and the key of Fields is cut to 64 bytes anyway.

Two smaller points:

- Consider 512 bytes (about 4x cheaper). Or keep 1024 and stop allocating `segmentEnds` per state.
- `TestJSON_FieldPairOfAPathOfDotsIsQuick` and its httpserver twin allow 5 s, about 100 times the real cost, so they would not catch a large regression. A bound near 1 s, or a benchmark, would.

### JZ-10 — Nit — a stray `/` in httpserver's doc comment

`httpserver/decode_field_v2.go`, `typeFieldPath`'s comment: `// / which leaves the key out (the caller names the whole body)`.

### What holds

- **Condition (1) for static types:** `decodesAny` follows pointers, slices, arrays, map keys and values, and struct fields, embedded ones included. It caches the answer, and it ends on recursive types.
- **The `time.Time` exemption:** checked in a slice, a map (with a dotted key), `**time.Time`, an array, and with `,string`. Each gives json's own path. A struct embedding `time.Time` gets the promoted `UnmarshalJSON`, is treated as decoding itself, and gives no pair. A bad `time.Time` map key is "Malformed JSON".
- **Generics, pointers to pointers, recursion:** generic types, `**struct`, recursive maps through pointers, and escaped names (`~`, `/`, both spellings) give the right pair or none.
- **Unicode folds:** the Kelvin sign and `ſ` match on both sides, because json v2's legacy fold is `strings.EqualFold`.
- **Other tag options:** `,inline` is not honoured under v1 options, so the walker's view of it is right. `case:strict` only adds readings, which is the safe direction. I first suspected an unexported embedded non-struct, but json v2 folds that member to the exported twin, so the pair is right.
- **The cache under concurrency:** `selfDecoding` is a `sync.Map`. Two goroutines that miss at once both compute the same boolean and store it, which is benign. `reaches` and `jsonFields` use only local state, `strings.Replacer` is safe for concurrent use, and each call has its own `walker`. `go test -count=20 -cpu 1,4,8` of the cache, goroutine, reach, exact and time tests passed in both modules.
- **json v1:** besides comments, the only change since `7fb3edd` is that the unused body argument is gone from `typeFieldPath` and `decodeFault`/`decodeFailure`. Behaviour is identical, and every probe above gives json's own `Field` on v1.
- **Exported API:** `go doc -all` of `messaging` and `httpserver` at `c8729cc` and at `815ecfb`, on both settings, differs only in doc prose (the package doc and `JSON`, and `Ctx.Decode`). No exported declaration changed.

### Probe list

All probes ran through `messaging.JSON` on both settings. Z1, Z5, Z7 and Z12 also ran through `Ctx.Decode`, with the same keys. "—" means no pair.

| # | Probe | Body | json v1 | json v2 | Verdict |
|---|---|---|---|---|---|
| Z1 | `map[int]S`, a dotted key | `{"m":{"x.a":1}}` | `m` | **`m.a`** | JZ-1 |
| Z2 | `map[int8]S`, an overflowing dotted key | `{"m":{"300.a":{}}}` | `m` | **`m.a`** | JZ-1 |
| Z3 | `map[int][]S` / `map[uint]map[string]S` | `{"m":{"x.0.a":[]}}` / `{"m":{"-1.z.a":{}}}` | `m` / `m` | **`m.a`** / **`m.a`** | JZ-1 |
| Z4 | `map[time.Time]S`, a dotted key | `{"m":{"x.a":{}}}` | Malformed | Malformed | ok |
| Z5 | a single-quoted tag `'Q'` plus a twin `q` | `{"Q":"s"}` | `q` | **`q`** | JZ-2 (correct on v1, wrong on v2) |
| Z6 | a malformed tag `a\b` / `a"b` plus a twin `x` | `{"X":"s"}` | `X` | **`x`** | JZ-2 |
| Z7 | two `x` tags plus `X` / two embedded `a` plus `A` | `{"x":"s"}` / `{"a":"s"}` | `X` / `A` | **`x`** / **`a`** | JZ-3 |
| Z8 | a dotted tag `a.b` next to a folded `A` | `{"a":{"b":"s"}}` | `A.b` | **`a.b`** | JZ-4 |
| Z9 | a map `a` next to a folded dotted tag `A.B` | `{"a.b":"s"}` | `A.B` | **`a`** | JZ-4 |
| Z10 | a nil embedded `*inner` plus `Self *T json:"E"` | `{"e":1}` | Malformed | **`E`** | JZ-5 |
| Z11 | an unexported embedded `myInt` plus `MYINT` | `{"myInt":"s"}` | `MYINT` | `MYINT` | ok (json folds to `MYINT`) |
| Z12 | httpserver: a pre-set `any` holding a type with `UnmarshalJSON` | `{"p":{}}` | `p.q` | **`q`** | JZ-6 |
| Z13 | `time.Time` in a slice, a map (dotted key), `**`, an array, with `,string` | five bodies | Malformed | `ts`, `m`, `p`, `a`, `t` | ok (documented difference in reason) |
| Z14 | a struct embedding `time.Time` | `{"n":"s"}` | Malformed | Malformed | ok |
| Z15 | a recursive map, a dotted key | `{"k":{"a":{"k":{"b.c":{"n":"s"}}}}}` | `k.k.n` | — | ok |
| Z16 | a generic `gen[gen[int]]` | `{"v":{"v":"s"}}` | `v.v` | `v.v` | ok |
| Z17 | escapes: tags `a~1b` and `a/b` | `{"a~1b":"s"}`, `{"a/b":"s"}` | `a~1b`, `a/b` | `a~1b`, `a/b` | ok |
| Z18 | Unicode folds: tags `K` (Kelvin) and `ſ` | `{"k":"s"}`, `{"S":"s"}` | `K`, `ſ` | `K`, `ſ` | ok |
| Z19 | `**struct` | `{"p":{"q":"s"}}` | `p.q` | `p.q` | ok |
| Z20 | `,inline` struct next to `B`; `case:strict` | `{"b":"s"}`; `{"A":"s"}`, `{"a":"s"}` | `B`; `A`, `a` | `B`; `A`, `a` | ok |
| Z21 | a key of 1010 dots in a `map[string]*Self` | `{"k":{"……":{"n":"s"}}}` | — | `k.n` in 32 ms | ok, see JZ-9 |

### Mutation table

Each mutant changed one operator of the json v2 code (`messaging/json_field_v2.go`, and the same edit in `httpserver/decode_field_v2.go`). It ran on the default setting against its module's committed suite (`go test -count=1 ./...`, fuzz seeds included), in a scratch worktree at `815ecfb`. K31 exists only in httpserver.

| ID | Mutation | messaging | httpserver | Note |
|---|---|---|---|---|
| K01 | `decodesAny` check skipped (httpserver: `typ == nil` only) | Killed | Killed | |
| K02 | `len(got) != 1` → `< 1` (keep the first of two readings) | Killed | Killed | |
| K03 | no `want == nil` check | Survived | Survived | untested guard; no committed test reaches a nil `Type` |
| K04 | `maxFieldPath` 1024 → 64 | Killed | Killed | |
| K05 | no `time.Time` exemption | Killed | Killed | |
| K06 | no `json.Unmarshaler` | Killed | Killed | |
| K07 | no `jsonv2.UnmarshalerFrom` | Killed | Killed | |
| K08 | no `encoding.TextUnmarshaler` | Killed | Killed | |
| K09 | map keys not walked by `reaches` | Killed | Killed | |
| K10 | arrays not walked by `reaches` | Killed | Killed | |
| K11 | the cache stores `false` | Killed | Killed | |
| K12 | fold pass only | Killed | Killed | |
| K13 | both passes always (no `break`) | Killed | Killed | |
| K14 | names not escaped as pointer tokens | Killed | Killed | |
| K15 | a slice index need not be all digits | Survived | Survived | can only drop a pair (JZ-8) |
| K16 | a map key may not be empty | Killed | Killed | |
| K17 | the end type is not checked | Killed | Killed | |
| K18 | `readings` keeps one, not two | Killed | Killed | |
| K19 | `skipDot` past the end: `end` instead of `end+1` | Killed | Killed | |
| K20 | `json:"-"` not skipped | Killed | Killed | |
| K21 | unexported fields not skipped | Killed | Killed | |
| K22 | `maxDeref` 16 → 0 | Killed | Killed | |
| K23 | `reaches`: a type already seen answers `true` | Killed | Killed | |
| K24 | no interface check in `decodesItself` | Survived | Survived | equivalent: `*I` of an interface has no methods |
| K25 | `!hasTag \|\| name == ""` → `!hasTag` | Killed | **Survived** | real gap in httpserver (JZ-8) |
| K26 | a struct segment may be empty | Survived | Survived | equivalent: a name is never empty |
| K27 | `jsonFields` without its `seen` guard | Killed (stack overflow) | **Survived** | real gap in httpserver (JZ-8) |
| K28 | the fold pass matches any name | Killed | Killed | |
| K29 | a struct segment ends at the first dot only | Killed | Killed | |
| K30 | the escaped name is emitted | Killed | Killed | |
| K31 | httpserver: no `typ == nil` check | — | Survived | equivalent in practice: a nil `typ` only comes with the `RawMessage` read, which returns no type error |

| | Mutants | Killed | Equivalent | Real survivors | Score (killed of non-equivalent) |
|---|---|---|---|---|---|
| messaging | 30 | 26 | 2 (K24, K26) | 2 (K03, K15) | 93% |
| httpserver | 31 | 24 | 3 (K24, K26, K31) | 4 (K03, K15, K25, K27) | 86% |

No mutant is needed for JZ-1 to JZ-6: they are holes in the unmutated code, and the committed suite passes with them.

### Fuzz results

The committed targets ran at `815ecfb` with no change, four at once (`-fuzztime 10m`, `-parallel 2`) on 8 CPUs. The json v1 runs used their own `GOCACHE`.

| Target | Setting | Executions | New interesting | Result |
|---|---|---|---|---|
| `FuzzJSONFieldPair` | json v2 | 6,058,138 | 68 (corpus 1000) | no failure, 10 min |
| `FuzzJSONFieldPair` | json v1 | 8,924,312 | 350 (corpus 387) | no failure, 10 min |
| `FuzzDecodeFieldsKey` | json v2 | 1,470,218 | 124 (corpus 857) | no failure, 10 min |
| `FuzzDecodeFieldsKey` | json v1 | 1,871,438 | 319 (corpus 356) | no failure, 10 min |

No file was written under `testdata/fuzz`. As JZ-7 explains, this is not evidence against JZ-1 to JZ-6.

### Validation (at `815ecfb`, both settings, in a clean worktree)

- `gofmt -l`: empty in `messaging`, `httpserver`, `currency`, `tests/units/messaging`, `tests/units/httpserver` and `tests/units/currency`.
- `go vet ./...`: clean in those six modules, on both settings.
- `go test -count=1 -cpu 1,4 ./...`:

  | Module | json v2 | json v1 |
  |---|---|---|
  | `tests/units/messaging` | ok, 15.2 s | ok, 15.0 s |
  | `tests/units/httpserver` | ok, 8.4 s | ok, 9.9 s |
  | `tests/units/currency` | ok, 2.2 s | ok, 2.0 s |

- `go test -count=20 -cpu 1,4,8` of the cache, goroutine, reach, exact and time tests: ok in both modules.
- **Not run here:** `-race` (no gcc), and Go 1.26 with `GOEXPERIMENT=jsonv2` (the `_old` files).

### Recommendation

Do not tag `messaging` or `httpserver` from this branch until JZ-1 is fixed. JZ-2 to JZ-6 need fixing too: each is a wrong field, although each needs a type the developer is unlikely to write.

This is the fifth round. The rule removed the second decode, and with it every finding of the earlier rounds. What is left comes from re-deriving json v2's private member model (`makeStructFields`, the tag grammar, dominance, the per-name fold) and its error shapes (key errors, `errNilField`) outside json. Each re-derivation can drift again. The simplest exact rule I see is a **whitelist of type shapes**, checked once per type and cached next to `decodesAny`. On json v2 the pair is built only when, for every type reachable from `T`:

1. no type decodes itself (as now, with `time.Time` exempt);
2. every map has a string key kind (closes JZ-1);
3. every `json` tag name is empty or made of letters, digits, `_` and `-` only: no dot, no quote, no backslash (closes JZ-2 and JZ-4, and removes the dotted-split machinery for names);
4. no struct has two members with the same name at the same depth after embedding (closes JZ-3);
5. no struct embeds a pointer to an unexported struct (closes JZ-5);
6. in httpserver, no interface type is reachable (closes JZ-6).

Map keys may still hold dots, so `w.dotted`'s unique-reading check stays for them. Everything outside the whitelist gets no pair (`body`), which the rule already accepts. Rewrite the fuzz oracle to know the true path by construction (JZ-7), and add the two missing httpserver tests (JZ-8).

## No-field re-check

- **Reviewer:** an independent, adversarial Opus reviewer who wrote none of the code.
- **Date:** 2026-12-05.
- **Scope:** `89c8c8a` (messaging) and `272109c` (httpserver) on `ci/go-1.27`, on top of `ac5d0f1`. The ruling under check: on json v2 a wrong-type decode error names **no** field. `messaging.JSON`'s `ErrDecode` has no `field` pair, and the key of `Ctx.Decode`'s `Fields` is always `body`. json v1 is unchanged. `.github/` was not read.
- **Toolchain:** Go 1.27.4 (`windows/amd64`, `GOTOOLCHAIN=local`), default setting (json v2) and `GOEXPERIMENT=nojsonv2` (json v1). No `-race` and no cgo on this machine.
- **Sources read:** the diff `ac5d0f1..272109c`, `messaging/json.go`, `messaging/json_field_v{1,2}.go`, `messaging/doc.go`, `httpserver/decode.go`, `httpserver/decode_field_v{1,2}.go`, the currency comments and the two specs, the new and edited tests, and Go 1.27.4's `encoding/json/v2_inject.go` (`transformUnmarshalError`), `v2_scanner.go` (`transformSyntacticError`), `v2/arshal_default.go` (struct members, `RejectUnknownMembers`), `v2/arshal_methods.go` (method errors under legacy semantics), `v2/errors.go` (`newUnmarshalErrorAfter`) and `jsontext/state.go` (`appendStackPointer`, `Pointer.LastToken`).
- **How:** every probe went through the exported API (`messaging.JSON`'s handler, and `Ctx.Decode` on a real `httpserver.Server`, reading both the answer and the log line) on both settings, next to the raw error that `encoding/json` returned for the same body. Probes, mutants and fuzz runs used a scratch worktree, now removed.

### Verdict

**Ship.** The ruling holds on json v2 by construction, and no probe, mutant or fuzz run broke it:

- On json v2 `typeFieldPath` is the constant `""` in both packages (`messaging/json_field_v2.go`, `httpserver/decode_field_v2.go`). It is the only place where a type error's pair or key is built.
- `messaging.decodeFault` then emits `topic`, `type` and `reason` only.
- `Ctx.decodeFailure` emits `Fields{"body": "Wrong type"}` with no context pair and no Metadata.

json v1's code is the same as at `ac5d0f1` once comments are stripped, and the exported API is unchanged. What is left is in the tests and the docs: the tests pin the `field` key and `Fields`, but not "no other pair", and not the value of the unknown-member name (JN-1, JN-2). Three comments are inaccurate or misplaced (JN-3, JN-4, JN-6), and some test comments still argue with the removed walker (JN-5). None blocks a tag.

| Finding | Severity | Package | What |
|---|---|---|---|
| **JN-1** | Minor | tests, both | no test pins "no other pair" on a wrong type: an extra log pair holding json v2's raw `Field` survives in httpserver, and an `offset` pair survives in both |
| **JN-2** | Minor | tests, httpserver | the logged unknown-member name is pinned by its length only: a wrong name survives on both settings |
| **JN-3** | Minor | docs, messaging | the summary list in `doc.go` still promises `field` for a wrong type inside the body, with no "json v1 only" |
| **JN-4** | Minor | docs, currency | "on json v2 they name no field" covers the unknown member too, but httpserver still names it (`field=x`, logs) |
| **JN-5** | Nit | tests, both | comments and test names still justify json v2's outcome with the removed walker ("two readings", "unprovable", "no reading of e ends on it") |
| **JN-6** | Nit | docs, httpserver | "The body is decoded once…" sits in `Ctx.Decode`'s json v1 paragraph, though it holds on both settings |

### 1. Does any json v2 path emit a name taken from the decoder's `Field` or `JSONPointer`?

**No field name, in either package.** The only name either package emits on json v2 is the unknown member's, in httpserver's log. It is still the member the client actually sent.

How each error kind reaches the packages on json v2 (Go 1.27.4, legacy semantics):

- **Every semantic error** (wrong kind, overflow, bad map key, `,string`, `time.Time`, `json.Number`, nil embedded pointer, `,format:`) becomes an `*UnmarshalTypeError` whose `Field` is the `JSONPointer` with dots (`v2_inject.go:144-153`). Both packages pass it only to `typeFieldPath`, which ignores it.
- **Errors from `UnmarshalJSON`, `UnmarshalText` and `UnmarshalJSONFrom`** are returned verbatim under `ReportErrorsWithLegacySemantics` (`v2/arshal_methods.go:321-322`, `349-351`, `388-393`). A method's own `*UnmarshalTypeError`, even wrapped with `%w`, is found by `errors.As` and gets no pair. A method's fault passes through unchanged in httpserver, with no `JSONPointer` around it, and is "Malformed JSON" in messaging. A `SemanticError` from an inner `jsonv2.UnmarshalDecode` call is transformed like any other.
- **Syntax errors, trailing data, truncation and the size limit** carry no field: the answers are `Malformed JSON`, `Trailing data` and `Too large`.
- **Duplicate members and invalid UTF-8:** `DefaultOptionsV1` allows both, so they add no new error.
- **Unknown member (httpserver only):** `transformUnmarshalError` builds `json: unknown field %q` from `err.JSONPointer.LastToken()` (`v2_inject.go:74-76`). That is the one place a name comes from the `JSONPointer`. It goes to the context pair `field` (logs only); `Fields` is `{"body": "Unknown field"}`. The name is the right member:
  - `newUnmarshalErrorAfter` runs right after the member name is read (`v2/arshal_default.go:1344`).
  - The names stack is updated for every member, even with the namespace disabled (`jsontext/decode.go:752`).
  - `LastToken` undoes the `~0`/`~1` escapes.
  - The first error is kept (`cmp.Or`), as json v1 keeps it.
  - Invalid UTF-8 in a name becomes U+FFFD on json v2, and json v1's `unquote` does the same, so both settings log the same text.
- **messaging has no equivalent:** `JSON` accepts unknown members. An unknown-member error that a type's own method returns (`currency.Amount` refuses unknown members) is "Malformed JSON" with no pair, on both settings.

Probes, all through the exported API. Raw `Field` is json v2's `UnmarshalTypeError.Field`. For json v1 the result is shown only where it differs from json v2's reason.

| # | Type / body | Raw `Field` on v2 | messaging v2 | httpserver v2 (answer; log `field`) | json v1 |
|---|---|---|---|---|---|
| N1 | wrong value at top level `{"a":"s"}` | `a` | Wrong type, no pair | `body`; none | `a` |
| N2 | in a slice `{"l":[{"a":"s"}]}` | `l.0.a` | no pair | `body` | `l.a` |
| N3 | in a map, dotted key `{"m":{"k.z":{"a":"s"}}}` | `m.k.z.a` | no pair | `body` | `m.a` |
| N4 | bad `map[int]` key `{"mi":{"x":{}}}` | `mi.x` | no pair | `body` | `mi` |
| N5 | `,string`, a number for `time.Time`, a string for `json.Number` | `s`, `t`, `""` | no pair | `body` | Malformed JSON |
| N6 | overflow, object for a slice, array for a struct, `[1]` for the root | `i8`, `l`, `sub`, `""` | no pair | `body` | the decoder's names |
| N7 | client's spelling `{"A":"s"}`; a duplicate `{"a":1,"a":"s"}`; invalid UTF-8 in a value | `A`, `a`, `a` | no pair | `body` | `a` |
| N8 | a method's `UnmarshalTypeError` (`Field` `secret.path`); wrapped with `%w`; from `UnmarshalText` (also as a map key) | `secret.path`, `q`, `q` | no pair | `body` | `u.secret.path`, `q`, `x.q` / `mk.q` |
| N9 | `UnmarshalJSONFrom` returning an `UnmarshalTypeError`; one whose inner `jsonv2.UnmarshalDecode` fails | `secret`, `i.a` | no pair | `body` | (json v2 only) |
| N10 | a method's fault, from `UnmarshalJSON` and from `UnmarshalJSONFrom` | — | Malformed JSON | the fault unchanged (39999, no `Fields`) | the same |
| N11 | nil embedded pointer to an unexported struct; a `,format:` tag | `e`, `""` | no pair | `body` | Malformed JSON; `d` |
| N12 | syntax error, `{"a":1} x`, truncated, empty | — | Malformed JSON | Malformed JSON / Trailing data / Required | the same |
| N13 | over a 64-byte limit, with a wrong value inside | — | — | `Too large`, `maxBytes` | the same |
| N14 | unknown member: top level, nested, in a map value, in a slice element | — | accepted | `Unknown field`; `nmae`, `zz`, `zz`, `zz` | the same |
| N15 | unknown member named `a/b~c~1`, `a/b\"cé`, `"z\xffz"` | — | accepted | `a/b~c~1`, `a/b"cé`, `z�z` | the same |
| N16 | unknown then wrong, wrong then unknown | — | — | `Unknown field` `zz`; `Wrong type` `body` | `zz`; `a` |
| N17 | an `UnmarshalJSONFrom` whose inner `jsonv2.UnmarshalDecode` meets an unknown member `x.y`, `x.y/z` | — | — | `Unknown field`; `x.y`, `x.y/z` (inherits `DisallowUnknownFields`; the member really sent) | (json v2 only) |
| N18 | `currency.Amount`: `{"premium":{"amountMinor":5,"currency":"DOP","x":1}}`; `"amountMinor":"5"` | —; `amountMinor` | — | `Unknown field` `x`; `body` | `x`; `premium.amountMinor` |

### 2. Is json v1's production code unchanged?

**Yes, apart from comments.** The two v1 files, `messaging/json_field_v1.go` and `httpserver/decode_field_v1.go`, are byte-identical to `ac5d0f1`. `messaging/json.go`, `messaging/doc.go` and `httpserver/decode.go` differ only in comments: each file was parsed without comments and printed with `go/printer` at both commits, and the outputs are identical. The two deleted `_old` files and the rewritten v2 files carry `goexperiment.jsonv2` tags, so they are not in the v1 build. The v1 build is therefore the same code, which is why the json v1 column above is json's own `Field`. The v1 suites pass, as do the v1 fuzz runs.

The removal of the `_old` files is sound. `json_field_v2.go` and `decode_field_v2.go` now carry `goexperiment.jsonv2` alone and import only `encoding/json` and `reflect`, so Go 1.26 with `GOEXPERIMENT=jsonv2` builds them too (not run here: no Go 1.26).

### 3. Exported API

**Unchanged.** `go doc -all` of `messaging` and `httpserver` was taken at `c8729cc`, `ac5d0f1` and `272109c` on both settings, from `git archive` trees. With the doc prose dropped, the declarations are identical: 76 lines for messaging and 70 for httpserver, at every commit and on both settings. At `272109c` the whole `go doc -all` output is the same on both settings. Only the prose changed: the package doc and `JSON` in messaging, and `Ctx.Decode` in httpserver.

### 4. Do the tests pin the ruling?

Each mutant changed one thing in production code. It ran against its module's committed suite (`go test -count=1 ./...`, fuzz seeds included) on json v2, unless the row says v1.

| ID | Mutation (messaging) | Result |
|---|---|---|
| M1 | v2 `typeFieldPath` returns `typeErr.Field` | Killed (171 failures) |
| M2 | returns `"x"` | Killed |
| M3 | returns the last dotted segment of `Field` | Killed |
| M4 | returns the first dotted segment of `Field` | Killed |
| M5 | returns the first Go field name of `T` (a guess from the type) | Killed |
| M6 | returns `Field` only when it holds no dot and no digit | Killed |
| M7 | the no-field fault adds `"path", typeErr.Field` | Killed, but only by `TestBlindJSONFieldNeverHoldsMapKey` (13 failures) |
| M8 | the no-field fault adds `"field", "body"` | Killed |
| M9 | `field != ""` → `true` (an empty `field=` pair) | Killed |
| M10 | build tags swapped so the v1 file builds on json v2 | Killed (171) |
| M11 | "Malformed JSON" adds `"field", err.Error()` | Killed |
| M12 | the no-field fault adds `"offset", typeErr.Offset` | **Survived** (v2 and v1), JN-1 |
| M13 | adds `"member"`, the last segment of `Field` | Killed, only by `TestJSON_WrongTypeInAMapNeverQuotesTheKey` |
| M14 | adds `"field", typeErr.Field` always | Killed |
| M15 | adds `"member"`, the first segment of `Field` | Killed, only by one subtest of `TestJSON_FieldPairIsLeftOutWithoutAStructField` |

| ID | Mutation (httpserver) | Result |
|---|---|---|
| H1 | v2 `typeFieldPath` returns `typeErr.Field` | Killed (123 failures) |
| H2 | returns `"x"` | Killed |
| H3 | the last dotted segment of `Field` | Killed |
| H4 | the first dotted segment of `Field` | Killed |
| H5 | the first Go field name of the body's type | Killed |
| H6 | `Field` only when it holds no dot and no digit | Killed |
| H7 | the wrong-type fault adds the context pair `"field", typeErr.Field` (log only) | **Survived** (v2 and v1), JN-1 |
| H8 | adds `fault.Metadata{"field": typeErr.Field}` (client-visible) | Killed |
| H9 | reason `"Wrong type " + typeErr.Field` | Killed |
| H10 | build tags swapped so the v1 file builds on json v2 | Killed (123) |
| H11 | key `typeErr.Field + "body"` | Killed |
| H12 | adds the context pair `"offset", typeErr.Offset` | **Survived**, JN-1 |
| H13 | the unknown-member name logged is its second half | **Survived** (v2 and v1), JN-2 |
| H14 | the unknown-member name logged is lowercased, plus `x` | **Survived**, JN-2 |
| H15 | no `field` pair for an unknown member | Killed (`TestDecode_LongUnknownField_CutInLog`) |

| | Mutants (v2) | Killed | Survived |
|---|---|---|---|
| messaging | 15 | 14 | 1 (M12) |
| httpserver | 15 | 11 | 4 (H7, H12, H13, H14) |

**The ruling as worded is pinned.** Every mutant that puts a `field` pair into messaging's fault, or changes httpserver's `Fields` key, value or Metadata, dies, and so do the two tag swaps. The survivors are an extra pair under another name (JN-1) and the unknown-member name (JN-2).

### JN-1 — Minor — no test pins "no other pair" on a wrong type (messaging and httpserver)

`requireRefusalNoField` and `requireField` look for `" field="` in the error text, and `requireKey` compares `Fields` and nothing else. No test asserts the whole set of pairs of a wrong type on json v2.

- **H7:** httpserver adds the context pair `field` holding json v2's raw `Field`. That is the client's path with its map keys and indexes, in the log line. It survives the whole suite on both settings.
- **H12 and M12:** an `offset` pair survives in both packages.
- **M7, M13, M15:** in messaging an extra pair holding `Field` or one of its segments dies only when the body has a secret-looking map key (one test each).

**Reproduction:** apply H7 to `httpserver/decode.go:125`, `invalidField(cut(fieldOrBody(...), maxFieldBytes), "Wrong type", "field", typeErr.Field)`, then run `go test ./...` in `tests/units/httpserver`. It passes.

**Expected:** a mutant that adds any pair dies. **Actual:** H7, H12 and M12 survive.

**Fix direction:**

- **messaging:** assert the whole error text of a json v2 wrong type, `90812 … topic=… type=… reason=Wrong type` and nothing after it.
- **httpserver:** assert that the log line's `error` group of a json v2 wrong type has exactly `cause`, `code` and `message`.

### JN-2 — Minor — the logged unknown-member name is pinned by its length only (httpserver)

On json v2 the name comes from `SemanticError.JSONPointer.LastToken()` (`v2_inject.go:75`), not from json v1's decoder. It is correct in every probe (N14 to N17). `TestDecode_LongUnknownField_CutInLog` checks only that it is 64 bytes long. `TestDecode_Refused` and `mask_test.go` check `Fields`, where the key is `body`.

**Reproduction:** H13 (`cut(name[len(name)/2:], …)`) and H14 (`strings.ToLower(name)+"x"`) at `httpserver/decode.go:131`. Both pass on both settings.

**Expected:** a test that fails when the logged name is not the member sent. **Actual:** none.

**Fix direction:** assert `error.field == "nmae"` for `{"nmae":1}`, and add a nested, escaped case: `{"ship":{"a/b~c":1}}` → `a/b~c`.

### JN-3 — Minor — messaging's summary list still promises `field` for a wrong type

`messaging/doc.go:224-225`: "JSON returns Permanent(ErrDecode) with "topic", "type" and "reason" ("Malformed JSON" or "Wrong type"), and "field" for the latter when the wrong value is inside the body."

On json v2 `field` is never present (N1 to N11). The section above it says so, but this list, which claims to give every pair, does not.

**Expected:** "…and, on json v1 only, "field" for the latter…". **Actual:** unqualified.

### JN-4 — Minor — the currency comments say json v2 names no field for an unknown member

- `currency/amount_text.go:179-181`: "A type error, an unknown member and a syntax error are encoding/json's own errors, returned as they are: on json v1 httpserver and messaging name the field from them (on json v2 they name no field, for any type…)".
- `currency/doc.go:43-45`: "…where messaging and httpserver name no field at all, for any type".

On json v2 httpserver still names an Amount's unknown member: N18 gives `Unknown field` with the log pair `field=x`. `docs/superpowers/specs/2026-12-01-currency-amount-design.md` (the row for `{"amountMinor":5,"x":1}`) and the httpserver design say so too. The json v1 half also overstates, as it already did at `ac5d0f1`: messaging names no field for an unknown member or a syntax error. Those are "Malformed JSON" with no pair, on both settings.

**Expected:** limit "names no field on json v2" to the type error, and say that httpserver logs an unknown member's name on both settings. **Actual:** the unknown member and the syntax error are covered too.

### JN-5 — Nit — test comments and names still argue with the removed walker

The json v2 outcome is now "no field, always". These comments still explain it with the reading model that `89c8c8a` and `272109c` removed:

- `tests/units/messaging/json_exact_test.go:68-71` and `tests/units/httpserver/decode_exact_test.go:69-72`: "more than one reading over the type", and the test names `…WhenTheFieldHasTwoReadings`.
- `tests/units/messaging/json_nested_test.go:70-71`: "makes the path unprovable".
- `tests/units/messaging/json_settings_test.go:23-25` and `tests/units/httpserver/decode_settings_test.go:24-26`: "no reading of "e" ends on it".
- `tests/units/messaging/json_samefault_test.go:118-119` and `tests/units/httpserver/decode_samefault_test.go:114-115`: "an exact match ends the reading (a folded pass after it…)".
- `tests/units/messaging/json_exact_test.go:136` and `tests/units/httpserver/decode_exact_test.go:137`: "which the walk would read".
- `tests/units/messaging/json_fuzz_test.go:130`: "the "field" pair of a "Wrong type" is exact".
- The fuzz seeds' "JY-1 … two readings, no pair" (`json_fuzz_test.go:159`, `decode_fuzz_test.go:199`).

The assertions themselves are right. Only the reasoning is stale.

### JN-6 — Nit — `Ctx.Decode`'s "decoded once" sentence sits in the json v1 paragraph

`httpserver/decode.go:48-49` ends the json v1 paragraph with "The body is decoded once, and a type's UnmarshalJSON, UnmarshalJSONFrom or UnmarshalText runs once." That holds on both settings, and `UnmarshalJSONFrom` exists only with json v2. messaging's doc gives the same sentence a paragraph of its own (`messaging/doc.go:138`). **Expected:** the same in httpserver.

### 5. Docs

- **Accurate on both settings:**
  - `messaging/doc.go`'s decode section (lines 128-169);
  - `JSON`'s doc (`messaging/json.go:18-27`);
  - `Ctx.Decode`'s doc (`httpserver/decode.go:32-65`, apart from JN-6);
  - the httpserver design's table row (`docs/superpowers/specs/2026-11-29-httpserver-design.md:313-314`);
  - the currency amount design's row (`docs/superpowers/specs/2026-12-01-currency-amount-design.md:380`).

  Each says json v1 gives the decoder's own `Field`, and json v2 gives no pair or the key `body`.
- **Inaccurate:** `messaging/doc.go:224-225` (JN-3), and `currency/amount_text.go:179-181` with `currency/doc.go:43-45` (JN-4).
- **Stale references:** `git grep` over the repository (outside this review, `docs/bench/` and `docs/progress.svg`) for `exact rule`, `reachab`, `1024`, `sameFault`, `second decode`, `re-decode`, `one reading`, `decodes itself`, `walk`, `decodesAny`, `selfDecoding` and `_old`:
  - No production file and no spec still describes the walker or the exact rule.
  - `1024` is left only in unrelated limits (`maxMaskBytes`, kvstore, objectstore, snowflake, password).
  - The specs mention "the exact-rule check JZ-1 to JZ-10" only as the ruling's history.
  - Stale reasoning is left only in test comments (JN-5).

### Fuzz results

The committed targets ran unchanged at `272109c`, four at once (`-fuzztime 3m`, `-parallel 2`) on 8 CPUs. The json v1 runs had their own `GOCACHE`.

| Target | Setting | Executions | New interesting | Result |
|---|---|---|---|---|
| `FuzzJSONFieldPair` | json v2 | 2,508,035 | 11 (corpus 1051) | no failure, 3 min |
| `FuzzJSONFieldPair` | json v1 | 3,058,155 | 244 (corpus 287) | no failure, 3 min |
| `FuzzDecodeFieldsKey` | json v2 | 472,549 | 14 (corpus 902) | no failure, 3 min |
| `FuzzDecodeFieldsKey` | json v1 | 593,177 | 191 (corpus 234) | no failure, 3 min |

No file was written under `testdata/fuzz`. On json v2 the oracle now asserts what the ruling says (no pair, the key `body`), so it no longer shares a model with the code it checks (JZ-7 is moot).

### Validation (at `272109c`, both settings, in a clean worktree)

- `gofmt -l`: empty in `messaging`, `httpserver`, `currency`, `tests/units/messaging`, `tests/units/httpserver` and `tests/units/currency`.
- `go vet ./...`: clean in those six modules, on both settings.
- `go test -count=1 -cpu 1,4 ./...`:

  | Module | json v2 | json v1 |
  |---|---|---|
  | `tests/units/messaging` | ok, 15.1 s | ok, 15.0 s |
  | `tests/units/httpserver` | ok, 8.2 s | ok, 10.2 s |
  | `tests/units/currency` | ok, 2.0 s | ok, 2.1 s |

- **Not run here:** `-race` (no gcc), and Go 1.26 with `GOEXPERIMENT=jsonv2`.

### Recommendation

Tag from this branch when convenient. The ruling holds and needs no code change. Before or with the tag, fix the two Minor test gaps:

- **JN-1:** an exact pair set on a json v2 wrong type, in the error text (messaging) and in the log line (httpserver).
- **JN-2:** the value of the logged unknown-member name.

Fix the two Minor comments (JN-3, JN-4). The Nits (JN-5, JN-6) can ride along.
