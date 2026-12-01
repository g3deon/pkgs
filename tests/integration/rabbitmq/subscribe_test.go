//go:build integration

package rabbitmq_test

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// waitFor polls cond every 10 ms and fails the test with what it waited for after 15 s.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// receive waits up to 15 s for a value on ch and fails the test with what it waited for, so a
// regression ends a run with a message and not at go test's timeout.
func receive[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(15 * time.Second):
		t.Fatalf("gave up waiting for %s", what)
		panic("unreachable")
	}
}

// seen records the deliveries a handler got.
type seen struct {
	mu   sync.Mutex
	msgs []messaging.Message
}

func (s *seen) add(msg messaging.Message) {
	msg.Headers = maps.Clone(msg.Headers)
	s.mu.Lock()
	s.msgs = append(s.msgs, msg)
	s.mu.Unlock()
}

func (s *seen) all() []messaging.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]messaging.Message(nil), s.msgs...)
}

func (s *seen) ids() map[string]int {
	out := map[string]int{}
	for _, m := range s.all() {
		out[m.ID]++
	}
	return out
}

func subscribeWith(t *testing.T, b testBroker, queue string, topics []string, h messaging.Handler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: topics, Handler: h}); err != nil {
		t.Fatalf("Subscribe(%s) error = %v", queue, err)
	}
}

// getOne polls a raw Get on queue until a message is there (and removes it).
func getOne(t *testing.T, ch *amqp.Channel, queue string) amqp.Delivery {
	t.Helper()
	var d amqp.Delivery
	waitFor(t, "a message in "+queue, func() bool {
		var ok bool
		var err error
		d, ok, err = ch.Get(queue, true)
		if err != nil {
			t.Fatalf("Get(%s) error = %v", queue, err)
		}
		return ok
	})
	return d
}

func TestDeadLetter_WireHeaders(t *testing.T) {
	const queue = "sub.wire"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	subscribeWith(t, b, queue, []string{"sub.failed"}, func(context.Context, messaging.Message) error {
		return messaging.Permanent(fault.New(fault.NotFound, "secret", "s3cr3t"))
	})
	if err := b.Publish(t.Context(), messaging.Message{
		ID: "id-1", Topic: "sub.failed", Body: []byte("payload"), Headers: map[string]string{"x-correlation-id": "c1"},
	}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	d := getOne(t, adminChannel(t), queue+".dlq")
	if d.MessageId != "id-1" || string(d.Body) != "payload" || d.DeliveryMode != amqp.Persistent {
		t.Errorf("dead letter = id %q, body %q, delivery mode %d, want id-1, payload, %d", d.MessageId, d.Body, d.DeliveryMode, amqp.Persistent)
	}
	want := map[string]string{
		"x-correlation-id":      "c1",
		messaging.HeaderTopic:   "sub.failed",
		messaging.HeaderAttempt: "1",
		messaging.HeaderReason:  "permanent",
		messaging.HeaderError:   "1",
		messaging.HeaderQueue:   queue,
	}
	for key, wantValue := range want {
		got, isString := d.Headers[key].(string)
		if !isString || got != wantValue {
			t.Errorf("header %s = %#v, want the string %q", key, d.Headers[key], wantValue)
		}
	}
	for key, value := range d.Headers {
		if s, ok := value.(string); ok && strings.Contains(s, "s3cr3t") {
			t.Errorf("header %s holds the error's context: %q", key, s)
		}
	}
}

func TestDelivery_ForeignProducer(t *testing.T) {
	const queue = "sub.foreign"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})

	// A producer that knows nothing of the package: no headers at all, and a header that is not text.
	err := adminChannel(t).PublishWithContext(t.Context(), b.exchange, "sub.created", false, false, amqp.Publishing{
		MessageId: "f-1",
		Body:      []byte("foreign"),
		Headers:   amqp.Table{"x-number": int32(7), "x-text": "kept"},
	})
	if err != nil {
		t.Fatalf("raw publish: %v", err)
	}
	waitFor(t, "the foreign message", func() bool { return len(got.all()) >= 1 })

	msg := got.all()[0]
	if msg.Topic != "sub.created" || msg.Attempt != 1 || msg.ID != "f-1" || string(msg.Body) != "foreign" {
		t.Errorf("handler saw %+v, want topic sub.created, attempt 1, ID f-1, body foreign", msg)
	}
	if want := map[string]string{"x-text": "kept"}; !maps.Equal(msg.Headers, want) {
		t.Errorf("handler saw headers %v, want %v: a header that is not text is dropped", msg.Headers, want)
	}
}

func TestDelivery_PackageHeadersNeverReachAHandler(t *testing.T) {
	const queue = "sub.package"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})

	// What a dead letter replayed by an operator's move looks like: it carries the dead-letter headers.
	err := adminChannel(t).PublishWithContext(t.Context(), b.exchange, "sub.created", false, false, amqp.Publishing{
		MessageId: "r-1",
		Headers: amqp.Table{
			messaging.HeaderTopic:   "sub.created",
			messaging.HeaderAttempt: "4",
			messaging.HeaderReason:  "exhausted",
			messaging.HeaderError:   "1",
			messaging.HeaderQueue:   queue,
			"x-death":               []any{amqp.Table{"count": int64(1)}},
			"x-first-death-queue":   queue,
			"x-last-death-reason":   "rejected",
			"X-Messaging-Topic":     "other.topic", // the package's names in any case are the package's
			"x-Messaging-Reason":    "exhausted",
			"X-DEATH":               "broker",
			"X-First-Death-Reason":  "rejected",
			"X-LAST-DEATH-QUEUE":    queue,
			"x-correlation-id":      "c1",
		},
	})
	if err != nil {
		t.Fatalf("raw publish: %v", err)
	}
	waitFor(t, "the replayed message", func() bool { return len(got.all()) >= 1 })

	msg := got.all()[0]
	if msg.Attempt != 4 || msg.Topic != "sub.created" {
		t.Errorf("Attempt = %d, Topic = %q, want 4 and sub.created from the exact keys", msg.Attempt, msg.Topic)
	}
	if want := map[string]string{"x-correlation-id": "c1"}; !maps.Equal(msg.Headers, want) {
		t.Errorf("handler saw headers %v, want exactly %v", msg.Headers, want)
	}
}

func TestRetry_DeletedDelayQueue(t *testing.T) {
	const queue = "sub.deleted"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		if len(got.all()) == 1 {
			return fault.New(fault.NotFound)
		}
		return nil
	})
	// Subscribe declared the delay queue; with it gone, the move is confirmed but returned unrouted.
	if _, err := adminChannel(t).QueueDelete(queue+".retry.100ms", false, false, false); err != nil {
		t.Fatalf("delete the delay queue: %v", err)
	}

	if err := b.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "sub.created"}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	waitFor(t, "the second attempt", func() bool { return len(got.all()) >= 2 })

	msgs := got.all()
	if msgs[1].ID != "id-1" || msgs[1].Attempt != 2 {
		t.Errorf("second delivery = ID %q attempt %d, want id-1 attempt 2: the retry was lost or came back as a redelivery", msgs[1].ID, msgs[1].Attempt)
	}
	if _, err := adminChannel(t).QueueDeclarePassive(queue+".retry.100ms", true, false, false, false, nil); err != nil {
		t.Errorf("the delay queue was not declared again: %v", err)
	}
}

func TestDeadLetter_DeletedDeadLetterQueue(t *testing.T) {
	const queue = "sub.deleteddlq"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	subscribeWith(t, b, queue, []string{"sub.failed"}, func(context.Context, messaging.Message) error {
		return messaging.Permanent(fault.New(fault.NotFound))
	})
	if _, err := adminChannel(t).QueueDelete(queue+".dlq", false, false, false); err != nil {
		t.Fatalf("delete the dead-letter queue: %v", err)
	}

	if err := b.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "sub.failed"}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	// The queue is declared again by the move; a passive declare of a missing queue closes its channel,
	// so each probe has its own.
	waitFor(t, "the dead-letter queue to be declared again", func() bool {
		ch, err := admin.Channel()
		if err != nil {
			t.Fatalf("admin channel: %v", err)
		}
		defer ch.Close()
		_, err = ch.QueueDeclarePassive(queue+".dlq", true, false, false, false, nil)
		return err == nil
	})
	d := getOne(t, adminChannel(t), queue+".dlq")
	if d.MessageId != "id-1" {
		t.Errorf("dead letter ID = %q, want id-1: the dead letter was lost", d.MessageId)
	}
}

func TestSubscribe_QueueTwice(t *testing.T) {
	const queue = "sub.twice"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	subscribeOK(t, b, queue, "sub.created")

	err := b.Subscribe(t.Context(), messaging.Subscription{Queue: queue, Topics: []string{"sub.other"}, Handler: nothing})
	if !fault.Is(err, messaging.ErrInvalidSubscription) || !strings.Contains(err.Error(), "reason=already subscribed") {
		t.Errorf("Subscribe(same queue) error = %v, want ErrInvalidSubscription with reason=already subscribed", err)
	}
}

func TestClose_DeadlineRedelivers(t *testing.T) {
	const queue = "sub.deadline"
	deleteQueues(t, queue)
	a := open(t, nil, nil)
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	subscribeWith(t, a, queue, []string{"sub.created"}, func(context.Context, messaging.Message) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release // ignores its context, as a handler may
		return nil
	})
	if err := a.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "sub.created"}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	receive(t, started, "the handler to start")

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := a.Close(ctx); !fault.Is(err, messaging.ErrShutdownTimeout) {
		t.Fatalf("Close() error = %v, want ErrShutdownTimeout", err)
	}

	// A new broker on the same queue gets the message A never acknowledged.
	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	waitFor(t, "the redelivery to the other broker", func() bool { return got.ids()["id-1"] >= 1 })
	if m := got.all()[0]; m.Attempt != 1 {
		t.Errorf("redelivered Attempt = %d, want 1: a redelivery is not an attempt", m.Attempt)
	}
}

// waitClosing returns once b's Close has begun, which shows as Subscribe giving ErrClosed.
func waitClosing(t *testing.T, b testBroker, queue string) {
	t.Helper()
	probes := 0
	waitFor(t, "Subscribe to give ErrClosed", func() bool {
		probes++
		name := fmt.Sprintf("%s.probe%d", queue, probes)
		deleteQueues(t, name)
		err := b.Subscribe(t.Context(), messaging.Subscription{Queue: name, Topics: []string{"sub.probe"}, Handler: nothing})
		switch {
		case err == nil:
			return false
		case fault.Is(err, messaging.ErrClosed):
			return true
		}
		t.Fatalf("Subscribe while waiting for Close: error = %v", err)
		return false
	})
}

// With a prefetch of one, only the running handler's message is out of the queue: Close lets it finish
// and the other two never leave the queue. (The test for a delivery already prefetched and given back
// is TestClose_PrefetchedNackedBack.)
func TestClose_RunningFinishesAndTheRestStaysQueued(t *testing.T) {
	const queue = "sub.prefetch"
	deleteQueues(t, queue)
	a := open(t, func(c *rabbitmq.Config) { c.Concurrency = 1; c.HandlerTimeout = 30 * time.Second }, nil)
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	var handled seen
	subscribeWith(t, a, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		handled.add(msg)
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	})
	for i := 1; i <= 3; i++ {
		if err := a.Publish(t.Context(), messaging.Message{ID: fmt.Sprintf("id-%d", i), Topic: "sub.created"}); err != nil {
			t.Fatalf("Publish() error = %v", err)
		}
	}
	receive(t, started, "the handler to start")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	closed := make(chan error, 1)
	go func() { closed <- a.Close(ctx) }()
	waitClosing(t, a, queue)
	once.Do(func() { close(release) })
	if err := receive(t, closed, "Close to return"); err != nil {
		t.Fatalf("Close() error = %v, want nil", err)
	}
	if n := len(handled.all()); n != 1 {
		t.Errorf("A's handler ran %d times, want once: Close takes no more deliveries", n)
	}

	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	waitFor(t, "the two other messages on broker B", func() bool { return len(got.ids()) >= 2 })
	first := handled.all()[0].ID
	for id, n := range got.ids() {
		if id == first {
			t.Errorf("B received %s, which A handled and acknowledged", id)
		}
		if n != 1 {
			t.Errorf("B received %s %d times, want once", id, n)
		}
	}
}

// gatedLogger is a slog.Handler that records every record's message and blocks the goroutine that logs
// the first one named gate until release is closed.
type gatedLogger struct {
	gate    string
	reached chan struct{} // closed when the gate's record arrived
	release chan struct{}
	once    sync.Once
	mu      sync.Mutex
	records []slog.Record
}

func (g *gatedLogger) Enabled(context.Context, slog.Level) bool { return true }
func (g *gatedLogger) WithAttrs([]slog.Attr) slog.Handler       { return g }
func (g *gatedLogger) WithGroup(string) slog.Handler            { return g }

func (g *gatedLogger) Handle(_ context.Context, r slog.Record) error {
	g.mu.Lock()
	g.records = append(g.records, r.Clone())
	g.mu.Unlock()
	if r.Message == g.gate {
		first := false
		g.once.Do(func() { first = true; close(g.reached) })
		if first {
			<-g.release
		}
	}
	return nil
}

// count is how many records have the message msg and, when id is not empty, that messageID.
func (g *gatedLogger) count(msg, id string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, r := range g.records {
		if r.Message != msg {
			continue
		}
		match := id == ""
		r.Attrs(func(a slog.Attr) bool {
			if a.Key == "messageID" && a.Value.String() == id {
				match = true
			}
			return true
		})
		if match {
			n++
		}
	}
	return n
}

// A delivery the broker already handed to the process (prefetched) but no worker started is nacked back
// to the queue when Close begins, and a second broker gets it as a first attempt.
//
// The first message is dead-lettered, and the worker is held in the log line that follows its
// acknowledgement. By then the broker has delivered the second one to the consumer: with a prefetch of
// one, that happens only once the first is acknowledged. Close begins while the worker is held, so the
// second delivery is read after Close stopped taking.
func TestClose_PrefetchedNackedBack(t *testing.T) {
	const queue = "sub.nackedback"
	deleteQueues(t, queue)
	gate := &gatedLogger{gate: "messaging.message.deadLettered", reached: make(chan struct{}), release: make(chan struct{})}
	var releaseOnce sync.Once
	releaseGate := func() { releaseOnce.Do(func() { close(gate.release) }) }
	t.Cleanup(releaseGate) // runs before open's Close, so a failed test does not leave the worker held

	a := open(t, func(c *rabbitmq.Config) { c.Concurrency = 1 }, slog.New(gate))
	var handled seen
	subscribeWith(t, a, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		handled.add(msg)
		return messaging.Permanent(fault.New(fault.NotFound))
	})
	for _, id := range []string{"id-1", "id-2"} {
		if err := a.Publish(t.Context(), messaging.Message{ID: id, Topic: "sub.created"}); err != nil {
			t.Fatalf("Publish(%s) error = %v", id, err)
		}
	}
	receive(t, gate.reached, "the first message to be dead-lettered")
	// No ready message left means the second one was delivered to the consumer. Consumers is no proof of
	// anything: a quorum queue keeps a canceled consumer listed while it holds unacknowledged deliveries.
	probe := adminChannel(t)
	waitFor(t, "the second message to be prefetched", func() bool {
		q, err := probe.QueueDeclarePassive(queue, true, false, false, false, nil)
		if err != nil {
			t.Fatalf("passive declare of %s: %v", queue, err)
		}
		return q.Messages == 0
	})

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	closed := make(chan error, 1)
	go func() { closed <- a.Close(ctx) }()
	waitClosing(t, a, queue)
	time.Sleep(200 * time.Millisecond) // the consumer's cancellation reaches the broker
	releaseGate()
	if err := receive(t, closed, "Close to return"); err != nil {
		t.Fatalf("Close() error = %v, want nil", err)
	}
	if n := len(handled.all()); n != 1 {
		t.Errorf("A's handler ran %d times, want once: the prefetched delivery was started after Close began", n)
	}
	if n := gate.count("messaging.message.requeued", "id-2"); n != 1 {
		t.Errorf("messaging.message.requeued for id-2 was logged %d times, want once", n)
	}

	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"sub.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	waitFor(t, "id-2 on broker B", func() bool { return got.ids()["id-2"] >= 1 })
	msgs := got.all()
	if len(msgs) != 1 || msgs[0].ID != "id-2" || msgs[0].Attempt != 1 {
		t.Errorf("broker B got %+v, want id-2 once at attempt 1: a give-back is not an attempt, and id-1 is a dead letter", msgs)
	}
}

func TestClose_ExpiredContext(t *testing.T) {
	// Nothing in flight: an ended context is no failure.
	idle := open(t, nil, nil)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if err := idle.Close(expired); err != nil {
		t.Errorf("Close(expired ctx, nothing running) error = %v, want nil", err)
	}
	if err := idle.Publish(t.Context(), messaging.Message{Topic: "sub.created"}); !fault.Is(err, messaging.ErrClosed) {
		t.Errorf("Publish() after Close error = %v, want ErrClosed", err)
	}

	// A handler still running: the only error Close may give is ErrShutdownTimeout.
	const queue = "sub.expired"
	deleteQueues(t, queue)
	busy := open(t, nil, nil)
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	subscribeWith(t, busy, queue, []string{"sub.created"}, func(context.Context, messaging.Message) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	})
	if err := busy.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "sub.created"}); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	receive(t, started, "the handler to start")
	if err := busy.Close(expired); !fault.Is(err, messaging.ErrShutdownTimeout) {
		t.Errorf("Close(expired ctx, a handler running) error = %v, want ErrShutdownTimeout", err)
	}
}

// Two Close calls that overlap: the earliest deadline ends the handlers, and every overlapping call
// returns ErrShutdownTimeout, also the one whose own deadline was far away.
func TestClose_Overlapping(t *testing.T) {
	for _, longFirst := range []bool{true, false} {
		name := "short deadline first"
		if longFirst {
			name = "long deadline first"
		}
		t.Run(name, func(t *testing.T) {
			queue := fmt.Sprintf("sub.overlap%v", longFirst)
			deleteQueues(t, queue)
			b := open(t, nil, nil)
			started, release := make(chan struct{}, 1), make(chan struct{})
			var once sync.Once
			t.Cleanup(func() { once.Do(func() { close(release) }) })
			subscribeWith(t, b, queue, []string{"sub.created"}, func(context.Context, messaging.Message) error {
				select {
				case started <- struct{}{}:
				default:
				}
				<-release // ignores its context, as a handler may
				return nil
			})
			if err := b.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "sub.created"}); err != nil {
				t.Fatalf("Publish() error = %v", err)
			}
			receive(t, started, "the handler to start")

			long, cancelLong := context.WithTimeout(t.Context(), time.Minute)
			defer cancelLong()
			// The short deadline must still be ahead when the second Close is issued, or the calls do not
			// overlap and the second one rightly returns nil: 3 s is far more than the probes of waitClosing take.
			short, cancelShort := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancelShort()
			first, second := short, long
			if longFirst {
				first, second = long, short
			}
			firstDone := make(chan error, 1)
			go func() { firstDone <- b.Close(first) }()
			waitClosing(t, b, queue)
			// The second Close overlaps the first only while the first has not returned and the short
			// deadline has not passed: say so as a slow setup, not as a product failure.
			select {
			case err := <-firstDone:
				t.Fatalf("setup too slow: the first Close returned (%v) before the second was issued, so the calls cannot overlap", err)
			default:
			}
			if short.Err() != nil {
				t.Fatal("setup too slow: the short deadline passed before the second Close was issued, so the calls cannot overlap")
			}
			secondDone := make(chan error, 1)
			go func() { secondDone <- b.Close(second) }()

			for who, done := range map[string]chan error{"first": firstDone, "second": secondDone} {
				select {
				case err := <-done:
					if !fault.Is(err, messaging.ErrShutdownTimeout) || !strings.Contains(err.Error(), "inFlight=1") {
						t.Errorf("%s Close() error = %v, want ErrShutdownTimeout with inFlight=1", who, err)
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("%s Close() did not return: the short deadline did not end the handlers", who)
				}
			}
			if err := b.Close(t.Context()); err != nil {
				t.Errorf("Close() after both returned = %v, want nil", err)
			}
		})
	}
}
