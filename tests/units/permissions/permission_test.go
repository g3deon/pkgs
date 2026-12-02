package permissions_test

import (
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/permissions"
)

func TestParse_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		giveText    string
		wantService string
		wantName    string
		wantScope   string
	}{
		{"without a scope", "atta:jobs.retry", "atta", "jobs.retry", ""},
		{"scope all", "atta:agents.edit.all", "atta", "agents.edit", "all"},
		{"limited scope", "godeye:agents.read.selected", "godeye", "agents.read", "selected"},
		{"one letter each", "a:b.c", "a", "b.c", ""},
		{"digits and underscores", "a1_:b2_.c3_.d4_", "a1_", "b2_.c3_", "d4_"},
		{"the founder's example", "atta:jobs.retry", "atta", "jobs.retry", ""},
		{"longest segments", repeat("a", 31) + ":" + repeat("b", 31) + "." + repeat("c", 31) + "." + repeat("d", 31),
			repeat("a", 31), repeat("b", 31) + "." + repeat("c", 31), repeat("d", 31)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.Parse(tt.giveText)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.giveText, err)
			}
			if got.String() != tt.giveText {
				t.Errorf("String() = %q, want %q", got.String(), tt.giveText)
			}
			if got.Service() != tt.wantService || got.Name() != tt.wantName || got.Scope() != tt.wantScope {
				t.Errorf("Parse(%q) = %q %q %q, want %q %q %q", tt.giveText,
					got.Service(), got.Name(), got.Scope(), tt.wantService, tt.wantName, tt.wantScope)
			}
		})
	}
}

func TestParse_Invalid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveText   string
		wantReason string
	}{
		{"empty", "", "Empty"},
		{"over 127 bytes", repeat("a", 128), "Too long"},
		{"too long wins over invalid characters", repeat("A", 128), "Too long"},
		{"longest text with one more byte in the scope", repeat("a", 31) + ":" + repeat("b", 31) + "." + repeat("c", 31) + "." + repeat("d", 32), "Too long"},
		{"capital", "Atta:jobs.retry", "Invalid character"},
		{"star", "atta:jobs.*", "Invalid character"},
		{"star alone", "*", "Invalid character"},
		{"space", " atta:jobs.retry", "Invalid character"},
		{"newline", "atta:jobs.retry\n", "Invalid character"},
		{"hyphen", "atta:jobs-x.retry", "Invalid character"},
		{"accent", "atta:acción.edit", "Invalid character"},
		{"NUL", "atta:jobs.retry\x00", "Invalid character"},
		{"invalid character wins over a missing service", "Jobs.retry", "Invalid character"},
		{"no colon", "jobs.retry", "No service"},
		{"no colon, three segments", "agentes.edit.all", "No service"},
		{"two colons together", "atta::jobs.retry", "Too many colons"},
		{"two colons apart", "atta:jobs:retry", "Too many colons"},
		{"colon at the end", "atta:jobs.retry:x", "Too many colons"},
		{"empty service", ":jobs.retry", "Empty segment"},
		{"service starts with a digit", "1atta:jobs.retry", "Segment must start with a letter"},
		{"service starts with an underscore", "_atta:jobs.retry", "Segment must start with a letter"},
		{"service too long", repeat("a", 32) + ":b.c", "Segment too long"},
		{"service with a dot", "a.b:c.d", "Invalid character"},
		{"the service is checked before the pieces are counted", "1:jobs", "Segment must start with a letter"},
		{"empty service before too few segments", ":jobs", "Empty segment"},
		{"nothing after the colon", "atta:", "Too few segments"},
		{"one piece", "atta:jobs", "Too few segments"},
		{"four pieces", "atta:a.b.c.d", "Too many segments"},
		{"six pieces", "a:b.c.d.e.f.g", "Too many segments"},
		{"empty domain", "atta:.retry", "Empty segment"},
		{"empty action", "atta:jobs.", "Empty segment"},
		{"empty scope", "atta:jobs.retry.", "Empty segment"},
		{"empty middle", "atta:jobs..retry", "Empty segment"},
		{"domain starts with a digit", "atta:2jobs.retry", "Segment must start with a letter"},
		{"scope starts with an underscore", "atta:jobs.retry._x", "Segment must start with a letter"},
		{"scope starts with a digit", "atta:jobs.retry.9", "Segment must start with a letter"},
		{"action too long", "atta:jobs." + repeat("r", 32), "Segment too long"},
		{"empty action wins over a reserved domain", "atta:all.", "Empty segment"},
		{"all as the action", "atta:jobs.all", "Reserved word"},
		{"all as the domain", "atta:all.read", "Reserved word"},
		{"all as both", "atta:all.all", "Reserved word"},
		{"all as the service", "all:jobs.retry", "Reserved word"},
		{"Reserved word is the last check: all as the service with one piece", "all:jobs", "Too few segments"},
		{"Reserved word is the last check: all as the service with four pieces", "all:a.b.c.d", "Too many segments"},
		{"a segment error comes before a reserved word", "all:2x.y", "Segment must start with a letter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := permissions.Parse(tt.giveText)
			wantFault(t, err, permissions.ErrInvalidPermission, tt.wantReason, map[string]string{"grant": "-"})
			if got != (permissions.Permission{}) {
				t.Errorf("Parse(%q) = %+v with an error, want the zero Permission", tt.giveText, got)
			}
			if tt.giveText != "" && strings.Contains(err.Error(), tt.giveText) {
				t.Errorf("error %q holds the refused text", err)
			}
		})
	}
}

func TestParse_AllAsScopeIsAllowed(t *testing.T) {
	t.Parallel()
	// Only the whole word is reserved, and only as a service, a domain or an action.
	for _, text := range []string{"atta:jobs.retry.all", "all2:jobs.retry.all", "atta:alls.allx.all"} {
		if _, err := permissions.Parse(text); err != nil {
			t.Errorf("Parse(%q) error = %v", text, err)
		}
	}
}

func TestPermission_ZeroValue(t *testing.T) {
	t.Parallel()
	var p permissions.Permission
	if p.String() != "" || p.Service() != "" || p.Name() != "" || p.Scope() != "" {
		t.Errorf("zero Permission = %q %q %q %q, want all empty", p.String(), p.Service(), p.Name(), p.Scope())
	}
}

func TestParse_FaultIsInvalidArgument(t *testing.T) {
	t.Parallel()
	_, err := permissions.Parse("atta:jobs.*")
	if !fault.Is(err, permissions.ErrInvalidPermission) || fault.CodeOf(err).Number() != 91801 {
		t.Fatalf("error = %v, want 91801", err)
	}
	if fault.CodeOf(err).Kind() != fault.InvalidArgument || !fault.Expected(err) {
		t.Errorf("kind = %v expected = %v, want InvalidArgument, expected", fault.CodeOf(err).Kind(), fault.Expected(err))
	}
	if got, want := err.Error(), "91801 Invalid permission reason=Invalid character"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}
