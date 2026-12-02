package jcs_test

import (
	"fmt"

	"go.g3deon.com/pkgs/approvals/jcs"
)

func Example() {
	// The canonical form sorts members by UTF-16 code units and drops whitespace.
	canon, err := jcs.Canonicalize([]byte(` {"b":2,"a":{"y":1,"x":[true,null]}} `), 1<<16)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(canon))

	// The strict reader refuses a document with two readings: names that differ only by case, a
	// number that is not an integer.
	_, err = jcs.Parse([]byte(`{"amount":1,"Amount":2}`), 1<<16)
	fmt.Println(err)
	_, err = jcs.Parse([]byte(`{"amount":1.0}`), 1<<16)
	fmt.Println(err)

	// An executor decodes the arguments it runs with Decode, from the bytes that were verified.
	var args struct {
		B int `json:"b"`
	}
	err = jcs.Decode([]byte(`{"b":2}`), 1<<16, &args)
	fmt.Println(args.B, err)
	// Output:
	// {"a":{"x":[true,null],"y":1},"b":2}
	// 91901 The approval receipt is malformed part=json reason=Case-colliding name
	// 91901 The approval receipt is malformed part=json reason=Not an integer
	// 2 <nil>
}
