package autoenv_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

type stageConfig struct {
	Stage string `env:"APP_ENV" required:"true" options:"development,production"`
	HTTP  struct {
		Port    int           `env:"HTTP_PORT" yaml:"port" default:"8080"`
		Origins []string      `env:"WEB_ORIGINS" yaml:"origins"`
		Timeout time.Duration `env:"HTTP_TIMEOUT" yaml:"timeout,omitempty" default:"15s"`
		Name    string
	} `yaml:"http"`
	Broker struct {
		Kind string `env:"BROKER" yaml:"kind" default:"memory" options:"memory,rabbitmq"`
		URL  string `env:"BROKER_URL"` // a secret: no yaml tag
	} `yaml:"broker"`
	Log struct {
		Level string `yaml:"level"` // document only under WithEnvTagsOnly
	} // no yaml tag: adds no level, so the key is "level"
}

func stageDocument() map[string]any {
	return map[string]any{
		"http": map[string]any{
			"port":    9090,
			"origins": []any{"https://a.example", "https://b.example"},
		},
		"broker": map[string]any{"kind": "rabbitmq"},
		"level":  "debug",
	}
}

func TestDocument_Layers(t *testing.T) {
	t.Parallel()
	var cfg stageConfig

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "development", "HTTP_TIMEOUT": "2s"}),
		autoenv.WithVariables(map[string]string{"HTTP_PORT": "7070", "BROKER_URL": "amqp://x", "HTTP_TIMEOUT": "9s"}),
		autoenv.WithDocument(stageDocument(), "yaml"),
		autoenv.WithStrictDocument())

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.HTTP.Port != 7070 {
		t.Errorf("Port = %d, want 7070: variables win over the document", cfg.HTTP.Port)
	}
	if cfg.HTTP.Timeout != 2*time.Second {
		t.Errorf("Timeout = %v, want 2s: the environment wins over the variables", cfg.HTTP.Timeout)
	}
	if want := []string{"https://a.example", "https://b.example"}; !slices.Equal(cfg.HTTP.Origins, want) {
		t.Errorf("Origins = %v, want %v", cfg.HTTP.Origins, want)
	}
	if cfg.Broker.Kind != "rabbitmq" || cfg.Broker.URL != "amqp://x" {
		t.Errorf("Broker = %+v, want Kind rabbitmq and URL amqp://x", cfg.Broker)
	}
	if cfg.HTTP.Name != "" {
		t.Errorf("Name = %q, want empty: no env tag and no key", cfg.HTTP.Name)
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("Level = %q, want debug", cfg.Log.Level)
	}
}

func TestDocument_Defaults(t *testing.T) {
	t.Parallel()
	var cfg stageConfig

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "production"}))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.HTTP.Port != 8080 || cfg.HTTP.Timeout != 15*time.Second || cfg.Broker.Kind != "memory" {
		t.Errorf("Port, Timeout, Kind = %d, %v, %q, want 8080, 15s, memory",
			cfg.HTTP.Port, cfg.HTTP.Timeout, cfg.Broker.Kind)
	}
}

func TestDocument_NullEmptyListAndSectionAreUnset(t *testing.T) {
	t.Parallel()
	var cfg stageConfig
	document := map[string]any{
		"http":  map[string]any{"port": nil, "origins": []any{}},
		"level": map[string]any{"x": 1},
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
		autoenv.WithDocument(document, "yaml"))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.HTTP.Port != 8080 {
		t.Errorf("Port = %d, want 8080: a null is unset", cfg.HTTP.Port)
	}
	if cfg.HTTP.Origins != nil {
		t.Errorf("Origins = %v, want nil: an empty list is unset", cfg.HTTP.Origins)
	}
	if cfg.Log.Level != "" {
		t.Errorf("Level = %q, want empty: a map at a field's key is unset", cfg.Log.Level)
	}
}

func TestDocument_JSONNumber_FillsInt(t *testing.T) {
	t.Parallel()
	var document map[string]any
	if err := json.Unmarshal([]byte(`{"http":{"port":1000000}}`), &document); err != nil {
		t.Fatal(err)
	}
	var cfg stageConfig

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
		autoenv.WithDocument(document, "yaml"))

	if err != nil {
		t.Fatalf("Load() = %v: JSON's float64 must not read as 1e+06", err)
	}
	if cfg.HTTP.Port != 1000000 {
		t.Errorf("Port = %d, want 1000000", cfg.HTTP.Port)
	}
}

func TestDocument_ValueText(t *testing.T) {
	t.Parallel()
	var cfg struct {
		S string    `yaml:"s"`
		B bool      `yaml:"b"`
		F float64   `yaml:"f"`
		T time.Time `yaml:"t"`
		L []int     `yaml:"l"`
	}
	document := map[string]any{
		"s": "text",
		"b": true,
		"f": 2.5,
		"t": time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC),
		"l": []any{1, 2.0, "3"},
	}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(nil),
		autoenv.WithDocument(document, "yaml"))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.S != "text" || !cfg.B || cfg.F != 2.5 {
		t.Errorf("S, B, F = %q, %v, %v, want text, true, 2.5", cfg.S, cfg.B, cfg.F)
	}
	if want := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC); !cfg.T.Equal(want) {
		t.Errorf("T = %v, want %v", cfg.T, want)
	}
	if want := []int{1, 2, 3}; !slices.Equal(cfg.L, want) {
		t.Errorf("L = %v, want %v", cfg.L, want)
	}
}

func TestDocument_InvalidValue_NamesKeyAndSource(t *testing.T) {
	t.Parallel()
	var cfg stageConfig
	document := map[string]any{"http": map[string]any{"port": "eighty"}}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
		autoenv.WithDocument(document, "yaml"))

	const want = "91504 A setting's value does not parse as its type variable=HTTP_PORT key=http.port field=HTTP.Port source=document type=int"
	if !fault.Is(err, autoenv.ErrInvalidValue) || err.Error() != want {
		t.Errorf("Load() = %v, want %q", err, want)
	}
}

func TestDocument_OptionsAndRequired_NameKey(t *testing.T) {
	t.Parallel()
	environment := map[string]string{"APP_ENV": "development"}

	t.Run("not an option", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig
		document := map[string]any{"broker": map[string]any{"kind": "kafka"}}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(environment),
			autoenv.WithDocument(document, "yaml"))

		const want = "91505 A setting's value is not one of its options variable=BROKER key=broker.kind field=Broker.Kind source=document options=memory,rabbitmq"
		if !fault.Is(err, autoenv.ErrNotAnOption) || err.Error() != want {
			t.Errorf("Load() = %v, want %q", err, want)
		}
	})
	t.Run("missing key-only field", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			Level string `yaml:"level" required:"true"`
		}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(nil),
			autoenv.WithDocument(map[string]any{}, "yaml"))

		const want = "91503 A required setting is missing key=level field=Level"
		if !fault.Is(err, autoenv.ErrMissing) || err.Error() != want {
			t.Errorf("Load() = %v, want %q", err, want)
		}
	})
}

func TestDocument_KeyOnlyField_TypeChecked(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		wantText   string
	}{
		{
			"map", &struct {
				M map[string]string `yaml:"m"`
			}{},
			"91502 A field's type cannot be loaded field=M type=map[string]string",
		},
		{
			"bytes in a section", &struct {
				S struct {
					B []byte `yaml:"b"`
				} `yaml:"s"`
			}{},
			"91502 A field's type cannot be loaded field=S.B type=[]uint8",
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

func TestDocument_KeyNames(t *testing.T) {
	t.Parallel()

	t.Run("tag options are not part of the key", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			A string `yaml:"a,omitempty"`
		}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(nil),
			autoenv.WithDocument(map[string]any{"a": "x"}, "yaml"))

		if err != nil || cfg.A != "x" {
			t.Errorf("Load() = %v, A = %q, want nil and x", err, cfg.A)
		}
	})
	t.Run("the tag is the one WithDocument names", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			A string `yaml:"y" toml:"t"`
		}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(nil),
			autoenv.WithDocument(map[string]any{"t": "x", "y": "no"}, "toml"))

		if err != nil || cfg.A != "x" {
			t.Errorf("Load() = %v, A = %q, want nil and x", err, cfg.A)
		}
	})
	t.Run("a dash is no key, and keeps a struct's fields keyless", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name         string
			giveDocument map[string]any
		}{
			{"the dash itself", map[string]any{"-": "x"}},
			{"the struct's field", map[string]any{"b": "y"}},
			{"the struct's own name", map[string]any{"s": map[string]any{"b": "y"}}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var cfg struct {
					A string `yaml:"-"`
					S struct {
						B string `yaml:"b"`
					} `yaml:"-"`
				}

				err := autoenv.Load(&cfg,
					autoenv.WithEnvTagsOnly(),
					autoenv.WithEnvironment(nil),
					autoenv.WithDocument(tt.giveDocument, "yaml"),
					autoenv.WithStrictDocument())

				if !fault.Is(err, autoenv.ErrUnknownKey) {
					t.Fatalf("Load() = %v, want ErrUnknownKey", err)
				}
				if cfg.A != "" || cfg.S.B != "" {
					t.Errorf("A, S.B = %q, %q, want both empty", cfg.A, cfg.S.B)
				}
			})
		}
	})
	t.Run("a dash and a comma is the key dash", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			K string `yaml:"-,"`
		}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(nil),
			autoenv.WithDocument(map[string]any{"-": "x"}, "yaml"),
			autoenv.WithStrictDocument())

		if err != nil || cfg.K != "x" {
			t.Errorf("Load() = %v, K = %q, want nil and x", err, cfg.K)
		}
	})
	t.Run("a variable-derived field also reads its key", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			MaxRetries int `yaml:"max_retries"`
		}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvironment(nil),
			autoenv.WithDocument(map[string]any{"max_retries": 3}, "yaml"))

		if err != nil || cfg.MaxRetries != 3 {
			t.Errorf("Load() = %v, MaxRetries = %d, want nil and 3", err, cfg.MaxRetries)
		}
	})
}

func TestDocument_StrictRefusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		giveDocument map[string]any
		wantText     string
	}{
		{
			"typo in a section", map[string]any{"http": map[string]any{"prot": 1}},
			"91506 A document key is not read by any field key=http.prot",
		},
		{
			"a secret in the document", map[string]any{"broker": map[string]any{"url": "amqp://x"}},
			"91506 A document key is not read by any field key=broker.url",
		},
		{
			"sorted, the first is reported", map[string]any{"zeta": 1, "alpha": 2},
			"91506 A document key is not read by any field key=alpha",
		},
		{
			"a scalar where a section is read", map[string]any{"http": 8080},
			"91506 A document key is not read by any field key=http",
		},
		{
			"a list where a section is read", map[string]any{"broker": []any{"x"}},
			"91506 A document key is not read by any field key=broker",
		},
		{
			"a map under a leaf", map[string]any{"http": map[string]any{"port": map[string]any{"timeout": "5s", "a": 1}}},
			"91506 A document key is not read by any field key=http.port.a",
		},
		{
			"a map[any]any under a leaf", map[string]any{"http": map[string]any{"port": map[any]any{"timeout": "5s"}}},
			"91506 A document key is not read by any field key=http.port.timeout",
		},
		{
			"a map[any]any section with a typo", map[string]any{"http": map[any]any{"prot": 1}},
			"91506 A document key is not read by any field key=http.prot",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var cfg stageConfig

			err := autoenv.Load(&cfg,
				autoenv.WithEnvTagsOnly(),
				autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
				autoenv.WithDocument(tt.giveDocument, "yaml"),
				autoenv.WithStrictDocument())

			if !fault.Is(err, autoenv.ErrUnknownKey) {
				t.Fatalf("Load() = %v, want ErrUnknownKey", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}

	t.Run("not strict", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
			autoenv.WithDocument(map[string]any{"http": map[string]any{"prot": 1}}, "yaml"))

		if err != nil {
			t.Errorf("Load() = %v, want nil: unknown keys are refused only when strict", err)
		}
	})
	t.Run("null section is fine", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
			autoenv.WithDocument(map[string]any{"http": nil}, "yaml"),
			autoenv.WithStrictDocument())

		if err != nil {
			t.Errorf("Load() = %v, want nil", err)
		}
	})
	t.Run("strict without a document", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
			autoenv.WithStrictDocument())

		if err != nil {
			t.Errorf("Load() = %v, want nil", err)
		}
	})
}

// The value failures come first, then the document's keys: an unknown key is the last thing Load
// looks at.
func TestDocument_StrictComesAfterValues(t *testing.T) {
	t.Parallel()
	var cfg stageConfig

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(nil),
		autoenv.WithDocument(map[string]any{"zzz": 1}, "yaml"),
		autoenv.WithStrictDocument())

	if !fault.Is(err, autoenv.ErrMissing) {
		t.Errorf("Load() = %v, want ErrMissing for APP_ENV before the unknown key", err)
	}
}

func TestDocument_List_RefusedWhenItWouldCorrupt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		giveValue any
	}{
		{"an item with a comma", []any{"https://a/x?q=1,2"}},
		{"items that are maps", []any{map[string]any{"u": "a"}, map[string]any{"u": "b"}}},
		{"a null item", []any{nil, "a"}},
		{"an item that is a list", []any{[]any{"a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var cfg stageConfig
			document := map[string]any{"http": map[string]any{"origins": tt.giveValue}}

			err := autoenv.Load(&cfg,
				autoenv.WithEnvTagsOnly(),
				autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
				autoenv.WithDocument(document, "yaml"))

			const want = "91504 A setting's value does not parse as its type variable=WEB_ORIGINS key=http.origins field=HTTP.Origins source=document type=[]string"
			if !fault.Is(err, autoenv.ErrInvalidValue) || err.Error() != want {
				t.Errorf("Load() = %v, want %q", err, want)
			}
		})
	}
}

func TestDocument_ListForANonSlice_Refused(t *testing.T) {
	t.Parallel()
	var cfg stageConfig
	document := map[string]any{"broker": map[string]any{"kind": []any{"memory", "rabbitmq"}}}

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "development"}),
		autoenv.WithDocument(document, "yaml"))

	const want = "91504 A setting's value does not parse as its type variable=BROKER key=broker.kind field=Broker.Kind source=document type=string"
	if !fault.Is(err, autoenv.ErrInvalidValue) || err.Error() != want {
		t.Errorf("Load() = %v, want %q", err, want)
	}
}

// go.yaml.in/yaml/v3 gives map[string]any for a mapping, and map[any]any when one has a key that
// is not a string; some other decoders give map[any]any for every mapping.
func TestDocument_MapWithAnyKeys(t *testing.T) {
	t.Parallel()
	environment := map[string]string{"APP_ENV": "development"}

	t.Run("a section with string keys is read and checked", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig
		document := map[string]any{"http": map[any]any{"port": 9090}}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(environment),
			autoenv.WithDocument(document, "yaml"),
			autoenv.WithStrictDocument())

		if err != nil || cfg.HTTP.Port != 9090 {
			t.Errorf("Load() = %v, Port = %d, want nil and 9090", err, cfg.HTTP.Port)
		}
	})
	t.Run("a leaf holding one is unset", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig
		document := map[string]any{"http": map[string]any{"port": map[any]any{"x": 1}}}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(environment),
			autoenv.WithDocument(document, "yaml"))

		if err != nil || cfg.HTTP.Port != 8080 {
			t.Errorf("Load() = %v, Port = %d, want nil and 8080", err, cfg.HTTP.Port)
		}
	})
	t.Run("a section with a non-string key is refused", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig
		document := map[string]any{"http": map[any]any{"port": 9090, 7: "x"}}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(environment),
			autoenv.WithDocument(document, "yaml"),
			autoenv.WithStrictDocument())

		const want = "91504 A setting's value does not parse as its type key=http.7 source=document"
		if !fault.Is(err, autoenv.ErrInvalidValue) || err.Error() != want {
			t.Errorf("Load() = %v, want %q", err, want)
		}
	})
	t.Run("an earlier key in sorted order is reported first", func(t *testing.T) {
		t.Parallel()
		var cfg stageConfig
		document := map[string]any{"http": map[any]any{"prot": 1, true: "x"}}

		err := autoenv.Load(&cfg,
			autoenv.WithEnvTagsOnly(),
			autoenv.WithEnvironment(environment),
			autoenv.WithDocument(document, "yaml"),
			autoenv.WithStrictDocument())

		const want = "91506 A document key is not read by any field key=http.prot"
		if !fault.Is(err, autoenv.ErrUnknownKey) || err.Error() != want {
			t.Errorf("Load() = %v, want %q", err, want)
		}
	})
}

func TestDocument_Time_KeepsFractionalSeconds(t *testing.T) {
	t.Parallel()
	var cfg struct {
		T time.Time `yaml:"t"`
	}
	want := time.Date(2026, 10, 28, 12, 0, 0, 123456789, time.UTC)

	err := autoenv.Load(&cfg,
		autoenv.WithEnvTagsOnly(),
		autoenv.WithEnvironment(nil),
		autoenv.WithDocument(map[string]any{"t": want}, "yaml"))

	if err != nil || !cfg.T.Equal(want) {
		t.Errorf("Load() = %v, T = %v, want nil and %v", err, cfg.T, want)
	}
}
