package memory

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

type state int

const (
	open    state = iota // Publish and Subscribe work and handlers are fed
	closing              // Close began: Subscribe is refused, Publish is accepted, nothing is delivered
	closed               // Close finished: Publish and Subscribe are refused
)

// Broker is a messaging.Broker in this process. It is safe for concurrent use.
type Broker struct {
	cfg    messaging.Config
	logger *slog.Logger

	// stop is the handlers' context. It ends only when a Close deadline passes: a handler never sees
	// the shutdown otherwise, since Close waits for it.
	stop     context.Context
	stopFunc context.CancelFunc
	workers  sync.WaitGroup

	// mu guards everything below, and is the lock of every queue's condition.
	mu      sync.Mutex
	state   state
	queues  map[string]*queue   // by queue name
	routes  map[string][]*queue // by topic, in the order the queues were subscribed
	dead    map[string][]messaging.Message
	retries map[*retry]struct{} // retries waiting for their delay
	queued  int                 // messages waiting in all queues
	running int                 // handlers running
	changed chan struct{}       // closed and cleared by signal; nil while nobody waits
	cut     error               // the ErrShutdownTimeout of the Close whose deadline ended the handlers
}

// retry is a message waiting for its delay to pass before going back to its queue.
type retry struct{ timer *time.Timer }

var _ messaging.Broker = (*Broker)(nil)

// New is a broker in this process: every rule of messaging, no network. It is for tests and
// single-process tools. A zero field of cfg takes its default; an invalid one is ErrInvalidConfig. It
// panics on a nil logger, a wiring bug.
func New(cfg messaging.Config, logger *slog.Logger) (*Broker, error) {
	if logger == nil {
		panic("memory: New needs a *slog.Logger")
	}
	cfg, err := cfg.Resolve()
	if err != nil {
		return nil, err
	}
	b := &Broker{
		cfg:     cfg,
		logger:  logger,
		queues:  make(map[string]*queue),
		routes:  make(map[string][]*queue),
		dead:    make(map[string][]messaging.Message),
		retries: make(map[*retry]struct{}),
	}
	b.stop, b.stopFunc = context.WithCancel(context.Background())
	return b, nil
}

// Publish puts a copy of msg in every queue subscribed to its topic and returns, so it is
// synchronous: when it returns nil, the message is in every bound queue. A topic with no subscription
// accepts the message and drops it. While Close is waiting for handlers Publish is still accepted, since
// a running handler may publish a follow-up event, but nothing is delivered any more and the message is
// dropped, as everything else a closing broker holds.
//
// The message is checked as messaging.PrepareMessage says (ErrInvalidMessage), then ctx (ErrCanceled
// or ErrTimeout, pair "op" "publish"), then the broker's state (ErrClosed).
func (b *Broker) Publish(ctx context.Context, msg messaging.Message) error {
	msg, err := messaging.PrepareMessage(msg)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return endedContext("publish", err)
	}
	// A delivery's attempt is 1 on its first try; PrepareMessage left it 0.
	msg.Attempt = 1

	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case closed:
		return fault.New(messaging.ErrClosed, "op", "publish")
	case closing:
		return nil
	}
	for _, q := range b.routes[msg.Topic] {
		q.push(b, cloneMessage(msg), false)
	}
	return nil
}

// Subscribe starts the subscription's handlers: Concurrency goroutines that run until Close. ctx only
// bounds the call, so an ended ctx is refused (ErrCanceled or ErrTimeout, pair "op" "subscribe") and
// canceling it later changes nothing. The checks run in this order: the subscription as
// Subscription.Validate says (ErrInvalidSubscription), the broker's state (ErrClosed), a queue already
// subscribed on this broker (ErrInvalidSubscription with the reason "already subscribed"), then ctx.
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	if err := sub.Validate(); err != nil {
		return err
	}
	// The caller may reuse its slice. A topic listed twice routes once, or the queue would get two copies.
	sub.Topics = slices.Compact(slices.Sorted(slices.Values(sub.Topics)))
	// Process takes the broker's delays when the subscription has none. Cloned: the caller may reuse its slice.
	sub.RetryDelays = slices.Clone(sub.RetryDelays)

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != open {
		return fault.New(messaging.ErrClosed, "op", "subscribe")
	}
	if _, ok := b.queues[sub.Queue]; ok {
		return fault.New(messaging.ErrInvalidSubscription, "field", "Queue", "reason", "already subscribed")
	}
	if err := ctx.Err(); err != nil {
		return endedContext("subscribe", err)
	}
	q := newQueue(b, sub)
	b.queues[sub.Queue] = q
	for _, topic := range sub.Topics {
		b.routes[topic] = append(b.routes[topic], q)
	}
	b.workers.Add(b.cfg.Concurrency)
	for range b.cfg.Concurrency {
		go q.work(b)
	}
	return nil
}

// Close stops delivering, waits for the deliveries in flight until ctx ends, and releases the workers.
// A delivery is in flight from the moment a worker takes it to the end of its settlement (the handler,
// then its retry, dead letter or give-back), and Close never returns nil while one is.
//
//   - Closing: Subscribe is refused (ErrClosed), Publish is accepted and dropped, and what is queued or
//     waiting for a retry is dropped: this is a process's memory, so a test calls Wait first.
//   - If ctx ends before the handlers have returned, their contexts are canceled and Close returns
//     ErrShutdownTimeout with the pair "inFlight" (the deliveries in flight). A handler that ignores
//     its context runs on; the delivery is dropped when it returns.
//   - Closes that overlap: the earliest deadline ends the handlers, and every Close call that overlaps
//     returns ErrShutdownTimeout (the same fault, wrapping the context error of the call whose deadline
//     it was) if any handler was interrupted, also one whose own ctx has not ended. A call never returns
//     nil for handlers another call's deadline cut.
//   - Closed: Publish and Subscribe are refused (ErrClosed). A Close that does not overlap one in
//     progress, made after the first returned, returns nil.
func (b *Broker) Close(ctx context.Context) error {
	b.mu.Lock()
	switch b.state {
	case closed:
		b.mu.Unlock()
		return nil
	case open:
		b.state = closing
		b.dropPending()
		for _, q := range b.queues {
			q.ready.Broadcast() // idle workers end
		}
	}
	// Another call's deadline may end the wait: b.cut is then set and signaled.
	err := b.await(ctx, func() bool { return b.running == 0 || b.cut != nil })
	if err != nil && b.cut == nil {
		b.cut = fault.Wrap(err, messaging.ErrShutdownTimeout, "inFlight", b.running)
		b.signal() // wakes the overlapping calls
	}
	b.state = closed
	cut := b.cut
	b.mu.Unlock()

	// Cancel in both cases: after the deadline it tells the handlers to stop, and after a drain it
	// only releases the context.
	b.stopFunc()
	if cut != nil {
		return cut
	}
	b.workers.Wait() // every handler has returned, so the workers are on their way out
	return nil
}

// Wait returns once nothing is queued, running or waiting for a retry, so a test can publish and then
// wait instead of sleeping. When ctx ends first it returns ErrCanceled or ErrTimeout with the pair "op"
// "wait". After Close it waits only for handlers that outlived the Close deadline.
func (b *Broker) Wait(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.await(ctx, func() bool { return b.queued == 0 && b.running == 0 && len(b.retries) == 0 }); err != nil {
		return endedContext("wait", err)
	}
	return nil
}

// DeadLetters is every message dead-lettered from queue so far, oldest first, as copies: changing them
// changes nothing the broker holds. It stays available after Close.
func (b *Broker) DeadLetters(queue string) []messaging.Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]messaging.Message, len(b.dead[queue]))
	for i, msg := range b.dead[queue] {
		out[i] = cloneMessage(msg)
	}
	return out
}

// settle applies Process's decision to a delivery that has finished running.
func (b *Broker) settle(q *queue, msg messaging.Message, out messaging.Outcome) {
	// Logged before the state changes below: a caller of Wait reads the log once it returns.
	b.log(q, msg, out)

	b.mu.Lock()
	defer b.mu.Unlock()
	switch out.Action {
	case messaging.Retry:
		b.scheduleRetry(q, out)
	case messaging.DeadLetter:
		b.dead[q.sub.Queue] = append(b.dead[q.sub.Queue], out.Message)
	case messaging.Requeue:
		// Shutdown interrupted the handler, so the broker is already closing and this is dropped, as
		// everything else queued; the rule lives here so that it reads the same as RabbitMQ's.
		if b.state == open {
			q.push(b, msg, true)
		}
	}
	b.running--
	b.signal()
}

// scheduleRetry puts out.Message back in q once out.Delay has passed. The broker's mutex is held.
func (b *Broker) scheduleRetry(q *queue, out messaging.Outcome) {
	if b.state != open {
		return // nothing is delivered after Close began
	}
	r := &retry{}
	r.timer = time.AfterFunc(out.Delay, func() { b.fire(r, q, out.Message) })
	b.retries[r] = struct{}{}
}

// fire runs when a retry's delay has passed.
func (b *Broker) fire(r *retry, q *queue, msg messaging.Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.retries[r]; !ok {
		return // Close dropped it while the timer was firing
	}
	delete(b.retries, r)
	if b.state == open {
		q.push(b, msg, false)
	}
	b.signal()
}

// dropPending forgets what is queued and stops the timers of the retries waiting. The broker's mutex
// is held. A timer that is already firing finds its retry gone and does nothing.
func (b *Broker) dropPending() {
	for _, q := range b.queues {
		clear(q.items)
		q.items = nil
	}
	b.queued = 0
	for r := range b.retries {
		// Only frees the timer early: the retry is forgotten below, so a late fire finds nothing.
		r.timer.Stop()
		delete(b.retries, r)
	}
	b.signal()
}

// await blocks until done reports true or ctx ends, and returns ctx's error in the second case. The
// broker's mutex is held on entry and on return, and released while waiting.
func (b *Broker) await(ctx context.Context, done func() bool) error {
	for !done() {
		if b.changed == nil {
			b.changed = make(chan struct{})
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
			b.mu.Lock()
		case <-ctx.Done():
			b.mu.Lock()
			if done() {
				return nil
			}
			return ctx.Err()
		}
	}
	return nil
}

// signal wakes everyone in await. The broker's mutex is held. The channel is made only when someone
// waits, so a broker nobody waits on pays nothing per message.
func (b *Broker) signal() {
	if b.changed != nil {
		close(b.changed)
		b.changed = nil
	}
}

// log writes the line a delivery's outcome calls for, with the events and keys of the messaging
// design. "attempt" is the one that just ran: a retry is scheduled after attempt n, and a dead letter
// says how many were made. Never a body or a header value.
func (b *Broker) log(q *queue, msg messaging.Message, out messaging.Outcome) {
	queue, topic, id := slog.String("queue", q.sub.Queue), slog.String("topic", msg.Topic), slog.String("messageID", msg.ID)
	switch out.Action {
	case messaging.Retry:
		b.logger.LogAttrs(b.stop, slog.LevelWarn, "messaging.message.retried", queue, topic, id,
			slog.Int("attempt", msg.Attempt), slog.Duration("delay", out.Delay), slog.Any("error", out.Err))
	case messaging.DeadLetter:
		b.logger.LogAttrs(b.stop, slog.LevelError, "messaging.message.deadLettered", queue, topic, id,
			slog.Int("attempt", out.Message.Attempt), slog.String("reason", out.Message.Headers[messaging.HeaderReason]),
			slog.Any("error", out.Err))
	case messaging.Requeue:
		b.logger.LogAttrs(b.stop, slog.LevelDebug, "messaging.message.requeued", queue, topic, id)
	}
}

// endedContext is the fault of a call whose ctx ended: canceled or timed out, wrapping ctx's error.
func endedContext(op string, err error) error {
	code := messaging.ErrCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		code = messaging.ErrTimeout
	}
	return fault.Wrap(err, code, "op", op)
}

// cloneMessage shares neither Body nor Headers with msg. A nil stays nil.
func cloneMessage(msg messaging.Message) messaging.Message {
	msg.Body = bytes.Clone(msg.Body)
	msg.Headers = maps.Clone(msg.Headers)
	return msg
}
