package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

const (
	stageVariable     = "APP_ENV"
	configDirVariable = "CONFIG_DIR"
)

// stageFiles maps the stage names APP_ENV may hold to the file each one reads.
var stageFiles = map[string]string{
	"development": "dev.yml",
	"test":        "test.yml",
	"production":  "prod.yml",
}

const stageOptions = "development,test,production"

// validName reports whether name is 1 or more of a-z, 0-9, - and _, starting with a letter or a
// digit. It becomes a path segment, so nothing else may pass.
func validName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || (c != '-' && c != '_')) {
			return false
		}
	}
	return true
}

// readEnvironment is read once per load, so a variable changed halfway cannot give two steps a
// different view.
func readEnvironment(o *options) map[string]string {
	if o.hasEnvironment {
		if o.environment == nil {
			return map[string]string{}
		}
		return o.environment
	}
	entries := os.Environ()
	environment := make(map[string]string, len(entries))
	for _, entry := range entries {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			environment[name] = value
		}
	}
	return environment
}

// stageDir finds the directory of the stage files, and the .env file's path and variables that go
// with it (both empty when none is read).
// CONFIG_DIR means an image or an installed program, whose environment comes from its platform: no
// walk, and no .env, since one in some parent of the working directory must not reach it.
func stageDir(service string, environment map[string]string, o *options) (dir, dotenvPath string, dotenv map[string]string, err error) {
	configDir := environment[configDirVariable]
	if filepath.IsAbs(configDir) {
		// An image's process may run where its working directory cannot be resolved, and needs none.
		return configDir, "", map[string]string{}, nil
	}

	wd, err := workingDir(service, o)
	if err != nil {
		return "", "", nil, err
	}
	if configDir != "" {
		return filepath.Join(wd, configDir), "", map[string]string{}, nil
	}

	for d := wd; ; d = filepath.Dir(d) {
		candidate := filepath.Join(d, "configs", service)
		// Any Stat error, not only a missing directory, means this one is not it: the walk goes on.
		if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
			dotenvPath = filepath.Join(d, ".env")
			dotenv, err = autoenv.ReadFile(dotenvPath)
			return candidate, dotenvPath, dotenv, err
		}
		if filepath.Dir(d) == d {
			return "", "", nil, fault.New(ErrNoConfigDir, "service", service, "from", wd)
		}
	}
}

// workingDir is only called when a relative path or the walk needs it. Without one nothing can be
// located, and no spec'd code names that failure: the missing directory is its closest. The
// directory is named when it is known, which is when WithWorkingDir gave it.
func workingDir(service string, o *options) (string, error) {
	wd := o.workingDir
	if wd == "" {
		var err error
		if wd, err = os.Getwd(); err != nil {
			return "", fault.Wrap(err, ErrNoConfigDir, "service", service)
		}
	}
	abs, err := filepath.Abs(wd)
	if err != nil {
		return "", fault.Wrap(err, ErrNoConfigDir, "service", service, "from", o.workingDir)
	}
	return abs, nil
}

// stageFile is the path of the file APP_ENV names, and the stage that chose it, so the program
// reads the same answer the file did. There is no default stage, so a process that lost its APP_ENV
// fails unless a .env beside configs/<service> names one (the package doc says how to deploy
// without one). The value is never named in the error, since it is whatever
// the operator typed.
func stageFile(dir string, environment, dotenv map[string]string) (path string, stage Stage, err error) {
	name := strings.TrimSpace(environment[stageVariable])
	if name == "" {
		name = strings.TrimSpace(dotenv[stageVariable])
	}
	file, ok := stageFiles[name]
	if !ok {
		return "", "", fault.New(ErrStage, "variable", stageVariable, "options", stageOptions)
	}
	return filepath.Join(dir, file), Stage(name), nil
}

// readStageFile reads a file that must exist: a wrong working directory or a forgotten file would
// otherwise leave every setting on its default.
func readStageFile(path string) ([]byte, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fault.New(ErrMissingFile, "path", path)
	}
	if err != nil {
		return nil, fault.Wrap(err, ErrUnreadableFile, "path", path)
	}
	return content, nil
}
