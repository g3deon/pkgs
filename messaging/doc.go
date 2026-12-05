// Package messaging lets a service publish events and consume them with at-least-once delivery,
// bounded retries with growing delays, and a dead-letter queue. It holds the types, the settings and
// the rules every implementation keeps, so the in-memory broker used in tests and RabbitMQ in
// production cannot drift apart. A Broker is a Publisher and a Subscriber; a program makes one, passes
// it where it is needed, and closes it at shutdown.
//
// # Usage
//
// A program makes one Broker (memory.New in a test, rabbitmq.Open in production), subscribes its
// queues, publishes after its writes, and closes the broker at shutdown. Here a handler decodes a JSON
// body into its own type, on the in-memory broker:
//
//	ctx := context.Background()
//	broker, err := memory.New(messaging.Config{}, slog.New(slog.DiscardHandler))
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer broker.Close(ctx)
//
//	// A queue is <service>.<purpose>; JSON decodes the body into the handler's own type.
//	type payment struct {
//		OrderID string `json:"orderID"`
//	}
//	err = broker.Subscribe(ctx, messaging.Subscription{
//		Queue:  "orders.markPaid",
//		Topics: []string{"payment.captured"},
//		Handler: messaging.JSON(func(_ context.Context, msg messaging.Message, p payment) error {
//			fmt.Printf("paid order %s (message %s, attempt %d)\n", p.OrderID, msg.ID, msg.Attempt)
//			return nil
//		}),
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
//	// Wait is the memory broker's: a test calls it instead of sleeping.
//	if err := broker.Wait(ctx); err != nil {
//		fmt.Println(err)
//	}
//	// Output: paid order 7 (message evt-1, attempt 1)
//
// Runnable example: tests/units/messaging/example_test.go (Example).
//
// # Delivery
//
// A delivery is acknowledged only after its handler returned nil, or after its copy is safely in a
// delay queue or the dead-letter queue, so a message is not lost. A handler may therefore see a message
// more than once, after a lost connection, a crash, or a crash between the copy and the acknowledgement:
// the consumer deduplicates on Message.ID, which is the same on every attempt and every redelivery, or
// makes the write itself idempotent (a versioned update, INSERT ... ON CONFLICT DO NOTHING). Publish
// with a meaningful ID when one exists, such as the event's own snowflake; the generated one only
// covers a re-publish of the same Message value. There is no ordering: concurrent handlers, retries
// and redeliveries reorder messages.
//
// A failed handler is tried again after RetryDelays[i], on attempt i+2, in its own queue only (never
// fanned out again to other queues bound to the topic). With the default delays a message is tried 5
// times. Retries are set per queue: Subscription.RetryDelays is that queue's own backoff (and so its own
// number of attempts, len+1), and a subscription that leaves it empty takes the broker's
// Config.RetryDelays, the service-wide default. Only the retries are per queue: Concurrency and
// HandlerTimeout stay the broker's. Queues are made only by Subscribe; changing a queue's delays between
// deployments applies from the next Subscribe, and a message already waiting for a retry still comes
// back to its queue. After the last attempt, or after one permanent failure, the message goes to the queue's
// dead-letter queue with its attempt count and the number of the last error's fault code in the
// headers below. Every subscription whose topics include the message's topic gets its own copy; the
// replicas of a service share one queue and compete for it. A topic with no subscription accepts the
// message and drops it.
//
// The headers this package sets are HeaderTopic ("x-messaging-topic"), HeaderAttempt
// ("x-messaging-attempt", decimal text), and on a dead letter HeaderReason ("x-messaging-reason":
// "permanent" or "exhausted"), HeaderError ("x-messaging-error": the fault code number as decimal
// text, never the message or its pairs) and HeaderQueue ("x-messaging-queue"). A published message may
// not set a header whose key starts with "x-messaging-", is "x-death" or starts with "x-first-death-"
// or "x-last-death-", in any case: RabbitMQ writes the last three itself and a delivery drops them,
// so memory and RabbitMQ give a handler the same headers. A delivered message's Headers are exactly
// what the publisher set, in a map that is never nil (empty when the publisher set none, so a handler may
// write to it): the broker consumes HeaderTopic and HeaderAttempt (into Topic and Attempt)
// and a handler never sees an "x-messaging-" key. Only a dead letter, read through a driver's own
// means, keeps them, with HeaderReason, HeaderError and HeaderQueue. Publish ignores Message.Attempt
// (the broker numbers the attempts), and a delivery's is 1 or more.
//
// # Handlers
//
// A Handler returns nil when the work is done. Any other result is a failure, which Process (the one
// function every implementation calls on a delivery) turns into an Outcome. Each rule is checked in
// this order, and the first that applies decides:
//
//	handler result                                   Action      then
//	-----------------------------------------------  ----------  ------------------------------------
//	nil, even if shutdown began meanwhile            Ack
//	a failure while the subscriber's context is done Requeue     not counted, not dead-lettered
//	Permanent(err), or an outermost InvalidArgument  DeadLetter  reason "permanent"
//	a failure on attempt n of len(RetryDelays)       Retry       after RetryDelays[n-1], attempt n+1
//	any other failure on the last attempt            DeadLetter  reason "exhausted"
//
// RetryDelays there is the subscription's, or the broker's when the subscription has none. Attempt 1 is
// the first delivery, so with the default delays a message is tried 5 times. A message
// whose Attempt is below 1, from a producer that does not set it, is attempt 1. A redelivery after a
// lost connection or a crash is not an attempt, because the handler did not fail. Only the outermost
// fault's kind counts: a use case that wraps a validation error in a retryable code of its own asked
// for a retry. NotFound, FailedPrecondition and AlreadyExists are retried, since another event may not
// have arrived yet; a use case that knows a transition can never succeed returns Permanent.
//
// The handler gets a context that ends after HandlerTimeout; one that returns after that deadline has
// failed with ErrHandlerTimeout (the pair "timeout"), wrapping its own error, except that a late
// Permanent or InvalidArgument failure still dead-letters as permanent with its own code, and a late
// panic still reports ErrPanic, since those say more than "ran out of time". A handler that ignores
// its context keeps its slot until it returns, because Process does not return before it does. A
// panic is recovered and becomes ErrPanic (the pairs "panic" and "stack"), retried like any error; it
// never stops the subscriber or the process. ErrPanic, ErrHandlerTimeout and ErrDecode are what a
// failure is logged as, and their numbers 90810, 90811 and 90812 are what a dead letter's HeaderError
// holds; an error that is not a fault holds 12.
//
// A dead letter is the message as delivered, with Attempt the number of attempts made, plus
// HeaderReason, HeaderQueue and HeaderError. HeaderError is only the number: the error's text, pairs,
// cause and stack stay in the log, since a dead-letter queue can be read by more people than the logs.
// A Retry's message is a copy with Attempt+1 and no dead-letter headers, even when the delivery arrived
// with some. Neither shares Headers or Body with the delivery. The handler gets its own copy of Headers,
// so editing them changes nothing that is sent on; Body is shared with it, not copied (it can be 1 MiB),
// and a handler must not write to it.
//
// JSON adapts a handler that wants a decoded payload: the body is decoded with encoding/json into a
// new T, unknown fields are accepted, and a body that does not decode is Permanent(ErrDecode), since
// the same bytes will never decode later. The ErrDecode fault has the pairs "topic", "type" (what
// reflect.Type.String gives for T: the package's name, not its path, and the type's name, such as
// "messaging_test.blindPayment", "[]order.Line" or "map[string]int") and "reason": "Wrong type" (a value
// the Go type cannot hold) with "field", the path from the body to the value in the type's own names,
// joined by dots ("line.unitPrice"): each name is the one in the json tag, or the Go field's name when
// there is none, never the spelling the payload used (JSON matches keys without regard to case, so a
// payload's "ORDERID" is reported as "orderID"). It never holds a map key, a slice index or a byte of the
// payload. The other reason is "Malformed JSON", which covers every other decode error: a syntax error,
// truncated input or an empty body. The decoder's own error is not wrapped, because it can quote a byte of
// the payload. A Permanent inside another fault, such as fault.Wrap(messaging.Permanent(err), code), still
// dead-letters as permanent, and the dead letter's HeaderError is the outer fault's number.
//
// The body is decoded once, and a type's UnmarshalJSON, UnmarshalJSONFrom or UnmarshalText runs once.
// On json v1 (GOEXPERIMENT=nojsonv2, or Go 1.26) the pair is the decoder's own Field, which holds only
// the type's names (and, for a type's own UnmarshalJSON, the Field that method returned, with the holder's
// path in front of it). On json v2 (Go 1.27's default) the Field is the payload's own path, with its
// spelling, its indexes and its map keys, joined by dots, so the pair is built from the type, and it is
// present only when the path is exact by construction: no type in T decodes itself and the decoder's Field
// has one reading over T; otherwise it is absent. "No type in T decodes itself" means that no type
// reachable from T, through pointers, slices, arrays, maps (their keys too) and struct fields (embedded
// ones included), has json.Unmarshaler, encoding/json/v2's UnmarshalerFrom or encoding.TextUnmarshaler,
// and so a method's own error (whose Field is relative to its type, or whatever the method chose) cannot
// reach the pair. time.Time is the one exception: it has UnmarshalJSON, but json v2 decodes it with its
// own code and its errors carry json's own path. "One reading" means that the dotted Field can be split
// into struct fields, slice indexes and map keys (a key or a tag may hold a dot) in exactly one way, and
// that way ends on the type of the value that failed; a Field that reads two ways, or none, or is longer
// than 1024 bytes, gives no pair. So on json v2 a type that decodes itself (currency.Amount, json.Number,
// a type with its own UnmarshalJSON) anywhere in T leaves every "Wrong type" of that T without a pair,
// including the ones of other members.
//
// The pair "field" is also left out, and a "Wrong type" has no field, when no struct field is on the
// path to the value: the wrong value is the body itself ([1] for a struct) or an element of a slice or a
// map whose type is not a struct ("[1,\"x\"]" for []int, {"k":"x"} for map[string]int). On Go 1.26
// built with GOEXPERIMENT=jsonv2 it is always left out.
//
// Go 1.27's json v2 (the default) and json v1 (GOEXPERIMENT=nojsonv2, or Go 1.26) differ in these ways
// that the pair and the reason show:
//
//   - A field of an embedded struct is named by its own name on json v2 ("id") and by the embedded
//     type's name in front of it on json v1 ("Base.id", and "inner.Deep.id" for an unexported embedded
//     type): a Go name, never the payload's.
//   - A bad value of a field with the tag option ",string" (the text is no number, or the value is not
//     quoted), a number for a time.Time and a string that is no number for a json.Number are
//     "Wrong type" on json v2 (with its field, except for a json.Number, which decodes itself), and
//     "Malformed JSON" on json v1.
//   - A nil embedded pointer to an unexported struct that the body has a member for ({"e":1} for a type
//     with an embedded *emb that has the field "e") is "Wrong type" on json v2, with no pair (the error
//     names the root's type, and no reading of "e" ends on it), and "Malformed JSON" on json v1.
//   - A struct with a field whose tag has the option ",format:" is refused on json v2 for every body, the
//     empty object included, as "Wrong type" with no pair (json v2 reports an unsupported format, and its
//     legacy mode does not hide it); json v1 ignores the option and decodes the body.
//
// # Names and limits
//
// A topic, a queue and a driver's exchange are names (ValidName): dot-separated segments of one or
// more of A-Z, a-z, 0-9, "_" and "-", at most 200 bytes. There are no wildcards. Beyond the name rule:
//
//   - A queue may not end in the segment "dlq" nor have a segment "retry". A driver's exchange may not
//     start with "amq.".
//   - A message ID is 1 to 255 bytes of "!" to "~"; an empty one is replaced by 32 lowercase hex
//     characters from crypto/rand. A body is at most 1048576 bytes. A header key is 1 to 255 bytes
//     (AMQP's short string) and not reserved (see the headers above), and the keys and values of the
//     headers together are at most 65536 bytes.
//   - A subscription has 1 to 64 topics, and a topic listed twice counts once. It needs a handler. Its
//     RetryDelays, when set, have the bounds of the setting below: 1 to 10 items, each 1ms to 24h and a
//     whole number of milliseconds. A zero inside a non-empty list is not the default: it is "below the
//     minimum" (only an empty or nil list takes the default).
//   - Concurrency is 1 to 256 handlers per subscription (default 8). HandlerTimeout is 1ms to 15m
//     (default 30s). RetryDelays has 1 to 10 items, each 1ms to 24h and a whole number of
//     milliseconds (default 1s, 10s, 1m, 10m). A zero field, including an explicit 0 or an empty list
//     in the environment or the YAML file, takes the default; but a zero item inside a non-empty list of
//     delays (1s,0) is not replaced: it is refused as "below the minimum". Config has env, yaml and default tags
//     (MESSAGING_CONCURRENCY, MESSAGING_HANDLER_TIMEOUT and MESSAGING_RETRY_DELAYS), so config fills it
//     with the rest of the settings.
//
// # Faults
//
// When several rules are broken, the first of these checks names the reason. A name is checked for
// empty, too long, wildcard, then malformed. A wildcard is a "*" or a "#" anywhere in the name, also
// inside a segment ("order.*x", "or#der.paid"), and it is named even when the name is malformed in other
// ways too ("a..*"). PrepareMessage checks Topic, ID, Body, then Headers: each
// key for empty, reserved, then too long, and afterwards the total size. When several keys fail, which
// key is named, and so which reason, is unspecified (the map is not sorted); Subscription.Validate
// checks Handler, Queue, Topics, then RetryDelays (as Config.Resolve checks its own, with the same
// reasons); Config.Resolve checks Concurrency, HandlerTimeout, then RetryDelays (the count, then each delay for
// below the minimum, above the maximum and not whole milliseconds).
//
// The log lines of an implementation write the pair "delay" of a retry as a slog.Duration, so how it
// reads depends on the handler: logger writes Duration.String ("1m0s"), and slog's own JSON handler an
// integer of nanoseconds (60000000000).
//
// Every failure is a fault of module 908 (ErrInvalidConfig 90801 to ErrShutdownTimeout 90813), and none
// is meant for a client: a use case wraps a failed Publish in its own error. A refusal never carries
// the value that was refused, because a topic, a header or a setting could hold a secret, only the
// pairs below, whose values come from these closed sets:
//
//   - PrepareMessage returns ErrInvalidMessage with the pair "field" ("Topic", "ID", "Body" or
//     "Headers") and the pair "reason": "empty", "too long", "malformed" or "wildcard" for a topic;
//     "too long" or "not printable ASCII" for an ID; "too large" for a body; "empty", "reserved
//     prefix" or "too long" for a header key, or "too large" for the headers' total size.
//   - Subscription.Validate returns ErrInvalidSubscription with "field" ("Handler", "Queue", "Topics"
//     or "RetryDelays") and "reason": "missing" for a nil handler or no topics; "empty", "too long",
//     "malformed" or "reserved name" for a queue; "empty", "too long", "malformed" or "too many" for a
//     topic or the topic list; "too many", "below the minimum", "above the maximum" or "not whole
//     milliseconds" for RetryDelays. A wildcard in a queue or a topic is "malformed" here.
//   - JSON returns Permanent(ErrDecode) with "topic", "type" and "reason" ("Malformed JSON" or "Wrong
//     type"), and "field" for the latter when the wrong value is inside the body.
//   - Config.Resolve returns ErrInvalidConfig with "setting" ("Concurrency", "HandlerTimeout" or
//     "RetryDelays") and "reason": "below the minimum", "above the maximum", "too many" (RetryDelays
//     only) or "not whole milliseconds" (RetryDelays only).
package messaging
