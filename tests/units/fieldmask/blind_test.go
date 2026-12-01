package fieldmask_test

import (
	"reflect"
	"slices"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

// Blind tests: written from the package's public documentation only.

type blindAddr struct {
	City string `json:"city"`
	Zip  string `json:"zip,omitempty"`
}

type blindOrder struct {
	Name   string            `json:"name"`
	Ship   *blindAddr        `json:"ship"`
	Bill   blindAddr         `json:"bill"`
	Tags   []string          `json:"tags"`
	Meta   map[string]string `json:"meta"`
	Count  int               `json:"count"`
	Note   string            // no tag: its JSON name is its Go name
	Secret string            `json:"-"`
	hidden string
}

// BlindPart is exported so it can be embedded as an exported embedded struct.
type BlindPart struct {
	X int `json:"x"`
}

type blindInner struct {
	X int `json:"x"`
}

type blindEmbeddedNoName struct {
	BlindPart
	A int `json:"a"`
}

type blindEmbeddedPtrNoName struct {
	*BlindPart
	A int `json:"a"`
}

type blindEmbeddedUnexportedNamed struct {
	blindInner `json:"inner"`
	A          int `json:"a"`
}

type blindEmbeddedNamed struct {
	BlindPart `json:"part"`
	A         int `json:"a"`
}

// The second field takes the name the first already has (the untagged A is
// named "A"); written this way so go vet's duplicate-tag check stays quiet.
type blindDup struct {
	A int
	B int `json:"A"`
}

type blindHolder struct {
	Bad blindDup `json:"bad"`
	Ok  int      `json:"ok"`
}

func blindFullOrder() *blindOrder {
	return &blindOrder{
		Name:   "n",
		Ship:   &blindAddr{City: "sc", Zip: "sz"},
		Bill:   blindAddr{City: "bc", Zip: "bz"},
		Tags:   []string{"t"},
		Meta:   map[string]string{"k": "v"},
		Count:  7,
		Note:   "note",
		Secret: "secret",
		hidden: "hidden",
	}
}

func blindMustNew(t *testing.T, paths ...string) fieldmask.Mask {
	t.Helper()
	m, err := fieldmask.New(paths...)
	if err != nil {
		t.Fatalf("New(%q): %v", paths, err)
	}
	return m
}

// "Each path is trimmed; blank paths and repeats (the first wins) are dropped.
// Redundant paths are kept as given". A bug here changes what a client is told
// back and which fields a PATCH writes.
func TestBlindNewNormalizes(t *testing.T) {
	tests := []struct {
		name      string
		givePaths []string
		wantPaths []string
	}{
		{name: "trimmed", givePaths: []string{"  name ", "\tship.city\t"}, wantPaths: []string{"name", "ship.city"}},
		{name: "blank dropped", givePaths: []string{"", "  ", "name", "\t"}, wantPaths: []string{"name"}},
		{name: "repeats dropped first wins", givePaths: []string{"b", "a", "b", " a "}, wantPaths: []string{"b", "a"}},
		{name: "redundant kept in order", givePaths: []string{"ship.city", "ship"}, wantPaths: []string{"ship.city", "ship"}},
		{name: "nothing", givePaths: nil, wantPaths: nil},
		{name: "only blanks", givePaths: []string{" ", ""}, wantPaths: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindMustNew(t, tt.givePaths...)
			got := m.Paths()
			if !slices.Equal(got, tt.wantPaths) {
				t.Fatalf("Paths() = %q, want %q", got, tt.wantPaths)
			}
			// "Paths returns ... nil when the mask is empty."
			if tt.wantPaths == nil && got != nil {
				t.Fatalf("Paths() = %#v, want nil for an empty mask", got)
			}
			if m.IsEmpty() != (len(tt.wantPaths) == 0) {
				t.Fatalf("IsEmpty() = %v with paths %q", m.IsEmpty(), got)
			}
		})
	}
}

// "Every malformed path (an empty segment or a comma) is listed at once in the
// fault" with Fields "Malformed path". A client must fix every path in one round.
func TestBlindMalformedPathsListedAtOnce(t *testing.T) {
	tests := []struct {
		name         string
		giveNew      []string
		giveParse    string
		giveViaParse bool
		wantKeys     []string
	}{
		{name: "new: every kind at once", giveNew: []string{"ok", "a..b", ".a", "a.", "x,y", "."}, wantKeys: []string{"a..b", ".a", "a.", "x,y", "."}},
		{name: "new: one bad among good", giveNew: []string{"name", "ship..city"}, wantKeys: []string{"ship..city"}},
		{name: "parse: two bad", giveParse: "name,a..b,c.", giveViaParse: true, wantKeys: []string{"a..b", "c."}},
		{name: "parse: leading dot", giveParse: ".name", giveViaParse: true, wantKeys: []string{".name"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			if tt.giveViaParse {
				_, err = fieldmask.Parse(tt.giveParse)
			} else {
				_, err = fieldmask.New(tt.giveNew...)
			}
			if fault.CodeOf(err) != fieldmask.ErrInvalidMask {
				t.Fatalf("code = %v, want %v (err %v)", fault.CodeOf(err), fieldmask.ErrInvalidMask, err)
			}
			fields := fault.FieldsOf(err)
			if len(fields) != len(tt.wantKeys) {
				t.Fatalf("Fields = %v, want exactly the keys %q", fields, tt.wantKeys)
			}
			for _, k := range tt.wantKeys {
				if fields[k] != "Malformed path" {
					t.Errorf("Fields[%q] = %q, want %q (all %v)", k, fields[k], "Malformed path", fields)
				}
			}
		})
	}
}

// "Parse reads a comma-separated list" and "String is the form Parse reads back".
// A round trip that drifts would make a server echo a mask the client cannot resend.
func TestBlindParseAndStringRoundTrip(t *testing.T) {
	tests := []struct {
		give      string
		wantPaths []string
	}{
		{give: "", wantPaths: nil},
		{give: ",,", wantPaths: nil},
		{give: "name", wantPaths: []string{"name"}},
		{give: " name , ship.city ", wantPaths: []string{"name", "ship.city"}},
		{give: "a,,b", wantPaths: []string{"a", "b"}},
		{give: "b,a,b", wantPaths: []string{"b", "a"}},
		{give: "ship,ship.city", wantPaths: []string{"ship", "ship.city"}},
	}
	for _, tt := range tests {
		t.Run(tt.give, func(t *testing.T) {
			m, err := fieldmask.Parse(tt.give)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.give, err)
			}
			if !slices.Equal(m.Paths(), tt.wantPaths) {
				t.Fatalf("Paths() = %q, want %q", m.Paths(), tt.wantPaths)
			}
			back, err := fieldmask.Parse(m.String())
			if err != nil {
				t.Fatalf("Parse(String() = %q): %v", m.String(), err)
			}
			if !slices.Equal(back.Paths(), m.Paths()) {
				t.Fatalf("round trip Paths() = %q, want %q", back.Paths(), m.Paths())
			}
			if back.String() != m.String() {
				t.Fatalf("round trip String() = %q, want %q", back.String(), m.String())
			}
		})
	}
	if got := blindMustNew(t, "name", "ship.city").String(); got != "name,ship.city" {
		t.Fatalf(`String() = %q, want "name,ship.city"`, got)
	}
}

// "Mask ... is immutable": neither the slice Paths returns nor the one given to
// New may alias the mask, or a caller could change a mask shared across requests.
func TestBlindPathsIsACopy(t *testing.T) {
	m := blindMustNew(t, "name", "ship.city")
	p := m.Paths()
	p[0] = "evil"
	if got := m.Paths(); got[0] != "name" {
		t.Fatalf("mask changed through Paths(): %q", got)
	}
	if !m.Covers("name") || m.Covers("evil") {
		t.Fatal("mask changed through the slice Paths returned")
	}
	if m.String() != "name,ship.city" {
		t.Fatalf("String() = %q after mutating Paths()", m.String())
	}

	// New's input slice belongs to the caller too: changing it afterwards must
	// not change the mask.
	in := []string{"name", "ship.city"}
	m2 := blindMustNew(t, in...)
	in[0], in[1] = "evil", "other"
	if got := m2.Paths(); !slices.Equal(got, []string{"name", "ship.city"}) {
		t.Fatalf("mask changed through New's input slice: %q", got)
	}
	if !m2.Covers("name") || m2.Covers("evil") || m2.String() != "name,ship.city" {
		t.Fatal("mask changed through New's input slice")
	}
}

// "the zero Mask is the empty mask": a handler that never parsed a mask must
// behave as "keep everything".
func TestBlindZeroMask(t *testing.T) {
	var m fieldmask.Mask
	if !m.IsEmpty() {
		t.Fatal("zero Mask is not empty")
	}
	if m.Paths() != nil {
		t.Fatalf("zero Mask Paths() = %#v, want nil", m.Paths())
	}
	if m.String() != "" {
		t.Fatalf("zero Mask String() = %q", m.String())
	}
	if m.Covers("name") || m.Touches("name") {
		t.Fatal("zero Mask covers or touches a path")
	}
	v := blindFullOrder()
	if err := m.Keep(v); err != nil {
		t.Fatalf("zero Mask Keep: %v", err)
	}
	if !reflect.DeepEqual(v, blindFullOrder()) {
		t.Fatalf("zero Mask Keep changed the value: %+v", v)
	}
	// "An empty mask still gets its value's kind checked".
	if err := m.Check(42); fault.CodeOf(err) != fieldmask.ErrNotStruct {
		t.Fatalf("zero Mask Check(42) = %v, want 91602", err)
	}
}

// "Covers reports whether path, or a path above it, is named ... Segments match
// whole". A prefix match on text would let a PATCH write fields nobody named.
func TestBlindCovers(t *testing.T) {
	tests := []struct {
		giveMask string
		givePath string
		want     bool
	}{
		{"name,ship", "name", true},
		{"name,ship", "ship", true},
		{"name,ship", "ship.city", true},
		{"name,ship", "ship.city.deep", true},
		{"name,ship", "na", false},
		{"name,ship", "names", false},
		{"name,ship", "shi", false},
		{"name,ship", "ships.city", false},
		{"name,ship", "bill", false},
		{"ship.city", "ship", false},
		{"ship.city", "ship.city", true},
		{"ship.city", "ship.city.x", true},
		{"ship.city", "ship.cit", false},
		{"ship.city", "ship.citys", false},
		{"ship.city", "ship.zip", false},
		{"ship.city", "city", false},
	}
	for _, tt := range tests {
		t.Run(tt.giveMask+"/"+tt.givePath, func(t *testing.T) {
			m, err := fieldmask.Parse(tt.giveMask)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Covers(tt.givePath); got != tt.want {
				t.Fatalf("Covers(%q) = %v, want %v", tt.givePath, got, tt.want)
			}
		})
	}
}

// "Touches reports whether something in path changes: path, a path under it, or a
// path above it is named." Touches must be a superset of Covers.
func TestBlindTouches(t *testing.T) {
	tests := []struct {
		giveMask string
		givePath string
		want     bool
	}{
		{"bill.city", "bill", true},
		{"bill.city", "bill.city", true},
		{"bill.city", "bill.city.x", true},
		{"bill.city", "bill.zip", false},
		{"bill.city", "bil", false},
		{"bill.city", "billing", false},
		{"bill.city", "bill.c", false},
		{"bill.city", "city", false},
		{"a.b.c", "a", true},
		{"a.b.c", "a.b", true},
		{"a.b.c", "a.bb", false},
		{"name", "name.x", true},
		{"name", "nam", false},
	}
	for _, tt := range tests {
		t.Run(tt.giveMask+"/"+tt.givePath, func(t *testing.T) {
			m, err := fieldmask.Parse(tt.giveMask)
			if err != nil {
				t.Fatal(err)
			}
			got := m.Touches(tt.givePath)
			if got != tt.want {
				t.Fatalf("Touches(%q) = %v, want %v", tt.givePath, got, tt.want)
			}
			if m.Covers(tt.givePath) && !got {
				t.Fatalf("Covers(%q) is true but Touches is false", tt.givePath)
			}
		})
	}
}

// "Check reports every path of the mask that names nothing in v's type ... All
// the bad paths are in one 91601 fault". Paths are JSON names, never Go names.
func TestBlindCheckUnknownPaths(t *testing.T) {
	givePathsValid := []string{"name", "ship", "ship.city", "ship.zip", "bill.city", "tags", "meta", "count", "Note"}
	for _, p := range givePathsValid {
		t.Run("valid/"+p, func(t *testing.T) {
			if err := blindMustNew(t, p).Check((*blindOrder)(nil)); err != nil {
				t.Fatalf("Check(%q) = %v, want nil", p, err)
			}
		})
	}

	givePathsBad := []string{
		"Name",          // Go name, not JSON name
		"nope",          // does not exist
		"ship.nope",     // does not exist below a pointer
		"tags.x",        // through a slice
		"meta.k",        // through a map
		"count.x",       // through a scalar
		"bill.city.x",   // through a scalar below a struct
		"Secret",        // json:"-"
		"hidden",        // unexported
		"ship.City",     // Go name below
		"names",         // whole-segment matching
		"ship.city.zip", // through a scalar below a pointer
	}
	for _, p := range givePathsBad {
		t.Run("bad/"+p, func(t *testing.T) {
			err := blindMustNew(t, p).Check((*blindOrder)(nil))
			if fault.CodeOf(err) != fieldmask.ErrInvalidMask {
				t.Fatalf("Check(%q) = %v, want 91601", p, err)
			}
			if got := fault.FieldsOf(err)[p]; got != "Unknown field" {
				t.Fatalf("Fields[%q] = %q, want %q", p, got, "Unknown field")
			}
		})
	}

	t.Run("all bad at once", func(t *testing.T) {
		m := blindMustNew(t, append([]string{"name", "ship.city"}, givePathsBad...)...)
		err := m.Check((*blindOrder)(nil))
		if fault.CodeOf(err) != fieldmask.ErrInvalidMask {
			t.Fatalf("Check = %v, want 91601", err)
		}
		fields := fault.FieldsOf(err)
		if len(fields) != len(givePathsBad) {
			t.Fatalf("Fields has %d entries, want %d: %v", len(fields), len(givePathsBad), fields)
		}
		for _, p := range givePathsBad {
			if fields[p] != "Unknown field" {
				t.Errorf("Fields[%q] = %q", p, fields[p])
			}
		}
	})

	// "v only gives the type, so Check((*T)(nil)) and Check(T{}) are the same".
	t.Run("nil pointer and value agree", func(t *testing.T) {
		m := blindMustNew(t, "name", "nope", "ship.city", "tags.x")
		e1 := m.Check((*blindOrder)(nil))
		e2 := m.Check(blindOrder{})
		e3 := m.Check(blindFullOrder())
		for i, e := range []error{e2, e3} {
			if fault.CodeOf(e) != fault.CodeOf(e1) || !reflect.DeepEqual(fault.FieldsOf(e), fault.FieldsOf(e1)) {
				t.Fatalf("variant %d: %v (%v), want %v (%v)", i, e, fault.FieldsOf(e), e1, fault.FieldsOf(e1))
			}
		}
	})
}

// "A v that is not a struct or a pointer to one is 91602 ... An empty mask still
// gets its value's kind checked". 91602 is the program's bug, so its kind is Internal.
func TestBlindCheckNotStruct(t *testing.T) {
	order := blindOrder{}
	pp := &order
	tests := []struct {
		name string
		give any
	}{
		{name: "nil", give: nil},
		{name: "int", give: 42},
		{name: "pointer to int", give: new(int)},
		{name: "string", give: "name"},
		{name: "slice of structs", give: []blindOrder{}},
		{name: "map", give: map[string]any{}},
		{name: "pointer to pointer to struct", give: &pp},
	}
	giveMasks := map[string]fieldmask.Mask{"empty": {}, "named": blindMustNew(t, "name")}
	for _, tt := range tests {
		for mname, m := range giveMasks {
			t.Run(tt.name+"/"+mname, func(t *testing.T) {
				err := m.Check(tt.give)
				if fault.CodeOf(err) != fieldmask.ErrNotStruct {
					t.Fatalf("Check(%T) = %v, want 91602", tt.give, err)
				}
				if fault.CodeOf(err).Kind() != fault.Internal {
					t.Fatalf("kind = %v, want Internal", fault.CodeOf(err).Kind())
				}
			})
		}
	}
}

// 91603 for "a struct type with a field that cannot be named", but "A type is
// described only where a path walks into it" and an empty mask "never describes
// the type". A struct that is never walked into must not break a mask.
func TestBlindUnsupportedTypesOnlyWhenWalked(t *testing.T) {
	tests := []struct {
		name     string
		giveType any
		givePath []string
		wantCode fault.Code
	}{
		{name: "embedded no json name", giveType: (*blindEmbeddedNoName)(nil), givePath: []string{"a"}, wantCode: fieldmask.ErrUnsupportedType},
		{name: "embedded pointer no json name", giveType: (*blindEmbeddedPtrNoName)(nil), givePath: []string{"a"}, wantCode: fieldmask.ErrUnsupportedType},
		{name: "unexported embedded with json name", giveType: (*blindEmbeddedUnexportedNamed)(nil), givePath: []string{"a"}, wantCode: fieldmask.ErrUnsupportedType},
		{name: "duplicate json name", giveType: (*blindDup)(nil), givePath: []string{"A"}, wantCode: fieldmask.ErrUnsupportedType},
		{name: "exported embedded with json name is a field", giveType: (*blindEmbeddedNamed)(nil), givePath: []string{"part.x", "a"}},
		{name: "empty mask never describes", giveType: (*blindDup)(nil), givePath: nil},
		{name: "empty mask never describes embedded", giveType: blindEmbeddedNoName{}, givePath: nil},
		{name: "sibling path does not describe bad field type", giveType: (*blindHolder)(nil), givePath: []string{"ok"}},
		{name: "path stopping at bad field does not describe it", giveType: (*blindHolder)(nil), givePath: []string{"bad"}},
		{name: "path walking into bad field describes it", giveType: (*blindHolder)(nil), givePath: []string{"bad.A"}, wantCode: fieldmask.ErrUnsupportedType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := blindMustNew(t, tt.givePath...)
			err := m.Check(tt.giveType)
			if fault.CodeOf(err) != tt.wantCode {
				t.Fatalf("Check = %v, want code %v", err, tt.wantCode)
			}
			if tt.wantCode == fieldmask.ErrUnsupportedType && fault.CodeOf(err).Kind() != fault.Internal {
				t.Fatalf("kind = %v, want Internal", fault.CodeOf(err).Kind())
			}
		})
	}
}

// Keep "zeroes every field of *v the mask does not name ... A field named whole
// is left, one named only by sub-paths is walked into (a nil pointer stays nil),
// and a field no path reaches is set to its zero value. Fields a path can never
// name (json:"-", unexported) are not touched."
func TestBlindKeep(t *testing.T) {
	tests := []struct {
		name     string
		giveMask []string
		giveNil  bool // Ship starts nil
		want     func() *blindOrder
	}{
		{
			name:     "name and ship.city",
			giveMask: []string{"name", "ship.city"},
			want: func() *blindOrder {
				return &blindOrder{Name: "n", Ship: &blindAddr{City: "sc"}, Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "ship whole",
			giveMask: []string{"ship"},
			want: func() *blindOrder {
				return &blindOrder{Ship: &blindAddr{City: "sc", Zip: "sz"}, Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "redundant ship and ship.city keeps ship whole",
			giveMask: []string{"ship.city", "ship"},
			want: func() *blindOrder {
				return &blindOrder{Ship: &blindAddr{City: "sc", Zip: "sz"}, Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "bill.zip walks a value struct",
			giveMask: []string{"bill.zip"},
			want: func() *blindOrder {
				return &blindOrder{Bill: blindAddr{Zip: "bz"}, Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "slice map and untagged",
			giveMask: []string{"tags", "meta", "Note", "count"},
			want: func() *blindOrder {
				return &blindOrder{Tags: []string{"t"}, Meta: map[string]string{"k": "v"}, Count: 7, Note: "note", Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "nil pointer stays nil when walked",
			giveMask: []string{"ship.city", "name"},
			giveNil:  true,
			want: func() *blindOrder {
				return &blindOrder{Name: "n", Secret: "secret", hidden: "hidden"}
			},
		},
		{
			name:     "empty mask keeps everything",
			giveMask: nil,
			want:     blindFullOrder,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := blindFullOrder()
			if tt.giveNil {
				v.Ship = nil
			}
			if err := blindMustNew(t, tt.giveMask...).Keep(v); err != nil {
				t.Fatalf("Keep: %v", err)
			}
			want := tt.want()
			if tt.giveNil {
				want.Ship = nil
			}
			if !reflect.DeepEqual(v, want) {
				t.Fatalf("Keep(%q)\n got %+v (ship %+v)\nwant %+v (ship %+v)", tt.giveMask, v, v.Ship, want, want.Ship)
			}
		})
	}

	// "it changes what v points to, through pointers too": the Ship the caller
	// holds is the one changed, not a copy swapped in.
	t.Run("changes through the same pointer", func(t *testing.T) {
		v := blindFullOrder()
		ship := v.Ship
		if err := blindMustNew(t, "ship.city").Keep(v); err != nil {
			t.Fatal(err)
		}
		if v.Ship != ship {
			t.Fatal("Keep replaced the Ship pointer")
		}
		if ship.Zip != "" || ship.City != "sc" {
			t.Fatalf("pointee = %+v, want City kept and Zip zeroed", *ship)
		}
	})
}

// "v must be a non-nil pointer to a struct (91602). The mask is checked first and
// v is left as it was when that fails."
func TestBlindKeepRefusesAndLeavesValue(t *testing.T) {
	t.Run("invalid mask leaves v unchanged", func(t *testing.T) {
		v := blindFullOrder()
		err := blindMustNew(t, "name", "nope", "tags.x").Keep(v)
		if fault.CodeOf(err) != fieldmask.ErrInvalidMask {
			t.Fatalf("Keep = %v, want 91601", err)
		}
		if fields := fault.FieldsOf(err); len(fields) != 2 || fields["nope"] != "Unknown field" || fields["tags.x"] != "Unknown field" {
			t.Fatalf("Fields = %v", fields)
		}
		if !reflect.DeepEqual(v, blindFullOrder()) {
			t.Fatalf("v changed after a failed Keep: %+v", v)
		}
	})

	t.Run("unsupported type leaves v unchanged", func(t *testing.T) {
		v := &blindHolder{Bad: blindDup{A: 1, B: 2}, Ok: 3}
		err := blindMustNew(t, "bad.A").Keep(v)
		if fault.CodeOf(err) != fieldmask.ErrUnsupportedType {
			t.Fatalf("Keep = %v, want 91603", err)
		}
		if v.Ok != 3 || v.Bad.A != 1 || v.Bad.B != 2 {
			t.Fatalf("v changed after a failed Keep: %+v", v)
		}
	})

	n := 3
	tests := []struct {
		name string
		give any
	}{
		{name: "nil", give: nil},
		{name: "nil pointer to struct", give: (*blindOrder)(nil)},
		{name: "struct value", give: blindOrder{Name: "n"}},
		{name: "pointer to int", give: &n},
		{name: "int", give: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := blindMustNew(t, "name").Keep(tt.give)
			if fault.CodeOf(err) != fieldmask.ErrNotStruct {
				t.Fatalf("Keep(%T) = %v, want 91602", tt.give, err)
			}
		})
	}
}

// "A valid mask allocates nothing once the types are cached, because Keep runs
// Check on every request." An allocation per request is a regression the
// package explicitly promised not to have.
func TestBlindNoAllocations(t *testing.T) {
	m := blindMustNew(t, "name", "ship.city", "bill", "Note")
	v := blindFullOrder()
	if err := m.Check((*blindOrder)(nil)); err != nil {
		t.Fatal(err)
	}
	if err := m.Keep(v); err != nil {
		t.Fatal(err)
	}
	var target any = (*blindOrder)(nil)
	var ptr any = v
	if n := testing.AllocsPerRun(100, func() { _ = m.Check(target) }); n != 0 {
		t.Errorf("Check allocates %v times per run, want 0", n)
	}
	if n := testing.AllocsPerRun(100, func() { _ = m.Keep(ptr) }); n != 0 {
		t.Errorf("Keep allocates %v times per run, want 0", n)
	}
}

// "It is immutable, so it is safe for concurrent use": one mask parsed at start
// is shared by every request goroutine. Run under -race.
func TestBlindConcurrentUse(t *testing.T) {
	m := blindMustNew(t, "name", "ship.city", "bill.zip")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				v := blindFullOrder()
				if err := m.Keep(v); err != nil {
					t.Error(err)
					return
				}
				if v.Ship.Zip != "" || v.Bill.City != "" || v.Name != "n" {
					t.Errorf("Keep result %+v", v)
					return
				}
				if err := m.Check((*blindOrder)(nil)); err != nil {
					t.Error(err)
					return
				}
				if !m.Covers("ship.city") || !m.Touches("ship") || m.Covers("tags") {
					t.Error("Covers or Touches changed")
					return
				}
				_ = m.Paths()
				_ = m.String()
			}
		}()
	}
	wg.Wait()
}
