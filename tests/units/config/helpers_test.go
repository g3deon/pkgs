package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
)

type settings struct {
	Stage string `env:"APP_ENV"`
	HTTP  struct {
		Port    int      `env:"HTTP_PORT" yaml:"port" default:"8080"`
		Origins []string `env:"WEB_ORIGINS" yaml:"origins"`
	} `yaml:"http"`
	Database struct {
		URL  string `env:"DATABASE_URL" yaml:"url"`
		Pool int    `env:"DATABASE_POOL" yaml:"pool" default:"10"`
	} `yaml:"database"`
	Token string `env:"API_TOKEN"` // a secret: env only
}

// tree makes a temporary directory and writes files into it (slash paths relative to it; a path
// ending in "/" is an empty directory), creating parents. It returns the root.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// load runs config.Load for the service "api" with a fixed environment and working directory, so
// no test reads the machine's.
func load(t *testing.T, dir string, env map[string]string, opts ...config.Option) (settings, error) {
	t.Helper()
	var s settings
	opts = append([]config.Option{config.WithWorkingDir(dir), config.WithEnvironment(env)}, opts...)
	err := config.Load("api", &s, opts...)
	return s, err
}

// invalidFile is the text of an ErrInvalidFile: rest is what follows the reason, such as
// " line=2".
func invalidFile(file, reason, rest string) string {
	return "91106 The stage's settings file is invalid path=" + file + " reason=" + reason + rest
}
