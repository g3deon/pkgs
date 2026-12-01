package autoenv_test

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.g3deon.com/pkgs/autoenv"
)

// settings is a program's configuration as the packages here usually see it: scalars of each kind, a
// duration, a list, a text-unmarshaled type, a pointer, a required setting, one with options and a
// nested struct. The yaml tags name the keys of the document the layered benchmark reads.
type settings struct {
	Name    string        `env:"APP_NAME" yaml:"name" required:"true"`
	Port    int           `env:"APP_PORT" yaml:"port" default:"8080"`
	Debug   bool          `env:"APP_DEBUG" yaml:"debug"`
	Ratio   float64       `env:"APP_RATIO" yaml:"ratio"`
	Timeout time.Duration `env:"APP_TIMEOUT" yaml:"timeout" default:"5s"`
	Origins []string      `env:"APP_ORIGINS" yaml:"origins"`
	Level   string        `env:"APP_LEVEL" yaml:"level" options:"debug,info,warn"`
	Addr    netip.Addr    `env:"APP_ADDR" yaml:"addr"`
	Retries *int          `env:"APP_RETRIES" yaml:"retries"`

	Database struct {
		Host string `env:"DB_HOST" yaml:"host"`
		Port int    `env:"DB_PORT" yaml:"port" default:"5432"`
		Pool int    `env:"DB_POOL" yaml:"pool" default:"10"`
	} `yaml:"database"`
}

// full gives a value to every field, so a load that reads from the environment parses all of them.
var full = map[string]string{
	"APP_NAME":    "orders",
	"APP_PORT":    "9090",
	"APP_DEBUG":   "true",
	"APP_RATIO":   "0.75",
	"APP_TIMEOUT": "30s",
	"APP_ORIGINS": "https://app.example,https://admin.example",
	"APP_LEVEL":   "info",
	"APP_ADDR":    "10.0.0.7",
	"APP_RETRIES": "3",
	"DB_HOST":     "db.internal",
	"DB_PORT":     "5432",
	"DB_POOL":     "20",
}

const dotenv = `# the program's variables
export APP_NAME=orders
APP_PORT=9090
APP_DEBUG=true
APP_RATIO = 0.75
APP_TIMEOUT='30s' # half a minute
APP_ORIGINS="https://app.example,https://admin.example"
APP_LEVEL=info
APP_ADDR=10.0.0.7
APP_RETRIES=3

DB_HOST=db.internal
DB_PORT=5432
DB_POOL=20
`

// The results go to these, so the compiler cannot drop the work that makes them.
var (
	sinkSettings settings
	sinkVars     map[string]string
)

func BenchmarkLoad_Environment(b *testing.B) {
	for name, value := range full {
		b.Setenv(name, value)
	}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := autoenv.Load(&cfg); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Database.Pool != 20 {
		b.Fatalf("Database.Pool = %d, want 20", sinkSettings.Database.Pool)
	}
}

func BenchmarkLoad_Map(b *testing.B) {
	opts := []autoenv.Option{autoenv.WithEnvironment(full)}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := autoenv.Load(&cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Database.Pool != 20 {
		b.Fatalf("Database.Pool = %d, want 20", sinkSettings.Database.Pool)
	}
}

// BenchmarkLoad_Defaults has one setting, the required one: the rest come from the default tags or
// stay empty.
func BenchmarkLoad_Defaults(b *testing.B) {
	opts := []autoenv.Option{autoenv.WithEnvironment(map[string]string{"APP_NAME": "orders"})}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := autoenv.Load(&cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Port != 8080 {
		b.Fatalf("Port = %d, want 8080", sinkSettings.Port)
	}
}

// BenchmarkLoad_Layers is the order config uses: some settings in the environment, some in a .env
// file's variables, some in a decoded stage document (read strictly) and the rest from defaults.
func BenchmarkLoad_Layers(b *testing.B) {
	document := map[string]any{
		"name":    "orders",
		"port":    9090,
		"debug":   true,
		"ratio":   0.75,
		"timeout": "30s",
		"origins": []any{"https://app.example", "https://admin.example"},
		"retries": 3,
		"database": map[string]any{
			"host": "db.internal",
			"pool": 20,
		},
	}
	opts := []autoenv.Option{
		autoenv.WithEnvironment(map[string]string{"APP_LEVEL": "info", "DB_HOST": "db.internal"}),
		autoenv.WithVariables(map[string]string{"APP_ADDR": "10.0.0.7", "DB_POOL": "20"}),
		autoenv.WithDocument(document, "yaml"),
		autoenv.WithStrictDocument(),
	}
	b.ReportAllocs()

	for b.Loop() {
		var cfg settings
		if err := autoenv.Load(&cfg, opts...); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Name != "orders" || sinkSettings.Database.Pool != 20 {
		b.Fatalf("Load() = %+v, want the name and the pool from the lower layers", sinkSettings)
	}
}

func writeDotenv(b *testing.B) string {
	b.Helper()
	path := filepath.Join(b.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(dotenv), 0o600); err != nil {
		b.Fatal(err)
	}
	return path
}

func BenchmarkReadFile(b *testing.B) {
	path := writeDotenv(b)
	b.ReportAllocs()

	for b.Loop() {
		vars, err := autoenv.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		sinkVars = vars
	}
	if len(sinkVars) != 12 {
		b.Fatalf("ReadFile() has %d variables, want 12", len(sinkVars))
	}
}

// BenchmarkLoad_DotEnv is the startup of a program with a .env file: read it, then load from it.
func BenchmarkLoad_DotEnv(b *testing.B) {
	path := writeDotenv(b)
	empty := autoenv.WithEnvironment(map[string]string{})
	b.ReportAllocs()

	for b.Loop() {
		vars, err := autoenv.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		var cfg settings
		if err := autoenv.Load(&cfg, empty, autoenv.WithVariables(vars)); err != nil {
			b.Fatal(err)
		}
		sinkSettings = cfg
	}
	if sinkSettings.Database.Pool != 20 {
		b.Fatalf("Database.Pool = %d, want 20", sinkSettings.Database.Pool)
	}
}
