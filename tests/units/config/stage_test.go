package config_test

import (
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/config"
	"go.g3deon.com/pkgs/fault"
)

func TestStage_Methods(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                          string
		give                          config.Stage
		wantDev, wantTest, wantProduc bool
	}{
		{"development", config.Development, true, false, false},
		{"test", config.Test, false, true, false},
		{"production", config.Production, false, false, true},
		{"empty", config.Stage(""), false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.IsDevelopment(); got != tt.wantDev {
				t.Errorf("%q.IsDevelopment() = %v, want %v", tt.give, got, tt.wantDev)
			}
			if got := tt.give.IsTest(); got != tt.wantTest {
				t.Errorf("%q.IsTest() = %v, want %v", tt.give, got, tt.wantTest)
			}
			if got := tt.give.IsProduction(); got != tt.wantProduc {
				t.Errorf("%q.IsProduction() = %v, want %v", tt.give, got, tt.wantProduc)
			}
		})
	}
}

func TestStage_Values(t *testing.T) {
	t.Parallel()
	// The strings are what APP_ENV accepts and what a program may log or compare.
	if config.Development != "development" || config.Test != "test" || config.Production != "production" {
		t.Errorf("stages = %q, %q, %q, want development, test, production",
			config.Development, config.Test, config.Production)
	}
}

// stageTarget has a Stage field with no tag at all: Load fills it by its type.
type stageTarget struct {
	Env config.Stage
}

func loadStage(t *testing.T, dir string, env map[string]string) (stageTarget, error) {
	t.Helper()
	var s stageTarget
	err := config.Load("api", &s, config.WithWorkingDir(dir), config.WithEnvironment(env))
	return s, err
}

func TestLoad_Stage_FromEnvironment(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/test.yml": ""})

	s, err := loadStage(t, root, map[string]string{"APP_ENV": "test"})

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.Env != config.Test {
		t.Errorf("Env = %q, want %q", s.Env, config.Test)
	}
}

func TestLoad_Stage_FromDotenv(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "",
		".env":                "APP_ENV=development\n",
	})

	s, err := loadStage(t, root, map[string]string{})

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.Env != config.Development {
		t.Errorf("Env = %q, want %q", s.Env, config.Development)
	}
}

func TestLoad_Stage_Trimmed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveEnv   map[string]string
		giveFiles map[string]string
	}{
		{
			"environment",
			map[string]string{"APP_ENV": " production "},
			map[string]string{"configs/api/prod.yml": ""},
		},
		{
			"dotenv",
			map[string]string{},
			map[string]string{"configs/api/prod.yml": "", ".env": "APP_ENV=\" production \"\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, tt.giveFiles)

			s, err := loadStage(t, root, tt.giveEnv)

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			// The same trimmed text chose prod.yml, so the program must not see the spaces.
			if s.Env != config.Production {
				t.Errorf("Env = %q, want %q", s.Env, config.Production)
			}
		})
	}
}

func TestLoad_Stage_ConfigDir(t *testing.T) {
	t.Parallel()
	// Without CONFIG_DIR the walk would find configs/api and read the .env beside it, which says
	// development; with it, no .env is read, so the stage comes from the environment or not at all.
	root := tree(t, map[string]string{
		"configs/api/dev.yml": "",
		"image/prod.yml":      "",
		".env":                "APP_ENV=development\n",
	})
	dir := filepath.Join(root, "image")

	s, err := loadStage(t, root, map[string]string{"CONFIG_DIR": dir, "APP_ENV": "production"})
	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if s.Env != config.Production {
		t.Errorf("Env = %q, want %q (the environment only)", s.Env, config.Production)
	}

	s, err = loadStage(t, root, map[string]string{"CONFIG_DIR": dir})
	if !fault.Is(err, config.ErrStage) {
		t.Fatalf("Load() without APP_ENV = %v, want ErrStage (the .env must not be read)", err)
	}
	if s.Env != "" {
		t.Errorf("Env = %q after a failed load, want empty", s.Env)
	}
}

type StageBase struct {
	Stage config.Stage
}

type stageHidden struct {
	Stage config.Stage
}

type StagePtrBase struct {
	Stage config.Stage
}

func TestLoad_Stage_EmbeddedPointer(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml": ""})
	var target struct {
		*StagePtrBase // nil: made, as autoenv makes a *struct one of whose fields gets a value
	}

	err := config.Load("api", &target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
		"APP_ENV": "production",
	}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if target.StagePtrBase == nil || target.Stage != config.Production {
		t.Fatalf("embedded pointer = %+v, want Stage %q", target.StagePtrBase, config.Production)
	}
}

func TestLoad_Stage_FieldShapes(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml": ""})
	var target struct {
		StageBase   // embedded: filled, as autoenv fills its fields
		stageHidden // unexported embedded type: its exported field is filled too
		Direct      config.Stage
	}

	err := config.Load("api", &target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
		"APP_ENV": "production",
	}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if target.StageBase.Stage != config.Production || target.stageHidden.Stage != config.Production {
		t.Errorf("embedded = %q, %q, want %q", target.StageBase.Stage, target.stageHidden.Stage, config.Production)
	}
	if target.Direct != config.Production {
		t.Errorf("Direct = %q, want %q", target.Direct, config.Production)
	}
}

type StageTagged struct {
	Stage config.Stage `env:"X"`
}

type StageNode struct {
	Stage config.Stage
	Next  *StageNode
}

type StageLoopA struct {
	*StageLoopB `env:"-"`
	Stage       config.Stage
}

type StageLoopB struct {
	*StageLoopA
}

type StageSelf struct {
	*StageSelf `env:"-"`
	Name       string `yaml:"name"`
}

// A target that embeds a pointer to its own type, with no Stage, loads as before: the walks end.
func TestLoad_Stage_SelfEmbeddingWithoutStage(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml": "name: api\n"})
	var target StageSelf

	err := config.Load("api", &target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
		"APP_ENV": "production",
	}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if target.Name != "api" || target.StageSelf != nil {
		t.Errorf("target = %+v, want Name api and no allocation", target)
	}
}

// The refusal is the program's bug, so it comes first, whatever the deployment holds.
func TestLoad_Stage_RefusedBeforeReading(t *testing.T) {
	t.Parallel()
	var target struct{ Env *config.Stage }

	err := config.Load("api", &target, config.WithWorkingDir(t.TempDir()), config.WithEnvironment(nil))

	if !fault.Is(err, config.ErrInvalidCall) {
		t.Fatalf("Load() = %v, want ErrInvalidCall before ErrNoConfigDir", err)
	}
}

// A "-" only tells autoenv to skip the field, which Load sets anyway, so it is allowed.
func TestLoad_Stage_DashTags(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/test.yml": ""})
	var target struct {
		Env config.Stage `env:"-" yaml:"-"`
	}

	err := config.Load("api", &target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
		"APP_ENV": "test",
	}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if target.Env != config.Test {
		t.Errorf("Env = %q, want %q", target.Env, config.Test)
	}
}

// A Stage field Load would not set, or one a tag could feed, is refused: left empty it reads as
// "not production", and a gate written as !IsProduction() would open (fail closed).
func TestLoad_Stage_Refused(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		target    any
		wantField string
	}{
		{"env tag", &struct {
			Env config.Stage `env:"STAGE_OVERRIDE"`
		}{}, "Env"},
		{"yaml tag", &struct {
			Env config.Stage `yaml:"stage"`
		}{}, "Env"},
		{"default tag", &struct {
			Env config.Stage `default:"development"`
		}{}, "Env"},
		{"unexported", &struct {
			Name string
			env  config.Stage
		}{}, "env"},
		{"pointer", &struct{ Env *config.Stage }{}, "Env"},
		{"slice", &struct{ Envs []config.Stage }{}, "Envs"},
		{"map", &struct{ Envs map[string]config.Stage }{}, "Envs"},
		{"nested section", &struct {
			App struct {
				Stage config.Stage
			} `yaml:"app"`
		}{}, "App.Stage"},
		{"nested pointer section", &struct {
			App *struct{ Stage config.Stage }
		}{}, "App.Stage"},
		{"tag inside embedded", &struct {
			StageTagged
		}{}, "StageTagged.Stage"},
		{"array of sections", &struct {
			Tenants [2]struct{ Stage config.Stage }
		}{}, "Tenants"},
		{"slice of sections", &struct {
			Tenants []struct{ Stage config.Stage }
		}{}, "Tenants"},
		{"map of sections", &struct {
			Tenants map[string]struct{ Stage config.Stage }
		}{}, "Tenants"},
		{"pointer to pointer", &struct{ Env **config.Stage }{}, "Env"},
		{"slice of pointers", &struct{ Envs []*config.Stage }{}, "Envs"},
		{"map key", &struct{ Envs map[config.Stage]string }{}, "Envs"},
		{"channel", &struct{ Envs chan config.Stage }{}, "Envs"},
		{"same type behind a field", &StageNode{}, "Next.Stage"},
		{"embedded cycle with a stage", &StageLoopA{}, "StageLoopB.StageLoopA"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tree(t, map[string]string{"configs/api/prod.yml": ""})

			err := config.Load("api", tt.target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
				"APP_ENV": "production", "STAGE_OVERRIDE": "development", "X": "development",
			}))

			if !fault.Is(err, config.ErrInvalidCall) {
				t.Fatalf("Load() = %v, want ErrInvalidCall", err)
			}
			if !strings.Contains(err.Error(), "field="+tt.wantField+" ") {
				t.Errorf("Load() = %v, want field=%s", err, tt.wantField)
			}
		})
	}
}

func TestLoadPart_Stage_Refused(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml": "database:\n  pool: 5\n"})
	var target struct {
		Env config.Stage `yaml:"stage"`
	}

	err := config.LoadPart("api", "database", &target, config.WithWorkingDir(root),
		config.WithEnvironment(map[string]string{"APP_ENV": "production"}))

	if !fault.Is(err, config.ErrInvalidCall) {
		t.Fatalf("LoadPart() = %v, want ErrInvalidCall", err)
	}
}

func TestLoad_Stage_NoStageField(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/dev.yml": ""})
	var target struct {
		Name string
	}

	// A target without a Stage field is as before.
	err := config.Load("api", &target, config.WithWorkingDir(root), config.WithEnvironment(map[string]string{
		"APP_ENV": "development",
	}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
}

func TestLoadPart_Stage(t *testing.T) {
	t.Parallel()
	root := tree(t, map[string]string{"configs/api/prod.yml": "database:\n  pool: 5\n"})
	var target struct {
		Env  config.Stage
		Pool int `yaml:"pool"`
	}

	err := config.LoadPart("api", "database", &target, config.WithWorkingDir(root),
		config.WithEnvironment(map[string]string{"APP_ENV": "production"}))

	if err != nil {
		t.Fatalf("LoadPart() = %v", err)
	}
	if target.Env != config.Production {
		t.Errorf("Env = %q, want %q", target.Env, config.Production)
	}
	if target.Pool != 5 {
		t.Errorf("Pool = %d, want 5", target.Pool)
	}
}
