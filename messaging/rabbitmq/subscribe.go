package rabbitmq

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// subscription is one queue's consumer channel and workers. The consumer is replaced when its channel is
// lost; the mover reopens its own channel when it needs one.
type subscription struct {
	b      *Broker
	sub    messaging.Subscription // Topics without repeats
	tag    string
	mover  *mover
	closed atomic.Bool // Close began: what is read now goes back to the queue, unprocessed

	mu      sync.Mutex
	sess    *session      // the session cons belongs to
	cons    consumer      // the current one
	changed chan struct{} // closed, and replaced, when cons changes or closed is set
}

// consumer is one consumer channel and what tells that it is gone: the channel closed (the connection
// was lost, or the broker closed the channel), or the broker canceled the consumer (the queue was deleted).
type consumer struct {
	ch       *amqp.Channel
	feed     <-chan amqp.Delivery
	closed   chan *amqp.Error
	canceled chan string
}

// Subscribe declares the queue, its dead-letter queue, a delay queue per step of the
// subscription's RetryDelays (the broker's when it has none) and a binding per topic, as the package
// documentation's topology table says, and starts Concurrency workers that run until Close. ctx bounds
// the declaration: ending it afterwards changes nothing.
//
// The checks run in this order: the subscription as Subscription.Validate says
// (ErrInvalidSubscription), the broker's state (ErrClosed, pair "op" "subscribe"), a queue already
// subscribed on this broker (ErrInvalidSubscription, "field" "Queue", "reason" "already subscribed"),
// then ctx (ErrCanceled or ErrTimeout, pair "op" "subscribe"). A queue that exists with other
// arguments is ErrTopology with the pair "queue", wrapping the fixed reason "topology conflict" (never
// the broker's own text). A Subscribe that fails after Close began is ErrClosed.
//
// While the broker is disconnected Subscribe waits for the next connection until ctx ends (ErrCanceled
// or ErrTimeout with the pair "reason" "waiting for the broker"). A broker that is connected but does not
// answer cannot hold Subscribe past ctx either: it returns ErrTimeout or ErrCanceled, and the
// declarations it left in flight end by themselves, releasing what they opened, when the broker answers or
// the connection is lost.
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	// The caller may reuse its slice, and a topic listed twice binds once.
	sub.Topics = slices.Compact(slices.Sorted(slices.Values(sub.Topics)))
	// The effective delays, resolved once: every declaration, on connect and on reconnect, and every
	// move uses the subscription's own, or the broker's when it has none. Cloned for the same reason.
	if len(sub.RetryDelays) == 0 {
		sub.RetryDelays = b.cfg.RetryDelays
	}
	sub.RetryDelays = slices.Clone(sub.RetryDelays)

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
	b.loops.Add(1)
	go s.keep()
	b.mu.Unlock()
	return nil
}

// start waits for a connection, then declares the topology and opens the subscription's channels,
// without starting a worker. A connection that falls while it declares sends it back to wait for the next.
func (b *Broker) start(ctx context.Context, sub messaging.Subscription) (*subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, endedContext("subscribe", err)
	}
	var failed *session
	for {
		sess, err := b.liveSession(ctx, "subscribe", failed)
		if err != nil {
			return nil, err
		}
		s, err := b.startBounded(ctx, sess, sub)
		if err != nil && fault.Is(err, messaging.ErrUnavailable) && sess.conn.IsClosed() && !b.isClosed() {
			failed = sess
			continue
		}
		return s, err
	}
}

// startBounded is openSubscription on sess, ended by ctx. amqp091's channel calls take no ctx, so a broker that is up
// and silent holds them: they run in a goroutine of their own, on channels of their own, and when ctx
// ends first the caller leaves. The goroutine then releases what it opened as soon as it returns, which
// the broker's answer or the connection's loss brings about. No channel is closed from another goroutine,
// which would itself wait for an answer.
func (b *Broker) startBounded(ctx context.Context, sess *session, sub messaging.Subscription) (*subscription, error) {
	b.mu.Lock()
	if b.state != open {
		b.mu.Unlock()
		return nil, fault.New(messaging.ErrClosed, "op", "subscribe")
	}
	b.loops.Add(1) // under the lock that checked the state, as the workers' are
	b.mu.Unlock()

	type result struct {
		s   *subscription
		err error
	}
	res := make(chan result, 1)
	var claimed atomic.Bool // whoever sets it first owns the outcome: the caller or the goroutine
	go func() {
		defer b.loops.Done()
		s, err := b.openSubscription(sess, sub)
		if claimed.CompareAndSwap(false, true) {
			res <- result{s, err}
			return
		}
		if s != nil {
			s.release() // the caller gave up
		}
	}()
	select {
	case r := <-res:
		return r.s, r.err
	case <-ctx.Done():
		if claimed.CompareAndSwap(false, true) {
			return nil, endedContext("subscribe", ctx.Err())
		}
		r := <-res
		return r.s, r.err
	}
}

// openSubscription declares the topology on sess's connection and opens the mover's channel and the consumer.
func (b *Broker) openSubscription(sess *session, sub messaging.Subscription) (*subscription, error) {
	if err := b.declareTopology(sess.conn, sub); err != nil {
		return nil, err
	}
	s := &subscription{b: b, sub: sub, tag: "messaging." + sub.Queue, changed: make(chan struct{})}
	var err error
	if s.mover, err = newMover(b, sub, sess.conn); err != nil {
		return nil, err
	}
	c, err := s.consume(sess.conn)
	if err != nil {
		s.release()
		return nil, err
	}
	s.install(c, sess)
	return s, nil
}

// consume opens a consumer channel: Concurrency unacknowledged deliveries at most, so the broker
// never hands this process more messages than it can run at once. The consumer is not tied to a
// caller's ctx, which only bounds Subscribe.
func (s *subscription) consume(conn *amqp.Connection) (consumer, error) {
	b := s.b
	ch, err := conn.Channel()
	if err != nil {
		return consumer{}, b.unavailable(err)
	}
	c := consumer{
		ch:       ch,
		closed:   ch.NotifyClose(make(chan *amqp.Error, 1)),
		canceled: ch.NotifyCancel(make(chan string, 1)),
	}
	if err := ch.Qos(b.cfg.Concurrency, 0, false); err != nil {
		_ = ch.Close()
		return consumer{}, b.unavailable(err)
	}
	c.feed, err = ch.Consume(s.sub.Queue, s.tag, false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return consumer{}, b.topologyError(err, "queue", s.sub.Queue)
	}
	return c, nil
}

// install makes c the subscription's consumer and wakes the workers that waited for it. It reports false,
// leaving c to the caller, when Close has begun: nothing new may be taken then.
func (s *subscription) install(c consumer, sess *session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return false
	}
	s.cons, s.sess = c, sess
	s.wakeLocked()
	return true
}

// wakeLocked wakes the workers waiting in nextFeed. The mutex is held.
func (s *subscription) wakeLocked() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// release closes the subscription's channels, for a subscription that never ran.
func (s *subscription) release() {
	s.mu.Lock()
	ch := s.cons.ch
	s.mu.Unlock()
	if ch != nil {
		_ = ch.Close()
	}
	if s.mover != nil {
		s.mover.close()
	}
}

// stopTaking is the first step of Close: from now on a delivery a worker reads goes back to the queue
// unprocessed, and no consumer is installed. It is set before the consumer is canceled, so no delivery
// slips through between.
func (s *subscription) stopTaking() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed.Store(true)
	s.wakeLocked()
}

// cancel tells the broker to stop sending. The deliveries already prefetched stay in the feed, which
// ends after them, and each goes back to the queue.
func (s *subscription) cancel() {
	s.mu.Lock()
	ch := s.cons.ch
	s.mu.Unlock()
	_ = ch.Cancel(s.tag, false)
}

// work is one of the Concurrency workers. A feed ends when the consumer is canceled or its channel
// closes; unless Close began, the worker then waits for the next one, which the keeper opens.
func (s *subscription) work() {
	defer s.b.workers.Done()
	s.mu.Lock()
	feed := s.cons.feed
	s.mu.Unlock()
	for {
		for d := range feed {
			s.handle(d)
		}
		var ok bool
		if feed, ok = s.nextFeed(feed); !ok {
			return
		}
	}
}

// nextFeed waits for a feed other than old, and reports false when Close began instead.
func (s *subscription) nextFeed(old <-chan amqp.Delivery) (<-chan amqp.Delivery, bool) {
	for {
		s.mu.Lock()
		if s.cons.feed != old {
			feed := s.cons.feed
			s.mu.Unlock()
			return feed, true
		}
		if s.closed.Load() {
			s.mu.Unlock()
			return nil, false
		}
		changed := s.changed
		s.mu.Unlock()
		<-changed
	}
}

// rebindEvery is how often a keeper binds its queue again. It is a constant: nothing asks for another.
const rebindEvery = time.Minute

// keep is the subscription's keeper: it opens the consumer again whenever it is lost, whether the
// connection fell or only the consumer's channel did (the broker closed it, or canceled the consumer
// because the queue was deleted). It also binds the queue to the exchange again every rebindEvery, since
// an exchange deleted from outside takes its bindings with it and tells a consumer nothing. It is the
// only goroutine that does either, so a consumer is never opened twice and no channel is used by two
// goroutines, and it ends when Close begins.
func (s *subscription) keep() {
	defer s.b.loops.Done()
	tick := time.NewTicker(rebindEvery)
	defer tick.Stop()
	for {
		s.mu.Lock()
		cons, sess := s.cons, s.sess
		s.mu.Unlock()
		lost := false
		for !lost {
			select {
			case <-cons.closed:
				lost = true
			case <-cons.canceled:
				lost = true
			case <-tick.C:
				s.rebind()
			case <-s.b.closingCtx.Done():
				return
			}
		}
		if !s.restore(cons, sess) {
			return
		}
	}
}

// rebind binds the queue to the exchange again for each topic: idempotent, one round trip each plus
// opening and closing a channel of its own that is thrown away, since a refusal closes it. It logs
// nothing, and does nothing while the connection is down (the reconnection declares everything again).
// A refusal by the broker on a connection that lives (the exchange is gone: 404) is answered by
// declaring the whole topology, which makes the exchange, the queues and the bindings again; a refusal
// of that is left to the next tick.
func (s *subscription) rebind() {
	b := s.b
	conn, err := b.liveConn()
	if err != nil {
		return
	}
	if s.bind(conn) == nil || conn.IsClosed() {
		return
	}
	_ = b.declareTopology(conn, s.sub)
}

// bind is one QueueBind per topic on a new channel, which it closes.
func (s *subscription) bind(conn *amqp.Connection) error {
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	defer ch.Close()
	for _, topic := range s.sub.Topics {
		if err := ch.QueueBind(s.sub.Queue, topic, s.b.cfg.Exchange, false, nil); err != nil {
			return err
		}
	}
	return nil
}

// restore replaces a lost consumer: it waits for a connection (the one it was on is lost, or it is not),
// declares the topology again, since the queue may be the thing that is gone, and consumes. A refusal by
// the broker is tried again at the backoff's pace, and logged from the slowest pace on. It reports false
// when Close began.
func (s *subscription) restore(lost consumer, sess *session) bool {
	b := s.b
	_ = lost.ch.Close() // after a cancel the channel is open and would leak; a lost one returns at once
	var failed *session
	if sess.conn.IsClosed() {
		failed = sess
	}
	for refusals := 0; ; {
		next, err := b.session(b.closingCtx, failed)
		if err != nil {
			return false
		}
		c, err := s.reopen(next)
		if err == nil {
			if !s.install(c, next) {
				_ = c.ch.Close()
				return false
			}
			return true
		}
		if next.conn.IsClosed() {
			failed = next // the connection fell again: wait for the one after
			continue
		}
		failed = nil
		s.logRetrying(refusals, err)
		if !sleep(b.closingCtx, backoff(refusals)) {
			return false
		}
		refusals++
	}
}

// logRetrying logs a restoration the broker refused that waited the slowest pace, unless Close began.
func (s *subscription) logRetrying(refusals int, err error) {
	if !atCap(refusals) || s.b.closingCtx.Err() != nil {
		return
	}
	s.b.logger.LogAttrs(context.Background(), slog.LevelWarn, "messaging.subscription.retrying",
		slog.String("queue", s.sub.Queue), slog.Int("attempt", refusals+1), slog.Any("error", retryCause(err)))
}

// reopen declares the topology and opens a consumer on sess's connection.
func (s *subscription) reopen(sess *session) (consumer, error) {
	if err := s.b.declareTopology(sess.conn, s.sub); err != nil {
		return consumer{}, err
	}
	return s.consume(sess.conn)
}

// handle runs one delivery and carries out what messaging.Process decided. The delivery is in flight
// from here to the return: the handler, the move and the acknowledgement, or the nack of a delivery
// given back. So a Close whose deadline ends while a worker still holds a delivery never returns nil.
func (s *subscription) handle(d amqp.Delivery) {
	b := s.b
	b.inFlight.Add(1)
	defer b.inFlight.Add(-1)
	msg := fromDelivery(d)
	// A delivery whose channel closed before its handler started was requeued by the broker when the
	// channel closed: running it now would only make a second copy to deduplicate.
	if ch, ok := d.Acknowledger.(*amqp.Channel); ok && ch.IsClosed() {
		s.ackFailed(msg, amqp.ErrClosed)
		return
	}
	if s.closed.Load() {
		// Taken from the broker and not started: give it back, uncounted, for another replica.
		s.requeue(d, msg)
		return
	}

	out := messaging.Process(b.stop, b.cfg.Config, s.sub, msg)

	// A delivery whose channel closed while the handler ran was already requeued by the broker: moving
	// or acknowledging it now would leave two live copies. The check cannot close the window after it: a
	// channel that closes between this line and the move leaves the requeued original and the copy, which
	// is the duplicate a consumer that deduplicates on the ID absorbs.
	if ch, ok := d.Acknowledger.(*amqp.Channel); ok && ch.IsClosed() {
		s.ackFailed(msg, amqp.ErrClosed)
		return
	}
	switch out.Action {
	case messaging.Ack:
		s.ack(d, msg)
	case messaging.Retry:
		// Process numbered the copy one past the attempt that failed, and that attempt is the step.
		key := retryQueue(s.sub.Queue, out.Message.Attempt-1)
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
	if err := s.mover.move(key, out.Message); err != nil {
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
