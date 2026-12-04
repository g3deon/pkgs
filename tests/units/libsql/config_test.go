package libsql_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/database/libsql"
)

// The tags are what config and autoenv read: a renamed variable would silently stop a service's
// settings from loading.
func TestConfig_Tags(t *testing.T) {
	tests := []struct {
		field        string
		wantEnv      string
		wantRequired string
		wantYAML     string
		wantDefault  string
	}{
		{field: "URL", wantEnv: "DATABASE_URL", wantRequired: "true"},
		{field: "AuthToken", wantEnv: "DATABASE_AUTH_TOKEN"},
		{field: "Pool", wantEnv: "DATABASE_POOL", wantYAML: "pool", wantDefault: "10"},
	}
	typ := reflect.TypeOf(libsql.Config{})
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			f, ok := typ.FieldByName(tt.field)
			if !ok {
				t.Fatalf("Config has no field %s", tt.field)
			}
			for tag, want := range map[string]string{
				"env": tt.wantEnv, "required": tt.wantRequired, "yaml": tt.wantYAML, "default": tt.wantDefault,
			} {
				if got := f.Tag.Get(tag); got != want {
					t.Errorf("Config.%s tag %q = %q, want %q", tt.field, tag, got, want)
				}
			}
		})
	}
}

// A secret is read from the environment only: a yaml tag would let it into a stage's file.
func TestConfig_Secrets_HaveNoYAMLTag(t *testing.T) {
	typ := reflect.TypeOf(libsql.Config{})
	for _, name := range []string{"URL", "AuthToken"} {
		f, _ := typ.FieldByName(name)
		if _, ok := f.Tag.Lookup("yaml"); ok {
			t.Errorf("Config.%s has a yaml tag, want the environment only", name)
		}
	}
}
