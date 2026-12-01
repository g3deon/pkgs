package messaging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/memory"
	"go.g3deon.com/pkgs/messaging/messagingtest"
)

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newMemory makes a broker that is closed when the test ends.
func newMemory(t *testing.T, cfg messaging.Config, logger *slog.Logger) *memory.Broker {
	t.Helper()
	b, err := memory.New(cfg, logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.Close(ctx); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return b
}

func subscribe(t *testing.T, b *memory.Broker, queue, topic string, h messaging.Handler) {
	t.Helper()
	if err := b.Subscribe(context.Background(), messaging.Subscription{Queue: queue, Topics: []string{topic}, Handler: h}); err != nil {
		t.Fatalf("Subscribe(%s) error = %v", queue, err)
	}
}

func publish(t *testing.T, b *memory.Broker, msg messaging.Message) {
	t.Helper()
	if err := b.Publish(context.Background(), msg); err != nil {
		t.Fatalf("Publish(%s) error = %v", msg.ID, err)
	}
}

func wait(t *testing.T, b *memory.Broker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := b.Wait(ctx); err != nil {
		t.Fatalf("Wait() error = %v", err)
	}
}

func TestMemory_Conformance(t *testing.T) {
	t.Parallel()
	messagingtest.RunConformance(t, func(t *testing.T, cfg messaging.Config) messagingtest.Harness {
		b := newMemory(t, cfg, discard())
		return messagingtest.Harness{
			Broker: b,
			DeadLetters: func(_ context.Context, queue string) ([]messaging.Message, error) {
				return b.DeadLetters(queue), nil
			},
		}
	})
}

func TestMemory_New(t *testing.T) {
	t.Parallel()
	t.Run("zero config takes the defaults", func(t *testing.T) {
		t.Parallel()
		b, err := memory.New(messaging.Config{}, discard())
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		if err := b.Close(context.Background()); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	t.Run("invalid config", func(t *testing.T) {
		t.Parallel()
		b, err := memory.New(messaging.Config{Concurrency: -1}, discard())
		requireRefusal(t, err, messaging.ErrInvalidConfig, "setting", "Concurrency", "below the minimum")
		if b != nil {
			t.Errorf("New() = %v, want nil with an error", b)
		}
	})
	t.Run("nil logger panics", func(t *testing.T) {
		t.Parallel()
		const want = "memory: New needs a *slog.Logger"
		defer func() {
			if got := recover(); got != want {
				t.Errorf("panic = %v, want %q", got, want)
			}
		}()
		_, _ = memory.New(messaging.Config{}, nil)
	})
}

func TestMemory_Wait(t *testing.T) {
	t.Parallel()
	cfg := messaging.Config{RetryDelays: []time.Duration{100 * time.Millisecond}}
	b := newMemory(t, cfg, discard())

	var ok, flaky, perm atomic.Int32
	subscribe(t, b, "wait.ok", "wait.done", func(context.Context, messaging.Message) error {
		ok.Add(1)
		return nil
	})
	subscribe(t, b, "wait.flaky", "wait.done", func(context.Context, messaging.Message) error {
		if flaky.Add(1) == 1 {
			return failure
		}
		return nil
	})
	subscribe(t, b, "wait.perm", "wait.done", func(context.Context, messaging.Message) error {
		perm.Add(1)
		return messaging.Permanent(failure)
	})
	publish(t, b, messaging.Message{ID: "evt-1", Topic: "wait.done"})
	wait(t, b)

	// Wait returned, so the retry (100 ms away when the first attempt failed) has run and settled.
	if got := [3]int32{ok.Load(), flaky.Load(), perm.Load()}; got != [3]int32{1, 2, 1} {
		t.Errorf("handler runs (ok, flaky, perm) = %v, want [1 2 1]", got)
	}
	for queue, want := range map[string]int{"wait.ok": 0, "wait.flaky": 0, "wait.perm": 1} {
		if got := len(b.DeadLetters(queue)); got != want {
			t.Errorf("dead letters of %s = %d, want %d", queue, got, want)
		}
	}
}

func TestMemory_WaitEndedContext(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{RetryDelays: []time.Duration{time.Hour}}, discard())
	subscribe(t, b, "waitctx.failing", "waitctx.done", failWith(failure))
	publish(t, b, messaging.Message{ID: "evt-1", Topic: "waitctx.done"})

	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		err := b.Wait(ctx)
		if !fault.Is(err, messaging.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "op=wait") {
			t.Errorf("Wait() error = %v, want code %d, op=wait, wrapping context.DeadlineExceeded", err, messaging.ErrTimeout.Number())
		}
	})
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := b.Wait(ctx)
		if !fault.Is(err, messaging.ErrCanceled) || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "op=wait") {
			t.Errorf("Wait() error = %v, want code %d, op=wait, wrapping context.Canceled", err, messaging.ErrCanceled.Number())
		}
	})
}

func TestMemory_WaitWithNothingToDo(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{}, discard())
	wait(t, b)
	subscribe(t, b, "idle.queue", "idle.done", failWith(nil))
	wait(t, b)
}

func TestMemory_PublishCopies(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{}, discard())

	mutated := make(chan struct{})
	type seen struct{ body, header string }
	got := make(chan seen, 1)
	subscribe(t, b, "copies.queue", "copies.done", func(_ context.Context, msg messaging.Message) error {
		<-mutated // the handler reads only after the caller has reused its slice and map
		got <- seen{body: string(msg.Body), header: msg.Headers["k"]}
		return nil
	})

	body, headers := []byte("hello"), map[string]string{"k": "v"}
	publish(t, b, messaging.Message{ID: "evt-1", Topic: "copies.done", Body: body, Headers: headers})
	body[0], headers["k"] = 'J', "changed"
	close(mutated)

	select {
	case s := <-got:
		if s != (seen{body: "hello", header: "v"}) {
			t.Errorf("handler saw %+v, want the body and header as published", s)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler never ran")
	}
}

func TestMemory_DeadLettersAreCopies(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{}, discard())
	subscribe(t, b, "dlcopies.queue", "dlcopies.done", failWith(messaging.Permanent(failure)))
	publish(t, b, messaging.Message{ID: "evt-1", Topic: "dlcopies.done", Body: []byte("payload"), Headers: map[string]string{"k": "v"}})
	wait(t, b)

	first := b.DeadLetters("dlcopies.queue")
	if len(first) != 1 {
		t.Fatalf("dead letters = %d, want 1", len(first))
	}
	first[0].Body[0] = 'X'
	first[0].Headers["k"] = "changed"
	delete(first[0].Headers, messaging.HeaderReason)
	_ = append(first, messaging.Message{ID: "extra"})

	second := b.DeadLetters("dlcopies.queue")
	if len(second) != 1 || string(second[0].Body) != "payload" || second[0].Headers["k"] != "v" || second[0].Headers[messaging.HeaderReason] != "permanent" {
		t.Errorf("DeadLetters() after edits = %+v, want the original dead letter", second)
	}
	if got := b.DeadLetters("dlcopies.nobody"); len(got) != 0 {
		t.Errorf("DeadLetters(unknown queue) = %v, want none", got)
	}
}

func TestMemory_Logs(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	var mu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(lockedWriter{&mu, &buf}, nil))
	b := newMemory(t, messaging.Config{RetryDelays: []time.Duration{10 * time.Millisecond}}, logger)
	subscribe(t, b, "logs.queue", "logs.done", failWith(failure))
	publish(t, b, messaging.Message{
		ID:      "evt-1",
		Topic:   "logs.done",
		Body:    []byte("s3cr3t-body"),
		Headers: map[string]string{"x-correlation-id": "s3cr3t-header"},
	})
	wait(t, b)

	mu.Lock()
	text := buf.String()
	mu.Unlock()
	if strings.Contains(text, "s3cr3t") {
		t.Errorf("the log holds a body or header value:\n%s", text)
	}

	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q is not JSON: %v", line, err)
		}
		lines = append(lines, entry)
	}
	if len(lines) != 2 {
		t.Fatalf("%d log lines, want 2 (retried, deadLettered):\n%s", len(lines), text)
	}

	retried, dead := lines[0], lines[1]
	wantRetried := map[string]any{
		"msg": "messaging.message.retried", "level": "WARN", "queue": "logs.queue", "topic": "logs.done",
		"messageID": "evt-1", "attempt": float64(1), "delay": float64(10 * time.Millisecond),
	}
	wantDead := map[string]any{
		"msg": "messaging.message.deadLettered", "level": "ERROR", "queue": "logs.queue", "topic": "logs.done",
		"messageID": "evt-1", "attempt": float64(2), "reason": "exhausted",
	}
	for _, c := range []struct {
		name      string
		got, want map[string]any
	}{{"retried", retried, wantRetried}, {"deadLettered", dead, wantDead}} {
		for key, want := range c.want {
			if got := c.got[key]; got != want {
				t.Errorf("%s: %s = %v, want %v", c.name, key, got, want)
			}
		}
		if _, ok := c.got["error"]; !ok {
			t.Errorf("%s: no error field in %v", c.name, c.got)
		}
	}
}

// lockedWriter lets the test read the buffer while workers may still write to it.
type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func TestMemory_RequeueIsLoggedAndForgotten(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	var mu sync.Mutex
	logger := slog.New(slog.NewJSONHandler(lockedWriter{&mu, &buf}, &slog.HandlerOptions{Level: slog.LevelDebug}))
	b := newMemory(t, messaging.Config{}, logger)

	started, release := make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	subscribe(t, b, "requeue.queue", "requeue.done", func(ctx context.Context, _ messaging.Message) error {
		runs.Add(1)
		close(started)
		<-ctx.Done() // Close's deadline
		<-release
		return ctx.Err()
	})
	publish(t, b, messaging.Message{ID: "evt-1", Topic: "requeue.done"})
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := b.Close(ctx)
	if !fault.Is(err, messaging.ErrShutdownTimeout) || !strings.Contains(err.Error(), "inFlight=1") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close() error = %v, want code %d with inFlight=1, wrapping context.DeadlineExceeded", err, messaging.ErrShutdownTimeout.Number())
	}
	close(release)
	wait(t, b) // the requeued delivery settles

	mu.Lock()
	text := buf.String()
	mu.Unlock()
	if !strings.Contains(text, `"msg":"messaging.message.requeued"`) || !strings.Contains(text, `"level":"DEBUG"`) {
		t.Errorf("no requeued line in the log:\n%s", text)
	}
	if got := runs.Load(); got != 1 {
		t.Errorf("handler ran %d times, want 1: a closed broker delivers nothing more", got)
	}
	if got := b.DeadLetters("requeue.queue"); len(got) != 0 {
		t.Errorf("dead letters = %v, want none: shutdown's failure is not the message's", got)
	}
}

func TestMemory_CloseDropsWhatIsQueued(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{Concurrency: 1, RetryDelays: []time.Duration{time.Hour}}, discard())

	started, release := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	var handled []string
	subscribe(t, b, "drop.queue", "drop.done", func(_ context.Context, msg messaging.Message) error {
		mu.Lock()
		handled = append(handled, msg.ID)
		mu.Unlock()
		if msg.ID == "first" {
			close(started)
			<-release
		}
		return nil
	})
	// Concurrency is 1: the worker takes "marker" only after it has settled "retry", whose retry then
	// waits an hour. A handler that signals on the marker is the proof that the retry is pending.
	markerStarted := make(chan struct{})
	subscribe(t, b, "drop.failing", "drop.failed", func(_ context.Context, msg messaging.Message) error {
		if msg.ID == "marker" {
			close(markerStarted)
			return nil
		}
		return failure
	})

	publish(t, b, messaging.Message{ID: "first", Topic: "drop.done"})
	<-started // Concurrency is 1: the next two wait in the queue
	publish(t, b, messaging.Message{ID: "second", Topic: "drop.done"})
	publish(t, b, messaging.Message{ID: "third", Topic: "drop.done"})
	publish(t, b, messaging.Message{ID: "retry", Topic: "drop.failed"}) // fails and waits an hour
	publish(t, b, messaging.Message{ID: "marker", Topic: "drop.failed"})
	<-markerStarted

	closed := make(chan error, 1)
	go func() { closed <- b.Close(context.Background()) }()
	// Once Close has begun, a Subscribe is refused.
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := b.Subscribe(context.Background(), messaging.Subscription{Queue: "drop.probe", Topics: []string{"drop.probe"}, Handler: failWith(nil)})
		if fault.Is(err, messaging.ErrClosed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Close never began; Subscribe error = %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	if err := <-closed; err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	// Close dropped the queued messages and the pending retry, so nothing is left to wait for.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := b.Wait(ctx); err != nil {
		t.Errorf("Wait() error = %v, want nil: the pending retry was not dropped", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(handled, []string{"first"}) {
		t.Errorf("handled = %v, want only [first]", handled)
	}
}

// Two Close calls that overlap: the earliest deadline ends the handlers, and every overlapping call
// returns ErrShutdownTimeout, also the one whose own deadline was far away.
func TestMemory_OverlappingCloses(t *testing.T) {
	t.Parallel()
	for _, longFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "long deadline first", false: "short deadline first"}[longFirst], func(t *testing.T) {
			t.Parallel()
			b := newMemory(t, messaging.Config{}, discard())
			started, release := make(chan struct{}), make(chan struct{})
			subscribe(t, b, "overlap.queue", "overlap.done", func(ctx context.Context, _ messaging.Message) error {
				close(started)
				<-ctx.Done() // the shortest deadline cancels it
				<-release
				return ctx.Err()
			})
			publish(t, b, messaging.Message{ID: "evt-1", Topic: "overlap.done"})
			<-started

			long, cancelLong := context.WithTimeout(context.Background(), time.Minute)
			defer cancelLong()
			short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
			defer cancelShort()
			first, second := long, short
			if !longFirst {
				first, second = short, long
			}

			firstDone := make(chan error, 1)
			go func() { firstDone <- b.Close(first) }()
			// The first call is waiting once a Subscribe is refused.
			probeDeadline := time.Now().Add(5 * time.Second)
			for {
				err := b.Subscribe(context.Background(), messaging.Subscription{Queue: "overlap.probe", Topics: []string{"overlap.probe"}, Handler: failWith(nil)})
				if fault.Is(err, messaging.ErrClosed) {
					break
				}
				if time.Now().After(probeDeadline) {
					t.Fatalf("Close never began; Subscribe error = %v", err)
				}
				time.Sleep(time.Millisecond)
			}
			secondDone := make(chan error, 1)
			go func() { secondDone <- b.Close(second) }()

			for name, done := range map[string]chan error{"first": firstDone, "second": secondDone} {
				select {
				case err := <-done:
					if !fault.Is(err, messaging.ErrShutdownTimeout) || !strings.Contains(err.Error(), "inFlight=1") {
						t.Errorf("%s Close() error = %v, want code %d with inFlight=1", name, err, messaging.ErrShutdownTimeout.Number())
					}
				case <-time.After(10 * time.Second):
					t.Fatalf("%s Close() did not return: the short deadline did not end the handlers", name)
				}
			}
			close(release)
			if err := b.Close(context.Background()); err != nil {
				t.Errorf("Close() after both returned = %v, want nil", err)
			}
		})
	}
}

// settles waits for the goroutines of a closed broker to end: workers and timers start none of their
// own, so the count must return to what it was before the broker.
func settles(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("goroutines = %d after Close, want at most %d:\n%s", runtime.NumGoroutine(), baseline, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Not parallel: other tests' goroutines would move the count. A parallel test is paused until the
// sequential ones have finished, so this one runs alone.
func TestMemory_NoGoroutinesAfterClose(t *testing.T) {
	cfg := messaging.Config{Concurrency: 16, RetryDelays: []time.Duration{time.Hour}}

	t.Run("clean close", func(t *testing.T) {
		baseline := runtime.NumGoroutine()
		b, err := memory.New(cfg, discard())
		if err != nil {
			t.Fatal(err)
		}
		for _, queue := range []string{"leak.a", "leak.b", "leak.c"} {
			subscribe(t, b, queue, "leak.done", failWith(nil))
		}
		subscribe(t, b, "leak.failing", "leak.failed", failWith(failure)) // leaves a retry timer behind
		for i := range 50 {
			publish(t, b, messaging.Message{ID: strings.Repeat("x", i+1), Topic: "leak.done"})
		}
		publish(t, b, messaging.Message{ID: "retry", Topic: "leak.failed"})
		if err := b.Close(context.Background()); err != nil {
			t.Fatalf("Close() error = %v", err)
		}
		settles(t, baseline)
	})

	t.Run("close past its deadline", func(t *testing.T) {
		baseline := runtime.NumGoroutine()
		b, err := memory.New(cfg, discard())
		if err != nil {
			t.Fatal(err)
		}
		started, release := make(chan struct{}), make(chan struct{})
		subscribe(t, b, "leak.stuck", "leak.stuckdone", func(ctx context.Context, _ messaging.Message) error {
			close(started)
			<-release // ignores its context, as a handler may
			return ctx.Err()
		})
		publish(t, b, messaging.Message{ID: "evt-1", Topic: "leak.stuckdone"})
		<-started

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if err := b.Close(ctx); !fault.Is(err, messaging.ErrShutdownTimeout) {
			t.Fatalf("Close() error = %v, want code %d", err, messaging.ErrShutdownTimeout.Number())
		}
		close(release) // the handler returns late; the workers must still end
		settles(t, baseline)
	})
}

func TestMemory_SubscribeEndedContext(t *testing.T) {
	t.Parallel()
	b := newMemory(t, messaging.Config{}, discard())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sub := messaging.Subscription{Queue: "endedctx.queue", Topics: []string{"endedctx.done"}, Handler: failWith(nil)}

	err := b.Subscribe(ctx, sub)
	if !fault.Is(err, messaging.ErrCanceled) || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "op=subscribe") {
		t.Errorf("Subscribe(canceled) error = %v, want code %d, op=subscribe, wrapping context.Canceled", err, messaging.ErrCanceled.Number())
	}
	// A refused Subscribe declares nothing, so the queue is still free.
	subscribe(t, b, sub.Queue, sub.Topics[0], sub.Handler)
}
