package snowflake_test

import (
	"encoding/json"
	"fmt"

	"go.g3deon.com/pkgs/snowflake"
)

func Example() {
	gen, err := snowflake.New(snowflake.Config{Node: 7})
	if err != nil {
		fmt.Println(err)
		return
	}
	id := snowflake.ID(gen.Next())
	fmt.Println(id > 0, id.Node())
	// Output: true 7
}

func ExampleParse() {
	id, err := snowflake.Parse("2127372066616274945")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(id.Time(), id.Node())

	b, err := json.Marshal(struct {
		ID snowflake.ID `json:"id"`
	}{id})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(string(b))

	_, err = snowflake.Parse("01")
	fmt.Println(err)
	// Output:
	// 2026-11-30 12:00:00 +0000 UTC 7
	// {"id":"2127372066616274945"}
	// 90501 Invalid ID reason=Not a decimal number
}
