package autoenv_test

import (
	"strconv"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

type config struct{ Name string }

func TestLoad_InvalidTarget(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		wantText   string
	}{
		{"nil", nil, "91501 The target is not a pointer to a struct type=<nil>"},
		{"by value", config{}, "91501 The target is not a pointer to a struct type=autoenv_test.config"},
		{"pointer to string", new(string), "91501 The target is not a pointer to a struct type=*string"},
		{"nil pointer", (*config)(nil), "91501 The target is not a pointer to a struct type=*autoenv_test.config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget, autoenv.WithEnvironment(nil))

			if !fault.Is(err, autoenv.ErrInvalidTarget) {
				t.Fatalf("Load() = %v, want ErrInvalidTarget", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}
}

func TestLoad_LayerOrder(t *testing.T) {
	t.Parallel()
	var cfg struct {
		A string `default:"d"`
		B string `default:"d"`
		C string `default:"d"`
		D string `default:"d"`
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvironment(map[string]string{"A": "env"}),
		autoenv.WithVariables(map[string]string{"A": "v1", "B": "v1", "C": "v1"}),
		autoenv.WithVariables(map[string]string{"B": "v2"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != "env" || cfg.B != "v2" || cfg.C != "v1" || cfg.D != "d" {
		t.Errorf("A, B, C, D = %q, %q, %q, %q, want env, v2, v1, d", cfg.A, cfg.B, cfg.C, cfg.D)
	}
}

func TestLoad_EmptyValueIsUnset(t *testing.T) {
	t.Parallel()
	var cfg struct {
		A string `default:"d"`
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvironment(map[string]string{"A": ""}),
		autoenv.WithVariables(map[string]string{"A": "v"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != "v" {
		t.Errorf("A = %q, want %q: an empty environment value is unset", cfg.A, "v")
	}
}

func TestLoad_UnsetKeepsPreviousValue(t *testing.T) {
	t.Parallel()
	cfg := struct{ A string }{A: "before"}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != "before" {
		t.Errorf("A = %q, want %q", cfg.A, "before")
	}
}

func TestLoad_WithEnvironment_ProcessIgnored(t *testing.T) {
	t.Setenv("AUTOENV_TEST_A", "process")
	var cfg struct {
		A string `env:"AUTOENV_TEST_A"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != "" {
		t.Errorf("A = %q, want empty: WithEnvironment replaces the process's", cfg.A)
	}
}

func TestLoad_NoEnvironmentOption_ReadsProcess(t *testing.T) {
	t.Setenv("AUTOENV_TEST_B", "process")
	var cfg struct {
		B string `env:"AUTOENV_TEST_B"`
	}

	err := autoenv.Load(&cfg)

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.B != "process" {
		t.Errorf("B = %q, want %q", cfg.B, "process")
	}
}

func TestLoad_Concurrent_NoRace(t *testing.T) {
	t.Parallel()

	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var cfg struct{ A string }
			want := strconv.Itoa(i)

			err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"A": want}))

			if err != nil || cfg.A != want {
				t.Errorf("Load() = %v, A = %q, want %q", err, cfg.A, want)
			}
		}()
	}
	wg.Wait()
}
