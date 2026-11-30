// Package snowflake makes the IDs that identify G3deon's entities and carries them across the edges
// of a program. An ID is a positive int64 with the layout Twitter published: 41 bits of milliseconds
// since 2010-11-04T01:42:54.657Z, 10 bits of node (0 to 1023) and 12 bits of sequence (4096 IDs per
// millisecond per node). The 41 bits run out at 2080-07-10T17:30:30.208Z.
//
// Outside the program an ID is its decimal text, and in JSON it is a string, because JavaScript
// numbers lose precision above 2^53: a JSON number is refused, since a browser may already have
// rounded it. Text from a client is parsed strictly (ASCII digits only, no sign, no leading zero),
// so one ID has one spelling. The domain keeps plain int64 values; the ID type is for the edges.
//
// Every failure is a fault of module 905, and none carries the text a client sent.
//
// # Usage
//
// A program makes one Generator at startup and passes it where the domain asks for an ID generator
// (Next() int64); Next panics only once the 41 bits of time run out, in July 2080.
//
//	gen, err := snowflake.New(snowflake.Config{Node: 7})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	id := snowflake.ID(gen.Next())
//	fmt.Println(id > 0, id.Node())
//	// Output: true 7
//
// Runnable examples: tests/units/snowflake/example_test.go.
package snowflake
