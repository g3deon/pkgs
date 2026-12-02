package messaging_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// retryDelay is the one delay queue each benchmark's subscription declares, and cleanup deletes. No
// handler here fails, so it never carries a message.
const retryDelay = time.Second

// runs numbers the benchmarks' exchanges and queues, so no two share state on the broker.
var runs atomic.Int64

// newRabbit opens a broker on a unique exchange and subscribes a unique queue to topic with handler.
// What it made on the server (the exchange, the queue, its dead-letter queue and its delay queue) is
// deleted, with a plain AMQP client, after the broker has closed.
func newRabbit(b *testing.B, url string, handler messaging.Handler) *rabbitmq.Broker {
	b.Helper()
	n := fmt.Sprintf("%d-%d", os.Getpid(), runs.Add(1))
	exchange := "pkgs-bench-" + n
	queue := "bench.queue-" + n
	// Registered before Open: cleanups run last first, so this one runs after Close, and also
	// removes what a failed Open or Subscribe left behind.
	b.Cleanup(func() { deleteFromBroker(b, url, exchange, queue) })

	cfg := rabbitmq.Config{URL: url, Exchange: exchange}
	cfg.Concurrency = 8
	cfg.RetryDelays = []time.Duration{retryDelay}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	broker, err := rabbitmq.Open(ctx, cfg, slog.New(slog.DiscardHandler))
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
	err = broker.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: []string{topic}, Handler: handler})
	if err != nil {
		b.Fatal(err)
	}
	return broker
}

// deleteFromBroker removes the queues of queue and the exchange, which the driver leaves for the
// operator, since a program's topology outlives it.
func deleteFromBroker(b *testing.B, url, exchange, queue string) {
	b.Helper()
	conn, err := amqp.Dial(url)
	if err != nil {
		b.Errorf("cleanup: dial: %v", err)
		return
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		b.Errorf("cleanup: channel: %v", err)
		return
	}
	for _, name := range []string{queue, queue + ".dlq", fmt.Sprintf("%s.retry.%ds", queue, retryDelay/time.Second)} {
		if _, err := ch.QueueDelete(name, false, false, false); err != nil {
			b.Errorf("cleanup: delete queue %s: %v", name, err)
			return
		}
	}
	if err := ch.ExchangeDelete(exchange, false, false); err != nil {
		b.Errorf("cleanup: delete exchange %s: %v", exchange, err)
	}
}

// BenchmarkRabbitMQ needs a broker: `just integration-rabbitmq` starts one for the tests, and the
// URL it exports, here in RABBITMQ_TEST_URL, is read the same way. Without it nothing runs, so
// `just bench messaging` and `just bench-readme` work on a machine with no Docker. Through Docker's
// network on macOS the times are not comparable with the memory broker's.
func BenchmarkRabbitMQ(b *testing.B) {
	url := os.Getenv("RABBITMQ_TEST_URL")
	if url == "" {
		b.Skip("needs RABBITMQ_TEST_URL")
	}
	ctx := context.Background()

	// Publish is one confirmed publish per op: it returns when the broker has stored the message.
	b.Run("Publish", func(b *testing.B) {
		broker := newRabbit(b, url, ack)

		b.ReportAllocs()
		for b.Loop() {
			if err := broker.Publish(ctx, messaging.Message{Topic: topic, Body: body}); err != nil {
				b.Fatal(err)
			}
		}
	})

	// RoundTrip is one handled message per op: confirmed, delivered to a consumer, handled.
	b.Run("RoundTrip", func(b *testing.B) {
		done := make(handled, 1)
		broker := newRabbit(b, url, done.signal)
		stall := time.After(stallLimit)

		b.ReportAllocs()
		for b.Loop() {
			if err := broker.Publish(ctx, messaging.Message{Topic: topic, Body: body}); err != nil {
				b.Fatal(err)
			}
			done.await(b, stall)
		}
	})

	// PublishParallel is GOMAXPROCS confirmed publishers on one broker.
	b.Run("PublishParallel", func(b *testing.B) {
		broker := newRabbit(b, url, ack)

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
	})
}
