package autoenv_test

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

// Blind tests: written from the package's public documentation only. Every
// Load gets WithEnvironment, so the developer's environment never leaks in.

// blindLevel implements encoding.TextUnmarshaler on its pointer, as the header
// allows for a field's type.
type blindLevel int

func (l *blindLevel) UnmarshalText(b []byte) error {
	switch string(b) {
	case "low":
		*l = 1
	case "high":
		*l = 2
	default:
		return errors.New("not a level")
	}
	return nil
}

// blindEcho is a TextUnmarshaler whose own error quotes its input, as many
// parsers do; autoenv must still never put the value in its fault.
type blindEcho string

func (e *blindEcho) UnmarshalText(b []byte) error {
	if string(b) == "ok" {
		*e = "ok"
		return nil
	}
	return fmt.Errorf("cannot parse %q", b)
}

func blindLoad(target any, env map[string]string, opts ...autoenv.Option) error {
	return autoenv.Load(target, append([]autoenv.Option{autoenv.WithEnvironment(env)}, opts...)...)
}

func blindWantCode(t *testing.T, err error, want fault.Code) {
	t.Helper()
	if !fault.Is(err, want) || fault.CodeOf(err) != want {
		t.Fatalf("err = %v (code %v), want code %v", err, fault.CodeOf(err), want)
	}
}

// "For each field the first non-empty value wins" across environment,
// variables (a later map winning), document and default. A wrong order would
// let a file silently override what the platform injected.
func TestBlindLayerPrecedence(t *testing.T) {
	type cfg struct {
		Port string `yaml:"port" default:"1"`
	}
	tests := []struct {
		name    string
		giveEnv map[string]string
		giveV1  map[string]string
		giveV2  map[string]string
		giveDoc map[string]any
		want    string
	}{
		{name: "default only", want: "1"},
		{name: "document over default", giveDoc: map[string]any{"port": "2"}, want: "2"},
		{name: "variables over document", giveV1: map[string]string{"PORT": "3"}, giveDoc: map[string]any{"port": "2"}, want: "3"},
		{name: "later variables win", giveV1: map[string]string{"PORT": "3"}, giveV2: map[string]string{"PORT": "4"}, want: "4"},
		{name: "earlier variables used when later lacks it", giveV1: map[string]string{"PORT": "3"}, giveV2: map[string]string{"OTHER": "4"}, want: "3"},
		{name: "environment over all", giveEnv: map[string]string{"PORT": "5"}, giveV1: map[string]string{"PORT": "3"}, giveV2: map[string]string{"PORT": "4"}, giveDoc: map[string]any{"port": "2"}, want: "5"},
		{name: "empty environment is unset", giveEnv: map[string]string{"PORT": ""}, giveV1: map[string]string{"PORT": "3"}, want: "3"},
		{name: "empty later variable is unset", giveV1: map[string]string{"PORT": "3"}, giveV2: map[string]string{"PORT": ""}, want: "3"},
		{name: "empty variables fall to document", giveV1: map[string]string{"PORT": ""}, giveDoc: map[string]any{"port": "2"}, want: "2"},
		{name: "empty document is unset", giveDoc: map[string]any{"port": ""}, want: "1"},
		{name: "null document is unset", giveDoc: map[string]any{"port": nil}, want: "1"},
		{name: "empty list document is unset", giveDoc: map[string]any{"port": []any{}}, want: "1"},
		{name: "map document is unset", giveDoc: map[string]any{"port": map[string]any{"x": "y"}}, want: "1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			opts := []autoenv.Option{}
			if tt.giveV1 != nil {
				opts = append(opts, autoenv.WithVariables(tt.giveV1))
			}
			if tt.giveV2 != nil {
				opts = append(opts, autoenv.WithVariables(tt.giveV2))
			}
			if tt.giveDoc != nil {
				opts = append(opts, autoenv.WithDocument(tt.giveDoc, "yaml"))
			}
			if err := blindLoad(&c, tt.giveEnv, opts...); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.Port != tt.want {
				t.Fatalf("Port = %q, want %q", c.Port, tt.want)
			}
		})
	}
}

// "a field no layer gives keeps the value it had": a caller pre-fills defaults
// in code, and Load must not zero them.
func TestBlindUnsetFieldsKeepTheirValue(t *testing.T) {
	type cfg struct {
		Name    string
		Count   int
		On      bool
		Ptr     *int
		List    []string
		Timeout time.Duration
	}
	seven := 7
	c := cfg{Name: "kept", Count: 3, On: true, Ptr: &seven, List: []string{"a"}, Timeout: time.Second}
	want := c
	if err := blindLoad(&c, map[string]string{"NAME": "", "OTHER": "x"}); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v, want %+v", c, want)
	}
	if c.Ptr != &seven {
		t.Fatal("an unset pointer field was replaced")
	}

	var nilPtr struct{ Ptr *int }
	if err := blindLoad(&nilPtr, nil); err != nil {
		t.Fatal(err)
	}
	if nilPtr.Ptr != nil {
		t.Fatalf("unset nil pointer became %v", *nilPtr.Ptr)
	}
}

// Naming: an env tag is the whole name and never gets the prefix; otherwise the
// name comes from json or the Go name in SNAKE_CASE, joined to parents and to the
// prefix. A wrong name means a setting the operator gave is silently ignored.
func TestBlindVariableNames(t *testing.T) {
	type cfg struct {
		Port       string
		HTTPServer string
		MaxConns   int    `json:"max_conns"`
		Explicit   string `env:"WHOLE_NAME"`
		Database   struct {
			Host  string `env:"DB_HOST"`
			Name  string
			Inner struct {
				Deep string
			}
		}
	}
	env := map[string]string{
		"APP_PORT":                "8080",
		"APP_HTTP_SERVER":         "srv",
		"APP_MAX_CONNS":           "9",
		"WHOLE_NAME":              "whole",
		"APP_WHOLE_NAME":          "wrong",
		"DB_HOST":                 "db",
		"APP_DB_HOST":             "wrong",
		"APP_DATABASE_NAME":       "name",
		"APP_DATABASE_INNER_DEEP": "deep",
		// Unprefixed derived names must not be read when a prefix is set.
		"PORT": "wrong",
	}
	var c cfg
	if err := blindLoad(&c, env, autoenv.WithPrefix("app")); err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := []string{c.Port, c.HTTPServer, fmt.Sprint(c.MaxConns), c.Explicit, c.Database.Host, c.Database.Name, c.Database.Inner.Deep}
	want := []string{"8080", "srv", "9", "whole", "db", "name", "deep"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}

	t.Run("no prefix", func(t *testing.T) {
		var c cfg
		err := blindLoad(&c, map[string]string{"PORT": "1", "HTTP_SERVER": "s", "DATABASE_NAME": "n", "DB_HOST": "h"})
		if err != nil {
			t.Fatal(err)
		}
		if c.Port != "1" || c.HTTPServer != "s" || c.Database.Name != "n" || c.Database.Host != "h" {
			t.Fatalf("got %+v", c)
		}
	})
}

// "WithEnvTagsOnly names variables by env tags alone: a field without one has no
// variable." The document and default layers still apply to it.
func TestBlindEnvTagsOnly(t *testing.T) {
	type cfg struct {
		Tagged   string `env:"TAGGED"`
		Untagged string `yaml:"untagged" default:"def"`
		FromDoc  string `yaml:"fromDoc"`
	}
	var c cfg
	env := map[string]string{"TAGGED": "t", "UNTAGGED": "wrong", "FROM_DOC": "wrong"}
	vars := map[string]string{"UNTAGGED": "wrong"}
	doc := map[string]any{"fromDoc": "doc"}
	if err := blindLoad(&c, env, autoenv.WithEnvTagsOnly(), autoenv.WithVariables(vars), autoenv.WithDocument(doc, "yaml")); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Tagged != "t" || c.Untagged != "def" || c.FromDoc != "doc" {
		t.Fatalf("got %+v", c)
	}

	// "any other type on a field that has a variable or a key ... is refused":
	// with env tags only and no document, an untagged field has neither.
	t.Run("unsupported field with neither variable nor key", func(t *testing.T) {
		var c struct {
			Tagged string `env:"TAGGED"`
			Skip   chan int
		}
		if err := blindLoad(&c, map[string]string{"TAGGED": "x"}, autoenv.WithEnvTagsOnly()); err != nil {
			t.Fatalf("Load = %v, want nil", err)
		}
		if c.Tagged != "x" {
			t.Fatalf("Tagged = %q", c.Tagged)
		}
	})
}

// "WithEnvironment replaces the process environment ... A nil map is an empty
// environment, not the process's." Without it, the process's is read.
func TestBlindEnvironmentSource(t *testing.T) {
	t.Setenv("BLIND_AUTOENV_PROBE", "process")
	type cfg struct {
		Probe string `env:"BLIND_AUTOENV_PROBE" default:"def"`
	}

	var fromNil cfg
	if err := autoenv.Load(&fromNil, autoenv.WithEnvironment(nil)); err != nil {
		t.Fatal(err)
	}
	if fromNil.Probe != "def" {
		t.Fatalf("WithEnvironment(nil) read the process environment: %q", fromNil.Probe)
	}

	var fromMap cfg
	if err := autoenv.Load(&fromMap, autoenv.WithEnvironment(map[string]string{"BLIND_AUTOENV_PROBE": "map"})); err != nil {
		t.Fatal(err)
	}
	if fromMap.Probe != "map" {
		t.Fatalf("got %q, want map", fromMap.Probe)
	}

	var fromProcess cfg
	if err := autoenv.Load(&fromProcess); err != nil {
		t.Fatal(err)
	}
	if fromProcess.Probe != "process" {
		t.Fatalf("Load without WithEnvironment = %q, want the process's", fromProcess.Probe)
	}

	// The process environment is the top layer, above the variables.
	var top cfg
	if err := autoenv.Load(&top, autoenv.WithVariables(map[string]string{"BLIND_AUTOENV_PROBE": "vars"})); err != nil {
		t.Fatal(err)
	}
	if top.Probe != "process" {
		t.Fatalf("got %q, want the process's above the variables", top.Probe)
	}
}

// Every supported type parses, from text and through a pointer; a value that
// does not parse is 91504. A lax parser would start a program on a wrong setting.
func TestBlindTypes(t *testing.T) {
	type cfg struct {
		S   string          `env:"S"`
		B   bool            `env:"B"`
		I   int             `env:"I"`
		I8  int8            `env:"I8"`
		I64 int64           `env:"I64"`
		U   uint            `env:"U"`
		U8  uint8           `env:"U8"`
		F   float64         `env:"F"`
		F32 float32         `env:"F32"`
		D   time.Duration   `env:"D"`
		L   blindLevel      `env:"L"`
		SS  []string        `env:"SS"`
		SI  []int           `env:"SI"`
		SD  []time.Duration `env:"SD"`
		SL  []blindLevel    `env:"SL"`
		PI  *int            `env:"PI"`
		PS  *string         `env:"PS"`
		PD  *time.Duration  `env:"PD"`
	}
	env := map[string]string{
		"S": "text", "B": "true", "I": "-42", "I8": "-128", "I64": "9223372036854775807",
		"U": "42", "U8": "255", "F": "1.5", "F32": "-2.25", "D": "1m30s", "L": "high",
		"SS": "a,b,c", "SI": "1,-2,3", "SD": "1s,2m", "SL": "low,high",
		"PI": "7", "PS": "p", "PD": "3s",
	}
	var c cfg
	if err := blindLoad(&c, env); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.S != "text" || !c.B || c.I != -42 || c.I8 != -128 || c.I64 != 9223372036854775807 ||
		c.U != 42 || c.U8 != 255 || c.F != 1.5 || c.F32 != -2.25 || c.D != 90*time.Second || c.L != 2 {
		t.Fatalf("scalars: %+v", c)
	}
	if !reflect.DeepEqual(c.SS, []string{"a", "b", "c"}) || !reflect.DeepEqual(c.SI, []int{1, -2, 3}) ||
		!reflect.DeepEqual(c.SD, []time.Duration{time.Second, 2 * time.Minute}) || !reflect.DeepEqual(c.SL, []blindLevel{1, 2}) {
		t.Fatalf("slices: %+v", c)
	}
	if c.PI == nil || *c.PI != 7 || c.PS == nil || *c.PS != "p" || c.PD == nil || *c.PD != 3*time.Second {
		t.Fatalf("pointers: %+v", c)
	}

	tests := []struct {
		name    string
		giveVar string
		giveVal string
	}{
		{"bool word", "B", "maybe"},
		{"int text", "I", "forty"},
		{"int float", "I", "1.5"},
		{"int8 overflow", "I8", "128"},
		{"int8 underflow", "I8", "-129"},
		{"int64 overflow", "I64", "9223372036854775808"},
		{"uint negative", "U", "-1"},
		{"uint8 overflow", "U8", "256"},
		{"float text", "F", "x1"},
		{"duration no unit", "D", "90"},
		{"duration text", "D", "soon"},
		{"text unmarshaler refuses", "L", "medium"},
		{"slice item bad", "SI", "1,x,3"},
		{"slice unmarshaler item bad", "SL", "low,medium"},
		{"pointer bad", "PI", "seven"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			err := blindLoad(&c, map[string]string{tt.giveVar: tt.giveVal})
			blindWantCode(t, err, autoenv.ErrInvalidValue)
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Fatalf("kind = %v, want InvalidArgument", fault.CodeOf(err).Kind())
			}
		})
	}
}

// "a type whose pointer implements encoding.TextUnmarshaler" counts even when
// the type is itself a struct (time.Time, netip.Addr): a loader that walks into
// structs before asking for the unmarshaler would never reach it.
func TestBlindTextUnmarshalerStructs(t *testing.T) {
	type cfg struct {
		At    time.Time    `env:"AT" yaml:"at"`
		PAt   *time.Time   `env:"P_AT"`
		Ats   []time.Time  `env:"ATS"`
		Addr  netip.Addr   `env:"ADDR" yaml:"addr"`
		Addrs []netip.Addr `env:"ADDRS"`
		Echo  blindEcho    `env:"ECHO"`
	}
	t1 := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	t2 := time.Date(2027, 6, 7, 8, 9, 10, 0, time.UTC)

	t.Run("environment", func(t *testing.T) {
		var c cfg
		env := map[string]string{
			"AT": t1.Format(time.RFC3339), "P_AT": t2.Format(time.RFC3339),
			"ATS":  t1.Format(time.RFC3339) + "," + t2.Format(time.RFC3339),
			"ADDR": "10.0.0.1", "ADDRS": "10.0.0.2,::1", "ECHO": "ok",
		}
		if err := blindLoad(&c, env); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !c.At.Equal(t1) || c.PAt == nil || !c.PAt.Equal(t2) || len(c.Ats) != 2 || !c.Ats[0].Equal(t1) || !c.Ats[1].Equal(t2) {
			t.Fatalf("times: %+v", c)
		}
		if c.Addr != netip.MustParseAddr("10.0.0.1") || !reflect.DeepEqual(c.Addrs, []netip.Addr{netip.MustParseAddr("10.0.0.2"), netip.MustParseAddr("::1")}) {
			t.Fatalf("addrs: %+v", c)
		}
		if c.Echo != "ok" {
			t.Fatalf("Echo = %q", c.Echo)
		}
	})

	t.Run("document", func(t *testing.T) {
		var c cfg
		doc := map[string]any{"at": t1.Format(time.RFC3339), "addr": "192.168.1.1"}
		if err := blindLoad(&c, nil, autoenv.WithDocument(doc, "yaml"), autoenv.WithStrictDocument()); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !c.At.Equal(t1) || c.Addr != netip.MustParseAddr("192.168.1.1") {
			t.Fatalf("got %+v", c)
		}
	})

	t.Run("unset keeps the value", func(t *testing.T) {
		c := cfg{At: t1}
		if err := blindLoad(&c, nil); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !c.At.Equal(t1) || c.PAt != nil {
			t.Fatalf("got %+v", c)
		}
	})

	tests := []struct {
		name    string
		giveVar string
		giveVal string
	}{
		{"time", "AT", "yesterday"},
		{"time pointer", "P_AT", "2026-13-01"},
		{"time item", "ATS", t1.Format(time.RFC3339) + ",later"},
		{"addr", "ADDR", "300.1.1.1"},
		{"addr item", "ADDRS", "::1,host"},
	}
	for _, tt := range tests {
		t.Run("invalid/"+tt.name, func(t *testing.T) {
			var c cfg
			blindWantCode(t, blindLoad(&c, map[string]string{tt.giveVar: tt.giveVal}), autoenv.ErrInvalidValue)
		})
	}
}

// "any other type on a field that has a variable or a key, a []byte included, is
// refused by every Load" as 91502, Internal: a program bug found even when no
// value is given, not only on the day an operator sets it.
func TestBlindUnsupportedTypes(t *testing.T) {
	tests := []struct {
		name       string
		giveTarget any
	}{
		{name: "bytes", giveTarget: &struct{ Data []byte }{}},
		{name: "map", giveTarget: &struct{ M map[string]string }{}},
		{name: "chan", giveTarget: &struct{ C chan int }{}},
		{name: "func", giveTarget: &struct{ F func() }{}},
		{name: "complex", giveTarget: &struct{ X complex128 }{}},
		{name: "slice of slices", giveTarget: &struct{ X [][]string }{}},
		{name: "array", giveTarget: &struct{ X [2]int }{}},
		{name: "env tagged map", giveTarget: &struct {
			M map[string]int `env:"M"`
		}{}},
		{name: "nested", giveTarget: &struct {
			Inner struct{ Data []byte }
		}{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := blindLoad(tt.giveTarget, nil)
			blindWantCode(t, err, autoenv.ErrUnsupportedType)
			if fault.CodeOf(err).Kind() != fault.Internal {
				t.Fatalf("kind = %v, want Internal", fault.CodeOf(err).Kind())
			}
		})
	}

	// ERRORS.md: 91502 also covers "two fields on one variable" and "two on one key":
	// one setting cannot feed two fields by accident.
	t.Run("two fields on one variable", func(t *testing.T) {
		var c struct {
			A string `env:"SAME"`
			B string `env:"SAME"`
		}
		blindWantCode(t, blindLoad(&c, nil), autoenv.ErrUnsupportedType)
	})
	t.Run("two fields on one key", func(t *testing.T) {
		var c struct {
			A string `env:"A" yaml:"same"`
			B string `env:"B" yaml:"same"`
		}
		err := blindLoad(&c, nil, autoenv.WithDocument(map[string]any{}, "yaml"))
		blindWantCode(t, err, autoenv.ErrUnsupportedType)
	})
}

// A target that is not a non-nil pointer to a struct is 91501, Internal.
func TestBlindInvalidTarget(t *testing.T) {
	n := 1
	var nilStruct *struct{ A string }
	tests := []struct {
		name string
		give any
	}{
		{name: "nil", give: nil},
		{name: "struct value", give: struct{ A string }{}},
		{name: "pointer to int", give: &n},
		{name: "nil pointer to struct", give: nilStruct},
		{name: "map", give: map[string]string{}},
		{name: "pointer to pointer", give: &nilStruct},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := blindLoad(tt.give, nil)
			blindWantCode(t, err, autoenv.ErrInvalidTarget)
			if fault.CodeOf(err).Kind() != fault.Internal {
				t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
			}
		})
	}
}

// required:"true" refuses a missing value (91503), and an empty value counts as
// unset in every layer, so "" never satisfies a required setting.
func TestBlindRequired(t *testing.T) {
	type cfg struct {
		Key string `env:"KEY" yaml:"key" required:"true"`
	}
	tests := []struct {
		name    string
		giveEnv map[string]string
		giveVar map[string]string
		giveDoc map[string]any
		wantErr bool
	}{
		{name: "nothing", wantErr: true},
		{name: "empty env", giveEnv: map[string]string{"KEY": ""}, wantErr: true},
		{name: "empty variables", giveVar: map[string]string{"KEY": ""}, wantErr: true},
		{name: "null document", giveDoc: map[string]any{"key": nil}, wantErr: true},
		{name: "empty document", giveDoc: map[string]any{"key": ""}, wantErr: true},
		{name: "from env", giveEnv: map[string]string{"KEY": "x"}},
		{name: "from variables", giveVar: map[string]string{"KEY": "x"}},
		{name: "from document", giveDoc: map[string]any{"key": "x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			var opts []autoenv.Option
			if tt.giveVar != nil {
				opts = append(opts, autoenv.WithVariables(tt.giveVar))
			}
			if tt.giveDoc != nil {
				opts = append(opts, autoenv.WithDocument(tt.giveDoc, "yaml"))
			}
			err := blindLoad(&c, tt.giveEnv, opts...)
			if !tt.wantErr {
				if err != nil || c.Key != "x" {
					t.Fatalf("Load = %v, Key = %q", err, c.Key)
				}
				return
			}
			blindWantCode(t, err, autoenv.ErrMissing)
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
			}
		})
	}
}

// options:"a,b" refuses a value outside the list (91505) from any layer, and
// accepts one inside it.
func TestBlindOptions(t *testing.T) {
	type cfg struct {
		Mode string   `env:"MODE" yaml:"mode" options:"fast,safe"`
		Many []string `env:"MANY" options:"x,y"`
	}
	tests := []struct {
		name    string
		giveEnv map[string]string
		giveDoc map[string]any
		wantErr bool
		want    string
	}{
		{name: "env inside", giveEnv: map[string]string{"MODE": "safe"}, want: "safe"},
		{name: "env outside", giveEnv: map[string]string{"MODE": "slow"}, wantErr: true},
		{name: "env near miss", giveEnv: map[string]string{"MODE": "fas"}, wantErr: true},
		{name: "env joined", giveEnv: map[string]string{"MODE": "fast,safe"}, wantErr: true},
		{name: "document outside", giveDoc: map[string]any{"mode": "slow"}, wantErr: true},
		{name: "document inside", giveDoc: map[string]any{"mode": "fast"}, want: "fast"},
		{name: "unset is not checked", want: ""},
		{name: "slice items inside", giveEnv: map[string]string{"MANY": "x,y,x"}},
		{name: "slice item outside", giveEnv: map[string]string{"MANY": "x,z"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			var opts []autoenv.Option
			if tt.giveDoc != nil {
				opts = append(opts, autoenv.WithDocument(tt.giveDoc, "yaml"))
			}
			err := blindLoad(&c, tt.giveEnv, opts...)
			if tt.wantErr {
				blindWantCode(t, err, autoenv.ErrNotAnOption)
				return
			}
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if c.Mode != tt.want {
				t.Fatalf("Mode = %q, want %q", c.Mode, tt.want)
			}
		})
	}
}

// The document's keys: "a struct field's key is a level of its fields' keys, and
// one without the tag adds none." Values are what a YAML or JSON decoder gives.
func TestBlindDocumentKeys(t *testing.T) {
	type cfg struct {
		Port     int `yaml:"port"`
		Database struct {
			Host string        `yaml:"host"`
			Pool int           `yaml:"pool"`
			Wait time.Duration `yaml:"wait"`
		} `yaml:"database"`
		Flat struct {
			Level string `yaml:"level"`
		}
		Tags  []string   `yaml:"tags"`
		Nums  []int      `yaml:"nums"`
		Ratio float64    `yaml:"ratio"`
		On    bool       `yaml:"on"`
		Name  string     `yaml:"name"`
		Lv    blindLevel `yaml:"lv"`
	}
	doc := map[string]any{
		"port": 8080,
		"database": map[string]any{
			"host": "db",
			"pool": 5,
			"wait": "2s",
		},
		"level": "debug",
		"tags":  []any{"a", "b"},
		"nums":  []any{1, 2, 3},
		"ratio": 0.25,
		"on":    true,
		"name":  1234, // a YAML scalar that decodes as a number, into a string field
		"lv":    "low",
	}
	var c cfg
	if err := blindLoad(&c, nil, autoenv.WithDocument(doc, "yaml"), autoenv.WithStrictDocument()); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Port != 8080 || c.Database.Host != "db" || c.Database.Pool != 5 || c.Database.Wait != 2*time.Second ||
		c.Flat.Level != "debug" || !reflect.DeepEqual(c.Tags, []string{"a", "b"}) || !reflect.DeepEqual(c.Nums, []int{1, 2, 3}) ||
		c.Ratio != 0.25 || !c.On || c.Name != "1234" || c.Lv != 1 {
		t.Fatalf("got %+v", c)
	}

	// A JSON decoder gives every number as float64; WithDocument names "a decoded
	// YAML or JSON document", so whole floats must load into integer fields,
	// including large ones a %v formatting would turn into 1e+06.
	t.Run("json numbers", func(t *testing.T) {
		var c struct {
			Port  int    `json:"port"`
			Big   int64  `json:"big"`
			Count uint   `json:"count"`
			Nums  []int  `json:"nums"`
			Name  string `json:"name"`
		}
		doc := map[string]any{"port": float64(8080), "big": float64(1000000), "count": float64(3), "nums": []any{float64(1), float64(2000000)}}
		if err := blindLoad(&c, nil, autoenv.WithDocument(doc, "json")); err != nil {
			t.Fatalf("Load: %v", err)
		}
		if c.Port != 8080 || c.Big != 1000000 || c.Count != 3 || !reflect.DeepEqual(c.Nums, []int{1, 2000000}) {
			t.Fatalf("got %+v", c)
		}
	})

	// "Given more than once, the last one is used."
	t.Run("last document used", func(t *testing.T) {
		var c struct {
			A string `yaml:"a" default:"def"`
			B string `yaml:"b" default:"def"`
		}
		first := map[string]any{"a": "first", "b": "first"}
		last := map[string]any{"a": "last"}
		if err := blindLoad(&c, nil, autoenv.WithDocument(first, "yaml"), autoenv.WithDocument(last, "yaml")); err != nil {
			t.Fatal(err)
		}
		if c.A != "last" || c.B != "def" {
			t.Fatalf("got %+v, want a=last and b from the default (the first document is not used)", c)
		}
	})

	// The tag named by WithDocument is the one read: a json tag is not a yaml key.
	t.Run("only the named tag", func(t *testing.T) {
		var c struct {
			A string `json:"a" yaml:"aa" default:"def"`
		}
		if err := blindLoad(&c, nil, autoenv.WithDocument(map[string]any{"a": "json"}, "yaml")); err != nil {
			t.Fatal(err)
		}
		if c.A != "def" {
			t.Fatalf("A = %q, want def: the yaml key is aa", c.A)
		}
	})
}

// "a list item that holds a comma or is not a scalar, and a list given to a field
// that is not a slice, are refused as invalid" (91504).
func TestBlindDocumentInvalidLists(t *testing.T) {
	type cfg struct {
		Tags []string `yaml:"tags"`
		Name string   `yaml:"name"`
		Port int      `yaml:"port"`
	}
	tests := []struct {
		name    string
		giveDoc map[string]any
	}{
		{name: "item with comma", giveDoc: map[string]any{"tags": []any{"a", "b,c"}}},
		{name: "item is a map", giveDoc: map[string]any{"tags": []any{"a", map[string]any{"x": "y"}}}},
		{name: "item is a list", giveDoc: map[string]any{"tags": []any{"a", []any{"b"}}}},
		{name: "list to a string", giveDoc: map[string]any{"name": []any{"a", "b"}}},
		{name: "list to an int", giveDoc: map[string]any{"port": []any{1}}},
		{name: "text to an int", giveDoc: map[string]any{"port": "eighty"}},
		{name: "fraction to an int", giveDoc: map[string]any{"port": 1.5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			err := blindLoad(&c, nil, autoenv.WithDocument(tt.giveDoc, "yaml"))
			blindWantCode(t, err, autoenv.ErrInvalidValue)
		})
	}
}

// WithStrictDocument "refuses a document key no field reads" (91506); without it
// an unknown key is ignored.
func TestBlindStrictDocument(t *testing.T) {
	type cfg struct {
		Port     int `yaml:"port"`
		Database struct {
			Host string `yaml:"host"`
		} `yaml:"database"`
		NoTag string
	}
	tests := []struct {
		name    string
		giveDoc map[string]any
		wantErr bool
	}{
		{name: "all known", giveDoc: map[string]any{"port": 1, "database": map[string]any{"host": "h"}}},
		{name: "unknown root key", giveDoc: map[string]any{"port": 1, "prot": 2}, wantErr: true},
		{name: "unknown nested key", giveDoc: map[string]any{"database": map[string]any{"host": "h", "password": "p"}}, wantErr: true},
		{name: "go name is not a key", giveDoc: map[string]any{"Port": 1}, wantErr: true},
		{name: "untagged field has no key", giveDoc: map[string]any{"NoTag": "x"}, wantErr: true},
		{name: "struct key at root does not read nested keys at root", giveDoc: map[string]any{"host": "h"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			err := blindLoad(&c, nil, autoenv.WithDocument(tt.giveDoc, "yaml"), autoenv.WithStrictDocument())
			if tt.wantErr {
				blindWantCode(t, err, autoenv.ErrUnknownKey)
				if fault.CodeOf(err).Kind() != fault.InvalidArgument {
					t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
				}
			} else if err != nil {
				t.Fatalf("Load: %v", err)
			}

			var lax cfg
			if err := blindLoad(&lax, nil, autoenv.WithDocument(tt.giveDoc, "yaml")); err != nil {
				t.Fatalf("non-strict Load: %v", err)
			}
		})
	}
}

// "No pair ever holds a setting's value, since an error is logged and a value
// may be a secret", and ERRORS.md: source is the layer it came from.
func TestBlindErrorsNeverHoldValues(t *testing.T) {
	const secret = "hunter2-s3cr3t"
	type cfg struct {
		Port int           `env:"PORT" yaml:"port"`
		Mode string        `env:"MODE" yaml:"mode" options:"a,b"`
		Wait time.Duration `env:"WAIT" yaml:"wait"`
		On   bool          `env:"ON"`
		Nums []int         `env:"NUMS" yaml:"nums"`
		Echo blindEcho     `env:"ECHO" yaml:"echo"`
		At   time.Time     `env:"AT"`
		F    float64       `env:"F"`
	}
	tests := []struct {
		name       string
		giveEnv    map[string]string
		giveVars   map[string]string
		giveDoc    map[string]any
		wantCode   fault.Code
		wantSource string
	}{
		{name: "invalid from environment", giveEnv: map[string]string{"PORT": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "invalid from variables", giveVars: map[string]string{"PORT": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "variables"},
		{name: "invalid from document", giveDoc: map[string]any{"port": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "document"},
		{name: "option from environment", giveEnv: map[string]string{"MODE": secret}, wantCode: autoenv.ErrNotAnOption, wantSource: "environment"},
		{name: "option from document", giveDoc: map[string]any{"mode": secret}, wantCode: autoenv.ErrNotAnOption, wantSource: "document"},
		{name: "unknown key holding a secret", giveDoc: map[string]any{"password": secret}, wantCode: autoenv.ErrUnknownKey},
		{name: "duration", giveEnv: map[string]string{"WAIT": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "duration from document", giveDoc: map[string]any{"wait": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "document"},
		{name: "bool", giveEnv: map[string]string{"ON": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "float", giveEnv: map[string]string{"F": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "slice item", giveEnv: map[string]string{"NUMS": "1," + secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "document list item", giveDoc: map[string]any{"nums": []any{1, secret}}, wantCode: autoenv.ErrInvalidValue, wantSource: "document"},
		{name: "document list item with a comma", giveDoc: map[string]any{"nums": []any{"1," + secret}}, wantCode: autoenv.ErrInvalidValue, wantSource: "document"},
		{name: "unmarshaler that echoes its input", giveEnv: map[string]string{"ECHO": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
		{name: "unmarshaler from variables", giveVars: map[string]string{"ECHO": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "variables"},
		{name: "time", giveEnv: map[string]string{"AT": secret}, wantCode: autoenv.ErrInvalidValue, wantSource: "environment"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c cfg
			opts := []autoenv.Option{autoenv.WithStrictDocument()}
			if tt.giveVars != nil {
				opts = append(opts, autoenv.WithVariables(tt.giveVars))
			}
			if tt.giveDoc != nil {
				opts = append(opts, autoenv.WithDocument(tt.giveDoc, "yaml"))
			}
			err := blindLoad(&c, tt.giveEnv, opts...)
			blindWantCode(t, err, tt.wantCode)
			if strings.Contains(err.Error(), secret) || strings.Contains(fmt.Sprintf("%+v", err), secret) {
				t.Fatalf("error text holds the value: %v", err)
			}
			if tt.wantSource != "" && !strings.Contains(err.Error(), "source="+tt.wantSource) {
				t.Fatalf("error %q does not name source=%s", err, tt.wantSource)
			}
		})
	}

	t.Run("default is a source", func(t *testing.T) {
		var c struct {
			Port int `env:"PORT" default:"notanumber"`
		}
		err := blindLoad(&c, nil)
		blindWantCode(t, err, autoenv.ErrInvalidValue)
		if !strings.Contains(err.Error(), "source=default") {
			t.Fatalf("error %q does not name source=default", err)
		}
	})
}

// ReadFile's grammar, as the header spells it out line by line.
func TestBlindReadFileGrammar(t *testing.T) {
	content := strings.Join([]string{
		"# a comment",
		"",
		"   ",
		"PLAIN=value",
		"export EXPORTED=yes",
		"  SPACED  =   around   ",
		`DQ="  inner spaces  "`,
		`SQ='single # not a comment'`,
		`ESC="x\ny"`,
		`ESC_SQ='a\tb'`,
		"HASH=a#b",
		"COMMENTED=val # trailing",
		"TABBED=val\t# trailing",
		`DQ_HASH="v # kept"`,
		"_under_9=ok",
		"lower=case",
		"REPEAT=first",
		"REPEAT=second",
		"EQ=a=b=c",
	}, "\n") + "\n"
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := autoenv.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	want := map[string]string{
		"PLAIN":     "value",
		"EXPORTED":  "yes",
		"SPACED":    "around",
		"DQ":        "  inner spaces  ",
		"SQ":        "single # not a comment",
		"ESC":       `x\ny`,
		"ESC_SQ":    `a\tb`,
		"HASH":      "a#b",
		"COMMENTED": "val",
		"TABBED":    "val",
		"DQ_HASH":   "v # kept",
		"_under_9":  "ok",
		"lower":     "case",
		"REPEAT":    "second",
		"EQ":        "a=b=c",
	}
	if !maps.Equal(got, want) {
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %q, want %q", k, got[k], v)
			}
		}
		for k := range got {
			if _, ok := want[k]; !ok {
				t.Errorf("unexpected key %q", k)
			}
		}
	}

	// "without touching the process environment"
	for _, k := range []string{"COMMENTED", "DQ_HASH", "ESC_SQ", "_under_9"} {
		if _, ok := os.LookupEnv(k); ok {
			t.Errorf("ReadFile set %s in the process environment", k)
		}
	}

	// The map feeds Load through WithVariables.
	var c struct {
		Plain string `env:"PLAIN"`
	}
	if err := blindLoad(&c, nil, autoenv.WithVariables(got)); err != nil || c.Plain != "value" {
		t.Fatalf("Load from ReadFile's map: %v, %q", err, c.Plain)
	}
}

// "Any other line is refused with its number: neither it nor any value is in the
// error, since a file holds secrets." Missing file is no error; an unreadable one
// is 91507.
func TestBlindReadFileFailures(t *testing.T) {
	const secret = "TOPSECRETVALUE"
	tests := []struct {
		name     string
		giveBody string
		wantLine int
	}{
		{name: "no equals", giveBody: "OK=" + secret + "\n" + secret + "\n", wantLine: 2},
		{name: "key starts with digit", giveBody: "OK=1\n\n9" + secret + "=x\n", wantLine: 3},
		{name: "key with dash", giveBody: "A-" + secret + "=v\n", wantLine: 1},
		{name: "key with space inside", giveBody: "# c\nMY KEY=" + secret + "\n", wantLine: 2},
		{name: "empty key", giveBody: "OK=" + secret + "\nA=1\n=" + secret + "\n", wantLine: 3},
		{name: "key with dot", giveBody: "A.B=" + secret + "\n", wantLine: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".env")
			if err := os.WriteFile(path, []byte(tt.giveBody), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := autoenv.ReadFile(path)
			blindWantCode(t, err, autoenv.ErrInvalidFile)
			if fault.CodeOf(err).Kind() != fault.InvalidArgument {
				t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
			}
			if strings.Contains(err.Error(), secret) || strings.Contains(fmt.Sprintf("%+v", err), secret) {
				t.Fatalf("error holds the line or a value: %v", err)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("line=%d", tt.wantLine)) {
				t.Fatalf("error %q does not name line=%d", err, tt.wantLine)
			}
			for _, v := range got {
				if strings.Contains(v, secret) {
					t.Fatalf("a failed ReadFile returned values: %v", got)
				}
			}
		})
	}

	t.Run("missing file", func(t *testing.T) {
		got, err := autoenv.ReadFile(filepath.Join(t.TempDir(), "nope", ".env"))
		if err != nil {
			t.Fatalf("ReadFile(missing) = %v, want nil", err)
		}
		if len(got) != 0 {
			t.Fatalf("ReadFile(missing) = %v, want empty", got)
		}
	})

	t.Run("empty file", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := autoenv.ReadFile(path)
		if err != nil || len(got) != 0 {
			t.Fatalf("ReadFile(empty) = %v, %v", got, err)
		}
	})

	t.Run("a directory is unreadable", func(t *testing.T) {
		_, err := autoenv.ReadFile(t.TempDir())
		blindWantCode(t, err, autoenv.ErrUnreadableFile)
		if fault.CodeOf(err).Kind() != fault.Internal {
			t.Fatalf("kind = %v", fault.CodeOf(err).Kind())
		}
	})

	t.Run("no permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		path := filepath.Join(t.TempDir(), ".env")
		if err := os.WriteFile(path, []byte("A=1\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		_, err := autoenv.ReadFile(path)
		blindWantCode(t, err, autoenv.ErrUnreadableFile)
	})
}

// Load must not change the maps it is given: a caller reuses its environment map
// and a .env map across loads.
func TestBlindOptionsAreNotMutated(t *testing.T) {
	env := map[string]string{"A": "1", "EXTRA": "e"}
	vars := map[string]string{"B": "2", "A": "x"}
	doc := map[string]any{"c": "3", "nested": map[string]any{"d": "4"}}
	envCopy, varsCopy := maps.Clone(env), maps.Clone(vars)
	docCopy := map[string]any{"c": "3", "nested": map[string]any{"d": "4"}}

	var c struct {
		A      string `env:"A"`
		B      string `env:"B"`
		C      string `yaml:"c"`
		Nested struct {
			D string `yaml:"d"`
			E string `yaml:"e" default:"5"`
		} `yaml:"nested"`
		F string `default:"6"`
	}
	if err := autoenv.Load(&c, autoenv.WithEnvironment(env), autoenv.WithVariables(vars), autoenv.WithDocument(doc, "yaml")); err != nil {
		t.Fatal(err)
	}
	if c.A != "1" || c.B != "2" || c.C != "3" || c.Nested.D != "4" || c.Nested.E != "5" || c.F != "6" {
		t.Fatalf("got %+v", c)
	}
	if !maps.Equal(env, envCopy) || !maps.Equal(vars, varsCopy) || !reflect.DeepEqual(doc, docCopy) {
		t.Fatalf("Load changed its inputs: env %v vars %v doc %v", env, vars, doc)
	}
}

// "No global state is read or written, so Load can run in parallel." Under -race,
// parallel loads with different inputs must neither race nor mix their values.
func TestBlindParallelLoads(t *testing.T) {
	type cfg struct {
		ID    int      `env:"ID" yaml:"id"`
		Name  string   `yaml:"name"`
		Items []string `env:"ITEMS"`
		Inner struct {
			V string `yaml:"v"`
		} `yaml:"inner"`
	}
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				var c cfg
				name := fmt.Sprintf("n%d-%d", i, j)
				err := autoenv.Load(&c,
					autoenv.WithEnvironment(map[string]string{"ID": fmt.Sprint(i), "ITEMS": name + ",x"}),
					autoenv.WithPrefix(fmt.Sprintf("p%d", i)),
					autoenv.WithDocument(map[string]any{"name": name, "inner": map[string]any{"v": name}}, "yaml"),
					autoenv.WithStrictDocument(),
				)
				if err != nil {
					t.Error(err)
					return
				}
				if c.ID != i || c.Name != name || c.Inner.V != name || !reflect.DeepEqual(c.Items, []string{name, "x"}) {
					t.Errorf("mixed values: %+v", c)
					return
				}
			}
		}()
	}
	wg.Wait()
}
