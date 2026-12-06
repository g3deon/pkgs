// Package config loads a program's whole configuration in one call, config.Load("api", &cfg),
// and refuses a setting that is missing or wrong, naming the variable, the key, the field or the
// file, never a value.
//
// The layers, the first non-empty value winning (autoenv fills the struct and decides):
//
//  1. the process environment;
//  2. the nearest .env file, which holds APP_ENV and secrets only;
//  3. the stage's YAML file, where a secret may be written sealed (enc:v1:...);
//  4. the fields' default tags.
//
// Only fields with an env tag read a variable; the YAML file's keys are the fields' yaml tags,
// and a key no field reads is refused, which is how a secret pasted into the file is caught.
//
// # Where the files are
//
// CONFIG_DIR, when the environment sets it, is the directory of the stage files (a relative
// path is taken from the working directory) and no .env is read, since that case is an image or
// an installed program whose environment comes from its platform. Otherwise config looks for
// configs/<service> in the working directory and then in each parent: the first directory that
// holds it is the root, and the stage files are in it, and so is the .env file. The working
// directory is the process's, or the one WithWorkingDir gives.
//
// The stage is APP_ENV, from the environment or else from .env: development reads dev.yml, test
// reads test.yml and production reads prod.yml. There is no default stage. An APP_ENV that is
// empty or only spaces counts as unset, so the .env's is used: a production process that lost its
// APP_ENV loads dev.yml if a .env saying development sits beside configs/<service>. Deploy with
// CONFIG_DIR set (no .env is read) or without a .env. The stage file must exist, and it may be
// empty. CONFIG_DIR and the keyring's variable are read from the environment only.
//
// # The stage
//
// Stage, with Development, Test and Production, is the stage Load resolved: the trimmed APP_ENV
// that chose the stage file, from the environment or else from .env, so a program never asks the
// environment on its own and misses an APP_ENV written in .env. Load and LoadPart set every
// exported field of type config.Stage of the target, and of a struct it embeds, after autoenv has
// filled the target, so no variable or key in the file can change it. An exported embedded *struct
// that holds one is made when nil, even one tagged env:"-"; after a Load that returned an error it
// may still be nil, so cfg.Stage would panic, and any Stage may be unset.
//
// Every other config.Stage the target's type can hold (in a section, unexported, behind a pointer,
// in a slice, array, map or channel, or in a struct that embeds itself) and a Stage field with an
// env, yaml, default, required or options tag (other than env:"-" or yaml:"-") are refused with
// ErrInvalidCall before any file is read: a Stage Load did not set would read as empty, which is not
// production, and the program would not know. A Stage inside an interface value cannot be seen from
// the type and is not checked.
//
// The stage is operator input, not a security control: it says which file was read. Gate a
// development-only behaviour on IsDevelopment(), never on !IsProduction() (an empty stage is not
// production), and prefer a setting of its own in dev.yml (twoFactor.simulate: true) that the
// program refuses at start outside development: if cfg.TwoFactor.Simulate && !cfg.Stage.IsDevelopment()
// { stop }. The same line keeps a production file copied from the development one from turning on
// development settings: cfg.HTTP.DebugErrors = cfg.HTTP.DebugErrors && cfg.Stage.IsDevelopment().
//
// # Sealed settings
//
// A scalar in the stage file that starts with enc: is opened with the keyring in the
// environment variable CONFIG_KEYS (WithKeysVariable renames it), under the purpose Purpose
// gives for its key, so the value cannot be moved to another key. The key is the setting's path
// of YAML keys from the file's root joined by "." (database.url), a list item has its list's path
// (http.origins), and a mapping inside a list has the list's path and its own keys, with no index
// (a.b); Purpose's documentation is the whole rule, for the tool that seals a file's values. A
// value or key that holds enc: anywhere but as the start of a whole sealed value (after trimming
// spaces and line breaks) is refused: in the file as "sealed text not alone", as a key as an invalid
// key, and anywhere else after the load as a sealed value outside the file, so no character in
// front of a seal hides it. A secret has an env tag, and a yaml tag only when a stage
// file holds it sealed.
//
// # Parts
//
// LoadPart loads one top-level section of the stage file for a command that needs only that
// part. The faults autoenv gives there name keys relative to the section (pool, not
// database.pool), as the part's struct sees them; config's own faults always name the key from
// the file's root.
//
// Every failure is a fault of module 911, or an autoenv fault returned as it is, so fault.Is
// finds it and fault.CodeOf names the setting's real failure (see docs/ERRORS.md in the
// repository). No error or pair holds a setting's value.
package config
