package messaging_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"go.g3deon.com/pkgs/messaging"
)

// A rename of a tag would silently break the environment variables and YAML keys of every program.
func TestConfig_Tags(t *testing.T) {
	t.Parallel()
	tests := []struct {
		giveField   string
		wantEnv     string
		wantYAML    string
		wantDefault string
	}{
		{"Concurrency", "MESSAGING_CONCURRENCY", "concurrency", "8"},
		{"HandlerTimeout", "MESSAGING_HANDLER_TIMEOUT", "handlerTimeout", "30s"},
		{"RetryDelays", "MESSAGING_RETRY_DELAYS", "retryDelays", "1s,10s,1m,10m"},
	}
	typ := reflect.TypeFor[messaging.Config]()
	if typ.NumField() != len(tests) {
		t.Fatalf("Config has %d fields, want %d", typ.NumField(), len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.giveField, func(t *testing.T) {
			t.Parallel()
			field, ok := typ.FieldByName(tt.giveField)
			if !ok {
				t.Fatalf("Config has no field %s", tt.giveField)
			}
			for key, want := range map[string]string{"env": tt.wantEnv, "yaml": tt.wantYAML, "default": tt.wantDefault} {
				if got := field.Tag.Get(key); got != want {
					t.Errorf("%s tag %q = %q, want %q", tt.giveField, key, got, want)
				}
			}
		})
	}
}

func TestResolve_Defaults(t *testing.T) {
	t.Parallel()
	got, err := messaging.Config{}.Resolve()
	if err != nil {
		t.Fatalf("Config{}.Resolve() error = %v", err)
	}
	want := messaging.Config{
		Concurrency:    8,
		HandlerTimeout: 30 * time.Second,
		RetryDelays:    []time.Duration{time.Second, 10 * time.Second, time.Minute, 10 * time.Minute},
	}
	if got.Concurrency != want.Concurrency || got.HandlerTimeout != want.HandlerTimeout ||
		!slices.Equal(got.RetryDelays, want.RetryDelays) {
		t.Errorf("Config{}.Resolve() = %+v, want %+v", got, want)
	}
}

func TestResolve_KeepsWhatIsGiven(t *testing.T) {
	t.Parallel()
	give := messaging.Config{
		Concurrency:    3,
		HandlerTimeout: 5 * time.Second,
		RetryDelays:    []time.Duration{2 * time.Second, 4 * time.Second},
	}
	got, err := give.Resolve()
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got.Concurrency != 3 || got.HandlerTimeout != 5*time.Second ||
		!slices.Equal(got.RetryDelays, give.RetryDelays) {
		t.Errorf("Resolve() = %+v, want %+v", got, give)
	}
}

func TestResolve_Boundaries(t *testing.T) {
	t.Parallel()
	ten := slices.Repeat([]time.Duration{time.Second}, 10)
	eleven := slices.Repeat([]time.Duration{time.Second}, 11)

	accepted := []struct {
		name       string
		giveConfig messaging.Config
	}{
		{"concurrency 1", messaging.Config{Concurrency: 1}},
		{"concurrency 256", messaging.Config{Concurrency: 256}},
		{"handler timeout 1ms", messaging.Config{HandlerTimeout: time.Millisecond}},
		{"handler timeout 15m", messaging.Config{HandlerTimeout: 15 * time.Minute}},
		{"one delay of 1ms", messaging.Config{RetryDelays: []time.Duration{time.Millisecond}}},
		{"one delay of 24h", messaging.Config{RetryDelays: []time.Duration{24 * time.Hour}}},
		{"ten delays", messaging.Config{RetryDelays: ten}},
	}
	for _, tt := range accepted {
		t.Run("accepted/"+tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := tt.giveConfig.Resolve(); err != nil {
				t.Fatalf("Resolve(%+v) error = %v", tt.giveConfig, err)
			}
		})
	}

	refused := []struct {
		name        string
		giveConfig  messaging.Config
		wantSetting string
		wantReason  string
	}{
		{"concurrency -1", messaging.Config{Concurrency: -1}, "Concurrency", "below the minimum"},
		{"concurrency 257", messaging.Config{Concurrency: 257}, "Concurrency", "above the maximum"},
		{"handler timeout -1", messaging.Config{HandlerTimeout: -1}, "HandlerTimeout", "below the minimum"},
		{"handler timeout 999us", messaging.Config{HandlerTimeout: 999 * time.Microsecond}, "HandlerTimeout", "below the minimum"},
		{"handler timeout 15m+1ms", messaging.Config{HandlerTimeout: 15*time.Minute + time.Millisecond}, "HandlerTimeout", "above the maximum"},
		{"eleven delays", messaging.Config{RetryDelays: eleven}, "RetryDelays", "too many"},
		{"a delay of 0", messaging.Config{RetryDelays: []time.Duration{time.Second, 0}}, "RetryDelays", "below the minimum"},
		{"a delay of -1s", messaging.Config{RetryDelays: []time.Duration{-time.Second}}, "RetryDelays", "below the minimum"},
		{"a delay of 24h+1ms", messaging.Config{RetryDelays: []time.Duration{24*time.Hour + time.Millisecond}}, "RetryDelays", "above the maximum"},
		{"a delay of 1500us", messaging.Config{RetryDelays: []time.Duration{1500 * time.Microsecond}}, "RetryDelays", "not whole milliseconds"},
	}
	for _, tt := range refused {
		t.Run("refused/"+tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := tt.giveConfig.Resolve()
			requireRefusal(t, err, messaging.ErrInvalidConfig, "setting", tt.wantSetting, tt.wantReason)
		})
	}
}

func TestResolve_DoesNotShareDelays(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveConfig messaging.Config
	}{
		{"given", messaging.Config{RetryDelays: []time.Duration{time.Second, 2 * time.Second}}},
		{"default", messaging.Config{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			before := slices.Clone(tt.giveConfig.RetryDelays)
			got, err := tt.giveConfig.Resolve()
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			got.RetryDelays[0] = 42 * time.Hour
			if !slices.Equal(tt.giveConfig.RetryDelays, before) {
				t.Errorf("input RetryDelays = %v, want %v untouched", tt.giveConfig.RetryDelays, before)
			}
			again, err := tt.giveConfig.Resolve()
			if err != nil {
				t.Fatalf("second Resolve() error = %v", err)
			}
			if again.RetryDelays[0] == 42*time.Hour {
				t.Errorf("a second Resolve() saw the first one's write: %v", again.RetryDelays)
			}
		})
	}
}
