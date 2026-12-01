package config_test

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

// Blind tests: written from the package's public documentation only. Every
// Load gets WithEnvironment and WithWorkingDir, so the developer's APP_ENV,
// CONFIG_DIR or working directory never leak in.

const blindService = "blindsvc"

type blindCfg struct {
	Name     string `yaml:"name" default:"defname"`
	Port     int    `yaml:"port" default:"80"`
	Secret   string `env:"BLIND_SECRET"`
	Database struct {
		URL  string `env:"DATABASE_URL" yaml:"url"`
		Pool int    `yaml:"pool" default:"1"`
	} `yaml:"database"`
	HTTP struct {
		Origins []string `yaml:"origins"`
	} `yaml:"http"`
}

type blindDatabasePart struct {
	URL  string `env:"DATABASE_URL" yaml:"url"`
	Pool int    `yaml:"pool" default:"1"`
}

// blindWrite writes files (relative path -> content) under dir.
func blindWrite(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// blindStageDir makes a CONFIG_DIR holding the given stage files.
func blindStageDir(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	blindWrite(t, dir, files)
	return dir
}

// blindLoad loads with an explicit CONFIG_DIR and stage and an empty working
// directory, the layout the header states without ambiguity.
func blindLoad(t *testing.T, dir string, env map[string]string, target any, opts ...config.Option) error {
	t.Helper()
	full := map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir}
	maps.Copy(full, env)
	for k, v := range full {
		if v == "\x00unset" {
			delete(full, k)
		}
	}
	all := append([]config.Option{config.WithEnvironment(full), config.WithWorkingDir(t.TempDir())}, opts...)
	return config.Load(blindService, target, all...)
}

func blindKeyring(t *testing.T) (string, *encryption.Keyring) {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	text := "k1:" + base64.StdEncoding.EncodeToString(key)
	ring, err := encryption.NewKeyring(text)
	if err != nil {
		t.Fatal(err)
	}
	return text, ring
}

func blindWantCode(t *testing.T, err error, want fault.Code, wantKind fault.Code) {
	t.Helper()
	if fault.CodeOf(err) != want {
		t.Fatalf("err = %v (code %v), want code %v", err, fault.CodeOf(err), want)
	}
	if fault.CodeOf(err).Kind() != wantKind {
		t.Fatalf("kind = %v, want %v", fault.CodeOf(err).Kind(), wantKind)
	}
}

func blindNoText(t *testing.T, err error, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(err.Error(), s) || strings.Contains(fmt.Sprintf("%+v", err), s) {
			t.Fatalf("error holds a value %q: %v", s, err)
		}
	}
}

// "development reads dev.yml, test reads test.yml and production reads prod.yml.
// There is no default stage". Reading the wrong stage file is the worst bug
// a configuration loader can have.
func TestBlindStageSelection(t *testing.T) {
	dir := blindStageDir(t, map[string]string{
		"dev.yml":  "name: dev\n",
		"test.yml": "name: test\n",
		"prod.yml": "name: prod\n",
	})
	tests := []struct {
		giveStage string
		want      string
	}{
		{"development", "dev"},
		{"test", "test"},
		{"production", "prod"},
	}
	for _, tt := range tests {
		t.Run(tt.giveStage, func(t *testing.T) {
			var c blindCfg
			if err := blindLoad(t, dir, map[string]string{"APP_ENV": tt.giveStage}, &c); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.Name != tt.want {
				t.Fatalf("Name = %q, want %q", c.Name, tt.want)
			}
		})
	}

	giveStages := []string{"\x00unset", "", "dev", "prod", "staging", "developmentx", "secret-looking-stage"}
	for _, stage := range giveStages {
		t.Run("bad/"+stage, func(t *testing.T) {
			var c blindCfg
			err := blindLoad(t, dir, map[string]string{"APP_ENV": stage}, &c)
			blindWantCode(t, err, config.ErrStage, fault.InvalidArgument)
			if stage == "secret-looking-stage" {
				blindNoText(t, err, stage)
			}
			if c.Name == "dev" {
				t.Fatal("a bad stage loaded dev.yml")
			}
		})
	}
}

// "The stage file must exist, and it may be empty." An empty file leaves every
// field to its default.
func TestBlindStageFileMissingOrEmpty(t *testing.T) {
	t.Run("missing", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"prod.yml": "name: prod\n"})
		var c blindCfg
		err := blindLoad(t, dir, nil, &c)
		blindWantCode(t, err, config.ErrMissingFile, fault.FailedPrecondition)
		if !strings.Contains(err.Error(), "dev.yml") {
			t.Fatalf("error %q does not name the file", err)
		}
	})
	for name, body := range map[string]string{"empty": "", "only comment": "# nothing\n", "blank lines": "\n\n"} {
		t.Run(name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": body})
			var c blindCfg
			if err := blindLoad(t, dir, nil, &c); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.Name != "defname" || c.Port != 80 || c.Database.Pool != 1 {
				t.Fatalf("defaults not applied: %+v", c)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		dir := blindStageDir(t, map[string]string{"dev.yml": "name: x\n"})
		if err := os.Chmod(filepath.Join(dir, "dev.yml"), 0o000); err != nil {
			t.Fatal(err)
		}
		var c blindCfg
		blindWantCode(t, blindLoad(t, dir, nil, &c), config.ErrUnreadableFile, fault.Internal)
	})
}

// The layers: environment, then .env (search mode), then the stage file, then
// defaults; "Only fields with an env tag read a variable".
func TestBlindLayersAndEnvTags(t *testing.T) {
	dir := blindStageDir(t, map[string]string{
		"dev.yml": "name: fromfile\nport: 8080\ndatabase:\n  url: postgres://file\n  pool: 4\n",
	})
	tests := []struct {
		name    string
		giveEnv map[string]string
		wantOK  func(c blindCfg) bool
	}{
		{
			name: "file over defaults",
			wantOK: func(c blindCfg) bool {
				return c.Name == "fromfile" && c.Port == 8080 && c.Database.URL == "postgres://file" && c.Database.Pool == 4
			},
		},
		{
			name:    "env tag over file",
			giveEnv: map[string]string{"DATABASE_URL": "postgres://env", "BLIND_SECRET": "s"},
			wantOK:  func(c blindCfg) bool { return c.Database.URL == "postgres://env" && c.Secret == "s" },
		},
		{
			name:    "fields without env tag read no variable",
			giveEnv: map[string]string{"NAME": "env", "PORT": "1", "DATABASE_POOL": "9", "APP_NAME": "env", "BLINDSVC_NAME": "env"},
			wantOK:  func(c blindCfg) bool { return c.Name == "fromfile" && c.Port == 8080 && c.Database.Pool == 4 },
		},
		{
			name:    "empty env is unset",
			giveEnv: map[string]string{"DATABASE_URL": ""},
			wantOK:  func(c blindCfg) bool { return c.Database.URL == "postgres://file" },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c blindCfg
			if err := blindLoad(t, dir, tt.giveEnv, &c); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !tt.wantOK(c) {
				t.Fatalf("got %+v", c)
			}
		})
	}
}

// "a key no field reads is refused, which is how a secret pasted into the file is
// caught", returned as autoenv's fault, and never with the pasted value.
func TestBlindUnknownKeysRefused(t *testing.T) {
	const pasted = "sk_live_pasted_value"
	tests := []struct {
		name     string
		giveBody string
	}{
		{name: "root", giveBody: "name: x\npassword: " + pasted + "\n"},
		{name: "nested", giveBody: "database:\n  url: x\n  password: " + pasted + "\n"},
		{name: "env-only field has no key", giveBody: "secret: " + pasted + "\n"},
		{name: "go name is not a key", giveBody: "Name: " + pasted + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": tt.giveBody})
			var c blindCfg
			err := blindLoad(t, dir, nil, &c)
			if !fault.Is(err, autoenv.ErrUnknownKey) {
				t.Fatalf("err = %v, want autoenv's 91506", err)
			}
			blindNoText(t, err, pasted)
		})
	}
}

// The file is "invalid" (91106) for YAML that does not parse and for a dotted key
// ("a dotted key is refused when the file is read"), so Purpose stays unambiguous.
func TestBlindInvalidFile(t *testing.T) {
	const hidden = "zz_hidden_scalar"
	tests := []struct {
		name     string
		giveBody string
	}{
		{name: "syntax", giveBody: "name: [" + hidden + "\n"},
		{name: "dotted key at root", giveBody: "database.url: " + hidden + "\n"},
		{name: "dotted key nested", giveBody: "database:\n  url.x: " + hidden + "\n"},
		{name: "tab indentation", giveBody: "database:\n\turl: " + hidden + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": tt.giveBody})
			var c blindCfg
			err := blindLoad(t, dir, nil, &c)
			blindWantCode(t, err, config.ErrInvalidFile, fault.InvalidArgument)
			blindNoText(t, err, hidden)
		})
	}
}

// Sealed settings open with the keyring under Purpose(key), for a scalar and for
// every item of a list, also when YAML leaves a line break after the seal.
func TestBlindSealedSettingsOpen(t *testing.T) {
	keys, ring := blindKeyring(t)
	url := ring.Seal("postgres://user:pw@db/app", config.Purpose("database.url"))
	o1 := ring.Seal("https://a.example", config.Purpose("http.origins"))
	o2 := ring.Seal("https://b.example", config.Purpose("http.origins"))
	body := fmt.Sprintf("database:\n  url: %s\nhttp:\n  origins:\n    - %s\n    - %s\n", url, o1, o2)
	dir := blindStageDir(t, map[string]string{"dev.yml": body})

	var c blindCfg
	if err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Database.URL != "postgres://user:pw@db/app" {
		t.Fatalf("URL = %q", c.Database.URL)
	}
	if !reflect.DeepEqual(c.HTTP.Origins, []string{"https://a.example", "https://b.example"}) {
		t.Fatalf("Origins = %q", c.HTTP.Origins)
	}

	// "after trimming spaces and line breaks": a block scalar ends in a newline.
	t.Run("block scalar and spaces", func(t *testing.T) {
		body := fmt.Sprintf("database:\n  url: |\n    %s\n", url)
		dir := blindStageDir(t, map[string]string{"dev.yml": body})
		var c blindCfg
		if err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Database.URL != "postgres://user:pw@db/app" {
			t.Fatalf("URL = %q", c.Database.URL)
		}

		body = fmt.Sprintf("database:\n  url: \"  %s  \"\n", url)
		dir = blindStageDir(t, map[string]string{"dev.yml": body})
		c = blindCfg{}
		if err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c); err != nil {
			t.Fatalf("Load with spaces: %v", err)
		}
		if c.Database.URL != "postgres://user:pw@db/app" {
			t.Fatalf("URL = %q", c.Database.URL)
		}
	})

	// WithKeysVariable renames the variable; the old name is then not read.
	t.Run("renamed keys variable", func(t *testing.T) {
		var c blindCfg
		if err := blindLoad(t, dir, map[string]string{"BLIND_KEYS": keys}, &c, config.WithKeysVariable("BLIND_KEYS")); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Database.URL != "postgres://user:pw@db/app" {
			t.Fatalf("URL = %q", c.Database.URL)
		}
		c = blindCfg{}
		err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c, config.WithKeysVariable("BLIND_KEYS"))
		blindWantCode(t, err, config.ErrNoKeys, fault.InvalidArgument)
	})

	// The environment still wins over a sealed value in the file.
	t.Run("environment over sealed", func(t *testing.T) {
		var c blindCfg
		if err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys, "DATABASE_URL": "postgres://env"}, &c); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Database.URL != "postgres://env" {
			t.Fatalf("URL = %q", c.Database.URL)
		}
	})
}

// A seal that will not open is the operator's input: ErrOpen (InvalidArgument at
// the top, wrapping encryption's fault), and a missing or broken keyring has its
// own code. No error holds the plaintext or the keyring.
func TestBlindSealedSettingsRefused(t *testing.T) {
	keys, ring := blindKeyring(t)
	otherKeys, _ := blindKeyring(t)
	const plain = "plaintext-never-logged"
	movedFrom := ring.Seal(plain, config.Purpose("database.pool")) // sealed for another key
	good := ring.Seal(plain, config.Purpose("database.url"))
	otherRing, err := encryption.NewKeyring("k2:" + strings.TrimPrefix(otherKeys, "k1:"))
	if err != nil {
		t.Fatal(err)
	}
	unknownKeyID := otherRing.Seal(plain, config.Purpose("database.url"))

	tests := []struct {
		name     string
		giveURL  string
		giveEnv  map[string]string
		wantCode fault.Code
		wantKind fault.Code
		wantWrap fault.Code
	}{
		{name: "moved to another key", giveURL: movedFrom, giveEnv: map[string]string{"CONFIG_KEYS": keys}, wantCode: config.ErrOpen, wantKind: fault.InvalidArgument, wantWrap: encryption.ErrOpen},
		{name: "wrong key same id", giveURL: good, giveEnv: map[string]string{"CONFIG_KEYS": otherKeys}, wantCode: config.ErrOpen, wantKind: fault.InvalidArgument, wantWrap: encryption.ErrOpen},
		{name: "unknown key id", giveURL: unknownKeyID, giveEnv: map[string]string{"CONFIG_KEYS": keys}, wantCode: config.ErrOpen, wantKind: fault.InvalidArgument, wantWrap: encryption.ErrUnknownKey},
		{name: "malformed seal", giveURL: "enc:v1:not-a-seal", giveEnv: map[string]string{"CONFIG_KEYS": keys}, wantCode: config.ErrOpen, wantKind: fault.InvalidArgument, wantWrap: encryption.ErrMalformed},
		{name: "no keyring", giveURL: good, wantCode: config.ErrNoKeys, wantKind: fault.InvalidArgument},
		{name: "empty keyring", giveURL: good, giveEnv: map[string]string{"CONFIG_KEYS": ""}, wantCode: config.ErrNoKeys, wantKind: fault.InvalidArgument},
		{name: "broken keyring", giveURL: good, giveEnv: map[string]string{"CONFIG_KEYS": "k1:" + plain}, wantCode: config.ErrInvalidKeys, wantKind: fault.InvalidArgument, wantWrap: encryption.ErrInvalidKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": "database:\n  url: " + tt.giveURL + "\n"})
			var c blindCfg
			err := blindLoad(t, dir, tt.giveEnv, &c)
			blindWantCode(t, err, tt.wantCode, tt.wantKind)
			if tt.wantWrap != (fault.Code{}) && !fault.Is(err, tt.wantWrap) {
				t.Fatalf("err = %v does not wrap %v", err, tt.wantWrap)
			}
			blindNoText(t, err, plain, keys, strings.TrimPrefix(keys, "k1:"), strings.TrimPrefix(otherKeys, "k1:"))
			if c.Database.URL == plain {
				t.Fatal("a refused seal was opened into the target")
			}
		})
	}

	// "No pair ever holds a setting's value, a key or a plaintext": a sealed
	// value that opens but does not parse as its field's type is refused by
	// autoenv, and its plaintext must not ride along.
	t.Run("opened value that does not parse", func(t *testing.T) {
		const opened = "pool-plaintext-secret"
		dir := blindStageDir(t, map[string]string{"dev.yml": "database:\n  pool: " + ring.Seal(opened, config.Purpose("database.pool")) + "\n"})
		var c blindCfg
		err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c)
		if !fault.Is(err, autoenv.ErrInvalidValue) {
			t.Fatalf("err = %v, want autoenv's 91504", err)
		}
		blindNoText(t, err, opened, keys, strings.TrimPrefix(keys, "k1:"))
	})

	t.Run("empty keys variable name", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"dev.yml": ""})
		var c blindCfg
		blindWantCode(t, blindLoad(t, dir, nil, &c, config.WithKeysVariable("")), config.ErrInvalidCall, fault.Internal)
		var p blindDatabasePart
		err := config.LoadPart(blindService, "database", &p,
			config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir}),
			config.WithWorkingDir(t.TempDir()), config.WithKeysVariable(""))
		blindWantCode(t, err, config.ErrInvalidCall, fault.Internal)
	})
}

// "A value or key that holds enc: anywhere but as the start of a whole sealed
// value ... is refused: in the file as "sealed text not alone", as a key as an
// invalid key, and anywhere else after the load as a sealed value outside the
// file, so no character in front of a seal hides it."
func TestBlindSealedTextNotAlone(t *testing.T) {
	keys, ring := blindKeyring(t)
	seal := ring.Seal("pw", config.Purpose("database.url"))

	tests := []struct {
		name     string
		giveBody string
	}{
		{name: "text before seal", giveBody: "database:\n  url: x" + seal + "\n"},
		{name: "word then seal", giveBody: "database:\n  url: \"note " + seal + "\"\n"},
		{name: "enc in the middle of plain text", giveBody: "name: see enc:v1:abc\n"},
		{name: "enc in a list item", giveBody: "http:\n  origins:\n    - https://a\n    - x" + seal + "\n"},
		{name: "enc in a key", giveBody: "database:\n  enc:v1:k: x\n"},
	}
	for _, tt := range tests {
		t.Run("file/"+tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": tt.giveBody})
			var c blindCfg
			err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c)
			blindWantCode(t, err, config.ErrInvalidFile, fault.InvalidArgument)
			blindNoText(t, err, seal)
		})
	}

	testsOutside := []struct {
		name    string
		giveEnv map[string]string
	}{
		{name: "whole seal from env", giveEnv: map[string]string{"DATABASE_URL": seal}},
		{name: "seal behind text from env", giveEnv: map[string]string{"DATABASE_URL": "x" + seal}},
		{name: "env-only secret", giveEnv: map[string]string{"BLIND_SECRET": seal}},
	}
	for _, tt := range testsOutside {
		t.Run("outside/"+tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": ""})
			env := map[string]string{"CONFIG_KEYS": keys}
			maps.Copy(env, tt.giveEnv)
			var c blindCfg
			err := blindLoad(t, dir, env, &c)
			blindWantCode(t, err, config.ErrSealedOutsideFile, fault.InvalidArgument)
			blindNoText(t, err, seal)
		})
	}

	t.Run("outside/from a default tag", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"dev.yml": ""})
		var c struct {
			Token string `env:"TOKEN" default:"enc:v1:k1:abc"`
		}
		err := blindLoad(t, dir, map[string]string{"CONFIG_KEYS": keys}, &c)
		blindWantCode(t, err, config.ErrSealedOutsideFile, fault.InvalidArgument)
	})
}

// "CONFIG_DIR ... is the directory of the stage files (a relative path is taken
// from the working directory) and no .env is read". APP_ENV must then come from
// the environment alone.
func TestBlindConfigDirReadsNoDotEnv(t *testing.T) {
	root := t.TempDir()
	dotenv := "APP_ENV=test\nBLIND_SECRET=from-dotenv\n"
	blindWrite(t, root, map[string]string{
		"cfg/dev.yml":                          "name: dev\n",
		"cfg/test.yml":                         "name: test\n",
		"cfg/.env":                             dotenv,
		".env":                                 dotenv,
		"configs/" + blindService + "/.env":    dotenv,
		"configs/" + blindService + "/dev.yml": "name: searched\n",
	})

	t.Run("absolute", func(t *testing.T) {
		var c blindCfg
		err := config.Load(blindService, &c,
			config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": filepath.Join(root, "cfg")}),
			config.WithWorkingDir(root))
		if err != nil {
			t.Fatal(err)
		}
		if c.Name != "dev" || c.Secret != "" {
			t.Fatalf("got %+v: want dev.yml from CONFIG_DIR and no .env", c)
		}
	})

	t.Run("relative to the working directory", func(t *testing.T) {
		var c blindCfg
		err := config.Load(blindService, &c,
			config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": "cfg"}),
			config.WithWorkingDir(root))
		if err != nil {
			t.Fatal(err)
		}
		if c.Name != "dev" || c.Secret != "" {
			t.Fatalf("got %+v: want dev.yml from <wd>/cfg and no .env", c)
		}
	})

	t.Run("APP_ENV not taken from .env", func(t *testing.T) {
		var c blindCfg
		err := config.Load(blindService, &c,
			config.WithEnvironment(map[string]string{"CONFIG_DIR": filepath.Join(root, "cfg")}),
			config.WithWorkingDir(root))
		blindWantCode(t, err, config.ErrStage, fault.InvalidArgument)
	})
}

// Search mode: configs/<service> is looked for from the working directory up;
// the nearest wins; .env gives APP_ENV and secrets, below the environment. The
// .env file is placed both at the root and in configs/<service>, so the test
// holds under either reading of where it sits.
func TestBlindSearchAndDotEnv(t *testing.T) {
	root := t.TempDir()
	svc := filepath.Join("configs", blindService)
	dotenv := "APP_ENV=test\nBLIND_SECRET=from-dotenv\nDATABASE_URL=postgres://dotenv\n"
	blindWrite(t, root, map[string]string{
		filepath.Join(svc, "dev.yml"):  "name: dev\n",
		filepath.Join(svc, "test.yml"): "name: test\ndatabase:\n  url: postgres://file\n",
		filepath.Join(svc, ".env"):     dotenv,
		".env":                         dotenv,
	})
	deep := filepath.Join(root, "a", "b", "c")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("found from a deep working directory", func(t *testing.T) {
		env := map[string]string{}
		var c blindCfg
		err := config.Load(blindService, &c, config.WithEnvironment(env), config.WithWorkingDir(deep))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Name != "test" || c.Secret != "from-dotenv" || c.Database.URL != "postgres://dotenv" {
			t.Fatalf("got %+v: want test.yml chosen by .env, secrets from .env above the file", c)
		}
		if len(env) != 0 {
			t.Fatalf("Load changed the caller's environment map: %v", env)
		}
	})

	t.Run("environment over .env", func(t *testing.T) {
		env := map[string]string{"APP_ENV": "development", "BLIND_SECRET": "from-env"}
		want := maps.Clone(env)
		var c blindCfg
		err := config.Load(blindService, &c, config.WithEnvironment(env), config.WithWorkingDir(root))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Name != "dev" || c.Secret != "from-env" {
			t.Fatalf("got %+v", c)
		}
		if !maps.Equal(env, want) {
			t.Fatalf("Load changed the caller's environment map: %v", env)
		}
	})

	t.Run("nearest wins", func(t *testing.T) {
		near := filepath.Join(root, "a")
		blindWrite(t, near, map[string]string{
			filepath.Join(svc, "dev.yml"): "name: near\n",
		})
		var c blindCfg
		err := config.Load(blindService, &c,
			config.WithEnvironment(map[string]string{"APP_ENV": "development"}),
			config.WithWorkingDir(filepath.Join(near, "b")))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Name != "near" {
			t.Fatalf("Name = %q, want the nearer configs/%s", c.Name, blindService)
		}
	})

	t.Run("no directory", func(t *testing.T) {
		empty := t.TempDir()
		var c blindCfg
		err := config.Load("blindsvc-absent-everywhere", &c,
			config.WithEnvironment(map[string]string{"APP_ENV": "development"}),
			config.WithWorkingDir(empty))
		blindWantCode(t, err, config.ErrNoConfigDir, fault.FailedPrecondition)
	})

	// "CONFIG_DIR and the keyring's variable are read from the environment only."
	t.Run("keyring in .env refused", func(t *testing.T) {
		keys, _ := blindKeyring(t)
		r := t.TempDir()
		body := "APP_ENV=development\nCONFIG_KEYS=" + keys + "\n"
		blindWrite(t, r, map[string]string{
			filepath.Join(svc, "dev.yml"): "",
			filepath.Join(svc, ".env"):    body,
			".env":                        body,
		})
		var c blindCfg
		err := config.Load(blindService, &c, config.WithEnvironment(nil), config.WithWorkingDir(r))
		blindWantCode(t, err, config.ErrKeysInFile, fault.InvalidArgument)
		blindNoText(t, err, keys, strings.TrimPrefix(keys, "k1:"))
	})

	t.Run("CONFIG_DIR in .env is not read", func(t *testing.T) {
		r := t.TempDir()
		elsewhere := blindStageDir(t, map[string]string{"dev.yml": "name: elsewhere\n"})
		body := "APP_ENV=development\nCONFIG_DIR=" + elsewhere + "\n"
		blindWrite(t, r, map[string]string{
			filepath.Join(svc, "dev.yml"): "name: searched\n",
			filepath.Join(svc, ".env"):    body,
			".env":                        body,
		})
		var c blindCfg
		err := config.Load(blindService, &c, config.WithEnvironment(nil), config.WithWorkingDir(r))
		// Refusing the line is acceptable; loading from it is not.
		if err == nil && c.Name != "searched" {
			t.Fatalf("Name = %q, want searched: CONFIG_DIR was taken from .env", c.Name)
		}
	})

	t.Run("sealed value from .env is outside the file", func(t *testing.T) {
		keys, ring := blindKeyring(t)
		seal := ring.Seal("pw", config.Purpose("database.url"))
		r := t.TempDir()
		body := "APP_ENV=development\nDATABASE_URL=" + seal + "\n"
		blindWrite(t, r, map[string]string{
			filepath.Join(svc, "dev.yml"): "",
			filepath.Join(svc, ".env"):    body,
			".env":                        body,
		})
		var c blindCfg
		err := config.Load(blindService, &c, config.WithEnvironment(map[string]string{"CONFIG_KEYS": keys}), config.WithWorkingDir(r))
		blindWantCode(t, err, config.ErrSealedOutsideFile, fault.InvalidArgument)
	})
}

// "A nil map is an empty environment, not the process's." A test that sets the
// real APP_ENV or CONFIG_DIR must not change what a WithEnvironment load reads.
func TestBlindNilEnvironmentIgnoresProcess(t *testing.T) {
	elsewhere := blindStageDir(t, map[string]string{"dev.yml": "name: process\n"})
	t.Setenv("APP_ENV", "development")
	t.Setenv("CONFIG_DIR", elsewhere)
	t.Setenv("BLIND_SECRET", "process")

	root := t.TempDir()
	blindWrite(t, root, map[string]string{filepath.Join("configs", blindService, "dev.yml"): "name: searched\n"})
	var c blindCfg
	err := config.Load(blindService, &c, config.WithEnvironment(nil), config.WithWorkingDir(root))
	blindWantCode(t, err, config.ErrStage, fault.InvalidArgument)
	if c.Name == "process" || c.Secret == "process" {
		t.Fatalf("the process environment was read: %+v", c)
	}
}

// LoadPart: "The whole file is read and checked, but only the section goes to
// autoenv, so the strict check covers that section and its faults name keys
// relative to it"; config's own faults always name the key from the file's root.
func TestBlindLoadPart(t *testing.T) {
	keys, ring := blindKeyring(t)
	seal := ring.Seal("postgres://sealed", config.Purpose("database.url"))

	t.Run("loads the section with sealed values", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"dev.yml": "name: x\nunrelated:\n  anything: 1\ndatabase:\n  url: " + seal + "\n  pool: 7\n"})
		var p blindDatabasePart
		err := config.LoadPart(blindService, "database", &p,
			config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir, "CONFIG_KEYS": keys}),
			config.WithWorkingDir(t.TempDir()))
		if err != nil {
			t.Fatalf("LoadPart: %v", err)
		}
		if p.URL != "postgres://sealed" || p.Pool != 7 {
			t.Fatalf("got %+v", p)
		}
	})

	tests := []struct {
		name      string
		giveBody  string
		wantCode  fault.Code
		wantKey   string
		wantNoKey string
	}{
		{name: "autoenv invalid value names key relative to section", giveBody: "database:\n  pool: many\n", wantCode: autoenv.ErrInvalidValue, wantKey: "key=pool", wantNoKey: "key=database.pool"},
		{name: "autoenv unknown key relative to section", giveBody: "database:\n  poool: 1\n", wantCode: autoenv.ErrUnknownKey, wantKey: "key=poool", wantNoKey: "key=database.poool"},
		{name: "file checks cover other sections", giveBody: "database:\n  pool: 1\nother:\n  a.b: 1\n", wantCode: config.ErrInvalidFile},
		{name: "sealed text not alone in another section", giveBody: "database:\n  pool: 1\nother:\n  v: x" + seal + "\n", wantCode: config.ErrInvalidFile},
		{name: "config fault names key from the root", giveBody: "database:\n  url: " + ring.Seal("p", config.Purpose("url")) + "\n", wantCode: config.ErrOpen, wantKey: "key=database.url"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := blindStageDir(t, map[string]string{"dev.yml": tt.giveBody})
			var p blindDatabasePart
			err := config.LoadPart(blindService, "database", &p,
				config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir, "CONFIG_KEYS": keys}),
				config.WithWorkingDir(t.TempDir()))
			if fault.CodeOf(err) != tt.wantCode {
				t.Fatalf("err = %v, want %v", err, tt.wantCode)
			}
			if tt.wantKey != "" && !strings.Contains(err.Error(), tt.wantKey) {
				t.Fatalf("error %q does not name %s", err, tt.wantKey)
			}
			if tt.wantNoKey != "" && strings.Contains(err.Error(), tt.wantNoKey) {
				t.Fatalf("error %q names %s", err, tt.wantNoKey)
			}
		})
	}

	// Load names the same failure from the root.
	t.Run("Load names key from the root", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"dev.yml": "database:\n  pool: many\n"})
		var c blindCfg
		err := blindLoad(t, dir, nil, &c)
		if fault.CodeOf(err) != autoenv.ErrInvalidValue || !strings.Contains(err.Error(), "key=database.pool") {
			t.Fatalf("err = %v, want 91504 naming key=database.pool", err)
		}
	})

	// The strict check covers only the section: other sections' keys are not the
	// part's to read.
	t.Run("other sections are not strict-checked", func(t *testing.T) {
		dir := blindStageDir(t, map[string]string{"dev.yml": "database:\n  pool: 2\nlogger:\n  level: debug\n"})
		var p blindDatabasePart
		err := config.LoadPart(blindService, "database", &p,
			config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir}),
			config.WithWorkingDir(t.TempDir()))
		if err != nil || p.Pool != 2 {
			t.Fatalf("LoadPart = %v, %+v", err, p)
		}
	})
}

// A bad call is the program's bug: ErrInvalidCall, Internal, before any file.
func TestBlindInvalidCalls(t *testing.T) {
	dir := blindStageDir(t, map[string]string{"dev.yml": ""})
	opts := []config.Option{
		config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": dir}),
		config.WithWorkingDir(t.TempDir()),
	}
	var c blindCfg
	blindWantCode(t, config.Load("", &c, opts...), config.ErrInvalidCall, fault.Internal)
	var p blindDatabasePart
	blindWantCode(t, config.LoadPart("", "database", &p, opts...), config.ErrInvalidCall, fault.Internal)
	blindWantCode(t, config.LoadPart(blindService, "", &p, opts...), config.ErrInvalidCall, fault.Internal)

	// A target that is not a pointer to a struct is a program bug, whichever
	// package reports it.
	for name, target := range map[string]any{"nil": nil, "value": blindCfg{}, "int pointer": new(int)} {
		t.Run(name, func(t *testing.T) {
			err := config.Load(blindService, target, opts...)
			if err == nil || fault.CodeOf(err).Kind() != fault.Internal {
				t.Fatalf("Load(%T) = %v, want an Internal fault", target, err)
			}
		})
	}
}

// "The path does not depend on LoadPart, the service, the stage or the
// directory": Purpose is a pure function of the key, and different keys give
// different purposes, which is what keeps a seal from moving.
func TestBlindPurpose(t *testing.T) {
	keys := []string{"database.url", "database.pool", "url", "http.origins", "a.b", "a"}
	seen := map[string]string{}
	for _, k := range keys {
		p := config.Purpose(k)
		if p == "" {
			t.Fatalf("Purpose(%q) is empty", k)
		}
		if p != config.Purpose(k) {
			t.Fatalf("Purpose(%q) is not deterministic", k)
		}
		if other, ok := seen[p]; ok {
			t.Fatalf("Purpose(%q) == Purpose(%q) = %q", k, other, p)
		}
		seen[p] = k
	}
}
