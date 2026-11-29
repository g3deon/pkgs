package fieldmask_test

import (
	"reflect"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

func TestKeep_ZeroesUnnamedFields(t *testing.T) {
	o := fullOrder()
	bill := o.Bill
	m, _ := fieldmask.New("name", "ship.city", "bill.zip")
	if err := m.Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if o.Name != "n" {
		t.Errorf("Name = %q, want %q", o.Name, "n")
	}
	if o.Note != "" || o.Count != 0 {
		t.Errorf("Note = %q, Count = %d, want both zero", o.Note, o.Count)
	}
	if o.Ship != (address{City: "sc"}) {
		t.Errorf("Ship = %+v, want only City", o.Ship)
	}
	if o.Work != (address{}) {
		t.Errorf("Work = %+v, want zero", o.Work)
	}
	// The same pointer, so the walk went through it instead of replacing it.
	if o.Bill != bill || *o.Bill != (address{Zip: "bz"}) {
		t.Errorf("Bill = %+v, want the same pointer holding only Zip", o.Bill)
	}
	if o.Tags != nil || o.Attrs != nil {
		t.Errorf("Tags = %v, Attrs = %v, want both nil", o.Tags, o.Attrs)
	}
	if o.Secret != "s" || o.internal != "i" {
		t.Errorf("Secret = %q, internal = %q, want both untouched", o.Secret, o.internal)
	}
}

func TestKeep_WholeStructNamed_KeptWhole(t *testing.T) {
	o := fullOrder()
	m, _ := fieldmask.New("ship", "ship.city")
	if err := m.Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if o.Ship != (address{"sc", "sz"}) {
		t.Errorf("Ship = %+v, want it whole", o.Ship)
	}
	if o.Name != "" || o.Bill != nil {
		t.Errorf("Name = %q, Bill = %v, want zero", o.Name, o.Bill)
	}
}

func TestKeep_NilPointerOnPath_StaysNil(t *testing.T) {
	o := fullOrder()
	o.Bill = nil
	m, _ := fieldmask.New("bill.city")
	if err := m.Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if o.Bill != nil {
		t.Errorf("Bill = %+v, want nil", o.Bill)
	}
}

func TestKeep_SiblingsOfSameType_EachMasked(t *testing.T) {
	o := fullOrder()
	m, _ := fieldmask.New("ship.city", "work.zip")
	if err := m.Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if o.Ship != (address{City: "sc"}) || o.Work != (address{Zip: "wz"}) {
		t.Errorf("Ship = %+v, Work = %+v, want City of Ship and Zip of Work", o.Ship, o.Work)
	}
}

func TestKeep_RecursiveValue_FollowsMaskOnly(t *testing.T) {
	n := &node{Name: "a", Next: &node{Name: "b", Next: &node{Name: "c"}}}
	m, _ := fieldmask.New("next.name")
	if err := m.Keep(n); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if n.Name != "" || n.Next.Name != "b" || n.Next.Next != nil {
		t.Errorf("got %q, %q, %v, want \"\", \"b\", nil", n.Name, n.Next.Name, n.Next.Next)
	}
}

func TestKeep_PointerCycle_Terminates(t *testing.T) {
	n := &node{Name: "a"}
	n.Next = n
	m, _ := fieldmask.New("next.next.name")
	// The walk is bounded by the mask, so returning at all is the assertion.
	if err := m.Keep(n); err != nil {
		t.Errorf("Keep: %v", err)
	}
}

func TestKeep_UnknownPath_LeavesValueUnchanged(t *testing.T) {
	o := fullOrder()
	m, _ := fieldmask.New("name", "nme")
	err := m.Keep(&o)
	if !fault.Is(err, fieldmask.ErrInvalidMask) {
		t.Fatalf("err = %v, want ErrInvalidMask", err)
	}
	if got, want := fault.FieldsOf(err), (fault.Fields{"nme": "Unknown field"}); !reflect.DeepEqual(got, want) {
		t.Errorf("FieldsOf = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(o, fullOrder()) {
		t.Errorf("o = %+v, want it unchanged", o)
	}
}

func TestKeep_NotPointerToStruct_Fails(t *testing.T) {
	tests := []struct {
		name      string
		giveValue any
	}{
		{"struct, not a pointer", order{}},
		{"nil pointer", (*order)(nil)},
		{"nil", nil},
		{"pointer to int", new(int)},
	}
	m, _ := fieldmask.New("name")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := m.Keep(tt.giveValue); !fault.Is(err, fieldmask.ErrNotStruct) {
				t.Errorf("err = %v, want ErrNotStruct", err)
			}
		})
	}
}

func TestKeep_FirstFieldStruct_Masked(t *testing.T) {
	v := shipFirst{Ship: address{"sc", "sz"}, Name: "n"}
	m, _ := fieldmask.New("ship.city")
	if err := m.Keep(&v); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if v.Ship != (address{City: "sc"}) || v.Name != "" {
		t.Errorf("v = %+v, want only Ship.City", v)
	}
}

func TestKeep_EmptyMask_KeepsEverything(t *testing.T) {
	o := fullOrder()
	if err := (fieldmask.Mask{}).Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if !reflect.DeepEqual(o, fullOrder()) {
		t.Errorf("o = %+v, want it unchanged", o)
	}
	if err := (fieldmask.Mask{}).Keep(nil); !fault.Is(err, fieldmask.ErrNotStruct) {
		t.Errorf("Keep(nil) = %v, want ErrNotStruct", err)
	}
}

func TestKeep_EmbeddedStructWithoutName_ChangesNothing(t *testing.T) {
	v := withEmbedded{Base: Base{ID: 1}, Name: "n"}
	m, _ := fieldmask.New("name")
	err := m.Keep(&v)
	if !fault.Is(err, fieldmask.ErrUnsupportedType) {
		t.Fatalf("err = %v, want ErrUnsupportedType", err)
	}
	if v.ID != 1 || v.Name != "n" {
		t.Errorf("v = %+v, want it unchanged", v)
	}
}

func TestKeep_Concurrent_SameMask(t *testing.T) {
	m, _ := fieldmask.New("name", "ship.city")
	const goroutines = 32
	failures := make([]string, goroutines)
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			own := fullOrder()
			if err := m.Keep(&own); err != nil {
				failures[i] = err.Error()
				return
			}
			if own.Name != "n" || own.Note != "" || own.Ship != (address{City: "sc"}) {
				failures[i] = "value not masked"
			}
		}()
	}
	wg.Wait()
	for i, f := range failures {
		if f != "" {
			t.Errorf("goroutine %d: %s", i, f)
		}
	}
}

func TestKeep_Cached_NoAllocations(t *testing.T) {
	m, _ := fieldmask.New("name", "ship.city", "bill.zip")
	o := fullOrder()
	if err := m.Keep(&o); err != nil {
		t.Fatalf("first Keep: %v", err)
	}
	var keepErr error
	allocs := testing.AllocsPerRun(100, func() {
		if err := m.Keep(&o); err != nil {
			keepErr = err
		}
	})
	if keepErr != nil {
		t.Fatalf("Keep: %v", keepErr)
	}
	if allocs != 0 {
		t.Errorf("Keep allocates %v times per run once the type is cached, want 0", allocs)
	}
}

func TestKeep_WholeNamedPointerSliceMap_Survive(t *testing.T) {
	o := fullOrder()
	bill := o.Bill
	m, _ := fieldmask.New("bill", "tags", "attrs")
	if err := m.Keep(&o); err != nil {
		t.Fatalf("Keep: %v", err)
	}
	if o.Bill != bill || *o.Bill != (address{City: "bc", Zip: "bz"}) {
		t.Errorf("Bill = %+v, want the same pointer with its contents", o.Bill)
	}
	if !reflect.DeepEqual(o.Tags, []string{"t"}) {
		t.Errorf("Tags = %#v, want [t]", o.Tags)
	}
	if !reflect.DeepEqual(o.Attrs, map[string]string{"k": "v"}) {
		t.Errorf("Attrs = %#v, want map[k:v]", o.Attrs)
	}
	if o.Name != "" || o.Ship != (address{}) {
		t.Errorf("Name = %q, Ship = %+v, want both zero", o.Name, o.Ship)
	}
}
