package messaging_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/memory"
)

// These benchmarks measure the package's own public API on the in-memory broker, so a later change
// can be compared with them. The messages carry no ID, as most callers' do, so each Publish includes
// making one. The memory broker has no bound on a queue, so a publisher that outruns the handlers
// grows it until Wait: that is part of what Publish costs here.
const (
	bodySize = 256
	topic    = "bench.published"
	// stallLimit ends a round trip that never completes (a lost message) with a failure instead of a
	// hang. It is far above any benchmark's duration.
	stallLimit = 10 * time.Minute
)

// body is what every benchmark publishes.
var body = make([]byte, bodySize)

// handled lets a handler say it ran, without allocating.
type handled chan struct{}

// ack is a handler that does nothing and succeeds.
func ack(context.Context, messaging.Message) error { return nil }

// signal is a handler that reports each message it handled.
func (h handled) signal(context.Context, messaging.Message) error {
	h <- struct{}{}
	return nil
}

// await waits for one handled message; stall comes from time.After(stallLimit), made once per benchmark.
func (h handled) await(b *testing.B, stall <-chan time.Time) {
	b.Helper()
	select {
	case <-h:
	case <-stall:
		b.Fatal("no message was handled")
	}
}

// newMemory is a broker subscribed to topic by queue "bench.queue" with handler, closed when the
// benchmark ends.
func newMemory(b *testing.B, handler messaging.Handler) *memory.Broker {
	b.Helper()
	broker, err := memory.New(messaging.Config{Concurrency: 8}, slog.New(slog.DiscardHandler))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := broker.Close(ctx); err != nil {
			b.Errorf("Close() error = %v", err)
		}
	})
	err = broker.Subscribe(context.Background(), messaging.Subscription{
		Queue:   "bench.queue",
		Topics:  []string{topic},
		Handler: handler,
	})
	if err != nil {
		b.Fatal(err)
	}
	return broker
}

func BenchmarkMemory(b *testing.B) {
	ctx := context.Background()

	// Publish is the caller's side only: the handlers run meanwhile and Wait, outside the timer,
	// lets them finish.
	b.Run("Publish", func(b *testing.B) {
		broker := newMemory(b, ack)

		b.ReportAllocs()
		for b.Loop() {
			if err := broker.Publish(ctx, messaging.Message{Topic: topic, Body: body}); err != nil {
				b.Fatal(err)
			}
		}
		// b.Loop has stopped the timer by now.
		if err := broker.Wait(ctx); err != nil {
			b.Fatal(err)
		}
	})

	// RoundTrip is one handled message per op: published, delivered to a worker, handled.
	b.Run("RoundTrip", func(b *testing.B) {
		done := make(handled, 1)
		broker := newMemory(b, done.signal)
		stall := time.After(stallLimit)

		b.ReportAllocs()
		for b.Loop() {
			if err := broker.Publish(ctx, messaging.Message{Topic: topic, Body: body}); err != nil {
				b.Fatal(err)
			}
			done.await(b, stall)
		}
	})

	// PublishParallel is GOMAXPROCS publishers on one broker, a worker pool taking what they send.
	b.Run("PublishParallel", func(b *testing.B) {
		broker := newMemory(b, ack)

		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				// b.Fatal must not be called from a goroutine the benchmark did not start.
				if err := broker.Publish(ctx, messaging.Message{Topic: topic, Body: body}); err != nil {
					b.Error(err)
					return
				}
			}
		})
		b.StopTimer()
		if err := broker.Wait(ctx); err != nil {
			b.Fatal(err)
		}
	})
}
