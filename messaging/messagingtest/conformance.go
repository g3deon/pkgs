package messagingtest

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// Harness is what RunConformance needs from an implementation.
type Harness struct {
	Broker messaging.Broker
	// DeadLetters returns every message dead-lettered from queue so far, oldest first. The suite polls
	// it until a dead letter shows up and reads it again after Broker is closed, so a read must not
	// consume: a RabbitMQ harness browses q.dlq (a get it nacks back with requeue, or a copy it keeps),
	// it never gets and acks, or the next read would find the queue empty. It must keep working after
	// Broker is closed.
	DeadLetters func(ctx context.Context, queue string) ([]messaging.Message, error)
}

// subtest is one conformance rule. cfg changes the base settings when the rule needs others.
type subtest struct {
	name string
	cfg  func(*messaging.Config)
	run  func(c *conf)
}

// RunConformance runs the semantics every Broker must keep; the package documentation lists them.
// newHarness is called once per subtest with the settings that subtest needs. It returns a fresh broker
// and registers its own cleanup with t: Close, and removing what it declared. Many subtests close the
// broker themselves to see its handlers' final counts, so the cleanup's Close is a second Close, which
// must return nil: the cleanup expects nil and fails the test otherwise.
func RunConformance(t *testing.T, newHarness func(t *testing.T, cfg messaging.Config) Harness) {
	t.Helper()
	for _, st := range subtests {
		t.Run(st.name, func(t *testing.T) {
			cfg := baseConfig()
			if st.cfg != nil {
				st.cfg(&cfg)
			}
			// The harness comes first: cleanups run last to first, so what a subtest registers (a gate
			// that frees blocked handlers) runs before the harness's Close, which waits for them.
			h := newHarness(t, cfg)
			st.run(&conf{t: t, h: h, n: newNames(t)})
		})
	}
}

// baseConfig has three attempts: two delays, short enough to keep the suite quick and long enough to
// measure as lower bounds.
func baseConfig() messaging.Config {
	return messaging.Config{
		Concurrency:    4,
		HandlerTimeout: 2 * time.Second,
		RetryDelays:    []time.Duration{100 * time.Millisecond, 200 * time.Millisecond},
	}
}

// longHandlers is for a handler that blocks on a gate: it must be the test that ends it, not the
// handler timeout of a slow machine.
func longHandlers(cfg *messaging.Config) { cfg.HandlerTimeout = 30 * time.Second }

var subtests = []subtest{
	{name: "RoundTrip", run: testRoundTrip},
	{name: "GeneratedID", run: testGeneratedID},
	{name: "PublishIgnoresAttempt", run: testPublishIgnoresAttempt},
	{name: "HandlerMayAddHeaders", run: testHandlerMayAddHeaders},
	{name: "FanOut", run: testFanOut},
	{name: "OnlySubscribedTopics", run: testOnlySubscribedTopics},
	{name: "PublishWithoutSubscriber", run: testPublishWithoutSubscriber},
	{name: "EachMessageOnceWithoutFailures", run: testEachMessageOnce},
	{name: "RetryThenSuccess", run: testRetryThenSuccess},
	{name: "RetryStaysInItsQueue", cfg: func(cfg *messaging.Config) { cfg.Concurrency = 1 }, run: testRetryStaysInItsQueue},
	{name: "SubscriptionRetryDelays", run: testSubscriptionRetryDelays},
	{name: "ExhaustedDeadLetter", run: testExhaustedDeadLetter},
	{name: "PermanentDeadLetter", run: testPermanentDeadLetter},
	{name: "InvalidArgumentDeadLetter", run: testInvalidArgumentDeadLetter},
	{name: "PanicRetriedThenDeadLetter", run: testPanicRetriedThenDeadLetter},
	{name: "HandlerTimeout", cfg: func(cfg *messaging.Config) { cfg.HandlerTimeout = 200 * time.Millisecond }, run: testHandlerTimeout},
	{name: "DeadLetterHoldsNoErrorContext", run: testDeadLetterHoldsNoErrorContext},
	{name: "ConcurrencyCap", cfg: func(cfg *messaging.Config) { cfg.Concurrency = 3; longHandlers(cfg) }, run: testConcurrencyCap},
	{name: "SubscribeContextOnlyBoundsDeclaration", run: testSubscribeContextOnlyBoundsDeclaration},
	{name: "CloseWaitsForHandlers", cfg: longHandlers, run: testCloseWaitsForHandlers},
	{name: "CloseLetsHandlersPublish", cfg: longHandlers, run: testCloseLetsHandlersPublish},
	{name: "CloseDeadline", cfg: longHandlers, run: testCloseDeadline},
	{name: "ClosedBroker", run: testClosedBroker},
	{name: "SubscribeWhileClosing", cfg: longHandlers, run: testSubscribeWhileClosing},
	{name: "InvalidMessage", run: testInvalidMessage},
	{name: "InvalidSubscription", run: testInvalidSubscription},
	{name: "PublishEndedContext", run: testPublishEndedContext},
}

func testRoundTrip(c *conf) {
	queue, topic := c.n.queue("roundtrip"), c.n.topic("creat")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(nil))

	c.publish(messaging.Message{ID: "id-1", Topic: topic, Body: []byte("hello"), Headers: publishedHeaders()})
	eventually(c.t, "the message to be handled", func() bool { return p.count() >= 1 })

	got := p.snapshot()[0].msg
	if got.ID != "id-1" || got.Topic != topic || string(got.Body) != "hello" || got.Attempt != 1 {
		c.t.Errorf("handler saw %+v, want ID id-1, topic %s, body hello, attempt 1", got, topic)
	}
	// Exactly what the publisher set: the broker consumes the package's own x-messaging-* headers.
	if !maps.Equal(got.Headers, publishedHeaders()) {
		c.t.Errorf("handler saw headers %v, want exactly %v", got.Headers, publishedHeaders())
	}
	if got.Headers == nil {
		c.t.Error("handler saw nil Headers, want a map")
	}
}

// publishedHeaders is the header set of the messages that check what a delivery's headers are. Each
// call returns a new map, so a subtest never compares a map with the one it published.
func publishedHeaders() map[string]string { return map[string]string{"x-correlation-id": "c1"} }

// A message published without headers still reaches the handler with a map it may write to: a nil map
// would panic the handler on memory and not on RabbitMQ, and the broker's own headers never show.
func testHandlerMayAddHeaders(c *conf) {
	queue, topic := c.n.queue("addheaders"), c.n.topic("creat")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(func(_ context.Context, _ int, msg messaging.Message) error {
		if msg.Headers == nil {
			// Permanent, so a failure is dead-lettered at once and shows below, not retried after a delay.
			return messaging.Permanent(errors.New("Headers is nil"))
		}
		msg.Headers["x-added"] = "v"
		return nil
	}))

	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	eventually(c.t, "the message to be handled", func() bool { return p.finished() >= 1 })
	c.closeBroker()

	// Acknowledged once: a nil map is a dead letter, and a panic on the write is a retry (a second run).
	if n := p.count(); n != 1 {
		c.t.Errorf("handler ran %d times, want 1: it failed or panicked on the Headers map", n)
	}
	if got := c.deadLetters(queue); len(got) != 0 {
		c.t.Errorf("dead letters = %d, want none: the handler saw nil Headers", len(got))
	}
}

func testGeneratedID(c *conf) {
	queue, topic := c.n.queue("generated"), c.n.topic("creat")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(nil))

	c.publish(messaging.Message{Topic: topic, Body: []byte("hello")})
	eventually(c.t, "the message to be handled", func() bool { return p.count() >= 1 })

	if id := p.snapshot()[0].msg.ID; !isLowerHex(id, 32) {
		c.t.Errorf("generated ID = %q, want 32 lowercase hex characters", id)
	}
}

func testPublishIgnoresAttempt(c *conf) {
	queue, topic := c.n.queue("attempt"), c.n.topic("creat")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(nil))

	c.publish(messaging.Message{ID: "id-1", Topic: topic, Attempt: 7})
	eventually(c.t, "the message to be handled", func() bool { return p.count() >= 1 })

	if got := p.snapshot()[0].msg.Attempt; got != 1 {
		c.t.Errorf("handler saw attempt %d for a message published with attempt 7, want 1", got)
	}
}

func isLowerHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range len(s) {
		if c := s[i]; c < '0' || c > '9' && c < 'a' || c > 'f' {
			return false
		}
	}
	return true
}

func testFanOut(c *conf) {
	topic := c.n.topic("creat")
	var a, b probe
	c.subscribe(c.n.queue("a"), []string{topic}, a.handler(nil))
	c.subscribe(c.n.queue("b"), []string{topic}, b.handler(nil))

	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	eventually(c.t, "both queues to handle the message", func() bool { return a.count() >= 1 && b.count() >= 1 })
	c.closeBroker() // the counts are final once Close has waited for the handlers

	if a.count() != 1 || b.count() != 1 {
		c.t.Errorf("handled %d times in queue a and %d in queue b, want once each", a.count(), b.count())
	}
}

func testOnlySubscribedTopics(c *conf) {
	queue, wanted, other := c.n.queue("only"), c.n.topic("creat"), c.n.topic("delet")
	var p probe
	c.subscribe(queue, []string{wanted}, p.handler(nil))

	// Publish is synchronous for a bound queue, so a misrouted message of the other topic would be in
	// the queue before the wanted one is published.
	c.publish(messaging.Message{ID: "other", Topic: other})
	c.publish(messaging.Message{ID: "wanted", Topic: wanted})
	eventually(c.t, "the wanted message to be handled", func() bool { return p.count() >= 1 })
	c.closeBroker()

	calls := p.snapshot()
	if len(calls) != 1 || calls[0].msg.ID != "wanted" {
		c.t.Errorf("handled %v, want only the message of the subscribed topic", messageIDs(calls))
	}
}

func messageIDs(calls []call) []string {
	ids := make([]string, len(calls))
	for i, cl := range calls {
		ids[i] = cl.msg.ID
	}
	return ids
}

func testPublishWithoutSubscriber(c *conf) {
	c.publish(messaging.Message{ID: "id-1", Topic: c.n.topic("creat"), Body: []byte("nobody listens")})
}

func testEachMessageOnce(c *conf) {
	const total = 100
	queue, topic := c.n.queue("once"), c.n.topic("creat")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(nil))

	for i := range total {
		c.publish(messaging.Message{ID: fmt.Sprintf("id-%03d", i), Topic: topic})
	}
	eventually(c.t, "all messages to be handled", func() bool { return p.count() >= total })
	c.closeBroker()

	seen := make(map[string]int, total)
	for _, cl := range p.snapshot() {
		seen[cl.msg.ID]++
	}
	if len(seen) != total {
		c.t.Errorf("%d distinct IDs handled, want %d", len(seen), total)
	}
	for id, n := range seen {
		if n != 1 {
			c.t.Errorf("message %s handled %d times, want once", id, n)
		}
	}
}

// failing is a retryable failure: NotFound is retried, since another event may not have arrived yet.
func failing() error { return fault.New(fault.NotFound) }

func testRetryThenSuccess(c *conf) {
	queue, topic := c.n.queue("backoff"), c.n.topic("creat")
	delays := baseConfig().RetryDelays
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(func(_ context.Context, n int, _ messaging.Message) error {
		if n <= 2 {
			return failing()
		}
		return nil
	}))

	c.publish(messaging.Message{ID: "id-1", Topic: topic, Headers: publishedHeaders()})
	eventually(c.t, "the third attempt to finish", func() bool { return p.finished() >= 3 })
	c.closeBroker()

	calls := p.snapshot()
	if len(calls) != 3 {
		c.t.Fatalf("handler ran %d times, want 3", len(calls))
	}
	if got := p.attempts(); !equalInts(got, []int{1, 2, 3}) {
		c.t.Errorf("attempts = %v, want [1 2 3]", got)
	}
	for i, cl := range calls {
		if cl.msg.ID != "id-1" {
			c.t.Errorf("attempt %d saw ID %q, want id-1 every time", i+1, cl.msg.ID)
		}
		// A retry carries no header the broker added for the attempt, the topic or a death.
		if !maps.Equal(cl.msg.Headers, publishedHeaders()) || cl.msg.Headers == nil {
			c.t.Errorf("attempt %d saw headers %v (nil %t), want exactly %v in a map", i+1, cl.msg.Headers, cl.msg.Headers == nil, publishedHeaders())
		}
	}
	// From the failing handler's return to the next attempt's start, at least 80% of the step: a
	// timer is allowed some slack, never a shorter wait.
	for i, delay := range delays {
		gap, least := calls[i+1].start.Sub(calls[i].end), delay*8/10
		if gap < least {
			c.t.Errorf("gap before attempt %d = %s, want at least %s (80%% of %s)", i+2, gap, least, delay)
		}
	}
	if got := c.deadLetters(queue); len(got) != 0 {
		c.t.Errorf("dead letters = %d, want none after a success", len(got))
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func testRetryStaysInItsQueue(c *conf) {
	topic := c.n.topic("creat")
	var a, b probe
	c.subscribe(c.n.queue("a"), []string{topic}, a.handler(func(_ context.Context, n int, _ messaging.Message) error {
		if n == 1 {
			return failing()
		}
		return nil
	}))
	c.subscribe(c.n.queue("b"), []string{topic}, b.handler(nil))

	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	eventually(c.t, "queue a's second attempt to finish", func() bool { return a.finished() >= 2 })

	// B has one handler (Concurrency 1) and takes its queue in order, so a copy of the retry fanned out
	// to B before the marker is queued ahead of it and is handled before it: once B has handled the
	// marker, B has seen every copy that was queued before it. A broker that reorders weakens this check
	// (a late copy may slip past the marker) but never makes it fail on a correct one.
	c.publish(messaging.Message{ID: "marker", Topic: topic})
	eventually(c.t, "queue b to handle the marker", func() bool { return b.countID("marker") >= 1 })
	c.closeBroker()

	if got := b.countID("id-1"); got != 1 {
		c.t.Errorf("queue b handled id-1 %d times, want once: a retry belongs to its own queue", got)
	}
	if got := a.countID("id-1"); got != 2 {
		c.t.Errorf("queue a handled id-1 %d times, want twice", got)
	}
}

// testSubscriptionRetryDelays: a subscription's own RetryDelays replace the broker's, so this queue
// makes 2 attempts where the base settings give 3, after its own delay.
func testSubscriptionRetryDelays(c *conf) {
	queue, topic := c.n.queue("ownbackoff"), c.n.topic("fail")
	// Not one of the base delays, so a broker that keeps a delay queue per step has to build this queue's own.
	own := 150 * time.Millisecond
	var p probe
	c.subscribeSub(messaging.Subscription{
		Queue:       queue,
		Topics:      []string{topic},
		Handler:     p.handler(func(context.Context, int, messaging.Message) error { return failing() }),
		RetryDelays: []time.Duration{own},
	})

	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	got := c.waitDeadLetters(queue, 1)
	c.settled(queue, &p, 2, 1)

	if attempts := p.attempts(); !equalInts(attempts, []int{1, 2}) {
		c.t.Errorf("attempts = %v, want [1 2]", attempts)
	}
	if dl := got[0]; dl.Attempt != 2 || dl.Headers[messaging.HeaderReason] != "exhausted" {
		c.t.Errorf("dead letter attempt = %d, reason = %q, want attempt 2, reason exhausted", dl.Attempt, dl.Headers[messaging.HeaderReason])
	}
	calls := p.snapshot()
	if len(calls) == 2 {
		if gap, least := calls[1].start.Sub(calls[0].end), own*8/10; gap < least {
			c.t.Errorf("gap before attempt 2 = %s, want at least %s (80%% of %s)", gap, least, own)
		}
	}
}

// deadLetterCase publishes one message with a body and a header, handles it with run, waits for its
// dead letter and checks what the dead letter holds. It leaves the broker open.
func deadLetterCase(c *conf, p *probe, run func(ctx context.Context, n int, msg messaging.Message) error, wantCalls int, wantReason string, wantCode fault.Code) (queue string) {
	t := c.t
	t.Helper()
	queue, topic := c.n.queue("deadletter"), c.n.topic("fail")
	c.subscribe(queue, []string{topic}, p.handler(run))
	c.publish(messaging.Message{ID: "id-1", Topic: topic, Body: []byte("payload"), Headers: map[string]string{"x-correlation-id": "c1"}})

	got := c.waitDeadLetters(queue, 1)
	// The dead letter is the last thing that happens to a message, so the handler's count is final.
	if n := p.count(); n != wantCalls {
		t.Errorf("handler ran %d times when the dead letter appeared, want %d", n, wantCalls)
	}
	wantAttempts := make([]int, wantCalls)
	for i := range wantAttempts {
		wantAttempts[i] = i + 1
	}
	if attempts := p.attempts(); !equalInts(attempts, wantAttempts) {
		t.Errorf("attempts = %v, want %v", attempts, wantAttempts)
	}

	dl := got[0]
	if dl.ID != "id-1" || dl.Topic != topic || string(dl.Body) != "payload" || dl.Attempt != wantCalls {
		t.Errorf("dead letter = %+v, want ID id-1, topic %s, body payload, attempt %d", dl, topic, wantCalls)
	}
	wantHeaders := map[string]string{
		"x-correlation-id":     "c1",
		messaging.HeaderReason: wantReason,
		messaging.HeaderError:  strconv.Itoa(wantCode.Number()),
		messaging.HeaderQueue:  queue,
	}
	for key, want := range wantHeaders {
		if got := dl.Headers[key]; got != want {
			t.Errorf("dead letter header %s = %q, want %q", key, got, want)
		}
	}
	return queue
}

// settled closes the broker, which waits for every handler, and checks that nothing happened after
// the dead letter: the handler's count and the dead letters are final.
func (c *conf) settled(queue string, p *probe, wantCalls, wantDeadLetters int) {
	c.t.Helper()
	c.closeBroker()
	if n := p.count(); n != wantCalls {
		c.t.Errorf("handler ran %d times in all, want %d", n, wantCalls)
	}
	if n := len(c.deadLetters(queue)); n != wantDeadLetters {
		c.t.Errorf("%d dead letters in all, want %d", n, wantDeadLetters)
	}
}

func testExhaustedDeadLetter(c *conf) {
	var p probe
	queue := deadLetterCase(c, &p, func(context.Context, int, messaging.Message) error { return failing() },
		3, "exhausted", fault.NotFound)
	c.settled(queue, &p, 3, 1)
}

func testPermanentDeadLetter(c *conf) {
	var p probe
	queue := deadLetterCase(c, &p, func(context.Context, int, messaging.Message) error { return messaging.Permanent(errors.New("x")) },
		1, "permanent", fault.Internal)
	c.settled(queue, &p, 1, 1)
}

func testInvalidArgumentDeadLetter(c *conf) {
	var p probe
	queue := deadLetterCase(c, &p, func(context.Context, int, messaging.Message) error { return fault.New(fault.InvalidArgument) },
		1, "permanent", fault.InvalidArgument)
	c.settled(queue, &p, 1, 1)
}

func testPanicRetriedThenDeadLetter(c *conf) {
	var p probe
	queue := deadLetterCase(c, &p, func(_ context.Context, _ int, msg messaging.Message) error {
		if msg.ID == "id-1" {
			panic("boom")
		}
		return nil
	}, 3, "exhausted", messaging.ErrPanic)

	// A panic is a failure of the message, never of the subscriber: the queue still works.
	c.publish(messaging.Message{ID: "id-2", Topic: c.n.topic("fail")})
	eventually(c.t, "a later message to be handled after the panics", func() bool { return p.count() >= 4 })
	c.settled(queue, &p, 4, 1)
}

func testHandlerTimeout(c *conf) {
	g := newGate(c.t)
	var mu sync.Mutex
	var ctxErrs []error
	var p probe
	queue := deadLetterCase(c, &p, func(ctx context.Context, _ int, _ messaging.Message) error {
		select {
		case <-ctx.Done():
			mu.Lock()
			ctxErrs = append(ctxErrs, ctx.Err())
			mu.Unlock()
			return ctx.Err()
		case <-g.open:
			return nil
		}
	}, 3, "exhausted", messaging.ErrHandlerTimeout)
	c.settled(queue, &p, 3, 1)

	mu.Lock()
	defer mu.Unlock()
	if len(ctxErrs) != 3 {
		c.t.Fatalf("handler saw its context end %d times, want 3", len(ctxErrs))
	}
	for i, err := range ctxErrs {
		if !errors.Is(err, context.DeadlineExceeded) {
			c.t.Errorf("attempt %d: ctx.Err() = %v, want context.DeadlineExceeded", i+1, err)
		}
	}
}

func testDeadLetterHoldsNoErrorContext(c *conf) {
	queue, topic := c.n.queue("secret"), c.n.topic("fail")
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(func(context.Context, int, messaging.Message) error {
		return messaging.Permanent(fault.New(fault.NotFound, "secret", "s3cr3t"))
	}))

	c.publish(messaging.Message{ID: "id-1", Topic: topic, Body: []byte("payload")})
	got := c.waitDeadLetters(queue, 1)

	// The pairs of an error are for the log: a dead-letter queue can be read by more people.
	for key, value := range got[0].Headers {
		if strings.Contains(key, "s3cr3t") || strings.Contains(value, "s3cr3t") {
			c.t.Errorf("dead letter header %s=%q holds the error's context", key, value)
		}
	}
}

func testConcurrencyCap(c *conf) {
	const (
		limit = 3
		total = 9
	)
	g := newGate(c.t)
	queue, topic := c.n.queue("cap"), c.n.topic("creat")
	var running, peak atomic.Int32
	var p probe
	c.subscribe(queue, []string{topic}, p.handler(func(ctx context.Context, _ int, _ messaging.Message) error {
		now := running.Add(1)
		defer running.Add(-1)
		for old := peak.Load(); now > old && !peak.CompareAndSwap(old, now); old = peak.Load() {
		}
		select {
		case <-g.open:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}))

	for i := range total {
		c.publish(messaging.Message{ID: fmt.Sprintf("id-%d", i), Topic: topic})
	}
	// Nine are queued and every handler blocks, so once the slots are full the broker has decided how
	// many run: a fourth starting would show in the peak. The peak is read once running has reached the
	// limit, not before, since a handler counts itself in running before it updates the peak.
	eventually(c.t, "the handlers to fill every slot", func() bool { return running.Load() >= limit })
	if got := peak.Load(); got > limit {
		c.t.Errorf("handlers running at once = %d, want at most %d", got, limit)
	}

	g.release()
	eventually(c.t, "all messages to be handled", func() bool { return p.finished() >= total })
	c.closeBroker()
	if got, n := peak.Load(), p.count(); got != limit || n != total {
		c.t.Errorf("most handlers running at once = %d (want %d), handled %d times (want %d)", got, limit, n, total)
	}
}

func testSubscribeContextOnlyBoundsDeclaration(c *conf) {
	queue, topic := c.n.queue("ctx"), c.n.topic("creat")
	var p probe
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := c.h.Broker.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: []string{topic}, Handler: p.handler(nil)})
	if err != nil {
		c.t.Fatalf("Subscribe() error = %v", err)
	}
	cancel()

	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	eventually(c.t, "the message to be handled after Subscribe's context ended", func() bool { return p.count() >= 1 })
}

// blocker is a handler that tells the test when it runs and then waits for the gate.
type blocker struct {
	started chan struct{}
	gate    *gate
}

func newBlocker(c *conf) *blocker {
	return &blocker{started: make(chan struct{}, 1), gate: newGate(c.t)}
}

// signal says that a handler began, without blocking when a redelivery signals twice.
func (b *blocker) signal() {
	select {
	case b.started <- struct{}{}:
	default:
	}
}

func testCloseWaitsForHandlers(c *conf) {
	queue, topic := c.n.queue("drain"), c.n.topic("creat")
	b := newBlocker(c)
	var returned, canceledEarly atomic.Bool
	c.subscribe(queue, []string{topic}, func(ctx context.Context, _ messaging.Message) error {
		b.signal()
		select {
		case <-b.gate.open:
		case <-ctx.Done():
			// Close may cancel the handlers only when its own deadline passes, which this test never reaches.
			canceledEarly.Store(true)
			return ctx.Err()
		}
		// Some work after the gate, so a Close that returns as soon as the gate opens, or a little late
		// without waiting, still returns before the handler has.
		time.Sleep(50 * time.Millisecond)
		returned.Store(true)
		return nil
	})
	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	receive(c.t, "the handler to start", b.started, pollCap)

	closed := c.closeAsync(callTimeout)
	c.waitClosing()
	// A Close that returns while a handler runs fails at once, and one that waits passes this window;
	// the window starts once Close has begun, and is not a wait for anything to happen.
	select {
	case err := <-closed:
		c.t.Fatalf("Close() returned %v while a handler was running", err)
	case <-time.After(100 * time.Millisecond):
	}
	b.gate.release()

	if err := receive(c.t, "Close to return", closed, pollCap); err != nil {
		c.t.Errorf("Close() error = %v, want nil", err)
	}
	if !returned.Load() {
		c.t.Error("Close() returned before the handler did")
	}
	if canceledEarly.Load() {
		c.t.Error("the handler's context ended while Close waited: it may end only at Close's deadline")
	}
}

func testCloseLetsHandlersPublish(c *conf) {
	queue, topic, follow := c.n.queue("drain"), c.n.topic("creat"), c.n.topic("updat")
	b := newBlocker(c)
	published := make(chan error, 1)
	c.subscribe(queue, []string{topic}, func(context.Context, messaging.Message) error {
		b.signal()
		<-b.gate.open
		ctx, cancel := callCtx()
		defer cancel()
		err := c.h.Broker.Publish(ctx, messaging.Message{ID: "follow-up", Topic: follow})
		select {
		case published <- err:
		default:
		}
		return nil
	})
	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	receive(c.t, "the handler to start", b.started, pollCap)

	closed := c.closeAsync(callTimeout)
	c.waitClosing()
	b.gate.release()

	// Whether the follow-up is delivered is not asked: consumers have stopped.
	if err := receive(c.t, "the handler's Publish to return", published, pollCap); err != nil {
		c.t.Errorf("Publish() by a handler during Close error = %v, want nil", err)
	}
	if err := receive(c.t, "Close to return", closed, pollCap); err != nil {
		c.t.Errorf("Close() error = %v, want nil", err)
	}
}

func testCloseDeadline(c *conf) {
	queue, topic := c.n.queue("deadline"), c.n.topic("creat")
	b := newBlocker(c)
	ctxEnded := make(chan struct{})
	var once sync.Once
	// The handler waits for its context to end and then holds its slot, as one that ignores its
	// context would, so Close cannot wait for it.
	c.subscribe(queue, []string{topic}, func(ctx context.Context, _ messaging.Message) error {
		b.signal()
		<-ctx.Done()
		once.Do(func() { close(ctxEnded) })
		<-b.gate.open
		return ctx.Err()
	})
	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	receive(c.t, "the handler to start", b.started, pollCap)

	err := receive(c.t, "Close to return at its deadline", c.closeAsync(200*time.Millisecond), pollCap)
	if !fault.Is(err, messaging.ErrShutdownTimeout) {
		c.t.Errorf("Close() error = %v, want code %d", err, messaging.ErrShutdownTimeout.Number())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		c.t.Errorf("Close() error = %v, want it to wrap context.DeadlineExceeded", err)
	}
	receive(c.t, "the handler's context to end after the deadline", ctxEnded, time.Second)
	// A Close that gave up is a closed broker, though a handler still runs.
	c.expectClosed()
}

func testClosedBroker(c *conf) {
	c.closeBroker()
	c.expectClosed()
}

// expectClosed checks a broker whose Close has returned: Publish and Subscribe refuse, a second Close
// is nil.
func (c *conf) expectClosed() {
	c.t.Helper()
	sub := messaging.Subscription{
		Queue:   c.n.queue("late"),
		Topics:  []string{c.n.topic("creat")},
		Handler: func(context.Context, messaging.Message) error { return nil },
	}
	ctx, cancel := callCtx()
	defer cancel()

	if err := c.h.Broker.Publish(ctx, messaging.Message{ID: "id-1", Topic: c.n.topic("creat")}); !fault.Is(err, messaging.ErrClosed) {
		c.t.Errorf("Publish() after Close error = %v, want code %d", err, messaging.ErrClosed.Number())
	}
	if err := c.h.Broker.Subscribe(ctx, sub); !fault.Is(err, messaging.ErrClosed) {
		c.t.Errorf("Subscribe() after Close error = %v, want code %d", err, messaging.ErrClosed.Number())
	}
	if err := c.h.Broker.Close(ctx); err != nil {
		c.t.Errorf("second Close() error = %v, want nil", err)
	}
}

func testSubscribeWhileClosing(c *conf) {
	queue, topic := c.n.queue("closing"), c.n.topic("creat")
	b := newBlocker(c)
	c.subscribe(queue, []string{topic}, func(context.Context, messaging.Message) error {
		b.signal()
		<-b.gate.open
		return nil
	})
	c.publish(messaging.Message{ID: "id-1", Topic: topic})
	receive(c.t, "the handler to start", b.started, pollCap)

	closed := c.closeAsync(callTimeout)
	c.waitClosing()

	sub := messaging.Subscription{
		Queue:   c.n.queue("late"),
		Topics:  []string{topic},
		Handler: func(context.Context, messaging.Message) error { return nil },
	}
	ctx, cancel := callCtx()
	defer cancel()
	if err := c.h.Broker.Subscribe(ctx, sub); !fault.Is(err, messaging.ErrClosed) {
		c.t.Errorf("Subscribe() while closing error = %v, want code %d", err, messaging.ErrClosed.Number())
	}
	// A running handler may publish a follow-up, and a broker cannot tell its Publish from another.
	if err := c.h.Broker.Publish(ctx, messaging.Message{ID: "id-2", Topic: topic}); err != nil {
		c.t.Errorf("Publish() while closing error = %v, want nil", err)
	}

	b.gate.release()
	if err := receive(c.t, "Close to return", closed, pollCap); err != nil {
		c.t.Errorf("Close() error = %v, want nil", err)
	}
}

func testInvalidMessage(c *conf) {
	tests := []struct {
		name string
		give messaging.Message
	}{
		{name: "empty topic", give: messaging.Message{ID: "id-1"}},
		{name: "reserved header", give: messaging.Message{ID: "id-1", Topic: c.n.topic("creat"), Headers: map[string]string{messaging.HeaderTopic: "other"}}},
	}
	for _, tt := range tests {
		ctx, cancel := callCtx()
		err := c.h.Broker.Publish(ctx, tt.give)
		cancel()
		if !fault.Is(err, messaging.ErrInvalidMessage) {
			c.t.Errorf("Publish(%s) error = %v, want code %d", tt.name, err, messaging.ErrInvalidMessage.Number())
		}
	}
}

func testInvalidSubscription(c *conf) {
	handler := func(context.Context, messaging.Message) error { return nil }
	ctx, cancel := callCtx()
	defer cancel()

	err := c.h.Broker.Subscribe(ctx, messaging.Subscription{Topics: []string{c.n.topic("creat")}, Handler: handler})
	if !fault.Is(err, messaging.ErrInvalidSubscription) {
		c.t.Errorf("Subscribe(empty queue) error = %v, want code %d", err, messaging.ErrInvalidSubscription.Number())
	}

	sub := messaging.Subscription{Queue: c.n.queue("twice"), Topics: []string{c.n.topic("creat")}, Handler: handler}
	if err := c.h.Broker.Subscribe(ctx, sub); err != nil {
		c.t.Fatalf("Subscribe() error = %v", err)
	}
	if err := c.h.Broker.Subscribe(ctx, sub); !fault.Is(err, messaging.ErrInvalidSubscription) {
		c.t.Errorf("Subscribe(same queue twice) error = %v, want code %d", err, messaging.ErrInvalidSubscription.Number())
	}
}

func testPublishEndedContext(c *conf) {
	msg := messaging.Message{ID: "id-1", Topic: c.n.topic("creat")}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.h.Broker.Publish(canceled, msg)
	if !fault.Is(err, messaging.ErrCanceled) || !errors.Is(err, context.Canceled) {
		c.t.Errorf("Publish(canceled) error = %v, want code %d wrapping context.Canceled", err, messaging.ErrCanceled.Number())
	}

	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	err = c.h.Broker.Publish(expired, msg)
	if !fault.Is(err, messaging.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		c.t.Errorf("Publish(expired) error = %v, want code %d wrapping context.DeadlineExceeded", err, messaging.ErrTimeout.Number())
	}
}
