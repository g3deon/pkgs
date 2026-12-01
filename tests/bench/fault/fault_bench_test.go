package fault_test

import (
	"errors"
	"fmt"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// Module 398 belongs to the benchmarks.
var (
	errNotFound = fault.Define(39801, fault.NotFound, "Order not found")
	errSave     = fault.Define(39802, fault.Internal, "Cannot save the order")
	errRequest  = fault.Define(39803, fault.Unavailable, "The request failed")
)

// The results go to these, so the compiler cannot drop the work that makes them.
var (
	sinkErr  error
	sinkBool bool
	sinkText string
)

var errDriver = errors.New("connection reset by peer")

// chain is a failure as a request usually leaves it: a driver error wrapped by the repository, then
// annotated by the service with fmt.Errorf, then wrapped again by the handler. Is has to walk through
// all three layers to reach the repository's fault.
func chain() error {
	orderID, table := "A1", "orders"
	repo := fault.Wrap(errDriver, errSave, "table", table, "orderID", orderID)
	service := fmt.Errorf("saving the order: %w", repo)
	return fault.Wrap(service, errRequest, "route", "POST /orders")
}

func BenchmarkNew_NoPairs(b *testing.B) {
	b.ReportAllocs()

	for b.Loop() {
		sinkErr = fault.New(errNotFound)
	}
}

func BenchmarkNew_FourPairs(b *testing.B) {
	orderID, customerID, items, paid := "A1", "C9", 3, true
	b.ReportAllocs()

	for b.Loop() {
		sinkErr = fault.New(errNotFound,
			"orderID", orderID,
			"customerID", customerID,
			"items", items,
			"paid", paid,
		)
	}
}

func BenchmarkWrap_StdError(b *testing.B) {
	orderID := "A1"
	b.ReportAllocs()

	for b.Loop() {
		sinkErr = fault.Wrap(errDriver, errSave, "orderID", orderID)
	}
}

func BenchmarkIs_Code(b *testing.B) {
	err := chain()
	b.ReportAllocs()

	for b.Loop() {
		sinkBool = fault.Is(err, errSave)
	}
	if !sinkBool {
		b.Fatal("Is(chain, errSave) = false, want true")
	}
}

func BenchmarkIs_Kind(b *testing.B) {
	err := chain()
	b.ReportAllocs()

	for b.Loop() {
		sinkBool = fault.Is(err, fault.Internal)
	}
	if !sinkBool {
		b.Fatal("Is(chain, Internal) = false, want true")
	}
}

// BenchmarkIs_Miss is the worst case: no layer matches, so the walk reaches the driver's error.
func BenchmarkIs_Miss(b *testing.B) {
	err := chain()
	b.ReportAllocs()

	for b.Loop() {
		sinkBool = fault.Is(err, errNotFound)
	}
	if sinkBool {
		b.Fatal("Is(chain, errNotFound) = true, want false")
	}
}

func BenchmarkError_FourPairs(b *testing.B) {
	orderID, customerID, items, paid := "A1", "C9", 3, true
	err := fault.New(errNotFound,
		"orderID", orderID,
		"customerID", customerID,
		"items", items,
		"paid", paid,
	)
	b.ReportAllocs()

	for b.Loop() {
		sinkText = err.Error()
	}
	if sinkText == "" {
		b.Fatal("Error() is empty")
	}
}

func BenchmarkError_Chain(b *testing.B) {
	err := chain()
	b.ReportAllocs()

	for b.Loop() {
		sinkText = err.Error()
	}
	if sinkText == "" {
		b.Fatal("Error() is empty")
	}
}
