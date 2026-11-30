package config_test

import (
	"path/filepath"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/fault"
)

type part struct {
	URL  string `env:"DATABASE_URL" yaml:"url"`
	Pool int    `env:"DATABASE_POOL" yaml:"pool"`
}

// loadPart is load for config.LoadPart: the service is "api", and the environment and working
// directory are fixed.
func loadPart(t *testing.T, dir, section string, env map[string]string) (part, error) {
	t.Helper()
	var p part
	err := config.LoadPart("api", section, &p, config.WithWorkingDir(dir), config.WithEnvironment(env))
	return p, err
}

func TestLoadPart_ReadsOnlyItsSection(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": "http:\n  port: 1\n  extra: x\ndatabase:\n  pool: 5\n"})

	p, err := loadPart(t, root, "database", map[string]string{"APP_ENV": "development"})

	if err != nil {
		t.Fatalf("LoadPart() = %v", err)
	}
	if p.Pool != 5 {
		t.Errorf("Pool = %d, want 5", p.Pool)
	}
}

func TestLoadPart_StrictWithinSection_RelativeKeys(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": "database:\n  pool: 5\n  pol: 6\n"})

	_, err := loadPart(t, root, "database", map[string]string{"APP_ENV": "development"})

	if got := fault.CodeOf(err); got != autoenv.ErrUnknownKey {
		t.Fatalf("fault.CodeOf(LoadPart()) = %v, want autoenv.ErrUnknownKey (err %v)", got, err)
	}
	if want := "91506 A document key is not read by any field key=pol"; err.Error() != want {
		t.Errorf("LoadPart().Error() = %q, want %q", err.Error(), want)
	}
}

func TestLoadPart_AbsentOrNullSection(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, giveFile string }{
		{"absent", "http:\n  port: 1\n"},
		{"empty", "database:\n"},
		{"null", "database: ~\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			p, err := loadPart(t, root, "database", map[string]string{"APP_ENV": "development", "DATABASE_POOL": "3"})

			if err != nil {
				t.Fatalf("LoadPart() = %v", err)
			}
			if p.Pool != 3 {
				t.Errorf("Pool = %d, want 3 (the environment)", p.Pool)
			}
		})
	}
}

func TestLoadPart_NotASection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveFile string
		wantRest string
	}{
		{"scalar", "database: sqlite\n", " key=database line=1"},
		{"list", "database:\n  - a\n", " key=database line=2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})
			file := filepath.Join(root, "configs", "api", "dev.yml")

			_, err := loadPart(t, root, "database", map[string]string{"APP_ENV": "development"})

			if !fault.Is(err, config.ErrInvalidFile) {
				t.Fatalf("LoadPart() = %v, want ErrInvalidFile", err)
			}
			if want := invalidFile(file, "not a section", tt.wantRest); err.Error() != want {
				t.Errorf("LoadPart().Error() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestLoadPart_InvalidSection(t *testing.T) {
	t.Parallel()
	tests := []struct{ giveSection string }{{""}, {"database.url"}}
	for _, tt := range tests {
		t.Run(tt.giveSection, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": ""})

			_, err := loadPart(t, root, tt.giveSection, map[string]string{"APP_ENV": "development"})

			if !fault.Is(err, config.ErrInvalidCall) {
				t.Fatalf("LoadPart() = %v, want ErrInvalidCall", err)
			}
			if want := "91101 Invalid service or section name section=" + tt.giveSection; err.Error() != want {
				t.Errorf("LoadPart().Error() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestLoadPart_WholeFileChecked(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": "http:\n  port: [1,\ndatabase:\n  pool: 5\n"})

	file := filepath.Join(root, "configs", "api", "dev.yml")

	_, err := loadPart(t, root, "database", map[string]string{"APP_ENV": "development"})

	if !fault.Is(err, config.ErrInvalidFile) {
		t.Fatalf("LoadPart() = %v, want ErrInvalidFile", err)
	}
	if want := invalidFile(file, "syntax", " line=1"); err.Error() != want {
		t.Errorf("LoadPart().Error() = %q, want %q", err.Error(), want)
	}
}
