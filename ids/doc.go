// Package ids reads a list of IDs that arrives as text, such as GET /users?ids=12,7,99, a CSV column
// or a setting. ParseList splits a comma-separated list once and strictly: every item is the
// canonical decimal text of a positive int64 (ASCII digits only, no sign, no leading zero, no
// spaces), the same rule snowflake.Parse applies to one ID, so an ID that is valid alone is valid in
// a list and the other way round. Repeats are dropped and the first appearance fixes the order.
//
// The caller chooses a cap, there is no default, and it counts the items as written. It is checked
// first, by counting commas, so a megabyte of text over the cap costs one scan and allocates only
// the fault.
//
// Every failure is a fault of module 917 that the HTTP edge sends to the client as it is, and none
// carries the text given.
//
// # Usage
//
// A handler passes the query's text and its own cap; the first bad item decides the fault.
//
//	list, err := ids.ParseList("12,7,12,99", 50)
//	fmt.Println(list, err)
//
//	_, err = ids.ParseList("12,07", 50)
//	fmt.Println(err)
//
//	_, err = ids.ParseList("1,2,3", 2)
//	fmt.Println(err)
//	// Output:
//	// [12 7 99] <nil>
//	// 91701 Invalid ID list reason=Not a decimal number index=1
//	// 91702 Too many IDs count=3 max=2
//
// Runnable examples: tests/units/ids/example_test.go.
package ids
