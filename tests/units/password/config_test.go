package password_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
)

func TestNew_ZeroConfig_TakesTheDefaults(t *testing.T) {
	t.Parallel()
	h, err := password.New(password.Config{})
	if err != nil {
		t.Fatalf("New(Config{}) error = %v", err)
	}
	if h == nil {
		t.Fatal("New(Config{}) = nil, want a hasher")
	}
}

func TestNew_Boundaries(t *testing.T) {
	t.Parallel()
	refused := []struct {
		name        string
		giveConfig  password.Config
		wantSetting string
		giveValue   int64 // the refused value, which the error must never show
	}{
		{"memory below 8 KiB per thread", password.Config{Threads: 255, Memory: 8*255 - 1}, "Memory", 8*255 - 1},
		{"memory below 8 KiB", password.Config{Memory: 7, Threads: 1}, "Memory", 7},
		{"memory above 4 GiB", password.Config{Memory: 4194305}, "Memory", 4194305},
		{"iterations above 64", password.Config{Iterations: 65}, "Iterations", 65},
		{"max concurrent below zero", password.Config{MaxConcurrent: -1}, "MaxConcurrent", -1},
		{"max concurrent above 1024", password.Config{MaxConcurrent: 1025}, "MaxConcurrent", 1025},
	}
	for _, tt := range refused {
		t.Run("refused/"+tt.name, func(t *testing.T) {
			t.Parallel()
			h, err := password.New(tt.giveConfig)
			if !fault.Is(err, password.ErrInvalidConfig) {
				t.Fatalf("New(%+v) error = %v, want ErrInvalidConfig", tt.giveConfig, err)
			}
			if h != nil {
				t.Errorf("New(%+v) = %v, want nil with the error", tt.giveConfig, h)
			}
			text := err.Error()
			if want := " setting=" + tt.wantSetting + " "; !strings.Contains(text, want) {
				t.Errorf("New(%+v) error = %q, want the pair %q", tt.giveConfig, text, strings.TrimSpace(want))
			}
			if !strings.Contains(text, " reason=") {
				t.Errorf("New(%+v) error = %q, want a reason pair", tt.giveConfig, text)
			}
			if value := strconv.FormatInt(tt.giveValue, 10); strings.Contains(text, value) {
				t.Errorf("New(%+v) error = %q, must not show the value %s", tt.giveConfig, text, value)
			}
		})
	}

	accepted := []struct {
		name       string
		giveConfig password.Config
	}{
		{"smallest memory", password.Config{Memory: 8, Threads: 1}},
		{"largest memory", password.Config{Memory: 4194304, Threads: 1}},
		{"most iterations", password.Config{Iterations: 64}},
		{"most threads with their memory", password.Config{Threads: 255, Memory: 8 * 255}},
		{"most threads with the default memory", password.Config{Threads: 255}},
		{"one at a time", password.Config{MaxConcurrent: 1}},
		{"most at a time", password.Config{MaxConcurrent: 1024}},
	}
	for _, tt := range accepted {
		t.Run("accepted/"+tt.name, func(t *testing.T) {
			t.Parallel()
			h, err := password.New(tt.giveConfig)
			if err != nil {
				t.Fatalf("New(%+v) error = %v", tt.giveConfig, err)
			}
			if h == nil {
				t.Errorf("New(%+v) = nil, want a hasher", tt.giveConfig)
			}
		})
	}
}

// A rename of a tag would silently break every program's configuration, so the tags are pinned.
func TestConfig_Tags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		field                          string
		wantEnv, wantYAML, wantDefault string
	}{
		{"Memory", "PASSWORD_MEMORY_KIB", "memoryKiB", "19456"},
		{"Iterations", "PASSWORD_ITERATIONS", "iterations", "2"},
		{"Threads", "PASSWORD_THREADS", "threads", "1"},
		{"MaxConcurrent", "PASSWORD_MAX_CONCURRENT", "maxConcurrent", "4"},
	}
	typ := reflect.TypeFor[password.Config]()
	if typ.NumField() != len(tests) {
		t.Errorf("Config has %d fields, want %d", typ.NumField(), len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.field, func(t *testing.T) {
			t.Parallel()
			field, ok := typ.FieldByName(tt.field)
			if !ok {
				t.Fatalf("Config has no field %s", tt.field)
			}
			if got := field.Tag.Get("env"); got != tt.wantEnv {
				t.Errorf("%s env tag = %q, want %q", tt.field, got, tt.wantEnv)
			}
			if got := field.Tag.Get("yaml"); got != tt.wantYAML {
				t.Errorf("%s yaml tag = %q, want %q", tt.field, got, tt.wantYAML)
			}
			if got := field.Tag.Get("default"); got != tt.wantDefault {
				t.Errorf("%s default tag = %q, want %q", tt.field, got, tt.wantDefault)
			}
		})
	}
}

func TestCodes_NumbersKindsMessages(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		give        fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"ErrInvalidConfig", password.ErrInvalidConfig, 90601, fault.InvalidArgument, "Invalid password hashing setting"},
		{"ErrPasswordTooLong", password.ErrPasswordTooLong, 90602, fault.InvalidArgument, "The password is too long"},
		{"ErrMismatch", password.ErrMismatch, 90603, fault.Unauthenticated, "The password does not match"},
		{"ErrInvalidHash", password.ErrInvalidHash, 90604, fault.Internal, "The stored password hash is invalid"},
		{"ErrCanceled", password.ErrCanceled, 90605, fault.Canceled, "Password hashing was canceled"},
		{"ErrTimeout", password.ErrTimeout, 90606, fault.DeadlineExceeded, "Password hashing timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("number = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("kind = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("message = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}
