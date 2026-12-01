// Package memory is a messaging.Broker that lives in the process: every rule of messaging, no network.
// It is for tests and single-process tools, and it keeps the rules a consumer's tests mean something
// about: it runs messaging.Process on every delivery, as the RabbitMQ driver does, so attempts, retry
// delays, permanent failures, panics, handler timeouts and dead letters are decided by the same code,
// and it passes messagingtest.RunConformance with it.
//
// # What it keeps
//
//   - Publish is synchronous: when it returns nil, a copy of the message (its own Body and Headers) is in
//     every queue subscribed to the topic. A topic with no subscription accepts the message and drops it.
//   - A subscription has Concurrency workers, so no more than that many of its handlers run at once. A
//     queue is subscribed once per broker: a second Subscribe to it is ErrInvalidSubscription ("already
//     subscribed").
//   - A failed handler is retried in its own queue after the step's delay (the subscription's own
//     RetryDelays, or the broker's when it has none), with Attempt+1, and then
//     dead-lettered as messaging's documentation says. DeadLetters gives a queue's dead letters, as
//     copies.
//   - Close stops delivering, waits for the deliveries in flight (taken by a worker and not yet settled:
//     the handler and what follows it) until its context ends, and cancels the handlers' contexts when
//     it does (ErrShutdownTimeout). While it waits, Subscribe is refused and Publish is
//     accepted (a running handler may publish a follow-up), though nothing more is delivered. When
//     Close calls overlap, the earliest deadline ends the handlers and every overlapping call returns
//     ErrShutdownTimeout if a handler was interrupted, whichever deadline it was.
//   - Dead letters are kept for the broker's life, up to 1 MiB each (the message's size limit), and
//     stay readable through DeadLetters after Close. A long-lived broker that dead-letters a lot
//     grows without bound, which a test's broker never does.
//
// # What it does not do
//
//   - There is no persistence. Close drops what is still queued or waiting for a retry, and a message
//     published to a broker that is never subscribed is gone. A test calls Wait before it closes.
//   - Retries wait on timers of the process, so a delay is measured from the moment the failing handler
//     returned and is never shorter than the step; there is no redelivery after a lost connection,
//     since there is no connection.
//
// # Wait
//
// Wait returns once nothing is queued, running or waiting for a retry, or when its context ends
// (ErrCanceled or ErrTimeout with the pair "op" "wait"). A test publishes, calls Wait and then reads
// what its handlers did, with no sleep. A handler that calls Wait blocks until its own context ends,
// because it counts itself as running: Wait cannot return while the handler that called it has not. A message retried with the default delays keeps Wait waiting
// for 1 s, 10 s and so on, so a test that checks a retry sets short RetryDelays.
//
// # Logs
//
// The broker logs through the *slog.Logger it was given, with the messaging design's events and keys
// and never a body or a header value: "messaging.message.retried" (warn) with queue, topic, messageID,
// attempt (the one that failed), delay and error; "messaging.message.deadLettered" (error) with queue,
// topic, messageID, attempt (the number made), reason and error; and "messaging.message.requeued"
// (debug) with queue, topic and messageID. A success logs nothing. "delay" is a slog.Duration: the pair
// reads "1m0s" through the logger package and as an integer of nanoseconds through slog's JSON handler.
//
// # Usage
//
// A handler that returns an error no retry can fix, and the dead letter it leaves:
//
//	ctx := context.Background()
//	broker, err := memory.New(messaging.Config{}, slog.New(slog.DiscardHandler))
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer broker.Close(ctx)
//
//	// An error no retry can fix goes straight to the dead-letter queue.
//	err = broker.Subscribe(ctx, messaging.Subscription{
//		Queue:  "orders.markPaid",
//		Topics: []string{"payment.captured"},
//		Handler: func(context.Context, messaging.Message) error {
//			return messaging.Permanent(errors.New("order not found"))
//		},
//	})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//
//	err = broker.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "payment.captured", Body: []byte(`{"orderID":"7"}`)})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	if err := broker.Wait(ctx); err != nil {
//		fmt.Println(err)
//		return
//	}
//	dead := broker.DeadLetters("orders.markPaid")[0]
//	fmt.Println(dead.Headers[messaging.HeaderReason], dead.Headers[messaging.HeaderError])
//	// Output: permanent 12
//
// Runnable example: tests/units/messaging/example_test.go (Example_deadLetter).
package memory
