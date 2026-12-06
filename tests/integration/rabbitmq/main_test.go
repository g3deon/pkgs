//go:build integration

package rabbitmq_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// callTimeout bounds every call the harness makes, so a hung broker fails a run instead of stalling it.
const callTimeout = 30 * time.Second

var (
	// baseURL is the broker's URL; the tests read its credentials and address from it.
	baseURL string
	// admin is the connection the harness inspects and cleans the broker with. Each helper opens its
	// own channel on it, so one channel exception cannot poison the tests after it.
	admin *amqp.Connection

	exchangeCount atomic.Int64
)

func TestMain(m *testing.M) { os.Exit(run(m)) }

// run is TestMain's body, so the deferred close happens before os.Exit.
func run(m *testing.M) int {
	baseURL = os.Getenv("RABBITMQ_TEST_URL")
	if baseURL == "" {
		// Not a skip, as PostgreSQL's module: a silent skip would make a green run mean nothing.
		// `just integration` leaves this module out when the variable is unset.
		fmt.Fprintln(os.Stderr, "RABBITMQ_TEST_URL is not set: run just integration-rabbitmq")
		return 1
	}
	var err error
	admin, err = amqp.Dial(baseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open the admin connection: %v\n", err)
		return 1
	}
	defer admin.Close()
	return m.Run()
}

// uniqueExchange is a name no other test uses, so tests may share a broker.
func uniqueExchange() string {
	return fmt.Sprintf("pkgs-test-%d-%d", os.Getpid(), exchangeCount.Add(1))
}

// adminChannel opens a channel on the admin connection and closes it when the test ends.
func adminChannel(t *testing.T) *amqp.Channel {
	t.Helper()
	ch, err := admin.Channel()
	if err != nil {
		t.Fatalf("admin channel: %v", err)
	}
	t.Cleanup(func() { ch.Close() })
	return ch
}

// testConfig is the settings the tests open with, with a unique exchange that is deleted when the
// test ends, then mutate (nil allowed) applied. The deletion is registered here, before any Open, so an
// exchange a failed Open left behind is deleted too: cleanups run last first, so it runs after Close.
func testConfig(t *testing.T, mutate func(*rabbitmq.Config)) rabbitmq.Config {
	t.Helper()
	cfg := rabbitmq.Config{URL: baseURL, Exchange: uniqueExchange()}
	cfg.RetryDelays = []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}
	cfg.HandlerTimeout = 2 * time.Second
	if mutate != nil {
		mutate(&cfg)
	}
	exchange := cfg.Exchange
	t.Cleanup(func() { cleanupDeleteExchange(t, exchange) })
	return cfg
}

// testBroker is an open broker and the exchange it publishes to, which the raw consumers bind to.
type testBroker struct {
	*rabbitmq.Broker
	exchange string
}

// open opens a broker on a unique exchange (a nil logger discards), and closes it, with 10 s, when the
// test ends.
func open(t *testing.T, mutate func(*rabbitmq.Config), logger *slog.Logger) testBroker {
	t.Helper()
	cfg := testConfig(t, mutate)
	if logger == nil {
		logger = discard()
	}
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	b, err := rabbitmq.Open(ctx, cfg, logger)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := b.Close(ctx); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	return testBroker{Broker: b, exchange: cfg.Exchange}
}

// retryQueues are the names a queue's delay queues may have: a step is 1 to 10 (messaging.Config allows
// at most ten delays), and deleting one that was never declared is not an error in AMQP.
func retryQueues(queue string) []string {
	names := make([]string, 0, 10)
	for step := 1; step <= 10; step++ {
		names = append(names, fmt.Sprintf("%s.retry.%d", queue, step))
	}
	return names
}

// deleteQueues deletes queue, its dead-letter queue and every delay queue it may have, plus any other
// queue the test names, when the test ends.
func deleteQueues(t *testing.T, queue string, others ...string) {
	t.Helper()
	names := append(append([]string{queue, queue + ".dlq"}, retryQueues(queue)...), others...)
	t.Cleanup(func() {
		ch, err := admin.Channel()
		if err != nil {
			t.Errorf("cleanup: admin channel: %v", err)
			return
		}
		defer ch.Close()
		for _, name := range names {
			if _, err := ch.QueueDelete(name, false, false, false); err != nil {
				t.Errorf("cleanup: delete queue %s: %v", name, err)
				return
			}
		}
	})
}

// cleanupDeleteExchange deletes an exchange from a cleanup, which reports a failure without ending the
// cleanups after it.
func cleanupDeleteExchange(t *testing.T, name string) {
	t.Helper()
	ch, err := admin.Channel()
	if err != nil {
		t.Errorf("cleanup: admin channel: %v", err)
		return
	}
	defer ch.Close()
	if err := ch.ExchangeDelete(name, false, false); err != nil {
		t.Errorf("cleanup: delete exchange %s: %v", name, err)
	}
}

// rawQueue binds a queue of the broker's choosing to the exchange for the topic, so a test reads what
// the driver published with the plain client. Bind it before publishing: a message published to an
// unbound topic is dropped. The queue is deleted when the test ends.
func rawQueue(t *testing.T, exchange, topic string) (*amqp.Channel, string) {
	t.Helper()
	ch := adminChannel(t)
	q, err := ch.QueueDeclare("", false, false, true, false, nil)
	if err != nil {
		t.Fatalf("declare the raw queue: %v", err)
	}
	if err := ch.QueueBind(q.Name, topic, exchange, false, nil); err != nil {
		t.Fatalf("bind the raw queue: %v", err)
	}
	t.Cleanup(func() {
		ch, err := admin.Channel()
		if err != nil {
			t.Errorf("cleanup: admin channel: %v", err)
			return
		}
		defer ch.Close()
		if _, err := ch.QueueDelete(q.Name, false, false, false); err != nil {
			t.Errorf("cleanup: delete queue %s: %v", q.Name, err)
		}
	})
	return ch, q.Name
}

// discard is a logger for tests that do not read the log.
func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }

// jsonLogger writes JSON lines to the returned buffer; read it only once the broker has stopped
// logging (after the call whose line is wanted returned).
func jsonLogger() (*slog.Logger, *bytes.Buffer) {
	logs := &bytes.Buffer{}
	return slog.New(slog.NewJSONHandler(logs, nil)), logs
}

// logLine is what a service's logger writes for an error.
func logLine(err error) string {
	var b bytes.Buffer
	slog.New(slog.NewJSONHandler(&b, nil)).Error("x", "error", err)
	return b.String()
}
