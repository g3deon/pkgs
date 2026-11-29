package fieldmask_test

import (
	"fmt"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/fieldmask"
)

type updateOrder struct {
	Name string  `json:"name"`
	Note string  `json:"note"`
	Ship address `json:"ship"`
}

// A PATCH names the fields it changes. Keep clears what the client sent but did not name, and
// Covers tells the update which fields to take from the body, an empty Name included.
func Example() {
	m, _ := fieldmask.Parse("name,ship.city")
	body := updateOrder{Name: "", Note: "x", Ship: address{City: "Lima", Zip: "1"}}
	if err := m.Keep(&body); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%+v\n", body)
	fmt.Println(m.Covers("name"))
	fmt.Println(m.Covers("note"))
	// Output:
	// {Name: Note: Ship:{City:Lima Zip:}}
	// true
	// false
}

// A typo is a fault that names the path, never a silent clear of the field the client meant.
func Example_unknownPath() {
	m, _ := fieldmask.Parse("nmae")
	err := m.Check(updateOrder{})
	fmt.Println(fault.FieldsOf(err)["nmae"])
	fmt.Println(fault.Is(err, fault.InvalidArgument))
	// Output:
	// Unknown field
	// true
}
