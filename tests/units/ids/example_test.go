package ids_test

import (
	"fmt"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/ids"
)

func Example() {
	list, err := ids.ParseList("12,7,12,99", 50)
	fmt.Println(list, err)

	_, err = ids.ParseList("12,07", 50)
	fmt.Println(err)

	_, err = ids.ParseList("1,2,3", 2)
	fmt.Println(err)
	// Output:
	// [12 7 99] <nil>
	// 91701 Invalid ID list reason=Not a decimal number index=1
	// 91702 Too many IDs count=3 max=2
}

func ExampleParseList() {
	list, err := ids.ParseList("12,7,12,99", 50)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(list)
	// Output: [12 7 99]
}

func ExampleParseList_fault() {
	_, err := ids.ParseList("1,,3", 10)
	if fault.Is(err, ids.ErrInvalidList) {
		fmt.Println(fault.CodeOf(err).Number(), fault.CodeOf(err).Kind().Message())
	}
	// Output: 91701 Invalid argument
}
