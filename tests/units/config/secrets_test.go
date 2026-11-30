package config_test

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

// devEnv is the environment of most tests here: the dev stage, and the keyring.
func devEnv() map[string]string {
	return map[string]string{"APP_ENV": "development", "CONFIG_KEYS": keysText}
}

func TestPurpose(t *testing.T) {
	t.Parallel()

	if got, want := config.Purpose("database.url"), "config:database.url"; got != want {
		t.Errorf("Purpose() = %q, want %q", got, want)
	}
}

func TestSecrets_Opened(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveFile string
		check    func(s settings) bool
	}{
		{
			"a string",
			"database:\n  url: " + seal(t, "postgres://u:p@h/db", "database.url") + "\n",
			func(s settings) bool { return s.Database.URL == "postgres://u:p@h/db" },
		},
		{
			"an integer",
			"http:\n  port: " + seal(t, "9090", "http.port") + "\n",
			func(s settings) bool { return s.HTTP.Port == 9090 },
		},
		{
			"a list item",
			"http:\n  origins:\n    - https://a.example\n    - " + seal(t, "https://b.example", "http.origins") + "\n",
			func(s settings) bool {
				return slices.Equal(s.HTTP.Origins, []string{"https://a.example", "https://b.example"})
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			s, err := load(t, root, devEnv())

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if !tt.check(s) {
				t.Errorf("Load() = %+v, did not open the sealed value", s)
			}
		})
	}
}

func TestSecrets_SpacesAndBlockLiteral_Opened(t *testing.T) {
	t.Parallel()
	sealed := seal(t, "postgres://x", "database.url")
	tests := []struct{ name, giveFile string }{
		{"spaces", "database:\n  url: \"  " + sealed + "  \"\n"},
		{"block literal", "database:\n  url: |\n    " + sealed + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			s, err := load(t, root, devEnv())

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if s.Database.URL != "postgres://x" {
				t.Errorf("URL = %q, want postgres://x", s.Database.URL)
			}
		})
	}
}

func TestSecrets_MovedValueRefused(t *testing.T) {
	t.Parallel()
	moved := seal(t, "x", "database.url")
	root := tree(t, map[string]string{"configs/api/dev.yml": "http:\n  origins: [" + moved + "]\n"})
	file := filepath.Join(root, "configs", "api", "dev.yml")

	_, err := load(t, root, devEnv())

	if !fault.Is(err, config.ErrOpen) || !fault.Is(err, encryption.ErrOpen) {
		t.Fatalf("Load() = %v, want ErrOpen wrapping encryption.ErrOpen", err)
	}
	want := "91110 Cannot open a sealed setting path=" + file + " key=http.origins line=2: " +
		"90904 Cannot open the sealed value keyID=k1 purpose=config:http.origins"
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), moved) {
		t.Errorf("Load().Error() = %q holds the sealed text", err.Error())
	}
}

func TestSecrets_OpenedPlaintextNeverInAnError(t *testing.T) {
	t.Parallel()
	// The seal opens, and then autoenv refuses the plaintext for its field: the plaintext is what
	// the operator hid, and it must not come back in the error or in the log.
	sealed := seal(t, "s3cr3t", "http.port")
	root := tree(t, map[string]string{"configs/api/dev.yml": "http:\n  port: " + sealed + "\n"})

	_, err := load(t, root, devEnv())

	if err == nil {
		t.Fatal("Load() = nil, want a refusal of the plaintext")
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
	for _, text := range []string{err.Error(), buf.String()} {
		if strings.Contains(text, "s3cr3t") || strings.Contains(text, sealed) {
			t.Errorf("%q holds the plaintext or the sealed text", text)
		}
	}
}

func TestSecrets_NoKeys(t *testing.T) {
	t.Parallel()
	t.Run("a sealed value", func(t *testing.T) {
		t.Parallel()
		root := tree(t, map[string]string{"configs/api/dev.yml": "database:\n  url: " + seal(t, "u", "database.url") + "\n"})

		_, err := load(t, root, map[string]string{"APP_ENV": "development"})

		if !fault.Is(err, config.ErrNoKeys) {
			t.Fatalf("Load() = %v, want ErrNoKeys", err)
		}
		want := "91109 A sealed setting needs the configuration keyring variable=CONFIG_KEYS key=database.url line=2"
		if err.Error() != want {
			t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
		}
	})
	t.Run("nothing sealed", func(t *testing.T) {
		t.Parallel()
		root := tree(t, map[string]string{"configs/api/dev.yml": "database:\n  pool: 5\n"})

		_, err := load(t, root, map[string]string{"APP_ENV": "development"})

		if err != nil {
			t.Errorf("Load() = %v, want nil", err)
		}
	})
}

func TestSecrets_InvalidKeys_EvenWithNothingSealed(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})

	_, err := load(t, root, map[string]string{"APP_ENV": "development", "CONFIG_KEYS": "k1:s3cr3t"})

	if !fault.Is(err, config.ErrInvalidKeys) || !fault.Is(err, encryption.ErrInvalidKey) {
		t.Fatalf("Load() = %v, want ErrInvalidKeys wrapping encryption.ErrInvalidKey", err)
	}
	want := "91107 The configuration keyring is invalid variable=CONFIG_KEYS: 90901 Invalid encryption key entry=1 reason=not base64"
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("Load().Error() = %q holds the key", err.Error())
	}
}

func TestSecrets_KeysInDotenv(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "",
		".env":                "APP_ENV=development\nCONFIG_KEYS=" + keysText + "\n",
	})

	_, err := load(t, root, map[string]string{})

	if !fault.Is(err, config.ErrKeysInFile) {
		t.Fatalf("Load() = %v, want ErrKeysInFile", err)
	}
	want := "91108 The configuration keyring is in a file variable=CONFIG_KEYS path=" + filepath.Join(root, ".env")
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), keysText) {
		t.Errorf("Load().Error() = %q holds the keys", err.Error())
	}
}

func TestSecrets_KeysVariableRenamed(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": "database:\n  url: " + seal(t, "u", "database.url") + "\n"})

	t.Run("the renamed variable", func(t *testing.T) {
		t.Parallel()

		s, err := load(t, root, map[string]string{"APP_ENV": "development", "ATTA_CONFIG_KEYS": keysText},
			config.WithKeysVariable("ATTA_CONFIG_KEYS"))

		if err != nil {
			t.Fatalf("Load() = %v", err)
		}
		if s.Database.URL != "u" {
			t.Errorf("URL = %q, want u", s.Database.URL)
		}
	})
	t.Run("the default variable is ignored", func(t *testing.T) {
		t.Parallel()

		_, err := load(t, root, devEnv(), config.WithKeysVariable("ATTA_CONFIG_KEYS"))

		want := "91109 A sealed setting needs the configuration keyring variable=ATTA_CONFIG_KEYS key=database.url line=2"
		if !fault.Is(err, config.ErrNoKeys) || err.Error() != want {
			t.Errorf("Load() = %v, want %q", err, want)
		}
	})
}

// secretText reads itself from text, and is still a string.
type secretText string

func (s *secretText) UnmarshalText(text []byte) error {
	*s = secretText(text)
	return nil
}

// opaqueText is a struct that reads itself from text: config cannot see what it kept.
type opaqueText struct{ text string }

func (o *opaqueText) UnmarshalText(text []byte) error {
	o.text = string(text)
	return nil
}

func TestSecrets_SealedOutsideFile(t *testing.T) {
	t.Parallel()
	sealed := seal(t, "x", "database.url")
	tests := []struct {
		name       string
		giveEnv    map[string]string
		giveDotenv string
		giveFile   string
		wantField  string
	}{
		{name: "environment", giveEnv: map[string]string{"DATABASE_URL": sealed}, wantField: "Database.URL"},
		{name: "environment with spaces", giveEnv: map[string]string{"DATABASE_URL": "  " + sealed}, wantField: "Database.URL"},
		{name: ".env", giveEnv: map[string]string{}, giveDotenv: "APP_ENV=development\nAPI_TOKEN=" + sealed + "\n", wantField: "Token"},
		{name: "a list item", giveEnv: map[string]string{"WEB_ORIGINS": "https://a.example," + sealed}, wantField: "HTTP.Origins"},
		{
			name:      "a plaintext that looks sealed",
			giveFile:  "database:\n  url: " + seal(t, "enc:v1:k1:x", "database.url") + "\n",
			wantField: "Database.URL",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"configs/api/dev.yml": tt.giveFile}
			if tt.giveDotenv != "" {
				files[".env"] = tt.giveDotenv
			}
			root := tree(t, files)
			env := devEnv()
			for k, v := range tt.giveEnv {
				env[k] = v
			}

			_, err := load(t, root, env)

			if !fault.Is(err, config.ErrSealedOutsideFile) {
				t.Fatalf("Load() = %v, want ErrSealedOutsideFile", err)
			}
			if want := "91111 A sealed value came from outside the stage's file field=" + tt.wantField; err.Error() != want {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
			}
			if strings.Contains(err.Error(), sealed) {
				t.Errorf("Load().Error() = %q holds the sealed text", err.Error())
			}
		})
	}
}

func wantSealedOutside(t *testing.T, err error, field string) {
	t.Helper()
	if !fault.Is(err, config.ErrSealedOutsideFile) {
		t.Fatalf("Load() = %v, want ErrSealedOutsideFile", err)
	}
	if want := "91111 A sealed value came from outside the stage's file field=" + field; err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
}

func TestSecrets_SealedOutsideFile_Kinds(t *testing.T) {
	t.Parallel()
	sealed := seal(t, "x", "database.url")
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})
	run := func(t *testing.T, target any, env map[string]string) error {
		t.Helper()
		all := devEnv()
		for k, v := range env {
			all[k] = v
		}
		return config.Load("api", target, config.WithWorkingDir(root), config.WithEnvironment(all))
	}

	t.Run("a default tag", func(t *testing.T) {
		t.Parallel()
		var s struct {
			Note string `env:"NOTE" default:"enc:v1:k1:AAAA"`
		}

		err := run(t, &s, nil)

		wantSealedOutside(t, err, "Note")
	})
	t.Run("a string type that reads itself from text", func(t *testing.T) {
		t.Parallel()
		var s struct {
			Secret secretText `env:"SECRET"`
		}

		err := run(t, &s, map[string]string{"SECRET": sealed})

		wantSealedOutside(t, err, "Secret")
	})
	t.Run("a struct that reads itself from text is not entered", func(t *testing.T) {
		t.Parallel()
		var s struct {
			Opaque opaqueText `env:"OPAQUE"`
		}

		err := run(t, &s, map[string]string{"OPAQUE": sealed})

		if err != nil {
			t.Errorf("Load() = %v, want nil: the stated limit", err)
		}
	})
	t.Run("a pointer to a struct, and an embedded struct", func(t *testing.T) {
		t.Parallel()
		type embedded struct {
			Token string `env:"EMBEDDED_TOKEN"`
		}
		var s struct {
			embedded
			Nested *struct {
				Key string `env:"NESTED_KEY"`
			}
		}
		s.Nested = &struct {
			Key string `env:"NESTED_KEY"`
		}{}

		err := run(t, &s, map[string]string{"NESTED_KEY": sealed})

		wantSealedOutside(t, err, "Nested.Key")
		err = run(t, &s, map[string]string{"EMBEDDED_TOKEN": sealed})
		wantSealedOutside(t, err, "embedded.Token")
	})
}

func TestLoadPart_NoKeysForOtherSections(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "http:\n  origins: [" + seal(t, "x", "http.origins") + "]\ndatabase:\n  pool: 5\n",
	})
	env := map[string]string{"APP_ENV": "development"}

	p, err := loadPart(t, root, "database", env)

	if err != nil {
		t.Fatalf("LoadPart() = %v", err)
	}
	if p.Pool != 5 {
		t.Errorf("Pool = %d, want 5", p.Pool)
	}
	_, err = load(t, root, env)
	want := "91109 A sealed setting needs the configuration keyring variable=CONFIG_KEYS key=http.origins line=2"
	if !fault.Is(err, config.ErrNoKeys) || err.Error() != want {
		t.Errorf("Load() = %v, want %q", err, want)
	}
}

func TestLoadPart_PurposeFromFileRoot(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "database:\n  url: " + seal(t, "postgres://x", "database.url") + "\n",
	})

	p, err := loadPart(t, root, "database", devEnv())

	if err != nil {
		t.Fatalf("LoadPart() = %v", err)
	}
	if p.URL != "postgres://x" {
		t.Errorf("URL = %q, want postgres://x", p.URL)
	}
}
