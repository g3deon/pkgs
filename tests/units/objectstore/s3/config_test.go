package s3_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/s3"
)

func TestConfig_Tags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		field                          string
		wantEnv, wantYAML, wantDefault string
		wantRequired                   string
	}{
		{"Endpoint", "OBJECTSTORE_S3_ENDPOINT", "endpoint", "", ""},
		{"Region", "OBJECTSTORE_S3_REGION", "region", "us-east-1", ""},
		{"Bucket", "OBJECTSTORE_S3_BUCKET", "bucket", "", "true"},
		{"AccessKeyID", "OBJECTSTORE_S3_ACCESS_KEY_ID", "accessKeyID", "", "true"},
		{"SecretAccessKey", "OBJECTSTORE_S3_SECRET_ACCESS_KEY", "secretAccessKey", "", "true"},
		{"PathStyle", "OBJECTSTORE_S3_PATH_STYLE", "pathStyle", "false", ""},
		{"PartSizeMiB", "OBJECTSTORE_S3_PART_SIZE_MIB", "partSizeMiB", "8", ""},
		{"Concurrency", "OBJECTSTORE_S3_CONCURRENCY", "concurrency", "2", ""},
	}
	typ := reflect.TypeFor[s3.Config]()
	if typ.NumField() != len(tests) {
		t.Fatalf("Config has %d fields, the test knows %d", typ.NumField(), len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			t.Parallel()
			f, ok := typ.FieldByName(tt.field)
			if !ok {
				t.Fatalf("Config has no field %s", tt.field)
			}
			for tag, want := range map[string]string{
				"env": tt.wantEnv, "yaml": tt.wantYAML, "default": tt.wantDefault, "required": tt.wantRequired,
			} {
				got, present := f.Tag.Lookup(tag)
				if got != want || present != (want != "") {
					t.Errorf("%s tag = %q (present %v), want %q", tag, got, present, want)
				}
			}
		})
	}
	if got := reflect.TypeFor[s3.Secret]().Kind(); got != reflect.Struct {
		t.Errorf("Secret kind = %v, want an opaque struct: a string would print through an unexported field", got)
	}
}

// keysText is a keyring with one key, k1, of the bytes 0x00 to 0x1f.
var keysText = "k1:" + base64.StdEncoding.EncodeToString([]byte{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15,
	16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31,
})

type settings struct {
	Storage s3.Config `yaml:"storage"`
}

func TestConfig_SealedSecretLoads(t *testing.T) {
	t.Parallel()
	ring, err := encryption.NewKeyring(keysText)
	if err != nil {
		t.Fatal(err)
	}
	sealed := ring.Seal(secretMark, config.Purpose("storage.secretAccessKey"))
	tests := []struct {
		name      string
		giveFile  string
		giveEnv   map[string]string
		wantSetup func(cfg s3.Config) bool
	}{
		{
			name:     "sealed in the stage file",
			giveFile: "storage:\n  bucket: uploads\n  accessKeyID: AKIA-ID\n  secretAccessKey: " + sealed + "\n",
		},
		{
			name:     "plain in the environment",
			giveFile: "",
			giveEnv: map[string]string{
				"OBJECTSTORE_S3_BUCKET":            "uploads",
				"OBJECTSTORE_S3_ACCESS_KEY_ID":     "AKIA-ID",
				"OBJECTSTORE_S3_SECRET_ACCESS_KEY": secretMark,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			file := filepath.Join(dir, "configs", "api", "dev.yml")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tt.giveFile), 0o644); err != nil {
				t.Fatal(err)
			}
			env := map[string]string{"APP_ENV": "development", "CONFIG_KEYS": keysText}
			for k, v := range tt.giveEnv {
				env[k] = v
			}

			var s settings
			err := config.Load("api", &s, config.WithWorkingDir(dir), config.WithEnvironment(env))

			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got := s.Storage.SecretAccessKey.Reveal(); got != secretMark {
				t.Errorf("SecretAccessKey = %q, want the plaintext", got)
			}
			if s.Storage.Bucket != "uploads" || s.Storage.AccessKeyID != "AKIA-ID" {
				t.Errorf("Load() = %+v, want bucket uploads and the access key ID", s.Storage)
			}
			if s.Storage.Region != "us-east-1" || s.Storage.PartSizeMiB != 8 || s.Storage.Concurrency != 2 {
				t.Errorf("Load() = %+v, want the default tags applied", s.Storage)
			}
		})
	}
}

// config refuses a sealed text from the environment for a string field; the Secret, opaque to that
// check, refuses it itself, so the sealed text is never sent to the store as a password.
func TestConfig_SealedTextInEnvironmentRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "configs", "api", "dev.yml")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"APP_ENV":                          "development",
		"OBJECTSTORE_S3_BUCKET":            "uploads",
		"OBJECTSTORE_S3_ACCESS_KEY_ID":     "AKIA-ID",
		"OBJECTSTORE_S3_SECRET_ACCESS_KEY": "enc:v1:" + secretMark,
	}

	var s settings
	err := config.Load("api", &s, config.WithWorkingDir(dir), config.WithEnvironment(env))

	if err == nil {
		t.Fatalf("Load() = nil, want a refusal of a sealed text in the environment; secret = %v", s.Storage.SecretAccessKey.Reveal() != "")
	}
	if strings.Contains(err.Error(), secretMark) || strings.Contains(fmt.Sprintf("%+v", err), secretMark) {
		t.Errorf("the error %q holds the text", err)
	}
}

// valid is a Config every rule accepts.
func valid() s3.Config {
	return s3.Config{
		Endpoint:        "http://127.0.0.1:1",
		Region:          "us-east-1",
		Bucket:          "uploads",
		AccessKeyID:     "AKIA-ID",
		SecretAccessKey: s3.NewSecret(secretMark),
		PartSizeMiB:     8,
		Concurrency:     2,
	}
}

func TestOpen_InvalidConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		mutate      func(*s3.Config)
		wantSetting string
		wantReason  string
		giveValue   string // the refused value, which the error must never show
	}{
		{"endpoint not a URL", func(c *s3.Config) { c.Endpoint = "http://[::1" }, "Endpoint", "Not a URL", "[::1"},
		{"endpoint without a host", func(c *s3.Config) { c.Endpoint = "http://" }, "Endpoint", "Not a URL", ""},
		{"endpoint with a query", func(c *s3.Config) { c.Endpoint = "http://host?x=SECRETMARK" }, "Endpoint", "Not a URL", "SECRETMARK"},
		{"endpoint with a fragment", func(c *s3.Config) { c.Endpoint = "http://host/#SECRETMARK" }, "Endpoint", "Not a URL", "SECRETMARK"},
		{"endpoint without a scheme", func(c *s3.Config) { c.Endpoint = "minio.internal:9000" }, "Endpoint", "Not http or https", "minio.internal"},
		{"endpoint ftp", func(c *s3.Config) { c.Endpoint = "ftp://host" }, "Endpoint", "Not http or https", "ftp"},
		{"endpoint with credentials", func(c *s3.Config) { c.Endpoint = "https://user:SECRETMARK@host" }, "Endpoint", "Has credentials", "SECRETMARK"},
		{"endpoint with a user only", func(c *s3.Config) { c.Endpoint = "https://SECRETMARK@host" }, "Endpoint", "Has credentials", "SECRETMARK"},
		{"endpoint with a path", func(c *s3.Config) { c.Endpoint = "https://host/minio" }, "Endpoint", "Has a path", "/minio"},
		{"region with capitals", func(c *s3.Config) { c.Region = "US-East-1" }, "Region", "Not a region", "US-East-1"},
		{"region with an underscore", func(c *s3.Config) { c.Region = "us_east_1" }, "Region", "Not a region", "us_east_1"},
		{"region too long", func(c *s3.Config) { c.Region = strings.Repeat("a", 33) }, "Region", "Not a region", strings.Repeat("a", 33)},
		{"bucket empty", func(c *s3.Config) { c.Bucket = "" }, "Bucket", "Empty", ""},
		{"bucket too short", func(c *s3.Config) { c.Bucket = "ab" }, "Bucket", "Not a bucket name", ""},
		{"bucket too long", func(c *s3.Config) { c.Bucket = strings.Repeat("a", 64) }, "Bucket", "Not a bucket name", strings.Repeat("a", 64)},
		{"bucket with capitals", func(c *s3.Config) { c.Bucket = "Uploads" }, "Bucket", "Not a bucket name", "Uploads"},
		{"bucket with an underscore", func(c *s3.Config) { c.Bucket = "my_bucket" }, "Bucket", "Not a bucket name", "my_bucket"},
		{"bucket starting with a dot", func(c *s3.Config) { c.Bucket = ".uploads" }, "Bucket", "Not a bucket name", ".uploads"},
		{"bucket ending with a hyphen", func(c *s3.Config) { c.Bucket = "uploads-" }, "Bucket", "Not a bucket name", "uploads-"},
		{"access key ID empty", func(c *s3.Config) { c.AccessKeyID = "" }, "AccessKeyID", "Empty", ""},
		{"access key ID with a control character", func(c *s3.Config) { c.AccessKeyID = "AKIA\nID" }, "AccessKeyID", "Not printable ASCII", "AKIA"},
		{"access key ID not ASCII", func(c *s3.Config) { c.AccessKeyID = "AKIAé" }, "AccessKeyID", "Not printable ASCII", "AKIA"},
		{"access key ID too long", func(c *s3.Config) { c.AccessKeyID = strings.Repeat("K", 129) }, "AccessKeyID", "Too long", strings.Repeat("K", 129)},
		{"secret empty", func(c *s3.Config) { c.SecretAccessKey = s3.Secret{} }, "SecretAccessKey", "Empty", ""},
		{"part size below 5 MiB", func(c *s3.Config) { c.PartSizeMiB = 4 }, "PartSizeMiB", "below the minimum", ""},
		{"part size negative", func(c *s3.Config) { c.PartSizeMiB = -1 }, "PartSizeMiB", "below the minimum", ""},
		{"part size above 5120 MiB", func(c *s3.Config) { c.PartSizeMiB = 5121 }, "PartSizeMiB", "above the maximum", "5121"},
		{"concurrency negative", func(c *s3.Config) { c.Concurrency = -1 }, "Concurrency", "below the minimum", ""},
		{"concurrency above 64", func(c *s3.Config) { c.Concurrency = 65 }, "Concurrency", "above the maximum", "65"},
		// A large Put holds Concurrency parts at once, allocated in one piece.
		{"parts in flight above 256 MiB", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 64, 5 }, "Concurrency", "Part size times concurrency above 256 MiB", "320"},
		{"largest part and concurrency", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5120, 64 }, "Concurrency", "Part size times concurrency above 256 MiB", "320"},
		{"one part above 256 MiB", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 257, 1 }, "Concurrency", "Part size times concurrency above 256 MiB", "257"},
	}
	for _, tt := range tests {
		t.Run("refused/"+tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			tt.mutate(&cfg)
			var logs bytes.Buffer
			// Without the time: a short refused value ("65") would match the digits of a timestamp.
			logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			}}))

			store, err := s3.Open(context.Background(), cfg, logger)

			if !fault.Is(err, objectstore.ErrInvalidConfig) {
				t.Fatalf("Open() error = %v, want ErrInvalidConfig", err)
			}
			if store != nil {
				t.Errorf("Open() = %v, want nil with the error", store)
			}
			text := err.Error()
			for _, want := range []string{" setting=" + tt.wantSetting, " reason=" + tt.wantReason} {
				if !strings.Contains(text, want) {
					t.Errorf("Open() error = %q, want the pair %q", text, strings.TrimSpace(want))
				}
			}
			logger.Error("open failed", "err", err)
			for _, shown := range []string{text, logs.String()} {
				for _, never := range []string{tt.giveValue, secretMark} {
					if never != "" && strings.Contains(shown, never) {
						t.Errorf("%q shows %q", shown, never)
					}
				}
			}
		})
	}

	accepted := []struct {
		name   string
		mutate func(*s3.Config)
	}{
		{"defaults for the zero fields", func(c *s3.Config) { c.Region, c.PartSizeMiB, c.Concurrency = "", 0, 0 }},
		{"AWS itself, without an endpoint", func(c *s3.Config) { c.Endpoint = "" }},
		{"endpoint with a slash path", func(c *s3.Config) { c.Endpoint = "https://minio.internal:9000/" }},
		{"smallest part and concurrency", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, 1 }},
		{"largest parts in flight, many small parts", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 5, 51 }},
		{"largest parts in flight, one large part", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 256, 1 }},
		{"largest parts in flight, four parts", func(c *s3.Config) { c.PartSizeMiB, c.Concurrency = 64, 4 }},
		{"R2's auto region", func(c *s3.Config) { c.Region = "auto" }},
		{"shortest and longest bucket", func(c *s3.Config) { c.Bucket = strings.Repeat("a", 63) }},
		{"bucket with dots and hyphens", func(c *s3.Config) { c.Bucket = "a.b-c.0" }},
		{"bucket of three", func(c *s3.Config) { c.Bucket = "a1b" }},
		{"longest access key ID", func(c *s3.Config) { c.AccessKeyID = strings.Repeat("K", 128) }},
		{"access key ID with a space", func(c *s3.Config) { c.AccessKeyID = "AKIA ID" }},
	}
	for _, tt := range accepted {
		t.Run("accepted/"+tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := valid()
			tt.mutate(&cfg)

			// The context is already canceled so that the call stops after validation and reaches no
			// network (a Config without an Endpoint is AWS itself).
			ctx, cancel := context.WithCancel(context.Background())
			cancel()

			_, err := s3.Open(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))

			// The settings were accepted when the failure is the canceled context, not a setting.
			if fault.Is(err, objectstore.ErrInvalidConfig) {
				t.Errorf("Open() error = %v, want the settings accepted", err)
			}
		})
	}
}
