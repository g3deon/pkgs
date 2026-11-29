// Package fault gives a program's errors a number instead of a sentence: a fault carries a code, a
// common kind that says who caused it, context pairs for the logs and public metadata for the
// client, so every layer can decide what to do with it without parsing text.
//
// A code is MMMEE: a three-digit module and a two-digit error, as 10801 is error 01 of module 108.
// Each code is defined once, at program start, with Define.
//
//	var (
//		ErrOrderNotFound = fault.Define(10801, fault.NotFound, "Order not found")
//		ErrCannotSave    = fault.Define(10802, fault.Internal, "Cannot save an order")
//	)
//
//	func Find(id string) error {
//		return fault.New(ErrOrderNotFound, "orderID", id)
//	}
//
//	if err := Find("A1"); fault.Is(err, ErrOrderNotFound) {
//		// err.Error() is "10801 Order not found orderID=A1"
//	}
package fault
