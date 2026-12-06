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
// reads test.yml and production reads prod.yml. There is no default stage, so a production
// process that lost its APP_ENV never loads dev.yml. The stage file must exist, and it may be
// empty. CONFIG_DIR and the keyring's variable are read from the environment only.
//
// # The stage
//
// Stage, with Development, Test and Production, is the stage Load resolved: the trimmed APP_ENV
// that chose the stage file, from the environment or else from .env, so a program never asks the
// environment on its own and misses an APP_ENV written in .env. Load and LoadPart set every
// exported top-level field of the target whose type is exactly config.Stage, and those of an
// embedded struct or exported embedded *struct (made when nil), after autoenv has filled the target, so no variable, env or yaml tag or key in
// the file can change it. A named nested struct and a *config.Stage are not set. A Stage field
// needs no tag: one it has is still checked by autoenv before the stage replaces the value
// (options, required, a wrong type in the file), so a tag can make Load fail but never change the
// stage. The stage is only ever one of the three: there is still no default.
//
// A program may tie development-only settings to it after Load, so a production file copied from
// the development one cannot turn them on: cfg.HTTP.DebugErrors = cfg.Stage.IsDevelopment().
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
