//go:build integration

package rabbitmq_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// paid is the payload of the payment.captured event, which the service that consumes it defines.
type paid struct {
	OrderID string `json:"orderID"`
}

// Example opens a broker, consumes payment.captured on the queue orders.markPaid and publishes one
// event. The settings come from config in a program; here they are written out.
func Example() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	logger := slog.New(slog.DiscardHandler)
	exchange := uniqueExchange()
	broker, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: baseURL, Exchange: exchange}, logger)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer cleanupExample(exchange)

	handled := make(chan string, 1)
	err = broker.Subscribe(ctx, messaging.Subscription{
		Queue:  "orders.markPaid",
		Topics: []string{"payment.captured"},
		Handler: messaging.JSON(func(_ context.Context, msg messaging.Message, v paid) error {
			handled <- fmt.Sprintf("paid order %s (message %s, attempt %d)", v.OrderID, msg.ID, msg.Attempt)
			return nil
		}),
	})
	if err != nil {
		fmt.Println(err)
		return
	}

	err = broker.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "payment.captured", Body: []byte(`{"orderID":"7"}`)})
	if err != nil {
		fmt.Println(err)
		return
	}
	select {
	case line := <-handled:
		fmt.Println(line)
	case <-ctx.Done():
		fmt.Println("timed out")
	}

	// Close waits for running handlers; a program gives it what its platform allows.
	closeCtx, stop := context.WithTimeout(context.Background(), 25*time.Second)
	defer stop()
	if err := broker.Close(closeCtx); err != nil {
		fmt.Println(err)
	}
	// Output: paid order 7 (message evt-1, attempt 1)
}

// cleanupExample deletes what Example declared. An example has no *testing.T, so a failure goes to stderr.
func cleanupExample(exchange string) {
	ch, err := admin.Channel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "example cleanup:", err)
		return
	}
	defer ch.Close()
	for _, name := range []string{"orders.markPaid", "orders.markPaid.dlq", "orders.markPaid.retry.1s", "orders.markPaid.retry.10s", "orders.markPaid.retry.60s", "orders.markPaid.retry.600s"} {
		if _, err := ch.QueueDelete(name, false, false, false); err != nil {
			fmt.Fprintln(os.Stderr, "example cleanup:", err)
			return
		}
	}
	if err := ch.ExchangeDelete(exchange, false, false); err != nil {
		fmt.Fprintln(os.Stderr, "example cleanup:", err)
	}
}
