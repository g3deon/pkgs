package autoenv_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

func TestNames_DerivedSnakeCase(t *testing.T) {
	t.Parallel()

	tests := []struct{ giveTag, wantVariable string }{
		{"simpleCamelCase", "SIMPLE_CAMEL_CASE"},
		{"SimpleCamelCase", "SIMPLE_CAMEL_CASE"},
		{"HTML", "HTML"},
		{"aTest", "A_TEST"},
		{"HTTPServer", "HTTP_SERVER"},
		{"getXMLParser", "GET_XML_PARSER"},
		{"XMLHttpRequest", "XML_HTTP_REQUEST"},
		{"version2", "VERSION2"},
		{"test123Case", "TEST123_CASE"},
		{"IPv4Config", "IPV4_CONFIG"},
		{"already_snake", "ALREADY_SNAKE"},
		{"endsWithX", "ENDS_WITH_X"},
		{"databaseUrl", "DATABASE_URL"},
		{"DATABASE_URL", "DATABASE_URL"},
		{"http.port", "HTTP_PORT"},
		{"log-level", "LOG_LEVEL"},
		{"APIKey", "API_KEY"},
		{"userID", "USER_ID"},
		{"OAuth2Token", "O_AUTH2_TOKEN"},
		{"maxRetries,omitempty", "MAX_RETRIES"},
	}
	for _, tt := range tests {
		t.Run(tt.giveTag, func(t *testing.T) {
			t.Parallel()
			typ := reflect.StructOf([]reflect.StructField{{
				Name: "V",
				Type: reflect.TypeFor[string](),
				Tag:  reflect.StructTag(`json:"` + tt.giveTag + `"`),
			}})
			target := reflect.New(typ)

			err := autoenv.Load(target.Interface(), autoenv.WithEnvironment(map[string]string{tt.wantVariable: "x"}))

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got := target.Elem().Field(0).String(); got != "x" {
				t.Errorf("json:%q read %q, want it read from %s", tt.giveTag, got, tt.wantVariable)
			}
		})
	}
}

func TestNames_FieldNameWithoutTags(t *testing.T) {
	t.Parallel()
	var cfg struct{ MaxRetries string }

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"MAX_RETRIES": "3"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.MaxRetries != "3" {
		t.Errorf("MaxRetries = %q, want %q", cfg.MaxRetries, "3")
	}
}

func TestNames_EnvTagExactWhereverNested(t *testing.T) {
	t.Parallel()
	var cfg struct {
		HTTP struct {
			Port string `env:"HTTP_PORT"`
		}
	}

	err := autoenv.Load(&cfg,
		autoenv.WithPrefix("APP"),
		autoenv.WithEnvironment(map[string]string{
			"HTTP_PORT":          "1",
			"APP_HTTP_HTTP_PORT": "2",
			"HTTP_HTTP_PORT":     "3",
		}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.HTTP.Port != "1" {
		t.Errorf("Port = %q, want %q", cfg.HTTP.Port, "1")
	}
}

func TestNames_NestedAndPrefixed(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Database struct {
			Host string
			Pool struct {
				MaxSize string `json:"maxSize"`
			}
		}
	}

	err := autoenv.Load(&cfg,
		autoenv.WithPrefix("app"),
		autoenv.WithEnvironment(map[string]string{
			"APP_DATABASE_HOST":          "h",
			"APP_DATABASE_POOL_MAX_SIZE": "9",
		}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Database.Host != "h" || cfg.Database.Pool.MaxSize != "9" {
		t.Errorf("Host, MaxSize = %q, %q, want %q, %q", cfg.Database.Host, cfg.Database.Pool.MaxSize, "h", "9")
	}
}

func TestNames_ParentEnvTagNamesChildren(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Database struct{ Host string } `env:"DB"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"DB_HOST": "h"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Database.Host != "h" {
		t.Errorf("Host = %q, want %q", cfg.Database.Host, "h")
	}
}

type base struct{ Region string }

func TestNames_EmbeddedAddsNoParent(t *testing.T) {
	t.Parallel()
	var cfg struct {
		base
		Name string
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"REGION": "r", "NAME": "n"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Region != "r" || cfg.Name != "n" {
		t.Errorf("Region, Name = %q, %q, want %q, %q", cfg.Region, cfg.Name, "r", "n")
	}
}

func TestNames_DashAndUnexportedLeftOut(t *testing.T) {
	t.Parallel()
	var cfg struct {
		A string `env:"-"`
		B string `json:"-"`
		c string
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"A": "x", "-": "x", "B": "x", "C": "x"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != "" || cfg.B != "" || cfg.c != "" {
		t.Errorf("A, B, c = %q, %q, %q, want all empty", cfg.A, cfg.B, cfg.c)
	}
}

func TestNames_EnvTagsOnly(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Port string `env:"PORT"`
		Host string
		DB   struct {
			URL string `env:"DATABASE_URL"`
		}
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"PORT": "1", "HOST": "h", "DATABASE_URL": "u"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Port != "1" || cfg.Host != "" || cfg.DB.URL != "u" {
		t.Errorf("Port, Host, DB.URL = %q, %q, %q, want %q, %q, %q", cfg.Port, cfg.Host, cfg.DB.URL, "1", "", "u")
	}
}

// A *struct field is allocated only when one of its fields gets a value; the walk must not panic
// on the nil pointer either way.
func TestNames_NestedPointerWalked(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Cache *struct{ Host string }
		Queue *struct{ Host string }
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"CACHE_HOST": "c"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Cache == nil || cfg.Cache.Host != "c" {
		t.Errorf("Cache = %+v, want Host %q", cfg.Cache, "c")
	}
	if cfg.Queue != nil {
		t.Errorf("Queue = %+v, want nil: nothing inside it was given", cfg.Queue)
	}
}

type node struct {
	Name string
	Next *node
}

// A struct that contains itself has no finite set of variables; it must be refused, not recursed.
func TestNames_RecursiveTypeRefused(t *testing.T) {
	t.Parallel()
	var cfg node

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{}))

	if !fault.Is(err, autoenv.ErrUnsupportedType) {
		t.Errorf("Load() = %v, want ErrUnsupportedType", err)
	}
}
