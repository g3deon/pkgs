package password_test

import (
	"context"
	"fmt"
	"strings"

	"go.g3deon.com/pkgs/password"
)

func Example() {
	h, err := password.New(password.Config{})
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()

	encoded, err := h.Hash(ctx, "correct horse battery staple")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$"))
	fmt.Println(h.Verify(ctx, "Tr0ub4dor&3", encoded))
	fmt.Println(h.Verify(ctx, "correct horse battery staple", encoded))
	// Output:
	// true
	// 90603 The password does not match
	// <nil>
}

func ExampleHasher_NeedsRehash() {
	ctx := context.Background()
	old, _ := password.New(password.Config{Memory: 8192, Iterations: 1})
	current, _ := password.New(password.Config{})

	// A hash made when the settings were lighter still verifies; after a successful login, while the
	// program has the password, it stores a new hash made with today's settings.
	stored, _ := old.Hash(ctx, "correct horse battery staple")
	if err := current.Verify(ctx, "correct horse battery staple", stored); err == nil && current.NeedsRehash(stored) {
		stored, _ = current.Hash(ctx, "correct horse battery staple")
	}
	fmt.Println(current.NeedsRehash(stored))
	// Output: false
}
