package logger_test

import (
	"context"
	"os"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/logger"
)

// No Output comment in these examples: every line starts with the time of day, so they are compiled
// but not compared.

func Example() {
	ctx := context.Background()
	l, err := logger.New(os.Stdout, logger.Config{Level: "debug", Format: "pretty"})
	if err != nil {
		panic(err)
	}

	l.InfoContext(ctx, "app.ready", "port", 8080)
}

func Example_fault() {
	ctx := context.Background()
	l, err := logger.New(os.Stdout, logger.Config{Format: "pretty"})
	if err != nil {
		panic(err)
	}

	// errSave is a fault.Code; the fault's number, message and context print as error.* keys.
	saveErr := fault.New(errSave, "orderID", 42)
	l.ErrorContext(ctx, "orders.createOrder.saveFailed", "correlationID", "c-91", "error", saveErr)
}

func Example_json() {
	l, err := logger.New(os.Stdout, logger.Config{})
	if err != nil {
		panic(err)
	}

	l.With("service", "orders").Info("app.ready")
}
