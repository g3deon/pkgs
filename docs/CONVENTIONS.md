# Conventions

## Errors and texts

> A client gets fault codes, never a server-written text: the frontend owns every text and maps each
> code to it (i18n). A fault's `Message` is for developers, in logs and, in development only, in the
> answer through `httpserver`'s `DebugErrors`. Reasons in `fields` are fixed English tokens the
> frontend may use as keys.

## Examples

> Runnable examples live in `tests/units/<package>/example_test.go` (`Example`,
> `Example_<case>`, `Example<Type>_<Method>`), with `// Output:` whenever the output is
> deterministic, and run with the unit suite, so they cannot rot. pkg.go.dev cannot show them, so
> each package's `doc.go` carries one usage block of its main path, copied from its `Example`
> function, and names `tests/units/<package>/example_test.go`. A change to the `Example` changes the
> block in the same commit; a reviewer checks the two read alike.
