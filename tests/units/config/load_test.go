package config_test

import (
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/fault"
)

func TestLoad_Layers(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "http:\n  port: 9090\n  origins: [https://a.example, https://b.example]\n" +
			"database:\n  url: postgres://dev\n  pool: 5\n",
		".env": "APP_ENV=development\nDATABASE_POOL=20\nHTTP_PORT=7500\nAPI_TOKEN=t\n",
	})

	s, err := load(t, root, map[string]string{"HTTP_PORT": "7000"})

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.HTTP.Port != 7000 {
		t.Errorf("Port = %d, want 7000 (the environment wins)", s.HTTP.Port)
	}
	if s.Database.Pool != 20 {
		t.Errorf("Pool = %d, want 20 (.env over the file)", s.Database.Pool)
	}
	if s.Database.URL != "postgres://dev" {
		t.Errorf("URL = %q, want postgres://dev (the file)", s.Database.URL)
	}
	if want := []string{"https://a.example", "https://b.example"}; !slices.Equal(s.HTTP.Origins, want) {
		t.Errorf("Origins = %v, want %v", s.HTTP.Origins, want)
	}
	if s.Token != "t" || s.Stage != "development" {
		t.Errorf("Token, Stage = %q, %q, want t, development", s.Token, s.Stage)
	}
}

func TestLoad_EmptyFile_Defaults(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, giveFile string }{
		{"empty", ""},
		{"only a comment", "# only a comment\n"},
		{"document marker", "---\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			s, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if s.HTTP.Port != 8080 || s.Database.Pool != 10 {
				t.Errorf("Load() = port %d pool %d, want the defaults 8080 and 10", s.HTTP.Port, s.Database.Pool)
			}
		})
	}
}

func TestLoad_NilEnvironment_IsEmpty(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/test.yml": "",
		".env":                 "APP_ENV=test\n",
	})

	s, err := load(t, root, nil)

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.Stage != "test" {
		t.Errorf("Stage = %q, want test", s.Stage)
	}
}

func TestLoad_AutoenvFaults_ReturnedAsIs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveFile string
		wantCode fault.Code
		wantText string
	}{
		{"typo in a key", "http:\n  prot: 1\n", autoenv.ErrUnknownKey,
			"91506 A document key is not read by any field key=http.prot"},
		{"secret pasted into the file", "api_token: x\n", autoenv.ErrUnknownKey,
			"91506 A document key is not read by any field key=api_token"},
		{"value of the wrong type", "database:\n  pool: many\n", autoenv.ErrInvalidValue,
			"91504 A setting's value does not parse as its type variable=DATABASE_POOL key=database.pool field=Database.Pool source=document type=int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})

			_, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if got := fault.CodeOf(err); got != tt.wantCode {
				t.Fatalf("fault.CodeOf(Load()) = %v, want %v (err %v)", got, tt.wantCode, err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}
}

func TestLoad_Syntax(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": "http:\n  port: [1,\n"})
	file := filepath.Join(root, "configs", "api", "dev.yml")

	_, err := load(t, root, map[string]string{"APP_ENV": "development"})

	if !fault.Is(err, config.ErrInvalidFile) {
		t.Fatalf("Load() = %v, want ErrInvalidFile", err)
	}
	if want := invalidFile(file, "syntax", " line=2"); err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
}

func TestLoad_NotAMapping(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, giveFile string }{
		{"a list", "- a\n"},
		{"a scalar", "hello\n"},
		{"a list of a tagged scalar", "- !!binary aGk=\n"},
		{"a scalar tagged null", "!!null 5\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/dev.yml": tt.giveFile})
			file := filepath.Join(root, "configs", "api", "dev.yml")

			_, err := load(t, root, map[string]string{"APP_ENV": "development"})

			if !fault.Is(err, config.ErrInvalidFile) {
				t.Fatalf("Load() = %v, want ErrInvalidFile", err)
			}
			if want := invalidFile(file, "not a mapping", " line=1"); err.Error() != want {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
			}
		})
	}
}

func TestLoad_InvalidTarget(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})

	err := config.Load("api", settings{},
		config.WithWorkingDir(root), config.WithEnvironment(map[string]string{"APP_ENV": "development"}))

	if !fault.Is(err, autoenv.ErrInvalidTarget) {
		t.Errorf("Load() = %v, want autoenv.ErrInvalidTarget", err)
	}
}

// Not parallel: it changes the process's working directory and environment.
func TestLoad_ProcessDefaults(t *testing.T) {
	root := tree(t, map[string]string{"configs/api/dev.yml": "", "sub/": ""})
	t.Chdir(filepath.Join(root, "sub"))
	// Empty is unset in both config and autoenv, so the developer's shell cannot change the result.
	for _, name := range []string{"CONFIG_DIR", "CONFIG_KEYS", "DATABASE_URL", "DATABASE_POOL", "WEB_ORIGINS", "API_TOKEN"} {
		t.Setenv(name, "")
	}
	t.Setenv("APP_ENV", "development")
	t.Setenv("HTTP_PORT", "7100")
	var s settings

	err := config.Load("api", &s)

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.HTTP.Port != 7100 {
		t.Errorf("Port = %d, want 7100", s.HTTP.Port)
	}
}

func TestLoad_Concurrent(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})

	var wg sync.WaitGroup
	for i := range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := load(t, root, map[string]string{"APP_ENV": "development", "HTTP_PORT": strconv.Itoa(7000 + i)})
			if err != nil {
				t.Errorf("Load() #%d = %v", i, err)
				return
			}
			if s.HTTP.Port != 7000+i {
				t.Errorf("Load() #%d port = %d, want %d", i, s.HTTP.Port, 7000+i)
			}
		}()
	}
	wg.Wait()
}
