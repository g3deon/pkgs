package autoenv_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

// level is a file-level type so the failure's type text is stable: autoenv_test.level.
type level struct{ name string }

func (l *level) UnmarshalText(b []byte) error {
	switch string(b) {
	case "low", "high":
		l.name = string(b)
		return nil
	}
	return errors.New("not a level")
}

func TestLoad_Types(t *testing.T) {
	t.Parallel()
	var cfg struct {
		S   string
		B   bool
		I   int
		I8  int8
		U   uint16
		F   float64
		F32 float32
		D   time.Duration
		T   time.Time
		L   level
		SL  []string
		IL  []int
		DL  []time.Duration
		P   *int
		PL  *[]string
		LL  []level
	}
	env := map[string]string{
		"S": "x", "B": "true", "I": "-42", "I8": "127", "U": "65535", "F": "3.5", "F32": "1.25",
		"D": "1h30m", "T": "2026-10-28T12:00:00Z", "L": "high", "SL": "a, b ,c", "IL": "1,2,3",
		"DL": "500ms, 2s", "P": "7", "PL": "x,y", "LL": "low,high",
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(env))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.S != "x" || !cfg.B || cfg.I != -42 || cfg.I8 != 127 || cfg.U != 65535 || cfg.F != 3.5 || cfg.F32 != 1.25 {
		t.Errorf("scalars = %q %v %d %d %d %v %v", cfg.S, cfg.B, cfg.I, cfg.I8, cfg.U, cfg.F, cfg.F32)
	}
	if cfg.D != 90*time.Minute {
		t.Errorf("D = %v, want 1h30m", cfg.D)
	}
	if want := time.Date(2026, 10, 28, 12, 0, 0, 0, time.UTC); !cfg.T.Equal(want) {
		t.Errorf("T = %v, want %v", cfg.T, want)
	}
	if cfg.L.name != "high" {
		t.Errorf("L = %+v, want high", cfg.L)
	}
	if got := strings.Join(cfg.SL, "|"); got != "a|b|c" {
		t.Errorf("SL = %q, want a|b|c", cfg.SL)
	}
	if len(cfg.IL) != 3 || cfg.IL[0] != 1 || cfg.IL[1] != 2 || cfg.IL[2] != 3 {
		t.Errorf("IL = %v, want [1 2 3]", cfg.IL)
	}
	if len(cfg.DL) != 2 || cfg.DL[0] != 500*time.Millisecond || cfg.DL[1] != 2*time.Second {
		t.Errorf("DL = %v, want [500ms 2s]", cfg.DL)
	}
	if cfg.P == nil || *cfg.P != 7 {
		t.Errorf("P = %v, want pointer to 7", cfg.P)
	}
	if cfg.PL == nil || strings.Join(*cfg.PL, "|") != "x|y" {
		t.Errorf("PL = %v, want pointer to [x y]", cfg.PL)
	}
	if len(cfg.LL) != 2 || cfg.LL[0].name != "low" || cfg.LL[1].name != "high" {
		t.Errorf("LL = %+v, want [low high]", cfg.LL)
	}
}

func TestLoad_PointerWithoutValue_StaysNil(t *testing.T) {
	t.Parallel()
	var cfg struct{ P *int }

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.P != nil {
		t.Errorf("P = %v, want nil: no value was given", *cfg.P)
	}
}

// A default allocates a nested pointer like any other value; the nested walk test covers the
// environment.
func TestLoad_NestedPointer_AllocatedByDefault(t *testing.T) {
	t.Parallel()
	var cfg struct {
		A *inner
		B *struct {
			Host string `default:"h"`
		}
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.A != nil {
		t.Errorf("A = %+v, want nil", cfg.A)
	}
	if cfg.B == nil || cfg.B.Host != "h" {
		t.Errorf("B = %+v, want Host %q", cfg.B, "h")
	}
}

func TestLoad_InvalidValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		giveEnv  map[string]string
		wantText string
	}{
		{
			"int", map[string]string{"HTTP_PORT": "eighty"},
			"91504 A setting's value does not parse as its type variable=HTTP_PORT field=HTTP.Port source=environment type=int",
		},
		{
			"duration", map[string]string{"HTTP_TIMEOUT": "soon"},
			"91504 A setting's value does not parse as its type variable=HTTP_TIMEOUT field=HTTP.Timeout source=environment type=time.Duration",
		},
		{
			"text unmarshaler", map[string]string{"LEVEL": "mid"},
			"91504 A setting's value does not parse as its type variable=LEVEL field=Level source=environment type=autoenv_test.level",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var cfg struct {
				HTTP struct {
					Port    int `env:"HTTP_PORT" yaml:"port"`
					Timeout time.Duration
				}
				Level level `env:"LEVEL"`
			}

			err := autoenv.Load(&cfg, autoenv.WithEnvironment(tt.giveEnv))

			if !fault.Is(err, autoenv.ErrInvalidValue) {
				t.Fatalf("Load() = %v, want ErrInvalidValue", err)
			}
			if err.Error() != tt.wantText {
				t.Errorf("Load().Error() = %q, want %q", err.Error(), tt.wantText)
			}
		})
	}
}

func TestLoad_InvalidValue_NamesTheLayer(t *testing.T) {
	t.Parallel()
	var cfg struct{ N int }

	err := autoenv.Load(&cfg,
		autoenv.WithEnvironment(nil),
		autoenv.WithVariables(map[string]string{"N": "many"}))

	const want = "91504 A setting's value does not parse as its type variable=N field=N source=variables type=int"
	if !fault.Is(err, autoenv.ErrInvalidValue) || err.Error() != want {
		t.Errorf("Load() = %v, want %q", err, want)
	}
}

func TestLoad_InvalidDefault_SourceDefault(t *testing.T) {
	t.Parallel()
	var cfg struct {
		N int `env:"N" default:"many"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	if !fault.Is(err, autoenv.ErrInvalidValue) {
		t.Fatalf("Load() = %v, want ErrInvalidValue", err)
	}
	if !strings.HasSuffix(err.Error(), "variable=N field=N source=default type=int") {
		t.Errorf("Load().Error() = %q, want it to end with the default's source", err.Error())
	}
}

func TestLoad_OutOfRange_Refused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		giveValue  string
	}{
		{"int8 over", &struct{ V int8 }{}, "300"},
		{"int8 under", &struct{ V int8 }{}, "-129"},
		{"uint negative", &struct{ V uint }{}, "-1"},
		{"uint8 over", &struct{ V uint8 }{}, "256"},
		{"float32 over", &struct{ V float32 }{}, "1e39"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget, autoenv.WithEnvironment(map[string]string{"V": tt.giveValue}))

			if !fault.Is(err, autoenv.ErrInvalidValue) {
				t.Errorf("Load() = %v, want ErrInvalidValue", err)
			}
		})
	}
}

func TestLoad_Malformed_Refused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		giveValue  string
	}{
		{"int hex", &struct{ V int }{}, "0x10"},
		{"bool word", &struct{ V bool }{}, "maybe"},
		{"slice item", &struct{ V []int }{}, "1,x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget, autoenv.WithEnvironment(map[string]string{"V": tt.giveValue}))

			if !fault.Is(err, autoenv.ErrInvalidValue) {
				t.Errorf("Load() = %v, want ErrInvalidValue", err)
			}
		})
	}
}

// An error is logged and a value may be a secret: neither the error's text nor its log line may
// hold the value, which a parser's own error would quote.
func TestLoad_InvalidValue_ErrorNeverHoldsValue(t *testing.T) {
	t.Parallel()
	var cfg struct {
		Pool int `env:"DATABASE_POOL"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"DATABASE_POOL": "s3cr3t"}))

	if err == nil {
		t.Fatal("Load() = nil, want an error")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Errorf("Error() = %q, holds the value", err.Error())
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Error("x", "error", err)
	if strings.Contains(buf.String(), "s3cr3t") {
		t.Errorf("log line = %s, holds the value", buf.String())
	}
}

func TestLoad_UnsupportedType_RefusedWithoutValue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveTarget any
		wantText   string
	}{
		{"map", &struct{ M map[string]string }{}, "91502 A field's type cannot be loaded field=M type=map[string]string"},
		{"array", &struct{ A [2]int }{}, "91502 A field's type cannot be loaded field=A type=[2]int"},
		{
			"channel in a nested struct", &struct{ X struct{ C chan int } }{},
			"91502 A field's type cannot be loaded field=X.C type=chan int",
		},
		{"slice of slices", &struct{ SS [][]string }{}, "91502 A field's type cannot be loaded field=SS type=[][]string"},
		{
			"slice of pointers to slices", &struct{ SP []*[]string }{},
			"91502 A field's type cannot be loaded field=SP type=[]*[]string",
		},
		{"slice of pointers", &struct{ SP []*int }{}, "91502 A field's type cannot be loaded field=SP type=[]*int"},
		{"pointer to pointer", &struct{ PP **int }{}, "91502 A field's type cannot be loaded field=PP type=**int"},
		{"bytes", &struct{ B []byte }{}, "91502 A field's type cannot be loaded field=B type=[]uint8"},
		{"pointer to bytes", &struct{ B *[]byte }{}, "91502 A field's type cannot be loaded field=B type=*[]uint8"},
		{"interface", &struct{ I any }{}, "91502 A field's type cannot be loaded field=I type=interface {}"},
		{"slice of structs", &struct{ S []inner }{}, "91502 A field's type cannot be loaded field=S type=[]autoenv_test.inner"},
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

func TestLoad_UnsupportedType_LeftOutFieldNotChecked(t *testing.T) {
	t.Parallel()
	var cfg struct {
		M map[string]string `env:"-"`
		J map[string]string `json:"-"`
	}

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

	if err != nil {
		t.Errorf("Load() = %v, want nil: a left-out field is not checked", err)
	}
}

// Without a variable or a document key a field is not a setting, so its type is nobody's concern.
func TestLoad_UnsupportedType_FieldWithoutVariableNotChecked(t *testing.T) {
	t.Parallel()
	var cfg struct{ M map[string]string }

	err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil), autoenv.WithEnvTagsOnly())

	if err != nil {
		t.Errorf("Load() = %v, want nil", err)
	}
}

// A tag that needs a source on a field that has none is a forgotten env tag, which would otherwise
// load "" and no error.
func TestLoad_UnsupportedType_TagsWithoutSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveTarget  any
		giveOptions []autoenv.Option
		wantText    string
	}{
		{"required, env tag forgotten", &struct {
			APIKey string `required:"true"`
		}{}, []autoenv.Option{autoenv.WithEnvTagsOnly()}, "91502 A field's type cannot be loaded field=APIKey type=string"},
		{"default, env tag forgotten", &struct {
			Port int `default:"8080"`
		}{}, []autoenv.Option{autoenv.WithEnvTagsOnly()}, "91502 A field's type cannot be loaded field=Port type=int"},
		{"options, env tag forgotten", &struct {
			Mode string `options:"a,b"`
		}{}, []autoenv.Option{autoenv.WithEnvTagsOnly()}, "91502 A field's type cannot be loaded field=Mode type=string"},
		{"nested field", &struct {
			DB struct {
				Host string `required:"true"`
			}
		}{}, []autoenv.Option{autoenv.WithEnvTagsOnly()}, "91502 A field's type cannot be loaded field=DB.Host type=string"},
		{"a walked struct with a variable", &struct {
			URL *url.URL `env:"DATABASE_URL" required:"true"`
		}{}, nil, "91502 A field's type cannot be loaded field=URL type=*url.URL"},
		{"a walked struct with an env tag only", &struct {
			URL url.URL `env:"DATABASE_URL" required:"true"`
		}{}, []autoenv.Option{autoenv.WithEnvTagsOnly()}, "91502 A field's type cannot be loaded field=URL type=url.URL"},
		{"a nested struct with a default", &struct {
			DB struct{ Host string } `default:"x"`
		}{}, nil, "91502 A field's type cannot be loaded field=DB type=struct { Host string }"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := autoenv.Load(tt.giveTarget, append([]autoenv.Option{autoenv.WithEnvironment(nil)}, tt.giveOptions...)...)

			if !fault.Is(err, autoenv.ErrUnsupportedType) || err.Error() != tt.wantText {
				t.Errorf("Load() = %v, want ErrUnsupportedType %q", err, tt.wantText)
			}
		})
	}
}

func TestLoad_Required(t *testing.T) {
	t.Parallel()
	type target struct {
		DB struct {
			URL string `env:"DATABASE_URL" required:"true"`
		}
	}

	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

		if !fault.Is(err, autoenv.ErrMissing) {
			t.Fatalf("Load() = %v, want ErrMissing", err)
		}
		const want = "91503 A required setting is missing variable=DATABASE_URL field=DB.URL"
		if err.Error() != want {
			t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
		}
	})
	t.Run("empty is unset", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"DATABASE_URL": ""}))

		if !fault.Is(err, autoenv.ErrMissing) {
			t.Errorf("Load() = %v, want ErrMissing", err)
		}
	})
	t.Run("given", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"DATABASE_URL": "u"}))

		if err != nil || cfg.DB.URL != "u" {
			t.Errorf("Load() = %v, URL = %q, want nil and %q", err, cfg.DB.URL, "u")
		}
	})
	t.Run("default satisfies it", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			P string `env:"P" required:"true" default:"d"`
		}

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

		if err != nil || cfg.P != "d" {
			t.Errorf("Load() = %v, P = %q, want nil and %q", err, cfg.P, "d")
		}
	})
}

func TestLoad_Options(t *testing.T) {
	t.Parallel()
	type target struct {
		Stage string   `env:"APP_ENV" options:"development,test,production"`
		Kinds []string `env:"KINDS" options:"a,b"`
	}

	t.Run("scalar refused", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"APP_ENV": "staging"}))

		if !fault.Is(err, autoenv.ErrNotAnOption) {
			t.Fatalf("Load() = %v, want ErrNotAnOption", err)
		}
		const want = "91505 A setting's value is not one of its options variable=APP_ENV field=Stage source=environment options=development,test,production"
		if err.Error() != want {
			t.Errorf("Load().Error() = %q, want %q", err.Error(), want)
		}
	})
	t.Run("each slice item checked after trimming", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"APP_ENV": "test", "KINDS": "a, b"}))

		if err != nil {
			t.Errorf("Load() = %v, want nil", err)
		}
	})
	t.Run("tag items are trimmed like values", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			K string   `env:"K" options:"a, b"`
			L []string `env:"L" options:"a, b"`
		}

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"K": "b", "L": "a,b"}))

		if err != nil || cfg.K != "b" {
			t.Errorf("Load() = %v, K = %q, want nil and %q", err, cfg.K, "b")
		}
	})
	t.Run("one slice item outside", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"APP_ENV": "test", "KINDS": "a,c"}))

		if !fault.Is(err, autoenv.ErrNotAnOption) {
			t.Errorf("Load() = %v, want ErrNotAnOption", err)
		}
	})
	t.Run("default is checked too", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			K string `env:"K" default:"x" options:"a,b"`
		}

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

		if !fault.Is(err, autoenv.ErrNotAnOption) {
			t.Fatalf("Load() = %v, want ErrNotAnOption", err)
		}
		if !strings.Contains(err.Error(), "source=default") {
			t.Errorf("Load().Error() = %q, want source=default", err.Error())
		}
	})
	t.Run("unset is not checked", func(t *testing.T) {
		t.Parallel()
		var cfg target

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(nil))

		if err != nil {
			t.Errorf("Load() = %v, want nil: nothing was given", err)
		}
	})
}

func TestLoad_FirstFailureInFieldOrder(t *testing.T) {
	t.Parallel()

	t.Run("types before values", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			A int            `env:"A"`
			B string         `env:"B" required:"true"`
			M map[string]int `env:"M"`
		}

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"A": "x"}))

		if !fault.Is(err, autoenv.ErrUnsupportedType) {
			t.Errorf("Load() = %v, want ErrUnsupportedType", err)
		}
	})
	t.Run("values in field order", func(t *testing.T) {
		t.Parallel()
		var cfg struct {
			A int    `env:"A"`
			B string `env:"B" required:"true"`
		}

		err := autoenv.Load(&cfg, autoenv.WithEnvironment(map[string]string{"A": "x"}))

		if !fault.Is(err, autoenv.ErrInvalidValue) {
			t.Errorf("Load() = %v, want ErrInvalidValue for A", err)
		}
	})
}
