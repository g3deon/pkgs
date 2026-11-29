package encryption_test

import (
	"fmt"
	"strings"

	"go.g3deon.com/pkgs/encryption"
)

func Example() {
	ring, err := encryption.NewKeyring("k1:" + A.text)
	if err != nil {
		fmt.Println(err)
		return
	}
	sealed := ring.Seal("001-1234567-8", "users.national_id")
	opened, err := ring.Open(sealed, "users.national_id")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(encryption.IsSealed(sealed))
	fmt.Println(opened)
	// Output:
	// true
	// 001-1234567-8
}

func Example_rotation() {
	old, _ := encryption.NewKeyring("k1:" + A.text)
	sealed := old.Seal("001-1234567-8", "users.national_id")

	rotated, err := encryption.NewKeyring("k2:" + B.text + ",k1:" + A.text)
	if err != nil {
		fmt.Println(err)
		return
	}
	opened, err := rotated.Open(sealed, "users.national_id")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(opened)
	fmt.Println(strings.HasPrefix(rotated.Seal(opened, "users.national_id"), "enc:v1:k2:"))
	// Output:
	// 001-1234567-8
	// true
}

func Example_index() {
	x, err := encryption.NewIndex(A.text)
	if err != nil {
		fmt.Println(err)
		return
	}
	const phone, purpose = "18095550100", "users.phone"
	fmt.Println(x.Of(phone, purpose) == x.Of(phone, purpose))
	fmt.Println(x.Matches(x.Of(phone, purpose), phone, purpose))
	// Output:
	// true
	// true
}
