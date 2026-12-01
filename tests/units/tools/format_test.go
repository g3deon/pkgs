package tools_test

import (
	"testing"

	"go.g3deon.com/pkgs/tools/benchtable"
)

func TestFormatTime(t *testing.T) {
	tests := []struct {
		name string
		give float64
		want string
	}{
		{"zero", 0, "0 ns"},
		{"below one nanosecond keeps three digits", 0.25, "0.250 ns"},
		{"single digit", 5.42, "5.42 ns"},
		{"two digits", 54.16, "54.2 ns"},
		{"three digits", 412, "412 ns"},
		{"three digits round", 404.6, "405 ns"},
		{"rounding up to 100 drops the decimal", 99.96, "100 ns"},
		{"rounding up to 1000 changes the unit", 999.6, "1.00 µs"},
		{"microseconds", 1230, "1.23 µs"},
		{"trailing zeros stay", 1500, "1.50 µs"},
		{"ten microseconds", 12345, "12.3 µs"},
		{"hundreds of microseconds", 412_000, "412 µs"},
		{"rounding up from microseconds", 999_600, "1.00 ms"},
		{"milliseconds", 18.4e6, "18.4 ms"},
		{"seconds", 1.5e9, "1.50 s"},
		{"ten seconds", 12.3e9, "12.3 s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := benchtable.FormatTime(tt.give); got != tt.want {
				t.Errorf("FormatTime(%v) = %q, want %q", tt.give, got, tt.want)
			}
		})
	}
}

func TestFormatBytes(t *testing.T) {
	const kib, mib, gib = 1024.0, 1024.0 * 1024, 1024.0 * 1024 * 1024
	tests := []struct {
		name string
		give float64
		want string
	}{
		{"zero", 0, "0 B"},
		{"bytes are whole", 512, "512 B"},
		{"the last whole byte count", 1023, "1023 B"},
		{"a half byte rounds up", 0.5, "1 B"},
		{"rounding up to 1024 changes the unit", 1023.6, "1.00 KiB"},
		{"exactly one KiB", kib, "1.00 KiB"},
		{"kibibytes", 1.5 * kib, "1.50 KiB"},
		{"ten KiB", 12.34 * kib, "12.3 KiB"},
		{"hundreds of KiB", 412 * kib, "412 KiB"},
		{"mebibytes", 19 * mib, "19.0 MiB"},
		{"gibibytes", 2.5 * gib, "2.50 GiB"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := benchtable.FormatBytes(tt.give); got != tt.want {
				t.Errorf("FormatBytes(%v) = %q, want %q", tt.give, got, tt.want)
			}
		})
	}
}
