package config_test

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/fault"
)

func TestDocument_ScalarsAsWritten(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "v:\n  version: 1.10\n  mode: 0755\n  big: 1000000\n  when: 2026-01-01\n  enabled: true\n  ratio: 1e3\n",
	})
	var v struct {
		V struct {
			Version string  `yaml:"version"`
			Mode    string  `yaml:"mode"`
			Big     int     `yaml:"big"`
			When    string  `yaml:"when"`
			Enabled bool    `yaml:"enabled"`
			Ratio   float64 `yaml:"ratio"`
		} `yaml:"v"`
	}

	err := config.Load("api", &v, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{"APP_ENV": "development"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	got := v.V
	if got.Version != "1.10" || got.Mode != "0755" || got.Big != 1000000 || got.When != "2026-01-01" || !got.Enabled || got.Ratio != 1000.0 {
		t.Errorf("Load() = %+v, want 1.10, 0755, 1000000, 2026-01-01, true, 1000", got)
	}
}

func TestDocument_NullAndEmptyAreUnset(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, giveFile string }{
		{"null and empty list", "http:\n  port: ~\n  origins: []\n"},
		{"empty string", "http:\n  port: \"\"\n"},
		{"empty section", "http:\n"},
		{"explicit null tag", "http:\n  port: !!null\n  origins: !!null ~\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			s, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if s.HTTP.Port != 8080 || s.HTTP.Origins != nil {
				t.Errorf("Load() = port %d origins %v, want 8080 and nil", s.HTTP.Port, s.HTTP.Origins)
			}
		})
	}
}

func TestDocument_Refusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveFile   string
		wantReason string
		wantRest   string
	}{
		{"a: 1\n---\nb: 2\n", "several documents", " line=2"},
		{"a: 1\n---\nb: [\n", "syntax", " line=3"},
		{"http:\n  port: 1\n  port: 2\n", "duplicate key", " key=http.port line=3"},
		{"http:\n  1: x\n", "invalid key", " key=http line=2"},
		{"true: x\n", "invalid key", " line=1"},
		{"a.b: 1\n", "invalid key", " line=1"},
		{"\"\": 1\n", "invalid key", " line=1"},
		{"? [a]\n: 1\n", "invalid key", " line=1"},
		{"http:\n  <<: {port: 2}\n", "invalid key", " key=http line=2"},
		{"http:\n  port: &p 1\ndatabase:\n  pool: *p\n", "alias", " key=database.pool line=4"},
		{"http:\n  port: !!binary aGk=\n", "unsupported tag", " key=http.port line=2"},
		{"http: !custom\n  port: 1\n", "unsupported tag", " key=http line=1"},
		{"http:\n  origins:\n    - !custom a\n", "unsupported tag", " key=http.origins line=3"},
		{"http:\n  port: !!null 5\n", "unsupported tag", " key=http.port line=2"},
		{"http:\n  port: !!map 5\n", "unsupported tag", " key=http.port line=2"},
		{"http:\n  port: !!seq 5\n", "unsupported tag", " key=http.port line=2"},
		{"http: !!seq\n  port: 1\n", "unsupported tag", " key=http line=1"},
		{"http: !!str\n  port: 1\n", "unsupported tag", " key=http line=1"},
		{"http: !!null\n  port: 1\n", "unsupported tag", " key=http line=1"},
		{"http:\n  origins: !!map [a]\n", "unsupported tag", " key=http.origins line=2"},
		{"http:\n  origins: !!str [a]\n", "unsupported tag", " key=http.origins line=2"},
		{"a b: 1\n", "invalid key", " line=1"},
		{"enc:v1:k1:s3cr3t: 1\n", "invalid key", " line=1"},
		{"http:\n  \"\ufeffenc:v1:k1:s3cr3t\": 1\n", "invalid key", " key=http line=2"},
		{"\"a\\x01b\": 1\n", "invalid key", " line=1"},
		{"http:\n  \"a\\nb\": 1\n", "invalid key", " key=http line=2"},
		{"http:\n  \"a\\u00a0b\": 1\n", "invalid key", " key=http line=2"},
	}
	for _, tt := range tests {
		t.Run(tt.wantReason+" "+strings.TrimSpace(tt.giveFile), func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})
			file := filepath.Join(root, "configs", "api", "dev.yml")

			_, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if !fault.Is(err, config.ErrInvalidFile) {
				t.Fatalf("Load() = %v, want ErrInvalidFile", err)
			}
			if want := invalidFile(file, tt.wantReason, tt.wantRest); err.Error() != want {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestDocument_ErrorsNeverHoldContent(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, giveFile string }{
		{"syntax", "token: [s3cr3t,\n"},
		{"duplicate key", "http:\n  port: s3cr3t\n  port: s3cr3t\n"},
		{"tag", "http:\n  port: !!binary s3cr3t\n"},
		{"tag against its node", "http:\n  port: !!null s3cr3t\n"},
		{"key with a space", "s3cr3t x: 1\n"},
		{"sealed text as a key", "enc:v1:k1:s3cr3t: 1\n"},
		{"sealed text as a key behind a zero width space", "\"\u200benc:v1:k1:s3cr3t\": 1\n"},
		{"key with a control character", "\"s3cr3t\\x01\": 1\n"},
		{"dotted key", "s3cr3t.x: 1\n"},
		{"alias", "s3cr3t: &a 1\nb: *a\n"},
		{"value of the wrong type", "database:\n  pool: s3cr3t\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			_, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if err == nil {
				t.Fatal("Load() = nil, want a refusal")
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("Load().Error() = %q holds the content", err.Error())
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
			if strings.Contains(buf.String(), "s3cr3t") {
				t.Errorf("the logged line %s holds the content", buf.String())
			}
		})
	}
}
