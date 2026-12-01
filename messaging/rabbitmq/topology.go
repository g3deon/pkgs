package rabbitmq

import (
	"errors"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// deliveryLimit is RabbitMQ 4's default, set explicitly so the behavior does not depend on the
// server's: a message redelivered this many times without an ack goes to the dead-letter queue.
const deliveryLimit = 20

// deadLetterQueue is the name of queue's dead-letter queue.
func deadLetterQueue(queue string) string { return queue + ".dlq" }

// retryQueue is the name of queue's delay queue for d: "<queue>.retry.<n>s" when d is a whole number
// of seconds, "<queue>.retry.<n>ms" otherwise. messaging.Config.Resolve guarantees whole milliseconds.
func retryQueue(queue string, d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%s.retry.%ds", queue, d/time.Second)
	}
	return fmt.Sprintf("%s.retry.%dms", queue, d.Milliseconds())
}

// distinctDelays is the delays without repeats, in order of first appearance: one delay queue each.
func distinctDelays(delays []time.Duration) []time.Duration {
	var out []time.Duration
	for _, d := range delays {
		seen := false
		for _, o := range out {
			seen = seen || o == d
		}
		if !seen {
			out = append(out, d)
		}
	}
	return out
}

// declareTopology declares, idempotently and in the spec's order, the exchange, queue's dead-letter
// queue, its delay queues, the queue itself and a binding per topic. It uses a channel of its own:
// the broker closes a channel on a refused declaration, so one that failed is thrown away and never
// the publishing or consuming channel. A refusal by the broker (a queue that exists with other
// arguments) is ErrTopology naming the queue, or the exchange; anything else is the connection.
func (b *Broker) declareTopology(conn *amqp.Connection, queue string, topics []string) error {
	ch, err := conn.Channel()
	if err != nil {
		return b.unavailable(err)
	}
	defer ch.Close()

	if err := ch.ExchangeDeclare(b.cfg.Exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		return b.topologyError(err, "exchange", b.cfg.Exchange)
	}
	quorum := func(args amqp.Table) amqp.Table {
		args["x-queue-type"] = "quorum"
		return args
	}
	declare := func(name string, args amqp.Table) error {
		if _, err := ch.QueueDeclare(name, true, false, false, false, quorum(args)); err != nil {
			return b.topologyError(err, "queue", name)
		}
		return nil
	}

	if err := declare(deadLetterQueue(queue), amqp.Table{}); err != nil {
		return err
	}
	for _, d := range distinctDelays(b.cfg.RetryDelays) {
		err := declare(retryQueue(queue, d), amqp.Table{
			"x-message-ttl":             int32(d.Milliseconds()),
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": queue,
			// At-least-once dead-lettering needs reject-publish, or it falls back to at-most-once.
			"x-dead-letter-strategy": "at-least-once",
			"x-overflow":             "reject-publish",
		})
		if err != nil {
			return err
		}
	}
	err = declare(queue, amqp.Table{
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": deadLetterQueue(queue),
		"x-delivery-limit":          int32(deliveryLimit),
	})
	if err != nil {
		return err
	}
	for _, topic := range topics {
		if err := ch.QueueBind(queue, topic, b.cfg.Exchange, false, nil); err != nil {
			return b.topologyError(err, "queue", queue)
		}
	}
	return nil
}

// topologyError is ErrTopology for a refusal by the broker, naming the thing refused with key
// ("queue" or "exchange"), and the connection's fault for anything else.
func (b *Broker) topologyError(err error, key, name string) error {
	if amqpErr := (*amqp.Error)(nil); errors.As(err, &amqpErr) && amqpErr.Server {
		return fault.Wrap(err, messaging.ErrTopology, key, name)
	}
	return b.unavailable(err)
}
