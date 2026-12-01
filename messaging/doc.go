// Package messaging lets a service publish events and consume them with at-least-once delivery,
// bounded retries with growing delays, and a dead-letter queue. It holds the types, the settings and
// the rules every implementation keeps, so the in-memory broker used in tests and RabbitMQ in
// production cannot drift apart. A Broker is a Publisher and a Subscriber; a program makes one, passes
// it where it is needed, and closes it at shutdown.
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
// times. After the last attempt, or after one permanent failure, the message goes to the queue's
// dead-letter queue with its attempt count and the number of the last error's fault code in the
// headers below. Every subscription whose topics include the message's topic gets its own copy; the
// replicas of a service share one queue and compete for it. A topic with no subscription accepts the
// message and drops it.
//
// The headers this package sets are HeaderTopic ("x-messaging-topic"), HeaderAttempt
// ("x-messaging-attempt", decimal text), and on a dead letter HeaderReason ("x-messaging-reason":
// "permanent" or "exhausted"), HeaderError ("x-messaging-error": the fault code number as decimal
// text, never the message or its pairs) and HeaderQueue ("x-messaging-queue"). A published message may
// not set a header whose key starts with "x-messaging-", in any case.
//
// # Names and limits
//
// A topic, a queue and a driver's exchange are names (ValidName): dot-separated segments of one or
// more of A-Z, a-z, 0-9, "_" and "-", at most 200 bytes. There are no wildcards. Beyond the name rule:
//
//   - A queue may not end in the segment "dlq" nor have a segment "retry". A driver's exchange may not
//     start with "amq.".
//   - A message ID is 1 to 255 bytes of "!" to "~"; an empty one is replaced by 32 lowercase hex
//     characters from crypto/rand. A body is at most 1048576 bytes. A header key is not empty.
//   - A subscription has 1 to 64 topics, and a topic listed twice counts once. It needs a handler.
//   - Concurrency is 1 to 256 handlers per subscription (default 8). HandlerTimeout is 1ms to 15m
//     (default 30s). RetryDelays has 1 to 10 items, each 1ms to 24h and a whole number of
//     milliseconds (default 1s, 10s, 1m, 10m). A zero field, including an explicit 0 or an empty list
//     in the environment or the YAML file, takes the default. Config has env, yaml and default tags
//     (MESSAGING_CONCURRENCY, MESSAGING_HANDLER_TIMEOUT and MESSAGING_RETRY_DELAYS), so config fills it
//     with the rest of the settings.
//
// # Faults
//
// When several rules are broken, the first of these checks names the reason. A name is checked for
// empty, too long, wildcard, then malformed. PrepareMessage checks Topic, ID, Body, then Headers (which
// bad header key is named is unspecified); Subscription.Validate checks Handler, Queue, then Topics;
// Config.Resolve checks Concurrency, HandlerTimeout, then RetryDelays (the count, then each delay for
// below the minimum, above the maximum and not whole milliseconds).
//
// Every failure is a fault of module 908 (ErrInvalidConfig 90801 to ErrShutdownTimeout 90813), and none
// is meant for a client: a use case wraps a failed Publish in its own error. A refusal never carries
// the value that was refused, because a topic, a header or a setting could hold a secret, only the
// pairs below, whose values come from these closed sets:
//
//   - PrepareMessage returns ErrInvalidMessage with the pair "field" ("Topic", "ID", "Body" or
//     "Headers") and the pair "reason": "empty", "too long", "malformed" or "wildcard" for a topic;
//     "too long" or "not printable ASCII" for an ID; "too large" for a body; "empty" or "reserved
//     prefix" for a header key.
//   - Subscription.Validate returns ErrInvalidSubscription with "field" ("Handler", "Queue" or
//     "Topics") and "reason": "missing" for a nil handler or no topics; "empty", "too long",
//     "malformed" or "reserved name" for a queue; "empty", "too long", "malformed" or "too many" for a
//     topic or the topic list. A wildcard in a queue or a topic is "malformed" here.
//   - Config.Resolve returns ErrInvalidConfig with "setting" ("Concurrency", "HandlerTimeout" or
//     "RetryDelays") and "reason": "below the minimum", "above the maximum", "too many" (RetryDelays
//     only) or "not whole milliseconds" (RetryDelays only).
package messaging
