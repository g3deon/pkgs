//go:build integration

package rabbitmq_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"runtime/pprof"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

const (
	eventLost     = "messaging.connection.lost"
	eventRestored = "messaging.connection.restored"
	eventRetrying = "messaging.connection.retrying"
	eventSubRetry = "messaging.subscription.retrying"
	eventAckFail  = "messaging.message.ackFailed"
	eventRetried  = "messaging.message.retried"
)

// lockedBuffer is a log destination the broker's goroutines write while a test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// count is how many events are named msg.
func (l *lockedBuffer) count(msg string) int {
	n := 0
	for _, event := range l.events() {
		if event["msg"] == msg {
			n++
		}
	}
	return n
}

// events are the JSON lines written so far, in order.
func (l *lockedBuffer) events() []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(l.String(), "\n") {
		var event map[string]any
		if line != "" && json.Unmarshal([]byte(line), &event) == nil {
			out = append(out, event)
		}
	}
	return out
}

// index is the position of the first event named msg, or -1.
func (l *lockedBuffer) index(msg string) int {
	for i, event := range l.events() {
		if event["msg"] == msg {
			return i
		}
	}
	return -1
}

func (l *lockedBuffer) has(msg string) bool { return l.index(msg) >= 0 }

func recordingLogger() (*slog.Logger, *lockedBuffer) {
	logs := &lockedBuffer{}
	return slog.New(slog.NewJSONHandler(logs, nil)), logs
}

// openProxied opens a broker whose connection goes through a proxy the test can cut.
func openProxied(t *testing.T, logger *slog.Logger, mutate func(*rabbitmq.Config)) (testBroker, *proxy) {
	t.Helper()
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("RABBITMQ_TEST_URL is not a URL: %v", err)
	}
	p := newProxy(t, u.Host)
	u.Host = p.Addr()
	b := open(t, func(c *rabbitmq.Config) {
		c.URL = u.String()
		if mutate != nil {
			mutate(c)
		}
	}, logger)
	return b, p
}

// publishOK publishes with a 15 s bound and fails the test on any error.
func publishOK(t *testing.T, b testBroker, id, topic string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := b.Publish(ctx, messaging.Message{ID: id, Topic: topic}); err != nil {
		t.Fatalf("Publish(%s) error = %v", id, err)
	}
}

// closeNow closes the broker with 10 s and fails the test on an error.
func closeNow(t *testing.T, b testBroker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
}

// queueState is a queue's ready messages and its consumers; ok is false while the queue does not
// exist. A passive declare of a missing queue closes its channel, so each probe has its own.
func queueState(t *testing.T, name string) (messages, consumers int, ok bool) {
	t.Helper()
	ch, err := admin.Channel()
	if err != nil {
		t.Fatalf("admin channel: %v", err)
	}
	defer ch.Close()
	q, err := ch.QueueDeclarePassive(name, true, false, false, false, nil)
	if err != nil {
		return 0, 0, false
	}
	return q.Messages, q.Consumers, true
}

// driverStacks are the stacks of the goroutines the driver runs, which must all be gone once Close
// returned: the supervisor, the keepers, the workers and any Subscribe it left behind.
func driverStacks() []string {
	var buf bytes.Buffer
	_ = pprof.Lookup("goroutine").WriteTo(&buf, 2)
	var out []string
	for _, stack := range strings.Split(buf.String(), "\n\n") {
		if strings.Contains(stack, "go.g3deon.com/pkgs/messaging/rabbitmq.") {
			out = append(out, stack)
		}
	}
	return out
}

// waitDriverGoroutinesGone fails the test, with the stacks, when the driver still runs a goroutine 10 s
// after its Close returned.
func waitDriverGoroutinesGone(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		stacks := driverStacks()
		if len(stacks) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d goroutines of the driver outlived Close:\n%s", len(stacks), strings.Join(stacks, "\n\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestReconnect_PublishAndConsumeResume(t *testing.T) {
	const queue = "rc.resume"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	publishOK(t, b, "id-1", "rc.created")
	waitFor(t, "the first message", func() bool { return got.ids()["id-1"] >= 1 })

	p.DropAll()
	publishOK(t, b, "id-2", "rc.created")
	waitFor(t, "the message published after the drop", func() bool { return got.ids()["id-2"] >= 1 })
	waitFor(t, "the restored line", func() bool { return logs.has(eventRestored) })

	lost, restored := logs.index(eventLost), logs.index(eventRestored)
	if lost < 0 || restored < lost {
		t.Fatalf("lost at %d, restored at %d, want the lost line first", lost, restored)
	}
	events := logs.events()
	if events[lost]["level"] != "WARN" || events[lost]["host"] == nil || events[lost]["error"] == nil {
		t.Errorf("lost line = %v, want a warn with host and error", events[lost])
	}
	if events[restored]["level"] != "INFO" || events[restored]["host"] == nil || events[restored]["downFor"] == nil {
		t.Errorf("restored line = %v, want an info with host and downFor", events[restored])
	}
	if text := logs.String(); strings.Contains(text, "test:test") || strings.Contains(text, "amqp://") {
		t.Errorf("logs hold the URL or the credentials: %q", text)
	}

	closeNow(t, b)
	waitDriverGoroutinesGone(t)
}

// inFlightDrop drops the connection while the first call of the handler is running, then lets that call
// return firstResult. It returns what the handler saw, the logs, and the queue's name once the broker is
// closed.
func inFlightDrop(t *testing.T, queue string, firstResult error, settle time.Duration) (*seen, *lockedBuffer) {
	t.Helper()
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	gate, entered := make(chan struct{}), make(chan struct{}, 1)
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release) // runs before the broker's Close: a handler held on the gate would stall it
	var calls atomic.Int32
	got := &seen{}
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-gate
			return firstResult
		}
		return nil
	})
	publishOK(t, b, "id-1", "rc.created")
	receive(t, entered, "the first call")

	p.DropAll()
	// amqp091 sends the connection's close notification before it marks its channels closed, so the loss
	// line can come first: the wait for the redelivery below is what ends up deciding what the first call
	// does next, and the first call is held on the gate until then.
	waitFor(t, "the loss to be logged", func() bool { return logs.has(eventLost) })
	waitFor(t, "the redelivery", func() bool { return len(got.all()) >= 2 })
	release()
	waitFor(t, "the first call's acknowledgement to be refused", func() bool { return logs.has(eventAckFail) })

	// A copy made by a move would be back, as attempt 2, within settle (longer than a delay queue's TTL).
	time.Sleep(settle)

	// The redelivery is acknowledged and nothing is left on the queue, once the broker is closed.
	closeNow(t, b)
	waitFor(t, queue+" to be empty with no consumer", func() bool {
		messages, consumers, ok := queueState(t, queue)
		return ok && messages == 0 && consumers == 0
	})
	return got, logs
}

func TestReconnect_InFlightRedelivered(t *testing.T) {
	got, _ := inFlightDrop(t, "rc.inflight", nil, 0)
	for _, m := range got.all() {
		if m.ID != "id-1" || m.Attempt != 1 {
			t.Errorf("delivery = ID %q attempt %d, want id-1 attempt 1: a redelivery is not an attempt", m.ID, m.Attempt)
		}
	}
	if n := len(got.all()); n < 2 {
		t.Errorf("the handler ran %d times, want at least 2: the lost delivery must come back", n)
	}
}

// The first call fails after the connection was lost: the broker already requeued its delivery, so
// moving the message to a delay queue would leave two live copies.
func TestReconnect_InFlightFailedNotMoved(t *testing.T) {
	const queue = "rc.inflightfail"
	got, logs := inFlightDrop(t, queue, fault.New(fault.NotFound), 600*time.Millisecond)
	for _, m := range got.all() {
		if m.Attempt != 1 {
			t.Errorf("delivery = ID %q attempt %d, want attempt 1 only: the failed call must not be retried", m.ID, m.Attempt)
		}
	}
	if n := len(got.all()); n < 2 {
		t.Errorf("the handler ran %d times, want at least 2: the redelivery is handled with attempt 1", n)
	}
	if logs.has(eventRetried) {
		t.Error("a retry was logged for a delivery whose channel was closed")
	}
	for _, name := range []string{queue, queue + ".retry.100ms", queue + ".retry.200ms"} {
		if messages, _, ok := queueState(t, name); !ok || messages != 0 {
			t.Errorf("%s holds %d messages (exists %v), want 0: a copy of the failed delivery was made", name, messages, ok)
		}
	}
}

func TestReconnect_PublishInFlightResent(t *testing.T) {
	b, p := openProxied(t, nil, nil)
	ch, queue := rawQueue(t, b.exchange, "rc.flood")
	const total, workers = 200, 4
	var next atomic.Int64
	var dropped sync.Once
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= total {
					return
				}
				if i == total/3 {
					dropped.Do(p.DropAll)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				err := b.Publish(ctx, messaging.Message{ID: fmt.Sprintf("m-%03d", i), Topic: "rc.flood"})
				cancel()
				if err != nil {
					t.Errorf("Publish(m-%03d) error = %v", i, err)
				}
			}
		})
	}
	wg.Wait()

	ids := map[string]bool{}
	waitFor(t, "every message in the raw queue", func() bool {
		for {
			d, ok, err := ch.Get(queue, true)
			if err != nil {
				t.Fatalf("Get(%s) error = %v", queue, err)
			}
			if !ok {
				return len(ids) >= total
			}
			ids[d.MessageId] = true
		}
	})
}

func TestReconnect_PublishWaitsThenTimesOut(t *testing.T) {
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	p.Close() // no new connection
	p.DropAll()
	waitFor(t, "the loss to be logged", func() bool { return logs.has(eventLost) })

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := b.Publish(ctx, messaging.Message{ID: "id-1", Topic: "rc.created"})
	if !fault.Is(err, messaging.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Publish() error = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "reason=waiting for the broker") {
		t.Errorf("error = %q, want the pair reason=waiting for the broker", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Publish took %v, want about 300ms: a lost connection must not hold a call past its ctx", elapsed)
	}
}

func TestReconnect_CloseDuringOutage(t *testing.T) {
	const queue = "rc.outage"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	subscribeOK(t, b, queue, "rc.created")
	p.Close()
	p.DropAll()
	waitFor(t, "the loss to be logged", func() bool { return logs.has(eventLost) })
	time.Sleep(300 * time.Millisecond) // a redial or two fail meanwhile

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := b.Close(ctx)
	if elapsed := time.Since(start); elapsed > 2500*time.Millisecond {
		t.Errorf("Close took %v, want it back within its 2 s ctx", elapsed)
	}
	if err != nil && !fault.Is(err, messaging.ErrShutdownTimeout) {
		t.Errorf("Close() error = %v, want nil or ErrShutdownTimeout", err)
	}
	if err := b.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "rc.created"}); !fault.Is(err, messaging.ErrClosed) {
		t.Errorf("Publish() after Close error = %v, want ErrClosed", err)
	}
	waitDriverGoroutinesGone(t)
}

// A Close whose ctx has already expired does not wait the 5 s a ctx without a deadline gets: the
// connection's goodbye is bounded by a moment, even to a broker that has gone silent.
func TestClose_ExpiredContextIsBounded(t *testing.T) {
	tests := []struct {
		name    string
		giveCtx func() (context.Context, context.CancelFunc)
	}{
		{"deadline passed", func() (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
		}},
		// A signal's context: canceled, with no deadline to read.
		{"canceled without deadline", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			const queue = "rc.expired"
			deleteQueues(t, queue)
			b, p := openProxied(t, nil, nil)
			subscribeOK(t, b, queue, "rc.created")
			p.Stall()

			ctx, cancel := tt.giveCtx()
			defer cancel()
			start := time.Now()
			err := b.Close(ctx)
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("Close with an ended ctx took %v, want about 100ms, well under the 5 s of a ctx without a deadline", elapsed)
			}
			if err != nil {
				t.Errorf("Close() error = %v, want nil: nothing was in flight", err)
			}
			p.DropAll()
			waitDriverGoroutinesGone(t)
		})
	}
}

// A retry made after a reconnection goes through the new connection: the mover's channel is reopened on
// it, and the message comes back with attempt 2.
func TestReconnect_RetryAfterReconnect(t *testing.T) {
	const queue = "rc.again"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		if msg.Attempt < 2 {
			return fault.New(fault.NotFound)
		}
		return nil
	})
	p.DropAll()
	waitFor(t, "the restored line", func() bool { return logs.has(eventRestored) })
	waitFor(t, "the consumer to be back", func() bool {
		_, consumers, ok := queueState(t, queue)
		return ok && consumers == 1
	})

	publishOK(t, b, "id-1", "rc.created")
	waitFor(t, "the second attempt", func() bool {
		for _, m := range got.all() {
			if m.Attempt == 2 {
				return true
			}
		}
		return false
	})
}

// Retries and dead letters in flight while the connection keeps dropping: no message is lost (each is
// handled with attempt 2 at least once; a redelivery is allowed), the queues drain, and no goroutine of
// the driver is left spinning after Close.
func TestReconnect_MovesDuringDrops(t *testing.T) {
	const queue, total = "rc.moves", 30
	deleteQueues(t, queue)
	b, p := openProxied(t, nil, func(c *rabbitmq.Config) { c.Concurrency = 4 })
	var mu sync.Mutex
	succeeded := map[string]bool{}
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		if msg.Attempt < 2 {
			return fault.New(fault.NotFound)
		}
		mu.Lock()
		succeeded[msg.ID] = true
		mu.Unlock()
		return nil
	})

	stop := make(chan struct{})
	var dropper sync.WaitGroup
	dropper.Go(func() {
		for range 10 {
			select {
			case <-stop:
				return
			case <-time.After(60 * time.Millisecond):
				p.DropAll()
			}
		}
	})
	for i := range total {
		publishOK(t, b, fmt.Sprintf("m-%02d", i), "rc.created")
		time.Sleep(15 * time.Millisecond)
	}
	close(stop)
	dropper.Wait()

	waitFor(t, "every message to succeed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(succeeded) == total
	})
	waitFor(t, "the queues to drain", func() bool {
		for _, name := range []string{queue, queue + ".retry.100ms", queue + ".retry.200ms"} {
			if messages, _, ok := queueState(t, name); !ok || messages != 0 {
				return false
			}
		}
		return true
	})
	closeNow(t, b)
	waitFor(t, queue+" to hold nothing, ready or unacknowledged", func() bool {
		messages, consumers, ok := queueState(t, queue)
		return ok && messages == 0 && consumers == 0
	})
	waitDriverGoroutinesGone(t)
}

// The exchange is deleted from outside: the channel the broker closes with 404 does not take the
// connection with it. The one publish that met it is refused, the next works, and the queue is bound
// again.
func TestReconnect_ExchangeDeletedFromOutside(t *testing.T) {
	const queue = "rc.exchange"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b := open(t, nil, logger)
	var got seen
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	publishOK(t, b, "id-1", "rc.created")
	waitFor(t, "the first message", func() bool { return got.ids()["id-1"] >= 1 })

	if err := adminChannel(t).ExchangeDelete(b.exchange, false, false); err != nil {
		t.Fatalf("delete the exchange: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := b.Publish(ctx, messaging.Message{ID: "id-2", Topic: "rc.created"})
	if !fault.Is(err, messaging.ErrTopology) {
		t.Fatalf("Publish() on a deleted exchange error = %v, want ErrTopology", err)
	}
	if want := "exchange=" + b.exchange; !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "not found") {
		t.Errorf("error = %q, want the pair %s and the reason \"not found\"", err, want)
	}
	for _, text := range []string{"NOT_FOUND", "no exchange", "vhost"} {
		if strings.Contains(err.Error(), text) || strings.Contains(logLine(err), text) {
			t.Errorf("error or log line holds the broker's text %q: %q", text, err)
		}
	}

	publishOK(t, b, "id-3", "rc.created")
	waitFor(t, "the message published after the exchange came back", func() bool { return got.ids()["id-3"] >= 1 })
	if n := got.ids()["id-2"]; n != 0 {
		t.Errorf("the refused message was delivered %d times", n)
	}
	if logs.has(eventLost) {
		t.Error("the connection was lost: a deleted exchange must be mended on the live connection, without a redial")
	}
}

// The queue is deleted from outside: the broker cancels the consumer and the channel stays open. The
// subscription declares its topology again and consumes on.
func TestReconnect_QueueDeletedFromOutside(t *testing.T) {
	const queue = "rc.queue"
	deleteQueues(t, queue)
	b := open(t, nil, nil)
	var got seen
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	consumed := func() bool {
		_, consumers, ok := queueState(t, queue)
		return ok && consumers == 1
	}
	waitFor(t, "the consumer", consumed)

	if _, err := adminChannel(t).QueueDelete(queue, false, false, false); err != nil {
		t.Fatalf("delete the queue: %v", err)
	}
	waitFor(t, "the queue to be declared again with its consumer", consumed)

	publishOK(t, b, "id-1", "rc.created")
	waitFor(t, "the message published after the queue came back", func() bool { return got.ids()["id-1"] >= 1 })
	// Not asserted: no "connection lost" line. RabbitMQ 4.3.4 closes the connection with INTERNAL_ERROR in
	// about one run in ten when a quorum queue is declared again the instant it was deleted (seen with the
	// declaration 0 ms after the cancel, never with 300 ms), so the keeper's redeclaration may cost a redial.
	// The supervisor mends that too, which is all this test is about.
}

// refusedSubscription sets the scene of a subscription the broker refuses to declare again: two queues
// are subscribed, then "rc.bad.dlq" is swapped from outside for a classic queue (a quorum declaration of
// it is now a conflict) and the exchange is deleted, which takes every binding with it. It returns the
// broker, its proxy and what the healthy queue's handler saw. Deleting the dead-letter queue, and not the
// queue, leaves the consumer alone, so the refusal is met only by the declarations under test.
func refusedSubscription(t *testing.T) (testBroker, *proxy, *seen) {
	t.Helper()
	const bad, good = "rc.bad", "rc.good"
	deleteQueues(t, bad)
	deleteQueues(t, good)
	b, p := openProxied(t, nil, nil)
	subscribeOK(t, b, bad, "rc.bad")
	var got seen
	subscribeWith(t, b, good, []string{"rc.good"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})

	ch := adminChannel(t)
	if _, err := ch.QueueDelete(bad+".dlq", false, false, false); err != nil {
		t.Fatalf("delete %s.dlq: %v", bad, err)
	}
	if _, err := ch.QueueDeclare(bad+".dlq", true, false, false, false, nil); err != nil {
		t.Fatalf("declare %s.dlq as a classic queue: %v", bad, err)
	}
	if err := adminChannel(t).ExchangeDelete(b.exchange, false, false); err != nil {
		t.Fatalf("delete the exchange: %v", err)
	}
	return b, p, &got
}

// publishesReachGood publishes five messages to the healthy queue's topic, each bounded by publishOK's 15 s,
// and waits for the handler to have every one.
func publishesReachGood(t *testing.T, b testBroker, got *seen) {
	t.Helper()
	ids := []string{"g-1", "g-2", "g-3", "g-4", "g-5"}
	for _, id := range ids {
		publishOK(t, b, id, "rc.good")
	}
	waitFor(t, "every message of the healthy queue to be handled", func() bool {
		handled := got.ids()
		for _, id := range ids {
			if handled[id] < 1 {
				return false
			}
		}
		return true
	})
}

// One subscription the broker refuses must not block the others: the publish that meets the deleted
// exchange fails, the publishing channel is reopened although "rc.bad" cannot be declared, and the healthy
// queue is bound again and receives every later publish. It was an ErrTimeout "waiting for the broker" for
// every Publish, for good.
func TestReconnect_RefusedSubscriptionDoesNotBlockPublish(t *testing.T) {
	b, _, got := refusedSubscription(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := b.Publish(ctx, messaging.Message{ID: "id-0", Topic: "rc.good"})
	if !fault.Is(err, messaging.ErrTopology) {
		t.Fatalf("Publish() on a deleted exchange error = %v, want ErrTopology", err)
	}
	publishesReachGood(t, b, got)
	if n := got.ids()["id-0"]; n != 0 {
		t.Errorf("the refused message was delivered %d times", n)
	}
}

// The same scene with the connection lost before the next publish: the redial declares every subscription,
// the refused one included, before the session is installed, so no publish the broker confirms is dropped
// for want of a binding. The queue that was declared second used to be left unbound when the refused one
// came first, which depended on the map's order.
func TestReconnect_RefusedSubscriptionAfterDrop(t *testing.T) {
	b, p, got := refusedSubscription(t)
	p.DropAll()
	publishesReachGood(t, b, got)
}

// A broker that accepts every connection and hangs up at once is redialed at the backoff's pace, not
// in a loop, and says so once: the loss is one line, and the "retrying" lines wait for the backoff's cap
// (15 s), which a test cannot reach without a hook the package does not export, so only the pace and the
// silence before the cap are tested.
func TestReconnect_RefusalThatLastsKeepsItsPace(t *testing.T) {
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	p.HangUp()
	before := p.Accepts()
	p.DropAll()
	waitFor(t, "the loss to be logged", func() bool { return logs.has(eventLost) })
	time.Sleep(2 * time.Second)

	if n := p.Accepts() - before; n < 1 || n > 5 {
		t.Errorf("the broker was dialed %d times in about 2 s, want between 1 and 5: 100 ms doubling", n)
	}
	if n := logs.count(eventLost); n != 1 {
		t.Errorf("%d lost lines, want 1", n)
	}
	for _, event := range []string{eventRestored, eventRetrying, eventSubRetry} {
		if logs.has(event) {
			t.Errorf("%s logged before the backoff reached its cap", event)
		}
	}
	if n := len(logs.events()); n > 3 {
		t.Errorf("%d log lines in an outage of 2 s, want the opened and the lost lines only", n)
	}
	if text := logs.String(); strings.Contains(text, "test:test") || strings.Contains(text, "amqp://") {
		t.Errorf("logs hold the URL or the credentials: %q", text)
	}
	closeNow(t, b)
	waitDriverGoroutinesGone(t)
}

// A connection that is dropped as soon as it is restored does not start the backoff over: each redial
// waits twice as long (100 ms, 200, 400, 800), so the fourth outage lasts at least 640 ms, not another
// 100 ms.
func TestReconnect_BackoffKeptWhileFlapping(t *testing.T) {
	logger, logs := recordingLogger()
	b, p := openProxied(t, logger, nil)
	const drops = 4
	for i := 1; i <= drops; i++ {
		p.DropAll()
		waitFor(t, fmt.Sprintf("restoration %d", i), func() bool { return logs.count(eventRestored) >= i })
	}
	var last float64
	for _, event := range logs.events() {
		if event["msg"] == eventRestored {
			last, _ = event["downFor"].(float64) // nanoseconds
		}
	}
	if got := time.Duration(last); got < 500*time.Millisecond {
		t.Errorf("fourth outage lasted %v, want at least 500ms: the backoff must not start over after a connection that lived a moment", got)
	}
	closeNow(t, b)
}

// A broker that is up but not answering holds the declarations, not Subscribe: the call ends with its
// ctx, and the subscription it abandoned leaves nothing behind.
func TestSubscribe_BrokerStalls(t *testing.T) {
	const queue = "rc.stall"
	deleteQueues(t, queue)
	b, p := openProxied(t, nil, nil)
	p.Stall()

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := b.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: []string{"rc.created"}, Handler: nothing})
	if !fault.Is(err, messaging.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Subscribe() error = %v, want ErrTimeout wrapping context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("Subscribe took %v, want about 500ms: the stalled broker must not hold it past its ctx", elapsed)
	}

	// The connection is cut and the broker answers again: the queue can be subscribed, and works.
	p.DropAll()
	p.Unstall()
	var got seen
	subscribeWith(t, b, queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})
	publishOK(t, b, "id-1", "rc.created")
	waitFor(t, "the message", func() bool { return got.ids()["id-1"] >= 1 })

	closeNow(t, b)
	waitDriverGoroutinesGone(t)
}

// Review Focus 2, deterministically: the broker's answers are withheld, so every publish is on the wire
// and none is confirmed when the connection drops. Each confirmation then comes back "not acked" from a
// channel that closed, which is a lost connection and not a nack: every Publish sends again, on the next
// connection, and returns nil.
func TestReconnect_PublishConfirmLostResent(t *testing.T) {
	b, p := openProxied(t, nil, nil)
	ch, queue := rawQueue(t, b.exchange, "rc.lost")
	const total = 5
	p.Stall()
	errs := make(chan error, total)
	for i := range total {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			errs <- b.Publish(ctx, messaging.Message{ID: fmt.Sprintf("m-%d", i), Topic: "rc.lost"})
		}()
	}
	collect := func(what string) {
		t.Helper()
		ids := map[string]bool{}
		waitFor(t, what, func() bool {
			for {
				d, ok, err := ch.Get(queue, true)
				if err != nil {
					t.Fatalf("Get(%s) error = %v", queue, err)
				}
				if !ok {
					return len(ids) >= total
				}
				ids[d.MessageId] = true
			}
		})
	}
	collect("every message on the wire, unconfirmed")

	p.DropAll()
	p.Unstall()
	for range total {
		if err := receive(t, errs, "a Publish to return"); err != nil {
			t.Errorf("Publish() error = %v, want nil: a confirmation lost with the connection is not a nack", err)
		}
	}
	collect("every message sent again on the new connection")
}

// A connection cut in the middle of one move, at the moment the move is on the wire, once with the broker
// having heard it and once without. Nothing is lost: a retry comes back as attempt 2 (or a dead letter
// reaches q.dlq) at least once, a duplicate is allowed, the move that met the drop is logged as an
// acknowledgement that failed, and no goroutine of the driver outlives Close.
func TestReconnect_DropDuringMove(t *testing.T) {
	for _, tt := range []struct {
		name      string
		queue     string
		suffix    string // the move's queue, which only the move names on the wire after Subscribe
		permanent bool
		forwarded bool
	}{
		{name: "retry heard", queue: "rc.mvretryheard", suffix: ".retry.100ms", forwarded: true},
		{name: "retry unheard", queue: "rc.mvretrylost", suffix: ".retry.100ms"},
		{name: "dead letter heard", queue: "rc.mvdlqheard", suffix: ".dlq", permanent: true, forwarded: true},
		{name: "dead letter unheard", queue: "rc.mvdlqlost", suffix: ".dlq", permanent: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			deleteQueues(t, tt.queue)
			logger, logs := recordingLogger()
			b, p := openProxied(t, logger, nil)
			var got seen
			subscribeWith(t, b, tt.queue, []string{"rc.created"}, func(_ context.Context, msg messaging.Message) error {
				got.add(msg)
				switch {
				case tt.permanent:
					return messaging.Permanent(fault.New(fault.NotFound))
				case msg.Attempt < 2:
					return fault.New(fault.NotFound)
				}
				return nil
			})
			p.DropOn(tt.queue+tt.suffix, tt.forwarded) // armed after Subscribe, whose declarations name the queue too

			publishOK(t, b, "id-1", "rc.created")
			if tt.permanent {
				if d := getOne(t, adminChannel(t), tt.queue+".dlq"); d.MessageId != "id-1" {
					t.Errorf("dead letter ID = %q, want id-1", d.MessageId)
				}
			} else {
				waitFor(t, "attempt 2", func() bool {
					for _, m := range got.all() {
						if m.Attempt == 2 {
							return true
						}
					}
					return false
				})
			}
			waitFor(t, "the failed move to be logged", func() bool { return logs.has(eventAckFail) })
			waitFor(t, "the drop to be logged as lost and restored", func() bool { return logs.has(eventLost) && logs.has(eventRestored) })
			closeNow(t, b)
			waitDriverGoroutinesGone(t)
		})
	}
}
