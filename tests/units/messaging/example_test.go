package messaging_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/memory"
	"go.g3deon.com/pkgs/messaging/messagingtest"
)

func Example() {
	ctx := context.Background()
	broker, err := memory.New(messaging.Config{}, slog.New(slog.DiscardHandler))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer broker.Close(ctx)

	// A queue is <service>.<purpose>; JSON decodes the body into the handler's own type.
	type payment struct {
		OrderID string `json:"orderID"`
	}
	err = broker.Subscribe(ctx, messaging.Subscription{
		Queue:  "orders.markPaid",
		Topics: []string{"payment.captured"},
		Handler: messaging.JSON(func(_ context.Context, msg messaging.Message, p payment) error {
			fmt.Printf("paid order %s (message %s, attempt %d)\n", p.OrderID, msg.ID, msg.Attempt)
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
	// Wait is the memory broker's: a test calls it instead of sleeping.
	if err := broker.Wait(ctx); err != nil {
		fmt.Println(err)
	}
	// Output: paid order 7 (message evt-1, attempt 1)
}

func Example_deadLetter() {
	ctx := context.Background()
	broker, err := memory.New(messaging.Config{}, slog.New(slog.DiscardHandler))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer broker.Close(ctx)

	// An error no retry can fix goes straight to the dead-letter queue.
	err = broker.Subscribe(ctx, messaging.Subscription{
		Queue:  "orders.markPaid",
		Topics: []string{"payment.captured"},
		Handler: func(context.Context, messaging.Message) error {
			return messaging.Permanent(errors.New("order not found"))
		},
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
	if err := broker.Wait(ctx); err != nil {
		fmt.Println(err)
		return
	}
	dead := broker.DeadLetters("orders.markPaid")[0]
	fmt.Println(dead.Headers[messaging.HeaderReason], dead.Headers[messaging.HeaderError])
	// Output: permanent 12
}

func ExampleRecorder() {
	// A use case asks for a messaging.Publisher; its test gives it a Recorder and reads back what it sent.
	payOrder := func(ctx context.Context, events messaging.Publisher, orderID string) error {
		body := fmt.Sprintf(`{"orderID":%q}`, orderID)
		return events.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte(body)})
	}

	var events messagingtest.Recorder
	if err := payOrder(context.Background(), &events, "7"); err != nil {
		fmt.Println(err)
		return
	}
	sent := events.Messages()[0]
	fmt.Println(sent.Topic, sent.ID, string(sent.Body))
	// Output: order.paid evt-1 {"orderID":"7"}
}
