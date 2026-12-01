package messagingtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

const (
	// pollEvery and pollCap are how the suite waits: a broker over a network has no fixed speed, so a
	// check is repeated until it holds, and a failure is reported at the cap, not by a fixed sleep.
	pollEvery = 10 * time.Millisecond
	pollCap   = 10 * time.Second

	// callTimeout bounds each call the suite makes to the broker, so a stuck broker fails the subtest
	// instead of hanging it.
	callTimeout = 10 * time.Second
)

// eventually polls cond every 10 ms until it holds, and fails the test with what it waited for when
// 10 s pass first.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(pollCap)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("gave up after %s waiting for %s", pollCap, what)
		}
		time.Sleep(pollEvery)
	}
}

// receive waits for a value on ch for at most within, and fails the test with what it waited for.
func receive[T any](t *testing.T, what string, ch <-chan T, within time.Duration) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(within):
		t.Fatalf("gave up after %s waiting for %s", within, what)
		panic("unreachable")
	}
}

// names makes the queue and topic names of one subtest: a random part keeps two subtests, or two runs
// against one shared broker, from sharing a queue.
type names struct{ id string }

func newNames(t *testing.T) names {
	t.Helper()
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("crypto/rand: %v", err)
	}
	return names{id: "conf-" + hex.EncodeToString(b)}
}

// queue is "conf-<hex>.<purpose>".
func (n names) queue(purpose string) string { return n.id + "." + purpose }

// topic is "conf-<hex>.<event>ed", so topic("creat") is the topic of a created event.
func (n names) topic(event string) string { return n.id + "." + event + "ed" }

// gate is a barrier a handler blocks on until the test opens it. It is opened when the subtest ends,
// whatever happens, so a failed assertion never leaves a handler blocked, and so the broker's own
// cleanup, which runs after it, can finish.
type gate struct {
	open chan struct{}
	once sync.Once
}

func newGate(t *testing.T) *gate {
	t.Helper()
	g := &gate{open: make(chan struct{})}
	t.Cleanup(g.release)
	return g
}

func (g *gate) release() { g.once.Do(func() { close(g.open) }) }

// call is one run of a handler: the delivery it saw and when it began and returned (end is zero while
// it is running).
type call struct {
	msg   messaging.Message
	start time.Time
	end   time.Time
}

// probe records the runs of a handler, in the order they began.
type probe struct {
	mu    sync.Mutex
	calls []call
}

// handler returns a Handler that records the run and then calls run with the 1-based count of runs
// so far (nil run succeeds). The end is recorded even when run panics.
func (p *probe) handler(run func(ctx context.Context, n int, msg messaging.Message) error) messaging.Handler {
	return func(ctx context.Context, msg messaging.Message) error {
		p.mu.Lock()
		p.calls = append(p.calls, call{msg: cloneMessage(msg), start: time.Now()})
		n := len(p.calls)
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			p.calls[n-1].end = time.Now()
			p.mu.Unlock()
		}()
		if run == nil {
			return nil
		}
		return run(ctx, n, msg)
	}
}

func (p *probe) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.calls)
}

// finished is how many runs have returned.
func (p *probe) finished() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.calls {
		if !c.end.IsZero() {
			n++
		}
	}
	return n
}

// countID is how many runs saw a message with this ID.
func (p *probe) countID(id string) int {
	n := 0
	for _, c := range p.snapshot() {
		if c.msg.ID == id {
			n++
		}
	}
	return n
}

func (p *probe) snapshot() []call {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]call(nil), p.calls...)
}

func (p *probe) attempts() []int {
	var out []int
	for _, c := range p.snapshot() {
		out = append(out, c.msg.Attempt)
	}
	return out
}

// conf is what a subtest works with: its broker, its names and the calls every subtest repeats, which
// fail the test when the broker does not answer as it must.
type conf struct {
	t *testing.T
	h Harness
	n names
}

// callCtx is the context of one call to the broker; the caller cancels it when the call returns.
func callCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), callTimeout)
}

func (c *conf) subscribe(queue string, topics []string, h messaging.Handler) {
	c.t.Helper()
	c.subscribeSub(messaging.Subscription{Queue: queue, Topics: topics, Handler: h})
}

// subscribeSub is subscribe for a subscription with more than the usual fields.
func (c *conf) subscribeSub(sub messaging.Subscription) {
	c.t.Helper()
	ctx, cancel := callCtx()
	defer cancel()
	if err := c.h.Broker.Subscribe(ctx, sub); err != nil {
		c.t.Fatalf("Subscribe(%s) error = %v", sub.Queue, err)
	}
}

func (c *conf) publish(msg messaging.Message) {
	c.t.Helper()
	ctx, cancel := callCtx()
	defer cancel()
	if err := c.h.Broker.Publish(ctx, msg); err != nil {
		c.t.Fatalf("Publish(%s) error = %v", msg.ID, err)
	}
}

// closeBroker closes the broker, which waits for every running handler, so the handlers' counts are
// final after it. The harness closes it again in its cleanup, which a second Close allows.
func (c *conf) closeBroker() {
	c.t.Helper()
	ctx, cancel := callCtx()
	defer cancel()
	if err := c.h.Broker.Close(ctx); err != nil {
		c.t.Fatalf("Close() error = %v", err)
	}
}

// closeAsync starts Close with a context of the given length and delivers its result.
func (c *conf) closeAsync(timeout time.Duration) <-chan error {
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		done <- c.h.Broker.Close(ctx)
	}()
	return done
}

func (c *conf) deadLetters(queue string) []messaging.Message {
	c.t.Helper()
	ctx, cancel := callCtx()
	defer cancel()
	got, err := c.h.DeadLetters(ctx, queue)
	if err != nil {
		c.t.Fatalf("DeadLetters(%s) error = %v", queue, err)
	}
	return got
}

// waitDeadLetters waits until at least n messages are dead-lettered from queue and returns them.
func (c *conf) waitDeadLetters(queue string, n int) []messaging.Message {
	c.t.Helper()
	var got []messaging.Message
	eventually(c.t, fmt.Sprintf("%d dead letter(s) from %s", n, queue), func() bool {
		got = c.deadLetters(queue)
		return len(got) >= n
	})
	return got
}

// waitClosing returns once Close has begun, which a caller sees as Subscribe giving ErrClosed (Close
// does not say when it starts). Until then each probe is a real subscription, on a name of its own
// that no one publishes to, so the few made in the instant between starting Close and its beginning
// are harmless.
func (c *conf) waitClosing() {
	c.t.Helper()
	probes := 0
	eventually(c.t, "Subscribe to give ErrClosed", func() bool {
		probes++
		sub := messaging.Subscription{
			Queue:   c.n.queue(fmt.Sprintf("probe%d", probes)),
			Topics:  []string{c.n.topic("probe")},
			Handler: func(context.Context, messaging.Message) error { return nil },
		}
		ctx, cancel := callCtx()
		defer cancel()
		err := c.h.Broker.Subscribe(ctx, sub)
		switch {
		case err == nil:
			return false
		case fault.Is(err, messaging.ErrClosed):
			return true
		default:
			c.t.Fatalf("Subscribe while waiting for Close to begin: error = %v", err)
			return false
		}
	})
}
