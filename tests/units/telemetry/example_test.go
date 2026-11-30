package telemetry_test

import (
	"context"
	"fmt"
	"log/slog"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/telemetry"
)

// findOrder stands in for a repository call that finds nothing.
func findOrder(_ context.Context, id int) error {
	return fault.New(errOrderNotFound, "orderID", id)
}

func Example() {
	tel, err := telemetry.New(telemetry.Config{}, telemetry.Service{Name: "api"}, slog.New(slog.DiscardHandler))
	if err != nil {
		panic(err)
	}
	defer tel.Shutdown(context.Background())

	tracer := telemetry.NewTracer(tel.TracerProvider(), "orders")
	ctx, span := tracer.Start(context.Background(), "orders.createOrder", "orderID", 42)
	defer span.End()

	// Err records the failure on the span when it is the system's and returns it unchanged.
	fmt.Println(span.Err(findOrder(ctx, 42)))
	// Output: 30701 Order not found orderID=42
}
