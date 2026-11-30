package config

import (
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

	o := newOptions(opts)
	environment := readEnvironment(&o)

	dir, dotenv, err := stageDir(service, environment, &o)
	if err != nil {
		return err
	}
	path, err := stageFile(dir, environment, dotenv)
	if err != nil {
		return err
	}
	content, err := readStageFile(path)
	if err != nil {
		return err
	}
	doc, err := parseFile(path, content)
	if err != nil {
		return err
	}

	// autoenv's faults are returned as they are, so fault.CodeOf names the setting's real failure.
	return autoenv.Load(target,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(environment),
		autoenv.WithVariables(dotenv),
		autoenv.WithDocument(doc.values, "yaml"),
		autoenv.WithStrictDocument())
}
