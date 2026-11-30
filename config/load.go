package config

import (
	"strings"

	"go.g3deon.com/pkgs/autoenv"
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

	stage, err := readStage(service, opts)
	if err != nil {
		return err
	}
	return fill(target, stage, stage.doc.values)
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

	stage, err := readStage(service, opts)
	if err != nil {
		return err
	}
	values := map[string]any{}
	switch v := stage.doc.values[section].(type) {
	case nil:
	case map[string]any:
		values = v
	default:
		return invalidFile(stage.path, "not a section", section, stage.doc.lines[section])
	}
	return fill(target, stage, values)
}

// stageInput is everything Load and LoadPart read before autoenv fills the target.
type stageInput struct {
	path        string
	environment map[string]string
	dotenv      map[string]string
	doc         document
}

func readStage(service string, opts []Option) (stageInput, error) {
	o := newOptions(opts)
	environment := readEnvironment(&o)

	dir, dotenv, err := stageDir(service, environment, &o)
	if err != nil {
		return stageInput{}, err
	}
	path, err := stageFile(dir, environment, dotenv)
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
	return stageInput{path: path, environment: environment, dotenv: dotenv, doc: doc}, nil
}

func fill(target any, s stageInput, values map[string]any) error {
	// autoenv's faults are returned as they are, so fault.CodeOf names the setting's real failure.
	return autoenv.Load(target,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(s.environment),
		autoenv.WithVariables(s.dotenv),
		autoenv.WithDocument(values, "yaml"),
		autoenv.WithStrictDocument())
}
