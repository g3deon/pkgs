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

type Base struct{ Region string }

func TestNames_EmbeddedAddsNoParent(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Base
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

type base struct{ Region string }

// encoding/json walks the exported fields of an unexported embedded struct as the parent's own.
func TestNames_EmbeddedUnexportedWalkedAsParents(t *testing.T) {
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

// As in encoding/json, an embedded struct that carries a name in its tag is a named field.
func TestNames_EmbeddedWithTagNamesChildren(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget func() (target any, region func() string)
	}{
		{"env tag", func() (any, func() string) {
			var cfg struct {
				Base `env:"DB"`
			}
			return &cfg, func() string { return cfg.Region }
		}},
		{"json tag", func() (any, func() string) {
			var cfg struct {
				Base `json:"db"`
			}
			return &cfg, func() string { return cfg.Region }
		}},
		{"unexported with env tag", func() (any, func() string) {
			var cfg struct {
				base `env:"DB"`
			}
			return &cfg, func() string { return cfg.Region }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			target, region := tt.giveTarget()

			err := autoenv.Load(target, autoenv.WithEnvironment(map[string]string{"DB_REGION": "r", "REGION": "wrong"}))

			if err != nil {
				t.Fatalf("Load() = %v", err)
			}
			if got := region(); got != "r" {
				t.Errorf("Region = %q, want %q (read from DB_REGION)", got, "r")
			}
		})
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
		t.Fatalf("Load() = %v, want ErrUnsupportedType", err)
	}
	const want = "91502 A field's type cannot be loaded field=Next type=autoenv_test.node"
	if err.Error() != want {
		t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
	}
}

type inner struct{ Host string }

// The recursion guard tracks the types being walked, not the types seen: two fields of one struct
// type are not a cycle.
func TestNames_SiblingsOfOneTypeNotRefused(t *testing.T) {
	t.Parallel()
	var cfg struct{ A, B inner }

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"A_HOST": "a", "B_HOST": "b"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A.Host != "a" || cfg.B.Host != "b" {
		t.Errorf("A.Host, B.Host = %q, %q, want %q, %q", cfg.A.Host, cfg.B.Host, "a", "b")
	}
}

type region struct{ Region string }

// A setting has one home: two fields reading one variable would silently share a value, which is
// never what the struct's author meant.
func TestNames_SameVariableRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		wantText   string
	}{
		{
			"embedded and outer field",
			&struct {
				region
				Region string
			}{},
			"91502 A field's type cannot be loaded field=Region variable=REGION",
		},
		{
			"derived and env tag",
			&struct {
				Port  string
				Other string `env:"PORT"`
			}{},
			"91502 A field's type cannot be loaded field=Other variable=PORT",
		},
		{
			"two env tags",
			&struct {
				A string `env:"X"`
				B struct {
					C string `env:"X"`
				}
			}{},
			"91502 A field's type cannot be loaded field=B.C variable=X",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget, autoenv.WithEnvironment(nil))

			if !fault.Is(err, autoenv.ErrUnsupportedType) {
				t.Fatalf("Load() = %v, want ErrUnsupportedType", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}
}

// The same Go name under different parents derives different variables, so it is not a clash.
func TestNames_SameFieldNameInDifferentStructsNotRefused(t *testing.T) {
	t.Parallel()
	var cfg struct {
		DB    struct{ Host string }
		Cache struct{ Host string }
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"DB_HOST": "d", "CACHE_HOST": "c"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.DB.Host != "d" || cfg.Cache.Host != "c" {
		t.Errorf("DB.Host, Cache.Host = %q, %q, want %q, %q", cfg.DB.Host, cfg.Cache.Host, "d", "c")
	}
}

func TestNames_SameKeyRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		wantText   string
	}{
		{
			"two untagged sibling structs", &struct {
				A struct {
					Level string `yaml:"level"`
				}
				B struct {
					Level string `yaml:"level"`
				}
			}{},
			"91502 A field's type cannot be loaded field=B.Level key=level",
		},
		{
			"a leaf, then a section of that key", &struct {
				A string `yaml:"x"`
				B struct {
					C string `yaml:"c"`
				} `yaml:"x"`
			}{},
			"91502 A field's type cannot be loaded field=B.C key=x.c",
		},
		{
			"a section, then a leaf of that key", &struct {
				B struct {
					C string `yaml:"c"`
				} `yaml:"x"`
				A string `yaml:"x"`
			}{},
			"91502 A field's type cannot be loaded field=A key=x",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget,
				autoenv.WithEnvTagsOnly(),
				autoenv.WithEnvironment(nil),
				autoenv.WithDocument(map[string]any{}, "yaml"))

			if !fault.Is(err, autoenv.ErrUnsupportedType) {
				t.Fatalf("Load() = %v, want ErrUnsupportedType", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}
}

func TestNames_SameSectionOfTwoStructsNotRefused(t *testing.T) {
	t.Parallel()
	var cfg struct {
		A struct {
			X string `yaml:"x"`
		} `yaml:"s"`
		B struct {
			Y string `yaml:"y"`
		} `yaml:"s"`
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(nil),
		autoenv.WithDocument(map[string]any{"s": map[string]any{"x": "1", "y": "2"}}, "yaml"),
		autoenv.WithStrictDocument())

	if err != nil || cfg.A.X != "1" || cfg.B.Y != "2" {
		t.Errorf("Load() = %v, X, Y = %q, %q, want nil, 1, 2", err, cfg.A.X, cfg.B.Y)
	}
}
