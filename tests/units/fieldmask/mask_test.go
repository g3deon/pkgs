package fieldmask_test

import (
	"reflect"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

func TestNew_Normalizes(t *testing.T) {
	tests := []struct {
		name      string
		givePaths []string
		wantPaths []string
	}{
		{"blanks and duplicates", []string{"name", "", "  ", "ship.city", "name"}, []string{"name", "ship.city"}},
		{"trimmed", []string{" name ", "ship.city "}, []string{"name", "ship.city"}},
		{"redundant kept", []string{"ship", "ship.city"}, []string{"ship", "ship.city"}},
		{"none", []string{}, nil},
		{"only blanks", []string{"", " "}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := fieldmask.New(tt.givePaths...)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if got := m.Paths(); !reflect.DeepEqual(got, tt.wantPaths) {
				t.Errorf("Paths() = %#v, want %#v", got, tt.wantPaths)
			}
		})
	}
}

func TestNew_Malformed_ListsEveryBadPath(t *testing.T) {
	m, err := fieldmask.New("a..b", ".a", "ok", "a.", "x,y")
	if !fault.Is(err, fieldmask.ErrInvalidMask) {
		t.Fatalf("err = %v, want ErrInvalidMask", err)
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("err = %v, want kind InvalidArgument", err)
	}
	want := fault.Fields{"a..b": "Malformed path", ".a": "Malformed path", "a.": "Malformed path", "x,y": "Malformed path"}
	if got := fault.FieldsOf(err); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
	if !m.IsEmpty() {
		t.Errorf("mask after an error = %v, want empty", m)
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name      string
		giveList  string
		wantPaths []string
	}{
		{"two paths", "name,ship.city", []string{"name", "ship.city"}},
		{"spaces and trailing comma", " name , ship.city ,", []string{"name", "ship.city"}},
		{"names Check refuses later", "*,a b", []string{"*", "a b"}},
		{"empty", "", nil},
		{"only commas", ",,", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := fieldmask.Parse(tt.giveList)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if got := m.Paths(); !reflect.DeepEqual(got, tt.wantPaths) {
				t.Errorf("Paths() = %#v, want %#v", got, tt.wantPaths)
			}
		})
	}
}

func TestParse_Malformed_Fails(t *testing.T) {
	_, err := fieldmask.Parse("name,ship..city")
	want := fault.Fields{"ship..city": "Malformed path"}
	if got := fault.FieldsOf(err); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
}

func TestMask_String_RoundTrips(t *testing.T) {
	m, _ := fieldmask.New("name", "ship.city")
	if got := m.String(); got != "name,ship.city" {
		t.Errorf("String() = %q, want %q", got, "name,ship.city")
	}
	back, err := fieldmask.Parse(m.String())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !reflect.DeepEqual(back.Paths(), m.Paths()) {
		t.Errorf("round trip = %#v, want %#v", back.Paths(), m.Paths())
	}
	if got := (fieldmask.Mask{}).String(); got != "" {
		t.Errorf("zero String() = %q, want empty", got)
	}
}

func TestMask_Paths_ReturnsCopy(t *testing.T) {
	m, _ := fieldmask.New("name", "ship.city")
	p := m.Paths()
	p[0] = "x"
	if got := m.Paths()[0]; got != "name" {
		t.Errorf("Paths()[0] = %q after the caller changed a copy, want name", got)
	}
}

func TestMask_Zero_IsEmpty(t *testing.T) {
	var m fieldmask.Mask
	if !m.IsEmpty() {
		t.Error("zero mask is not empty")
	}
	if m.Paths() != nil {
		t.Errorf("Paths() = %#v, want nil", m.Paths())
	}
	if m.Covers("name") || m.Touches("name") {
		t.Error("zero mask covers or touches name")
	}
}

func TestMask_Covers(t *testing.T) {
	m, _ := fieldmask.New("name", "ship", "bill.city")
	tests := []struct {
		givePath string
		want     bool
	}{
		{"name", true}, {"ship", true}, {"ship.city", true}, {"ship.city.x", true}, {"bill.city", true},
		{"bill", false}, {"bill.zip", false}, {"na", false}, {"names", false}, {"shipping", false}, {"", false},
	}
	for _, tt := range tests {
		t.Run(tt.givePath, func(t *testing.T) {
			if got := m.Covers(tt.givePath); got != tt.want {
				t.Errorf("Covers(%q) = %v, want %v", tt.givePath, got, tt.want)
			}
		})
	}
}

func TestMask_Touches(t *testing.T) {
	m, _ := fieldmask.New("name", "ship", "bill.city")
	tests := []struct {
		givePath string
		want     bool
	}{
		{"name", true}, {"ship", true}, {"ship.city", true}, {"bill", true}, {"bill.city", true},
		{"bill.zip", false}, {"na", false}, {"other", false}, {"", false},
	}
	for _, tt := range tests {
		t.Run(tt.givePath, func(t *testing.T) {
			if got := m.Touches(tt.givePath); got != tt.want {
				t.Errorf("Touches(%q) = %v, want %v", tt.givePath, got, tt.want)
			}
		})
	}
}

func TestCoversTouches_NoAllocations(t *testing.T) {
	m, _ := fieldmask.New("bill.city", "name")
	allocs := testing.AllocsPerRun(100, func() {
		m.Covers("bill.city")
		m.Touches("bill")
	})
	if allocs != 0 {
		t.Errorf("Covers and Touches allocate %v times per run, want 0", allocs)
	}
}
