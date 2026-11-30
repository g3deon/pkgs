package config_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/encryption"
)

// keysText is a keyring with one key, k1, of the bytes 0x00 to 0x1f.
var keysText = "k1:" + base64.StdEncoding.EncodeToString([]byte{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31,
})

// seal is what `g3 seal` writes for the setting at key: the plaintext under keysText's key and
// config.Purpose(key).
func seal(t *testing.T, plaintext, key string) string {
	t.Helper()
	ring, err := encryption.NewKeyring(keysText)
	if err != nil {
		t.Fatal(err)
	}
	return ring.Seal(plaintext, config.Purpose(key))
}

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
