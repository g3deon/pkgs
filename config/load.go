package config

import (
	"strings"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

// Load fills target, a pointer to a struct, from the environment, the nearest .env, the stage's
// file and the fields' defaults, in that order. It returns the first failure, in the order the
// design lists the checks. A target may be partly filled when a load fails.
//
// No logger is injected: config runs before the logger exists, since the logger's own settings
// come from it, so every failure is returned for the program's entry point to report.
func Load(service string, target any, opts ...Option) error {
	if !validName(service) {
		return fault.New(ErrInvalidCall, "service", service)
	}
	// The target's shape is the program's bug: it is refused before any file is read.
	if err := checkStageFields(target); err != nil {
		return err
	}

	in, err := readStage(service, opts)
	if err != nil {
		return err
	}
	if err := in.open(in.doc.sealed); err != nil {
		return err
	}
	return in.fill(target, in.doc.values)
}

// LoadPart is Load for one top-level section of the stage's file, for a command that reads only
// that part. The whole file is read and checked, but only the section goes to autoenv, so the
// strict check covers that section and its faults name keys relative to it.
func LoadPart(service, section string, target any, opts ...Option) error {
	if !validName(service) {
		return fault.New(ErrInvalidCall, "service", service)
	}
	if section == "" || strings.Contains(section, ".") {
		return fault.New(ErrInvalidCall, "section", section)
	}
	if err := checkStageFields(target); err != nil {
		return err
	}

	in, err := readStage(service, opts)
	if err != nil {
		return err
	}
	values := map[string]any{}
	switch v := in.doc.values[section].(type) {
	case nil:
	case map[string]any:
		values = v
	default:
		return invalidFile(in.path, "not a section", section, in.doc.lines[section])
	}
	// Only the section's sealed values are opened, so a command that reads one section needs no
	// keyring for another's secrets. Opening replaces them in place, inside the maps values holds.
	if err := in.open(inSection(in.doc.sealed, section)); err != nil {
		return err
	}
	return in.fill(target, values)
}

// stageInput is everything Load and LoadPart read before autoenv fills the target.
type stageInput struct {
	path string
	// stage is what chose path; Load and LoadPart give it to the target's Stage fields.
	stage       Stage
	environment map[string]string
	dotenv      map[string]string
	doc         document
	// ring is nil when the keyring variable is unset; keysVariable names it in faults.
	ring         *encryption.Keyring
	keysVariable string
}

func readStage(service string, opts []Option) (stageInput, error) {
	o := newOptions(opts)
	// An empty name would read no keyring at all, and a sealed value would fail as if none were set.
	if o.keysVariable == "" {
		return stageInput{}, fault.New(ErrInvalidCall, "option", "WithKeysVariable")
	}
	environment := readEnvironment(&o)

	dir, dotenvPath, dotenv, err := stageDir(service, environment, &o)
	if err != nil {
		return stageInput{}, err
	}
	ring, err := readKeyring(o.keysVariable, environment, dotenv, dotenvPath)
	if err != nil {
		return stageInput{}, err
	}
	path, stage, err := stageFile(dir, environment, dotenv)
	if err != nil {
		return stageInput{}, err
	}
	content, err := readStageFile(path)
	if err != nil {
		return stageInput{}, err
	}
	doc, err := parseFile(path, content)
	if err != nil {
		return stageInput{}, err
	}
	return stageInput{
		path: path, stage: stage, environment: environment, dotenv: dotenv, doc: doc,
		ring: ring, keysVariable: o.keysVariable,
	}, nil
}

func (in stageInput) open(sealed []sealedValue) error {
	return openSealed(in.ring, in.keysVariable, in.path, sealed)
}

func (in stageInput) fill(target any, values map[string]any) error {
	// autoenv's faults are returned as they are, so fault.CodeOf names the setting's real failure.
	err := autoenv.Load(target,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(in.environment),
		autoenv.WithVariables(in.dotenv),
		autoenv.WithDocument(values, "yaml"),
		autoenv.WithStrictDocument())
	if err != nil {
		return err
	}
	setStage(target, in.stage)
	return refuseSealed(target)
}
