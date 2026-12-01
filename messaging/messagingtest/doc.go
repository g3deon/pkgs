// Package messagingtest holds what a project and a driver need to test against messaging: RunConformance,
// the suite every messaging.Broker must pass, and Recorder, a Publisher that keeps what a use case
// published. It lives in a shipped package so that the in-memory broker's tests, a driver's integration
// tests and a project's own can all run the same rules, and it defines no fault codes of its own: it
// uses the kinds (fault.NotFound, fault.InvalidArgument) as codes.
//
// # Recorder
//
// A use case that publishes asks for a messaging.Publisher. Its unit test gives it a Recorder and reads
// back the messages, which are copies. The zero value is ready to use; set Err before the first Publish
// to make every Publish fail with it and keep nothing. A Recorder keeps a message exactly as given, so
// an empty ID stays empty.
//
//	payOrder := func(ctx context.Context, events messaging.Publisher, orderID string) error {
//		body := fmt.Sprintf(`{"orderID":%q}`, orderID)
//		return events.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte(body)})
//	}
//
//	var events messagingtest.Recorder
//	if err := payOrder(context.Background(), &events, "7"); err != nil {
//		fmt.Println(err)
//		return
//	}
//	sent := events.Messages()[0]
//	fmt.Println(sent.Topic, sent.ID, string(sent.Body))
//	// Output: order.paid evt-1 {"orderID":"7"}
//
// Runnable example: tests/units/messaging/example_test.go.
//
// # RunConformance
//
// An implementation passes a function that builds a Harness: a broker made with the settings the subtest
// asks for, and a way to read a queue's dead letters. The function registers its own cleanup with t
// (Close, and removing what the broker declared), and the harness's DeadLetters must keep working after
// Broker is closed. The suite polls DeadLetters and reads it again after Close, so a read must not
// consume: a RabbitMQ harness browses q.dlq and never gets and acks from it. Many subtests close the
// broker themselves, to see their handlers' final counts, so the cleanup's Close is a second Close and
// must expect nil. The suite calls it once per subtest, runs the subtests one after another, and gives
// each its own queue and topic names (conf-<8 random hex>.<purpose> and conf-<8 random hex>.<event>ed),
// so one shared broker serves them all. While waiting for Close to begin, a few subtests also subscribe
// to throwaway queues named conf-<hex>.probe<n>, which no one publishes to.
//
// The base settings are Concurrency 4, HandlerTimeout 2s and RetryDelays 100ms and 200ms, so a message
// has three attempts. A subtest whose handlers block on a test gate uses HandlerTimeout 30s, so that
// only the test ends them (ConcurrencyCap also uses Concurrency 3), and the HandlerTimeout subtest
// uses 200ms.
//
// The suite is made to run against a real broker as well as memory:
//
//   - It waits by polling every 10ms, up to 10s, and fails with what it was waiting for. It never
//     sleeps to give something time to happen.
//   - It checks that something does not happen only where the implementation has already decided:
//     after a dead letter appears, after a handler it waited for has finished, or after Close has
//     returned and so waited for every handler.
//   - It checks a delay only as a lower bound of 80% of the step, measured from the time the failing
//     handler returned to the time the next attempt began.
//   - It releases every handler it blocked when the subtest ends.
//
// The subtests, by name:
//
//   - RoundTrip: the handler sees the published ID, topic and body, Attempt 1, and exactly the headers
//     the publisher set (no x-messaging-* key), in a non-nil map.
//   - HandlerMayAddHeaders: a message published without headers reaches the handler with a non-nil
//     Headers map it may write to; the handler is acknowledged once and nothing is dead-lettered.
//   - GeneratedID: a message published without an ID arrives with 32 lowercase hex characters.
//   - PublishIgnoresAttempt: a message published with Attempt 7 reaches the handler with Attempt 1.
//   - FanOut: two queues on one topic each get the message once.
//   - OnlySubscribedTopics: a queue gets only the topics it subscribed to.
//   - PublishWithoutSubscriber: Publish to a topic nobody subscribed to returns nil.
//   - EachMessageOnceWithoutFailures: 100 messages are each handled exactly once.
//   - RetryThenSuccess: a handler that fails twice sees attempts 1, 2, 3 with the same ID and exactly
//     the published headers every time, after the delays, and nothing is dead-lettered.
//   - RetryStaysInItsQueue: a retry goes back to the failing queue only, not to every queue bound to
//     the topic (checked with Concurrency 1 and a marker message published after the retry).
//   - SubscriptionRetryDelays: a subscription with its own RetryDelays (one delay, not one of the base
//     ones) on a broker whose default has more steps always fails: the handler runs exactly twice, the
//     second attempt starts after that delay (as a lower bound), and the dead letter has Attempt 2 and
//     HeaderReason "exhausted".
//   - ExhaustedDeadLetter: three failures give one dead letter with Attempt 3, HeaderReason
//     "exhausted", HeaderError the number of the last error's code, HeaderQueue the queue, and the
//     original body and headers.
//   - PermanentDeadLetter, InvalidArgumentDeadLetter: one call, then a dead letter with HeaderReason
//     "permanent" (and HeaderError 12 for a plain error, 2 for InvalidArgument).
//   - PanicRetriedThenDeadLetter: a handler that always panics is retried and dead-lettered with
//     HeaderError 90810, and the queue goes on working.
//   - HandlerTimeout: a handler that outlasts HandlerTimeout sees context.DeadlineExceeded, is retried,
//     and is dead-lettered with HeaderError 90811.
//   - DeadLetterHoldsNoErrorContext: the pairs of an error are in no header of the dead letter.
//   - ConcurrencyCap: no more than Concurrency handlers of a subscription run at once, and all of them
//     can.
//   - SubscribeContextOnlyBoundsDeclaration: cancelling Subscribe's context after it returns does not
//     stop consumption.
//   - CloseWaitsForHandlers: Close returns only after a running handler has returned, and the handler's
//     context does not end while Close waits.
//   - CloseLetsHandlersPublish: during Close, a running handler's Publish returns nil.
//   - CloseDeadline: when Close's context ends first, Close returns ErrShutdownTimeout wrapping
//     context.DeadlineExceeded, the handler's context is canceled, Publish and Subscribe return
//     ErrClosed and a second Close returns nil.
//   - ClosedBroker: after Close, Publish and Subscribe return ErrClosed and a second Close returns nil.
//   - SubscribeWhileClosing: while Close waits, Subscribe returns ErrClosed and Publish returns nil.
//   - InvalidMessage, InvalidSubscription: the validation faults, and one queue subscribed twice.
//   - PublishEndedContext: an ended context returns ErrCanceled or ErrTimeout, wrapping the context's
//     error.
//
// A project does not need RunConformance: it is for the implementations of messaging.Broker.
package messagingtest
