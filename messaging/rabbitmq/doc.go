// Package rabbitmq is the RabbitMQ driver of [messaging]: a Broker that publishes events through a
// topic exchange and, with the rules every implementation keeps, consumes them from quorum queues. It
// speaks AMQP 0-9-1 through github.com/rabbitmq/amqp091-go v1.17.0, is tested against RabbitMQ 4.3
// (image rabbitmq:4.3.4-alpine) and needs 4.3 or later: from 4.3 a nack with requeue no longer counts
// toward a queue's delivery limit, which a shutdown relies on. It works with any broker that speaks the
// protocol and has quorum queues.
//
// Subscribe is not built yet and returns an Unimplemented fault.
//
// # Settings
//
// Config holds the driver's settings, and the embedded messaging.Config (Concurrency, HandlerTimeout,
// RetryDelays) sits beside them, flat, in the variables and the file:
//
//	field          variable                   key              default
//	URL            RABBITMQ_URL               (none: secret)   required
//	Exchange       RABBITMQ_EXCHANGE          exchange         events
//	Concurrency    MESSAGING_CONCURRENCY      concurrency      8
//	HandlerTimeout MESSAGING_HANDLER_TIMEOUT  handlerTimeout   30s
//	RetryDelays    MESSAGING_RETRY_DELAYS     retryDelays      1s,10s,1m,10m
//
// The URL is amqp:// or amqps://, as amqp091-go reads it (its query parameters, such as heartbeat and
// connection_timeout, work). It holds the password, so it comes from the environment only. The exchange
// follows messaging.ValidName and may not start with "amq.", which RabbitMQ reserves.
//
// # Open
//
// Open checks the settings in this order: Concurrency, HandlerTimeout and RetryDelays as
// messaging.Config.Resolve says, the URL, the exchange. A refusal is messaging.ErrInvalidConfig with the
// pair "setting" ("Concurrency", "HandlerTimeout", "RetryDelays", "URL" or "Exchange") and a "reason".
// The reasons of the URL are "empty" and "malformed" (which includes a scheme other than amqp and
// amqps), and those of the exchange are "malformed" and "reserved prefix". The reasons are fixed words,
// never the setting's value.
//
// Then ctx is checked (messaging.ErrCanceled or messaging.ErrTimeout, pair "op" "open"), the broker is
// dialed, and the durable topic exchange is declared. ctx bounds the TCP connection and the AMQP
// handshake, and nothing stays open when Open fails:
//
//   - A broker that cannot be reached, or that refuses the login ("username or password not allowed"), is
//     messaging.ErrUnavailable with the pairs "host" (host:port) and "vhost", wrapping the dial's error.
//   - An exchange that exists with other arguments is messaging.ErrTopology with the pair "exchange",
//     wrapping the broker's PRECONDITION_FAILED.
//
// The URL, the user and the password never appear in an error or a log line. Open logs
// "messaging.broker.opened" (info) with host and exchange, and Close "messaging.broker.closed" with the
// same pairs.
//
// # Publish
//
// Publish checks the message as messaging.PrepareMessage says (messaging.ErrInvalidMessage), then ctx
// (messaging.ErrCanceled or messaging.ErrTimeout, pair "op" "publish"), then the broker's state
// (messaging.ErrClosed, pair "op" "publish"). It returns nil only after the broker confirmed the
// message, which for a quorum queue means a majority of replicas have it, so every call costs one round
// trip; concurrent calls share one channel. A refusal by the broker is messaging.ErrPublish with the
// pairs "topic" and "reason" "nacked". When ctx ends while the confirmation is awaited, the message may
// still reach the queues. A topic no queue is bound to is accepted and dropped by the broker, and Publish
// returns nil for it.
//
// # Topology
//
// Open declares the exchange, a durable "topic" exchange. For a subscription to queue q, all queues are
// durable quorum queues, declared in this order, and each topic is a binding of q to the exchange with
// the topic as its routing key:
//
//	queue           arguments
//	--------------  -----------------------------------------------------------------------------
//	q.dlq           x-queue-type=quorum
//	q.retry.<delay> x-queue-type=quorum, x-message-ttl=<ms>, x-dead-letter-exchange="",
//	                x-dead-letter-routing-key=q, x-dead-letter-strategy=at-least-once,
//	                x-overflow=reject-publish
//	q               x-queue-type=quorum, x-dead-letter-exchange="",
//	                x-dead-letter-routing-key=q.dlq, x-delivery-limit=20
//
// There is one delay queue per distinct delay of RetryDelays, named q.retry.<n>s for a whole number of
// seconds and q.retry.<n>ms otherwise (q.retry.1s, q.retry.600s, q.retry.100ms).
//
// # On the wire
//
// A published message goes to the exchange with the topic as routing key, delivery mode persistent,
// MessageId set to the ID, and as headers the caller's (all text) plus HeaderTopic ("x-messaging-topic").
// It is not mandatory. A message that is moved to a delay queue or the dead-letter queue goes through the
// default exchange to the queue's name, mandatory and persistent, with HeaderAttempt
// ("x-messaging-attempt", decimal text) and, for a dead letter, HeaderReason ("x-messaging-reason":
// "permanent" or "exhausted"), HeaderError ("x-messaging-error": the fault number) and HeaderQueue
// ("x-messaging-queue").
//
// A delivery is read like this: the topic is HeaderTopic, or else the routing key; the attempt is
// HeaderAttempt, or else 1; the ID is MessageId; every other header with a text value is kept, and the
// broker's own bookkeeping (x-death, x-first-death-*, x-last-death-*) and non-text values are dropped.
// So a handler's Headers are exactly what the publisher set, and no "x-messaging-" key reaches it.
package rabbitmq
