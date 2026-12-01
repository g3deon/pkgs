package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/fault"
)

func TestLoad_InvalidService(t *testing.T) {
	t.Parallel()

	tests := []struct{ giveService string }{{""}, {"../api"}, {"a/b"}, {"API"}, {"-x"}, {"."}}
	for _, tt := range tests {
		t.Run(tt.giveService, func(t *testing.T) {
			t.Parallel()
			var s settings

			err := config.Load(tt.giveService, &s, config.WithEnvironment(nil), config.WithWorkingDir(t.TempDir()))

			if !fault.Is(err, config.ErrInvalidCall) {
				t.Fatalf("Load() = %v, want ErrInvalidCall", err)
			}
			want := "91101 Invalid call to config service=" + tt.giveService
			if err.Error() != want {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestLoad_FindsRootUpward(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml":  "http:\n  port: 9090\n",
		".env":                 "APP_ENV=development\nAPI_TOKEN=t\n",
		"deployables/api/cmd/": "",
	})

	s, err := load(t, root+"/deployables/api/cmd", map[string]string{})

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.HTTP.Port != 9090 || s.Stage != "development" || s.Token != "t" {
		t.Errorf("Load() = port %d stage %q token %q, want 9090 development t", s.HTTP.Port, s.Stage, s.Token)
	}
}

func TestLoad_NoConfigDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	_, err := load(t, dir, map[string]string{"APP_ENV": "development"})

	if !fault.Is(err, config.ErrNoConfigDir) {
		t.Fatalf("Load() = %v, want ErrNoConfigDir", err)
	}
	want := "91103 No configuration directory for the service service=api from=" + dir
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
}

func TestLoad_ConfigDir_OverridesAndSkipsDotenv(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "http:\n  port: 1\n",
		".env":                "API_TOKEN=t\n",
		"etc/atta/dev.yml":    "http:\n  port: 2\n",
	})
	tests := []struct {
		name      string
		giveDir   string
		wantPort  int
		wantToken string
	}{
		{"absolute", root + "/etc/atta", 2, ""},
		{"relative to the working directory", "etc/atta", 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, err := load(t, root, map[string]string{"APP_ENV": "development", "CONFIG_DIR": tt.giveDir})

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if s.HTTP.Port != tt.wantPort || s.Token != tt.wantToken {
				t.Errorf("Load() = port %d token %q, want %d %q", s.HTTP.Port, s.Token, tt.wantPort, tt.wantToken)
			}
		})
	}
}

// Not parallel: it changes the process's working directory and makes it unresolvable.
// Two ways together, since neither works everywhere: removing the directory fails getcwd on Linux
// even for root, but macOS still names a removed directory; taking every permission away fails
// os.Getwd's stat of "." on both, but not for root.
func TestLoad_WorkingDir_ResolvedOnlyWhenNeeded(t *testing.T) {
	root := tree(t, map[string]string{"etc/atta/dev.yml": "http:\n  port: 2\n"})
	gone := t.TempDir()
	t.Chdir(gone)
	if err := os.Chmod(gone, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	if wd, err := os.Getwd(); err == nil {
		t.Fatalf("os.Getwd() = %q after its directory lost every permission and was removed, want an error", wd)
	}
	tests := []struct {
		name         string
		giveConfig   string
		giveWorkDir  string
		wantFrom     string
		wantResolves bool
	}{
		{"absolute CONFIG_DIR needs none", root + "/etc/atta", "", "", true},
		{"relative CONFIG_DIR needs it", "etc/atta", "", "", false},
		{"no CONFIG_DIR needs it", "", "", "", false},
		{"a relative working directory is named", "", "rel", " from=rel", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var s settings
			opts := []config.Option{config.WithEnvironment(map[string]string{"APP_ENV": "development", "CONFIG_DIR": tt.giveConfig})}
			if tt.giveWorkDir != "" {
				opts = append(opts, config.WithWorkingDir(tt.giveWorkDir))
			}

			err := config.Load("api", &s, opts...)

			if tt.wantResolves {
				if err != nil || s.HTTP.Port != 2 {
					t.Fatalf("Load() = port %d, %v, want port 2 and no error", s.HTTP.Port, err)
				}
				return
			}
			if !fault.Is(err, config.ErrNoConfigDir) {
				t.Fatalf("Load() = %v, want ErrNoConfigDir", err)
			}
			want := "91103 No configuration directory for the service service=api" + tt.wantFrom
			if !strings.HasPrefix(err.Error(), want+": ") {
				t.Errorf("Load().Error() = %q, want prefix %q", err.Error(), want+": ")
			}
		})
	}
}

func TestLoad_Stage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveEnv    map[string]string
		giveDotenv string
		wantPort   int
	}{
		{"production", map[string]string{"APP_ENV": "production"}, "", 3},
		{"trimmed", map[string]string{"APP_ENV": " test "}, "", 2},
		{"from .env", map[string]string{}, "APP_ENV=development\n", 1},
		{"environment wins", map[string]string{"APP_ENV": "test"}, "APP_ENV=production\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{
				"configs/api/dev.yml":  "http:\n  port: 1\n",
				"configs/api/test.yml": "http:\n  port: 2\n",
				"configs/api/prod.yml": "http:\n  port: 3\n",
				".env":                 tt.giveDotenv,
			})

			s, err := load(t, root, tt.giveEnv)

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if s.HTTP.Port != tt.wantPort {
				t.Errorf("Load() port = %d, want %d", s.HTTP.Port, tt.wantPort)
			}
		})
	}
}

func TestLoad_StageInvalid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		giveEnv map[string]string
	}{
		{"unset", map[string]string{}},
		{"empty", map[string]string{"APP_ENV": ""}},
		{"unknown", map[string]string{"APP_ENV": "staging"}},
		{"case matters", map[string]string{"APP_ENV": "Production"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": ""})

			_, err := load(t, root, tt.giveEnv)

			if !fault.Is(err, config.ErrStage) {
				t.Fatalf("Load() = %v, want ErrStage", err)
			}
			want := "91102 APP_ENV does not name a stage variable=APP_ENV options=development,test,production"
			if err.Error() != want {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
			}
			if strings.Contains(err.Error(), "staging") || strings.Contains(err.Error(), "Production") {
				t.Errorf("Load().Error() = %q holds the value of APP_ENV", err.Error())
			}
		})
	}
}

func TestLoad_StageFileMissing(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})

	_, err := load(t, root, map[string]string{"APP_ENV": "production"})

	if !fault.Is(err, config.ErrMissingFile) {
		t.Fatalf("Load() = %v, want ErrMissingFile", err)
	}
	want := "91104 The stage's settings file is missing path=" + filepath.Join(root, "configs", "api", "prod.yml")
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
}

func TestLoad_StageFileUnreadable(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml/": ""})
	file := filepath.Join(root, "configs", "api", "prod.yml")

	_, err := load(t, root, map[string]string{"APP_ENV": "production"})

	if !fault.Is(err, config.ErrUnreadableFile) {
		t.Fatalf("Load() = %v, want ErrUnreadableFile", err)
	}
	if want := "91105 Cannot read the stage's settings file path=" + file + ": "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("Load().Error() = %q, want prefix %q", err.Error(), want)
	}
}

func TestLoad_DotenvFault_ReturnedAsIs(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "",
		".env":                "APP_ENV=development\nnot a line\n",
	})

	_, err := load(t, root, map[string]string{})

	if got := fault.CodeOf(err); got != autoenv.ErrInvalidFile {
		t.Errorf("fault.CodeOf(Load()) = %v, want autoenv.ErrInvalidFile (err %v)", got, err)
	}
	if strings.Contains(err.Error(), "not a line") {
		t.Errorf("Load().Error() = %q holds the refused line", err.Error())
	}
}

func TestLoad_ConfigDirInDotenv_IsIgnored(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "http:\n  port: 1\n",
		"etc/atta/dev.yml":    "http:\n  port: 2\n",
		".env":                "APP_ENV=development\nCONFIG_DIR=etc/atta\n",
	})

	s, err := load(t, root, map[string]string{})

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.HTTP.Port != 1 {
		t.Errorf("Port = %d, want 1: CONFIG_DIR in .env must not move the stage files", s.HTTP.Port)
	}
}
