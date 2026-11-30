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

// stageDir finds the directory of the stage files, and the .env file's variables that go with it.
// CONFIG_DIR means an image or an installed program, whose environment comes from its platform: no
// walk, and no .env, since one in some parent of the working directory must not reach it.
func stageDir(service string, environment map[string]string, o *options) (dir string, dotenv map[string]string, err error) {
	// Without a working directory nothing below can be located, and no spec'd code names that
	// failure: the missing directory is its closest.
	wd := o.workingDir
	if wd == "" {
		if wd, err = os.Getwd(); err != nil {
			return "", nil, fault.Wrap(err, ErrNoConfigDir, "service", service)
		}
	}
	if wd, err = filepath.Abs(wd); err != nil {
		return "", nil, fault.Wrap(err, ErrNoConfigDir, "service", service)
	}

	if configDir := environment[configDirVariable]; configDir != "" {
		if !filepath.IsAbs(configDir) {
			configDir = filepath.Join(wd, configDir)
		}
		return configDir, map[string]string{}, nil
	}

	for d := wd; ; d = filepath.Dir(d) {
		candidate := filepath.Join(d, "configs", service)
		if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
			dotenv, err = autoenv.ReadFile(filepath.Join(d, ".env"))
			return candidate, dotenv, err
		}
		if filepath.Dir(d) == d {
			return "", nil, fault.New(ErrNoConfigDir, "service", service, "from", wd)
		}
	}
}

// stageFile is the path of the file APP_ENV names. There is no default stage: a production process
// that lost its APP_ENV must not load dev.yml. The value is never named in the error, since it is
// whatever the operator typed.
func stageFile(dir string, environment, dotenv map[string]string) (string, error) {
	stage := strings.TrimSpace(environment[stageVariable])
	if stage == "" {
		stage = strings.TrimSpace(dotenv[stageVariable])
	}
	name, ok := stageFiles[stage]
	if !ok {
		return "", fault.New(ErrStage, "variable", stageVariable, "options", stageOptions)
	}
	return filepath.Join(dir, name), nil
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
