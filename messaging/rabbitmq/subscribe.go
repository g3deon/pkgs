package rabbitmq

import (
	"context"
	"log/slog"
	"slices"
	"sync/atomic"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// subscription is one queue's consumer channel and workers.
type subscription struct {
	b      *Broker
	sub    messaging.Subscription // Topics without repeats
	tag    string
	mover  *mover
	cons   *amqp.Channel
	feed   <-chan amqp.Delivery
	closed atomic.Bool // Close began: what is read now goes back to the queue, unprocessed
}

// Subscribe declares the queue, its dead-letter queue, a delay queue per distinct delay of
// RetryDelays and a binding per topic, as the package documentation's topology table says, and starts
// Concurrency workers that run until Close. ctx bounds only the declaration: ending it later changes
// nothing.
//
// The checks run in this order: the subscription as Subscription.Validate says
// (ErrInvalidSubscription), the broker's state (ErrClosed, pair "op" "subscribe"), a queue already
// subscribed on this broker (ErrInvalidSubscription, "field" "Queue", "reason" "already subscribed"),
// then ctx (ErrCanceled or ErrTimeout, pair "op" "subscribe"). A queue that exists with other
// arguments is ErrTopology with the pair "queue", wrapping the fixed reason "topology conflict" (never
// the broker's own text). A Subscribe that fails after Close began is ErrClosed.
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	// The caller may reuse its slice, and a topic listed twice binds once.
	sub.Topics = slices.Compact(slices.Sorted(slices.Values(sub.Topics)))

	// The queue is reserved first, so two Subscribes of one queue cannot both declare it.
	b.mu.Lock()
	if b.state != open {
		b.mu.Unlock()
		return fault.New(messaging.ErrClosed, "op", "subscribe")
	}
	if _, ok := b.subs[sub.Queue]; ok {
		b.mu.Unlock()
		return fault.New(messaging.ErrInvalidSubscription, "field", "Queue", "reason", "already subscribed")
	}
	b.subs[sub.Queue] = nil
	b.mu.Unlock()

	s, err := b.start(ctx, sub)
	var unused *subscription // channels to close once the lock is released: closing is a round trip
	b.mu.Lock()
	if err == nil && b.state != open {
		// Close began while the queue was declared: no worker starts, and Close does not wait for one.
		unused = s
		err = fault.New(messaging.ErrClosed, "op", "subscribe")
	}
	if err != nil {
		delete(b.subs, sub.Queue)
		if b.state != open {
			// A connection Close just released is the broker's closing, not an outage.
			err = fault.New(messaging.ErrClosed, "op", "subscribe")
		}
		b.mu.Unlock()
		if unused != nil {
			unused.release()
		}
		return err
	}
	b.subs[sub.Queue] = s
	// Under the lock that checked the state: Close never waits on a group that is still growing.
	b.workers.Add(b.cfg.Concurrency)
	for range b.cfg.Concurrency {
		go s.work()
	}
	b.mu.Unlock()
	return nil
}

// start declares the topology and opens the subscription's channels, without starting a worker.
func (b *Broker) start(ctx context.Context, sub messaging.Subscription) (*subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, endedContext("subscribe", err)
	}
	sess, err := b.current(ctx, "subscribe")
	if err != nil {
		return nil, err
	}
	if err := b.declareTopology(sess.conn, sub.Queue, sub.Topics); err != nil {
		return nil, err
	}
	s := &subscription{b: b, sub: sub, tag: "messaging." + sub.Queue}
	if s.mover, err = newMover(b, sub.Queue, sess.conn); err != nil {
		return nil, err
	}
	if err := s.consume(sess.conn); err != nil {
		s.release()
		return nil, err
	}
	return s, nil
}

// consume opens the consumer channel: Concurrency unacknowledged deliveries at most, so the broker
// never hands this process more messages than it can run at once. The consumer is not tied to a
// caller's ctx, which only bounds Subscribe.
func (s *subscription) consume(conn *amqp.Connection) error {
	b := s.b
	ch, err := conn.Channel()
	if err != nil {
		return b.unavailable(err)
	}
	if err := ch.Qos(b.cfg.Concurrency, 0, false); err != nil {
		_ = ch.Close()
		return b.unavailable(err)
	}
	feed, err := ch.Consume(s.sub.Queue, s.tag, false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return b.topologyError(err, "queue", s.sub.Queue)
	}
	s.cons, s.feed = ch, feed
	return nil
}

// release closes the subscription's channels, for a subscription that never ran.
func (s *subscription) release() {
	if s.cons != nil {
		_ = s.cons.Close()
	}
	if s.mover != nil {
		s.mover.close()
	}
}

// stopTaking is the first step of Close: from now on a delivery a worker reads goes back to the queue
// unprocessed. It is set before the consumer is canceled, so no delivery slips through between.
func (s *subscription) stopTaking() { s.closed.Store(true) }

// cancel tells the broker to stop sending. The deliveries already prefetched stay in the feed, which
// ends after them, and each goes back to the queue.
func (s *subscription) cancel() { _ = s.cons.Cancel(s.tag, false) }

// work is one of the Concurrency workers. The feed ends when the consumer is canceled or the channel
// closes.
func (s *subscription) work() {
	defer s.b.workers.Done()
	for d := range s.feed {
		s.handle(d)
	}
}

// handle runs one delivery and carries out what messaging.Process decided. The delivery is in flight
// from here to the return: the handler, the move and the acknowledgement, or the nack of a delivery
// given back. So a Close whose deadline ends while a worker still holds a delivery never returns nil.
func (s *subscription) handle(d amqp.Delivery) {
	b := s.b
	b.inFlight.Add(1)
	defer b.inFlight.Add(-1)
	msg := fromDelivery(d)
	if s.closed.Load() {
		// Taken from the broker and not started: give it back, uncounted, for another replica.
		s.requeue(d, msg)
		return
	}

	out := messaging.Process(b.stop, b.cfg.Config, s.sub, msg)

	// A delivery whose channel closed while the handler ran was already requeued by the broker: moving
	// or acknowledging it now would leave two live copies.
	if ch, ok := d.Acknowledger.(*amqp.Channel); ok && ch.IsClosed() {
		s.ackFailed(msg, amqp.ErrClosed)
		return
	}
	switch out.Action {
	case messaging.Ack:
		s.ack(d, msg)
	case messaging.Retry:
		key := retryQueue(s.sub.Queue, out.Delay)
		if s.moved(d, msg, key, out) {
			b.logger.LogAttrs(context.Background(), slog.LevelWarn, "messaging.message.retried",
				slog.String("queue", s.sub.Queue), slog.String("topic", msg.Topic), slog.String("messageID", msg.ID),
				slog.Int("attempt", msg.Attempt), slog.Duration("delay", out.Delay), slog.Any("error", out.Err))
		}
	case messaging.DeadLetter:
		if s.moved(d, msg, deadLetterQueue(s.sub.Queue), out) {
			b.logger.LogAttrs(context.Background(), slog.LevelError, "messaging.message.deadLettered",
				slog.String("queue", s.sub.Queue), slog.String("topic", msg.Topic), slog.String("messageID", msg.ID),
				slog.Int("attempt", out.Message.Attempt), slog.String("reason", out.Message.Headers[messaging.HeaderReason]),
				slog.Any("error", out.Err))
		}
	case messaging.Requeue:
		s.requeue(d, msg)
	}
}

// moved sends out.Message to the queue named key and acknowledges the original, in that order: the
// original stays unacknowledged until the copy is confirmed and routed, so a failed move loses nothing.
// When the move fails (after redeclaring the topology once) the delivery is rejected with requeue,
// which counts toward the delivery limit, so a queue deleted for good ends with the message in the
// dead-letter queue and not lost. It reports whether the move succeeded.
func (s *subscription) moved(d amqp.Delivery, msg messaging.Message, key string, out messaging.Outcome) bool {
	if err := s.mover.move(key, out.Message, s.sub.Topics); err != nil {
		s.ackFailed(msg, err)
		_ = d.Reject(true)
		return false
	}
	s.ack(d, msg)
	return true
}

func (s *subscription) ack(d amqp.Delivery, msg messaging.Message) {
	if err := d.Ack(false); err != nil {
		s.ackFailed(msg, err)
	}
}

// requeue gives a delivery back with nack and requeue, which RabbitMQ 4.3 does not count toward the
// delivery limit.
func (s *subscription) requeue(d amqp.Delivery, msg messaging.Message) {
	if err := d.Nack(false, true); err != nil {
		s.ackFailed(msg, err)
		return
	}
	s.b.logger.LogAttrs(context.Background(), slog.LevelDebug, "messaging.message.requeued",
		slog.String("queue", s.sub.Queue), slog.String("topic", msg.Topic), slog.String("messageID", msg.ID))
}

// ackFailed logs a delivery the broker will hand out again.
func (s *subscription) ackFailed(msg messaging.Message, err error) {
	s.b.logger.LogAttrs(context.Background(), slog.LevelWarn, "messaging.message.ackFailed",
		slog.String("queue", s.sub.Queue), slog.String("messageID", msg.ID), slog.Any("error", err))
}
