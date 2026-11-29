package fault_test

import (
	"errors"
	"fmt"

	"go.g3deon.com/pkgs/fault"
)

// Codes of the examples; module 302 belongs to them. A module defines its codes once, as package
// variables, and every file of the module uses them.
var (
	errExOrderNotFound = fault.Define(30201, fault.NotFound, "Order not found")
	errExPublish       = fault.Define(30202, fault.Internal, "Cannot publish an order event")
	errExInvalidOrder  = fault.Define(30203, fault.InvalidArgument, "The order is invalid")
)

// A fault is a code and the context that explains it, as key-value pairs.
func Example() {
	err := fault.New(errExOrderNotFound, "orderID", 42)

	fmt.Println(err)
	// Output: 30201 Order not found orderID=42
}

// Wrap keeps the error underneath as the cause, and Is finds the code through the chain.
func Example_wrap() {
	err := fault.Wrap(errors.New("dial tcp: refused"), errExPublish, "op", "BrokerPublisher.Publish")

	fmt.Println(err)
	fmt.Println(fault.Is(err, errExPublish))
	// Output:
	// 30202 Cannot publish an order event op=BrokerPublisher.Publish: dial tcp: refused
	// true
}

// Fields is the cause of a validation failure: the client reads which field is wrong, and Expected
// tells the caller to answer with a 4xx and not to alert anyone.
func Example_validation() {
	err := fault.Wrap(fault.Fields{"items": "At least one item"}, errExInvalidOrder)

	fmt.Println(fault.FieldsOf(err)["items"])
	fmt.Println(fault.Expected(err))
	// Output:
	// At least one item
	// true
}

// A kind matches every code of the kind, so a caller decides by kind without knowing the module.
func Example_kind() {
	err := fault.New(errExOrderNotFound)

	fmt.Println(fault.Is(err, fault.NotFound))
	fmt.Println(fault.Is(err, fault.Internal))
	// Output:
	// true
	// false
}
