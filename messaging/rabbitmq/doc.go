// Package rabbitmq is the RabbitMQ driver of [messaging]: a Broker that publishes events through a
// topic exchange and, with the rules every implementation keeps, consumes them from quorum queues. It
// speaks AMQP 0-9-1 through github.com/rabbitmq/amqp091-go v1.17.0, is tested against RabbitMQ 4.3
// (image rabbitmq:4.3.4-alpine) and needs 4.3 or later: from 4.3 a nack with requeue no longer counts
// toward a queue's delivery limit, which a shutdown relies on. It works with any broker that speaks the
// protocol and has quorum queues.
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
// dialed, and the durable topic exchange is declared. ctx bounds the TCP connection, the AMQP
// handshake, the declaration of the exchange and the switch to confirm mode: a broker that goes silent
// after the handshake still lets ctx end Open (messaging.ErrTimeout or messaging.ErrCanceled, pair "op"
// "open"). Nothing stays open when Open fails:
//
//   - A broker that cannot be reached, or that refuses the handshake, is messaging.ErrUnavailable with
//     the pairs "host" (host:port) and "vhost". A network failure is wrapped as it came. A refusal by
//     the broker is never wrapped as the broker wrote it, since its text may name the user (for a
//     vhost the user cannot open it does): the cause is one of the fixed reasons "username or password
//     not allowed", "no access to this vhost" (also a vhost that does not exist), "no shared
//     authentication mechanism" and "refused by the broker".
//   - An exchange that exists with other arguments is messaging.ErrTopology with the pair "exchange",
//     wrapping the fixed reason "topology conflict". A refusal of the broker's is never wrapped as it
//     wrote it: the reasons are "topology conflict" (PRECONDITION_FAILED), "access refused" and
//     "not found", and "refused by the broker" for any other.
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
// trip; concurrent calls share one channel. A nack by the broker on a channel that stays open is
// messaging.ErrPublish with the pairs "topic" and "reason" "nacked". A publishing channel the broker
// closes while the connection lives fails the publish that was waiting on it, in fixed words and never
// the broker's text: messaging.ErrTopology with the pair "exchange" wrapping the reason "not found" (the
// exchange was deleted), or messaging.ErrPublish with "reason" "access refused" or "refused by the
// broker"; the next Publish works (see Reconnection). ctx is checked on entry and while the confirmation is awaited,
// and when it ends then the message may still reach the queues; a write blocked by the broker's flow
// control (a memory alarm) is bound only by the connection, not by ctx. A topic no queue is bound to is
// accepted and dropped by the broker, and Publish returns nil for it. A lost connection is not a failure
// of Publish: see Reconnection.
//
// # Topology
//
// Open declares the exchange, a durable "topic" exchange. For a subscription to queue q, all queues are
// durable quorum queues, declared in this order, and each topic is a binding of q to the exchange with
// the topic as its routing key:
//
//	queue           arguments
//	--------------  -----------------------------------------------------------------------------
//	q.dlq           x-queue-type=quorum, x-delivery-limit=-1 (unlimited)
//	q.retry.<step>  x-queue-type=quorum, x-message-ttl=<ms>, x-dead-letter-exchange="",
//	                x-dead-letter-routing-key=q, x-dead-letter-strategy=at-least-once,
//	                x-overflow=reject-publish
//	q               x-queue-type=quorum, x-dead-letter-exchange="",
//	                x-dead-letter-routing-key=q.dlq, x-delivery-limit=20
//
// q.dlq has no delivery limit, so an operator who reads dead letters with a get and a reject with
// requeue any number of times never has the broker drop a parked message.
//
// There is one delay queue per step of the subscription's own RetryDelays, or of the broker's when the
// subscription has none, named q.retry.<step> with the step counted from 1: the wait after the first
// attempt failed is q.retry.1, after the second q.retry.2. The name carries no unit; the delay is the
// queue's x-message-ttl. Retries are per queue, so two subscriptions on one broker with different delays
// each declare their own delay queues, and a queue that sets none declares the broker's. Subscribe
// resolves the effective delays once, so every declaration of the topology (Subscribe's, a move that
// found its queue gone, the consumer keeper's and the reconnection's) declares the same ones.
//
// Changing a queue's delays between deployments: more steps only add delay queues, and fewer leave the
// last ones unused, because the driver never removes topology. A step whose delay changed is another
// matter: RabbitMQ refuses to redeclare q.retry.<step> with a different TTL, so Subscribe returns
// ErrTopology (reason "topology conflict") naming that queue. An operator deletes the queue once it has
// drained (a message waiting in it still flows back to q when its TTL expires, since its dead-letter
// route is q itself) and Subscribe is called again.
//
// # On the wire
//
// A published message goes to the exchange with the topic as routing key, delivery mode persistent,
// MessageId set to the ID, and as headers the caller's (all text) plus HeaderTopic ("x-messaging-topic").
// It is not mandatory. A message that is moved to a delay queue or the dead-letter queue goes through the
// default exchange to the queue's name, mandatory and persistent, with HeaderAttempt
// ("x-messaging-attempt", decimal text) and, for a dead letter, HeaderReason ("x-messaging-reason":
// "permanent" or "exhausted"), HeaderError ("x-messaging-error": the fault number) and HeaderQueue
// ("x-messaging-queue"). So a message in a delay queue carries the caller's headers, HeaderTopic and
// HeaderAttempt; a dead letter carries the caller's headers, HeaderTopic, HeaderAttempt, HeaderReason,
// HeaderError and HeaderQueue, and nothing else.
//
// A delivery is read like this: the topic is HeaderTopic, or else the routing key; the attempt is
// HeaderAttempt, or else 1; the ID is MessageId; every other header with a text value is kept, and the
// broker's own bookkeeping (x-death, x-first-death-*, x-last-death-*) and non-text values are dropped.
// So a handler's Headers are exactly what the publisher set: no key with the "x-messaging-" prefix
// reaches it, in any case (a dead letter an operator moved back to its queue still carries
// HeaderReason, HeaderError and HeaderQueue, and loses them here), and "X-Death" and the like are
// dropped in any case too.
//
// # Subscribe
//
// Subscribe checks the subscription as messaging.Subscription.Validate says
// (messaging.ErrInvalidSubscription), then the broker's state (messaging.ErrClosed, pair "op"
// "subscribe"), then a queue already subscribed on this broker (messaging.ErrInvalidSubscription, pairs
// "field" "Queue" and "reason" "already subscribed"), then ctx (messaging.ErrCanceled or
// messaging.ErrTimeout, pair "op" "subscribe"). It declares the topology above, in that order, and
// starts Concurrency workers behind a consumer with a prefetch of Concurrency, so the broker never hands
// the process more messages than it can run at once. A queue that exists with other arguments, or a
// refusal of the exchange, is messaging.ErrTopology with the pair "queue" (or "exchange"), wrapping a
// fixed reason as Open's are ("topology conflict" for PRECONDITION_FAILED), never the broker's text. A
// Subscribe that fails after Close began is messaging.ErrClosed. ctx bounds the call, and nothing after
// it: the workers run until Close. A broker that is connected but does not answer cannot hold Subscribe
// past ctx (messaging.ErrTimeout or messaging.ErrCanceled, pair "op" "subscribe"): amqp091's channel
// calls take no ctx, so the declarations run in a goroutine of their own, on channels of their own, and
// when ctx ends first the call returns and the goroutine releases what it opened once the broker answers
// or the connection is lost (a channel is never closed from another goroutine, which would wait for the
// same answer). While the broker is disconnected Subscribe waits for the next connection, as Publish
// does. The driver adds bindings and never removes
// them: dropping a topic from the code leaves its binding until an operator removes it, and changing
// a queue's delays leaves the unused delay queues, which empty themselves, until an operator deletes them
// (a step whose delay changed is refused, as the topology section says).
//
// # Deliveries and acknowledgements
//
// A worker runs messaging.Process on each delivery and carries out its decision. The original delivery
// is acknowledged only after what it needs is safe:
//
//   - Ack: the delivery is acknowledged.
//   - Retry and DeadLetter: the message is moved, then the delivery is acknowledged. A move is a
//     publish through the default exchange to the delay queue (q.retry.<step>) or q.dlq, mandatory,
//     persistent, in confirm mode on a channel of the subscription's own. It counts only when the
//     broker confirmed it and did not return it as unroutable. Otherwise (the queue was deleted) the
//     driver declares the subscription's topology again and tries once more; if that fails too, the
//     delivery is rejected with requeue, which counts toward the queue's delivery limit of 20, so a
//     queue that is gone for good ends with the message in q.dlq and not lost. The failure is logged
//     as messaging.message.ackFailed.
//   - Requeue (the shutdown cancelled the handler): nack with requeue, which RabbitMQ 4.3 does not count
//     toward the delivery limit. This is why the driver needs 4.3 or later.
//
// A delivery whose consumer channel closed while its handler ran was already requeued by the broker, so
// the worker does nothing with it and logs messaging.message.ackFailed (the redelivery counts, and the
// handler may see the message twice: deduplicate on the ID). A redelivery after a lost connection or a
// crash keeps its attempt number.
//
// The driver logs, with camelCase keys and never a body, a header value or the URL:
// messaging.message.retried (warn: queue, topic, messageID, attempt, delay, error; delay is a
// slog.Duration, "1m0s" through the logger package and nanoseconds through slog's JSON handler),
// messaging.message.deadLettered (error: queue, topic, messageID, attempt, reason, error),
// messaging.message.requeued (debug: queue, topic, messageID), messaging.message.ackFailed (warn: queue,
// messageID, error), messaging.connection.lost (warn: host, error), messaging.connection.restored
// (info: host, downFor), messaging.connection.retrying (warn: host, attempt, error) and
// messaging.subscription.retrying (warn: queue, attempt, error); see Reconnection for the last two.
//
// # Reconnection
//
// amqp091-go's own recovery is left off: one goroutine of the driver, the supervisor, owns the
// connection from Open to Close.
//
// When the connection is lost it marks the broker down, logs messaging.connection.lost (the error is
// the failure of the connection as it came, or "closed by the broker (code n)" for a close the broker
// sent, never the broker's own text), and redials. The wait before each attempt is 100 ms, doubling up
// to 15 s, each with a jitter of up to 20% either way, so many processes that lost the same broker do not
// come back together. The backoff starts over only after a connection lived 15 s: a broker that accepts
// and drops at once is not redialed every 100 ms. A refusal that lasts (a changed password) is tried again
// at the slowest pace and, from there, each failed attempt logs messaging.connection.retrying (warn: host,
// attempt, error; the error is the failure as it came, or "closed by the broker (code n)", never the
// broker's text), so at most about four lines a minute. Once connected it declares the exchange, opens the
// publishing channel, declares the topology of every subscription again, every one even if the broker
// refuses one of them (a queue swapped from outside), and only then lets a Publish through, so it finds its
// queues bound; then it logs messaging.connection.restored with downFor, how long the broker was down. The consumers come back
// on their own, each subscription's keeper opening its consumer, so a subscription may still be
// restoring when the line is written. The supervisor goes on through Close while
// handlers are running, so a handler's follow-up Publish can still get through, and ends with Close.
//
//   - Publish and Subscribe called while the broker is down wait for the next connection until their ctx
//     ends (messaging.ErrCanceled or messaging.ErrTimeout with the pair "reason" "waiting for the broker").
//   - A Publish whose confirmation was lost with the connection (amqp091 marks a pending confirmation
//     not acked when its channel closes, so that is no nack) is sent again on the next connection, with
//     the same ID, so it may reach the queues twice. Only a nack on a channel that stayed open is
//     messaging.ErrPublish "nacked".
//   - A delivery in flight is requeued by the broker when its channel closes and is handled again,
//     with the same attempt (a redelivery is not an attempt). A handler that returns after that
//     does nothing with its delivery, neither a move nor an acknowledgement, and the driver logs
//     messaging.message.ackFailed; a delivery already read from the old channel and not started is skipped
//     the same way. So a failed handler is never moved while the broker's requeued original is alive,
//     except in one window: if the channel closes after that check and before the move, the broker's
//     requeued original (attempt 1) and the copy in the delay queue (attempt 2) are both live. The
//     handler may then see the message twice, which deduplicating on the ID absorbs.
//   - The workers wait for the new consumer, and the mover's channel is opened again on the new
//     connection when a move needs it.
//
// A channel the broker closes while the connection lives is mended without a new connection:
//
//   - The publishing channel (the exchange was deleted, so the publish met 404). The publish that
//     was waiting for its confirmation fails with the refusal in fixed words (see Publish; every publish
//     pending on that channel gets it, not only the one that caused it): the next
//     Publish waits for the channel to be opened again, which also redeclares the exchange and the topology
//     of every subscription (deleting an exchange deletes the queues' bindings), and then works.
//   - A consumer (the queue was deleted, which makes the broker cancel the consumer, or the broker closed
//     the channel). The subscription's keeper opens the channel again, declares the topology again and
//     consumes; the messages that were in the deleted queue are gone with it.
//   - The mover's channel is opened again the next time a move needs it.
//
// A restoration the broker refuses (a user without the right to declare) is tried again at the backoff's
// pace; the subscription is not consuming meanwhile, and from the slowest pace on each failed attempt logs
// messaging.subscription.retrying (warn: queue, attempt, error). A subscription the broker refuses never
// holds back another, or a Publish: the topology of the others is declared, and the publishing channel
// reopened, all the same.
//
// An exchange deleted from outside takes the queues' bindings with it and tells a consumer nothing, and
// whoever declares it again first (another process, an operator, this broker's own Subscribe) leaves it
// bare: Publish then works and the message is dropped, since no queue is bound. So each subscription's
// keeper binds its queue to the exchange again every minute (a constant, not a setting): one QueueBind
// per topic on a channel of its own, idempotent, logging nothing when it works and nothing while the
// connection is down. If the exchange is gone, the broker refuses the bind with 404 (which closes only
// that channel) and the keeper declares the topology again, the exchange included. So after an outside
// deletion a queue is bound again within about a minute, by a process that only consumes as much as by
// one that publishes (whose 404 path mends it at once); until then a message published to the bare
// exchange is dropped. The rebind ends with Close.
//
// # Close
//
// Close moves the broker through two states. While closing, Subscribe returns messaging.ErrClosed and
// Publish is still accepted (a running handler may publish a follow-up event); the consumers are
// cancelled and the deliveries already prefetched but not started go back to their queues with nack and
// requeue, uncounted. A delivery is in flight from the moment a worker receives it to its last
// acknowledgement, nack or reject: its handler, its move to a delay queue or q.dlq and the
// acknowledgement after it, or the nack of one given back. Close waits for every delivery in flight,
// whose handler contexts end only if Close's ctx does first. When they have finished, the broker is
// closed: Publish and Subscribe return messaging.ErrClosed and the connection is released; Close
// returns nil. When ctx ends first, the handlers' contexts are cancelled, the connection is released,
// and Close returns messaging.ErrShutdownTimeout wrapping ctx's error with the pair "inFlight" (the
// deliveries still in flight); with none in flight, an ended ctx is no failure and Close returns nil,
// and it never returns nil while a worker still holds a delivery. RabbitMQ redelivers
// what was left unacknowledged, and the late acknowledgement of a handler that ignored its context is
// lost and logged. Close calls that overlap: the earliest deadline ends the handlers, and every call
// that overlaps returns messaging.ErrShutdownTimeout if any handler was interrupted (the same fault,
// also for a call whose own ctx has not ended); the connection is released, and the closing line
// logged, once. A Close that does not overlap one in progress, made after the first returned, returns
// nil at once. Releasing the connection ends by ctx's deadline: without a deadline in ctx it takes at
// most 5 s, and when ctx has already ended (canceled, or past its deadline) at most 100 ms. A failure
// of the connection's own goodbye is not Close's.
//
// # Usage
//
//	broker, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: url, Exchange: "events"}, logger)
//	if err != nil {
//		return err
//	}
//	err = broker.Subscribe(ctx, messaging.Subscription{
//		Queue:  "orders.markPaid",
//		Topics: []string{"payment.captured"},
//		Handler: messaging.JSON(func(_ context.Context, msg messaging.Message, v paid) error {
//			// mark order v.OrderID paid; return nil to acknowledge
//			return nil
//		}),
//	})
//	if err != nil {
//		return err
//	}
//	err = broker.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "payment.captured", Body: []byte(`{"orderID":"7"}`)})
//	// ... and at shutdown, with what the platform allows:
//	err = broker.Close(closeCtx)
//
// Runnable example: tests/integration/rabbitmq/example_test.go.
package rabbitmq
