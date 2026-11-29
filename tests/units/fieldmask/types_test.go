package fieldmask_test

import "reflect"

type address struct {
	City string `json:"city"`
	Zip  string `json:"zip,omitempty"`
}

type order struct {
	Name     string            `json:"name"`
	Note     string            // untagged: named "Note"
	Count    int               `json:",omitempty"` // no name in the tag: named "Count"
	Ship     address           `json:"ship"`
	Work     address           `json:"work"` // a sibling of Ship with the same type
	Bill     *address          `json:"bill"`
	Tags     []string          `json:"tags"`
	Attrs    map[string]string `json:"attrs"`
	Secret   string            `json:"-"`
	internal string
}

// fullOrder sets every field, so a test sees which ones Keep cleared.
func fullOrder() order {
	return order{
		Name:     "n",
		Note:     "note",
		Count:    3,
		Ship:     address{City: "sc", Zip: "sz"},
		Work:     address{City: "wc", Zip: "wz"},
		Bill:     &address{City: "bc", Zip: "bz"},
		Tags:     []string{"t"},
		Attrs:    map[string]string{"k": "v"},
		Secret:   "s",
		internal: "i",
	}
}

type node struct {
	Name string `json:"name"`
	Next *node  `json:"next"`
}

type Base struct {
	ID int64 `json:"id"`
}
type base struct {
	ID int64 `json:"id"`
}
type Label string

type withEmbedded struct {
	Base
	Name string `json:"name"`
}
type withEmbeddedPointer struct {
	*Base
	Name string `json:"name"`
}
type withUnexportedEmbedded struct {
	base
	Name string `json:"name"`
}
type withUnexportedNamedEmbedded struct {
	base `json:"b"`
	Name string `json:"name"`
}
type withUnexportedNamedEmbeddedPointer struct {
	*base `json:"b"`
	Name  string `json:"name"`
}
type withNamedEmbedded struct {
	Base `json:"base"`
	Name string `json:"name"`
}
type withEmbeddedLabel struct {
	Label
}

// duplicateName is built with reflect because go vet refuses a struct literal with a repeated json
// name, which is the very thing the type under test must be refused for.
func duplicateName() any {
	typ := reflect.StructOf([]reflect.StructField{
		{Name: "A", Type: reflect.TypeFor[string](), Tag: `json:"a"`},
		{Name: "B", Type: reflect.TypeFor[string](), Tag: `json:"a"`},
	})
	return reflect.New(typ).Interface()
}

// shipFirst has a struct at offset 0, where v1's visited-address check skipped it.
type shipFirst struct {
	Ship address `json:"ship"`
	Name string  `json:"name"`
}

// twoUnsupported meets two unsupported types, so which fault Check reports is up to its walk order.
type twoUnsupported struct {
	A withEmbedded        `json:"a"`
	B withEmbeddedPointer `json:"b"`
}
