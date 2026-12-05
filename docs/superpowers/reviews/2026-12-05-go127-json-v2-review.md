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
