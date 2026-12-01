package config_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/encryption"
)

// settings is a small service's configuration: a stage, an HTTP and a database section read from the
// stage file, a log section, and a secret that is an environment variable (or sealed in the file).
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
	Log struct {
		Level string `env:"LOG_LEVEL" yaml:"level" default:"info" options:"debug,info,warn,error"`
	} `yaml:"log"`
	Token string `env:"API_TOKEN" yaml:"token"`
}

// database is what a command that needs only that section loads.
type database struct {
	URL  string `env:"DATABASE_URL" yaml:"url"`
	Pool int    `env:"DATABASE_POOL" yaml:"pool" default:"10"`
}

const plainStage = `http:
  port: 8080
  origins:
    - https://app.example
    - https://admin.example
database:
  url: postgres://orders@db.internal/orders
  pool: 20
log:
  level: info
`

const (
	databaseURL = "postgres://orders:p4ss@db.internal/orders"
	token       = "s3cr3t-token"
	dotenv      = "APP_ENV=development\nAPI_TOKEN=" + token + "\n"
)

// keys is a keyring with one key, k1, of the bytes 0x00 to 0x1f.
var keys = "k1:" + base64.StdEncoding.EncodeToString([]byte{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31,
})

// The results go to these, so the compiler cannot drop the work that makes them.
var (
	sinkSettings settings
	sinkDatabase database
)

// write puts the files under root (slash paths relative to it), creating their directories.
func write(b *testing.B, root string, files map[string]string) {
	b.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
}

// sealedStage is plainStage with the database's URL and the token sealed, as `g3 seal` writes them.
func sealedStage(b *testing.B) string {
	b.Helper()
	ring, err := encryption.NewKeyring(keys)
	if err != nil {
		b.Fatal(err)
	}
	sealedURL := ring.Seal(databaseURL, config.Purpose("database.url"))
	sealedToken := ring.Seal(token, config.Purpose("token"))
	return "http:\n  port: 8080\n  origins:\n    - https://app.example\n    - https://admin.example\n" +
		"database:\n  url: " + sealedURL + "\n  pool: 20\n" +
		"log:\n  level: info\n" +
		"token: " + sealedToken + "\n"
}

// BenchmarkLoad_ConfigDir is an image's startup: CONFIG_DIR names the stage files, no .env is read,
// and the secret is in the environment. The environment is given with WithEnvironment, so the
// machine's own does not change what is measured.
func BenchmarkLoad_ConfigDir(b *testing.B) {
	dir := b.TempDir()
	write(b, dir, map[string]string{"dev.yml": plainStage})
	opts := []config.Option{config.WithEnvironment(map[string]string{
		"APP_ENV":    "development",
		"CONFIG_DIR": dir,
		"API_TOKEN":  token,
	})}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := config.Load("api", &cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Database.Pool != 20 {
		b.Fatalf("Database.Pool = %d, want 20", sinkSettings.Database.Pool)
	}
}

// BenchmarkLoad_ProcessEnv is the same load reading the process's environment, as a program does.
func BenchmarkLoad_ProcessEnv(b *testing.B) {
	dir := b.TempDir()
	write(b, dir, map[string]string{"dev.yml": plainStage})
	b.Setenv("APP_ENV", "development")
	b.Setenv("CONFIG_DIR", dir)
	b.Setenv("API_TOKEN", token)
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := config.Load("api", &cfg); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Database.Pool != 20 {
		b.Fatalf("Database.Pool = %d, want 20", sinkSettings.Database.Pool)
	}
}

// BenchmarkLoad_Search is a development machine's startup: no CONFIG_DIR, so configs/api is looked
// for from the working directory (three levels below the root) upwards, and the .env beside it is read.
func BenchmarkLoad_Search(b *testing.B) {
	root := b.TempDir()
	write(b, root, map[string]string{
		"configs/api/dev.yml": plainStage,
		".env":                dotenv,
	})
	deep := filepath.Join(root, "services", "api", "internal")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		b.Fatal(err)
	}
	opts := []config.Option{
		config.WithEnvironment(map[string]string{}),
		config.WithWorkingDir(deep),
	}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := config.Load("api", &cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Token != token {
		b.Fatal("Token was not read from the .env file")
	}
}

// BenchmarkLoad_Sealed has two settings of the stage file sealed, so the load opens them with the
// keyring in the environment.
func BenchmarkLoad_Sealed(b *testing.B) {
	dir := b.TempDir()
	write(b, dir, map[string]string{"dev.yml": sealedStage(b)})
	opts := []config.Option{config.WithEnvironment(map[string]string{
		"APP_ENV":     "development",
		"CONFIG_DIR":  dir,
		"CONFIG_KEYS": keys,
	})}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := config.Load("api", &cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Token != token {
		b.Fatal("Token was not opened")
	}
}

// BenchmarkLoadPart reads one section of the same file: only the section's sealed value is opened.
func BenchmarkLoadPart(b *testing.B) {
	dir := b.TempDir()
	write(b, dir, map[string]string{"dev.yml": sealedStage(b)})
	opts := []config.Option{config.WithEnvironment(map[string]string{
		"APP_ENV":     "development",
		"CONFIG_DIR":  dir,
		"CONFIG_KEYS": keys,
	})}
	b.ReportAllocs()

	for b.Loop() {
		var part database
		if err := config.LoadPart("api", "database", &part, opts...); err != nil {
			b.Fatal(err)
		}
		sinkDatabase = part
	}
	if sinkDatabase.URL != databaseURL {
		b.Fatal("the sealed URL was not opened")
	}
}
