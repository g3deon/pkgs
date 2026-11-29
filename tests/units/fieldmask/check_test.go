package fieldmask_test

import (
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

func TestCheck_KnownPaths_Nil(t *testing.T) {
	values := map[string]any{"value": order{}, "pointer": &order{}, "nil pointer": (*order)(nil)}
	paths := []string{"name", "Note", "Count", "ship", "ship.city", "work.zip", "bill", "bill.zip", "tags", "attrs"}
	for _, givePath := range paths {
		for kind, v := range values {
			t.Run(givePath+"/"+kind, func(t *testing.T) {
				m, err := fieldmask.New(givePath)
				if err != nil {
					t.Fatalf("New: %v", err)
				}
				if err := m.Check(v); err != nil {
					t.Errorf("Check(%q) = %v, want nil", givePath, err)
				}
			})
		}
	}
}

func TestCheck_UnknownPaths_ListsEveryOne(t *testing.T) {
	m, err := fieldmask.New("name", "nme", "Name", "ship.town", "name.first", "tags.x", "attrs.k",
		"Secret", "-", "internal", "*")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	err = m.Check(order{})
	if !fault.Is(err, fieldmask.ErrInvalidMask) {
		t.Fatalf("err = %v, want ErrInvalidMask", err)
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("err = %v, want kind InvalidArgument", err)
	}
	want := fault.Fields{
		"nme": "Unknown field", "Name": "Unknown field", "ship.town": "Unknown field",
		"name.first": "Unknown field", "tags.x": "Unknown field", "attrs.k": "Unknown field",
		"Secret": "Unknown field", "-": "Unknown field", "internal": "Unknown field", "*": "Unknown field",
	}
	if got := fault.FieldsOf(err); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
	if !strings.Contains(err.Error(), "type=fieldmask_test.order") {
		t.Errorf("err = %q, want the pair type=fieldmask_test.order", err)
	}
}

func TestCheck_UnknownPathUnderUnknown_ListsBoth(t *testing.T) {
	m, _ := fieldmask.New("ship.town", "ship.town.x", "ship.city")
	want := fault.Fields{"ship.town": "Unknown field", "ship.town.x": "Unknown field"}
	if got := fault.FieldsOf(m.Check(order{})); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
}

func TestCheck_UnknownPathUnderNamedWhole_Listed(t *testing.T) {
	m, _ := fieldmask.New("ship", "ship.town")
	want := fault.Fields{"ship.town": "Unknown field"}
	if got := fault.FieldsOf(m.Check(order{})); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
}

func TestCheck_NotStruct_Fails(t *testing.T) {
	tests := []struct {
		name      string
		giveValue any
	}{
		{"nil", nil},
		{"int", 42},
		{"string", "x"},
		{"slice", []order{}},
		{"nil pointer to int", (*int)(nil)},
		{"pointer to pointer", (**order)(nil)},
		{"map", map[string]any{}},
	}
	m, _ := fieldmask.New("name")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := m.Check(tt.giveValue)
			if !fault.Is(err, fieldmask.ErrNotStruct) {
				t.Fatalf("err = %v, want ErrNotStruct", err)
			}
			if !fault.Is(err, fault.Internal) {
				t.Errorf("err = %v, want kind Internal", err)
			}
			if fault.Is(err, fault.InvalidArgument) {
				t.Errorf("err = %v, must not be InvalidArgument: the client did not cause it", err)
			}
			if !strings.Contains(err.Error(), "type=") {
				t.Errorf("err = %q, want the pair type", err)
			}
		})
	}
}

func TestCheck_EmptyMask_ChecksValue(t *testing.T) {
	if err := (fieldmask.Mask{}).Check(order{}); err != nil {
		t.Errorf("empty mask, struct: err = %v, want nil", err)
	}
	if err := (fieldmask.Mask{}).Check(42); !fault.Is(err, fieldmask.ErrNotStruct) {
		t.Errorf("empty mask, int: err = %v, want ErrNotStruct", err)
	}
	// The type is not even described, so an unsupported one passes: nothing was asked of it.
	if err := (fieldmask.Mask{}).Check(withEmbedded{}); err != nil {
		t.Errorf("empty mask, embedded struct: err = %v, want nil", err)
	}
}

func TestCheck_RecursiveType_Works(t *testing.T) {
	m, _ := fieldmask.New("name", "next.next.name")
	if err := m.Check(&node{}); err != nil {
		t.Errorf("Check = %v, want nil", err)
	}
	bad, _ := fieldmask.New("next.nme")
	want := fault.Fields{"next.nme": "Unknown field"}
	if got := fault.FieldsOf(bad.Check(&node{})); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
}

func TestCheck_EmbeddedStructWithoutName_Unsupported(t *testing.T) {
	tests := []struct {
		name      string
		giveValue any
	}{
		{"struct", withEmbedded{}},
		{"pointer", withEmbeddedPointer{}},
		{"unexported", withUnexportedEmbedded{}},
		// Refused with or without a json name: reflect cannot set an unexported field, so Keep could
		// neither clear it whole nor, for a pointer, make it.
		{"unexported with name", withUnexportedNamedEmbedded{}},
		{"unexported pointer with name", withUnexportedNamedEmbeddedPointer{}},
	}
	m, _ := fieldmask.New("name")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := m.Check(tt.giveValue)
			if !fault.Is(err, fieldmask.ErrUnsupportedType) {
				t.Fatalf("err = %v, want ErrUnsupportedType", err)
			}
			if !fault.Is(err, fault.Internal) {
				t.Errorf("err = %v, want kind Internal", err)
			}
			text := err.Error()
			if !strings.Contains(text, "field=Base") && !strings.Contains(text, "field=base") {
				t.Errorf("err = %q, want the pair field=Base or field=base", text)
			}
			if !strings.Contains(text, "type=fieldmask_test.with") {
				t.Errorf("err = %q, want the pair type", text)
			}
		})
	}
}

func TestCheck_NamedEmbedded_IsAField(t *testing.T) {
	m, _ := fieldmask.New("base.id", "name")
	if err := m.Check(withNamedEmbedded{}); err != nil {
		t.Errorf("Check = %v, want nil", err)
	}
	promoted, _ := fieldmask.New("id")
	want := fault.Fields{"id": "Unknown field"}
	if got := fault.FieldsOf(promoted.Check(withNamedEmbedded{})); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
	label, _ := fieldmask.New("Label")
	if err := label.Check(withEmbeddedLabel{}); err != nil {
		t.Errorf("Check(Label) = %v, want nil", err)
	}
}

func TestCheck_ConcurrentFirstUse_NoRace(t *testing.T) {
	type inner struct {
		C string `json:"c"`
	}
	type fresh struct {
		A string `json:"a"`
		B inner  `json:"b"`
	}
	const goroutines = 32
	errs := make([]error, goroutines)
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := fieldmask.New("a", "b.c")
			if err != nil {
				errs[i] = err
				return
			}
			errs[i] = m.Check(&fresh{})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("goroutine %d: err = %v, want nil", i, err)
		}
	}
}

func TestCheck_DuplicateName_Unsupported(t *testing.T) {
	m, _ := fieldmask.New("a")
	// Twice: the second answer comes from the cache and must be the same fault.
	for range 2 {
		err := m.Check(duplicateName())
		if !fault.Is(err, fieldmask.ErrUnsupportedType) {
			t.Fatalf("err = %v, want ErrUnsupportedType", err)
		}
		if !strings.Contains(err.Error(), "field=B") {
			t.Errorf("err = %q, want the pair field=B", err)
		}
	}
}

type wrapsUnsupported struct {
	Name  string       `json:"name"`
	Inner withEmbedded `json:"inner"`
}

func TestCheck_UnsupportedNestedType_OnlyWhenMet(t *testing.T) {
	outside, _ := fieldmask.New("name", "inner")
	if err := outside.Check(wrapsUnsupported{}); err != nil {
		t.Errorf("a path that stops at the field: err = %v, want nil", err)
	}
	inside, _ := fieldmask.New("inner.name")
	if err := inside.Check(wrapsUnsupported{}); !fault.Is(err, fieldmask.ErrUnsupportedType) {
		t.Errorf("a path into the type: err = %v, want ErrUnsupportedType", err)
	}
}

func TestCheck_Cached_NoAllocations(t *testing.T) {
	m, _ := fieldmask.New("name", "ship.city")
	v := &order{}
	if err := m.Check(v); err != nil {
		t.Fatalf("first Check: %v", err)
	}
	allocs := testing.AllocsPerRun(100, func() {
		m.Check(v)
	})
	if allocs != 0 {
		t.Errorf("Check allocates %v times per run once the type is cached, want 0", allocs)
	}
}

func TestCheck_SeveralUnsupported_ReportsTheFirstByPath(t *testing.T) {
	m, _ := fieldmask.New("b.name", "a.name")
	for range 50 {
		err := m.Check(twoUnsupported{})
		if !fault.Is(err, fieldmask.ErrUnsupportedType) || !strings.Contains(err.Error(), "type=fieldmask_test.withEmbedded ") {
			t.Fatalf("err = %v, want the one for a.name (withEmbedded) every time", err)
		}
	}
}

// allocated is the bytes f allocates, from the runtime's running total, so a quadratic walk shows
// whatever the bound is.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// The client chooses the path, so what reporting a bad one costs must grow with its length and no
// faster: a string built per level made it quadratic in time and memory.
func TestCheck_DeepBadPath_LinearAllocation(t *testing.T) {
	tests := []struct {
		name      string
		giveValue any
		givePath  func(depth int) string
	}{
		{"unknown first segment", &order{}, func(depth int) string {
			return "nme" + strings.Repeat(".a", depth)
		}},
		{"valid recursive prefix, bad leaf", &node{}, func(depth int) string {
			return strings.Repeat("next.", depth) + "nme"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const depth = 10000
			path := tt.givePath(depth)
			m, err := fieldmask.New(path)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			// The first call describes the types; it is not what is measured.
			m.Check(tt.giveValue)
			var err2 error
			bytes := allocated(func() { err2 = m.Check(tt.giveValue) })
			if !fault.Is(err2, fieldmask.ErrInvalidMask) {
				t.Fatalf("err = %v, want ErrInvalidMask", err2)
			}
			if _, ok := fault.FieldsOf(err2)[path]; !ok {
				t.Errorf("the bad path is not in the fault's fields")
			}
			if limit := uint64(64 * len(path)); bytes > limit {
				t.Errorf("Check allocated %d bytes for a path of %d, want at most %d", bytes, len(path), limit)
			}
		})
	}
}
