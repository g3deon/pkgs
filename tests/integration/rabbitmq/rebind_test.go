//go:build integration

package rabbitmq_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging"
)

// slowTests names the variable that turns on the tests that wait for the driver's once-a-minute rebind.
// Each runs up to about 70 s (the interval is a constant, with no exported hook to shorten it), so they
// run only when RABBITMQ_SLOW_TESTS is set, to anything: RABBITMQ_SLOW_TESTS=1 just integration-rabbitmq.
const slowTests = "RABBITMQ_SLOW_TESTS"

// rebindWait bounds the wait for a rebind: the interval is one minute, so 90 s is a minute and a half.
const rebindWait = 90 * time.Second

// slowOnly skips the test unless RABBITMQ_SLOW_TESTS is set, and lets it run beside the other slow ones.
func slowOnly(t *testing.T) {
	t.Helper()
	if os.Getenv(slowTests) == "" {
		t.Skipf("takes up to %s: set %s to run it", rebindWait, slowTests)
	}
	t.Parallel()
}

// declareBareExchange declares the exchange the way the driver does (a durable topic exchange) and with
// no bindings, which is what a deleted exchange comes back as when something else declares it first.
func declareBareExchange(t *testing.T, name string) {
	t.Helper()
	if err := adminChannel(t).ExchangeDeclare(name, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		t.Fatalf("declare the exchange %s: %v", name, err)
	}
}

// The exchange is deleted from outside and declared again, bare, before this process publishes anything,
// so the 404 path that mends a publishing channel never runs: the queue stays unbound, and a publish
// succeeds and is dropped. The subscription's keeper binds the queue again within about a minute.
func TestRebind_ExchangeRecreatedBare(t *testing.T) {
	slowOnly(t)
	const queue = "rb.bare"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b := open(t, nil, logger)
	var got seen
	subscribeWith(t, b, queue, []string{"rb.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})

	if err := adminChannel(t).ExchangeDelete(b.exchange, false, false); err != nil {
		t.Fatalf("delete the exchange: %v", err)
	}
	declareBareExchange(t, b.exchange)

	// Publish until one is delivered: each is accepted, and dropped while the queue is unbound.
	deadline := time.Now().Add(rebindWait)
	for i := 0; len(got.all()) == 0; i++ {
		if time.Now().After(deadline) {
			t.Fatalf("no message was delivered within %s of the exchange being recreated: the queue was never bound again", rebindWait)
		}
		publishOK(t, b, fmt.Sprintf("id-%d", i), "rb.created")
		time.Sleep(500 * time.Millisecond)
	}
	if logs.has(eventLost) {
		t.Error("the connection was lost: the rebind is on the live connection")
	}
}

// The exchange is deleted and left gone. The keeper's bind meets 404, which closes its channel and not
// the connection, and it declares the exchange and the topology again, so a Publish that is made after
// that finds the queue bound without ever meeting the 404 itself.
func TestRebind_ExchangeLeftGone(t *testing.T) {
	slowOnly(t)
	const queue = "rb.gone"
	deleteQueues(t, queue)
	logger, logs := recordingLogger()
	b := open(t, nil, logger)
	var got seen
	subscribeWith(t, b, queue, []string{"rb.created"}, func(_ context.Context, msg messaging.Message) error {
		got.add(msg)
		return nil
	})

	if err := adminChannel(t).ExchangeDelete(b.exchange, false, false); err != nil {
		t.Fatalf("delete the exchange: %v", err)
	}
	// Only the driver can bring it back. A passive declare of a missing exchange closes its channel, so each probe has its own.
	deadline := time.Now().Add(rebindWait)
	for !exchangeExists(t, b.exchange) {
		if time.Now().After(deadline) {
			t.Fatalf("the exchange was not declared again within %s", rebindWait)
		}
		time.Sleep(time.Second)
	}
	publishOK(t, b, "id-1", "rb.created")
	waitFor(t, "the message published after the exchange came back", func() bool { return got.ids()["id-1"] >= 1 })
	if logs.has(eventLost) {
		t.Error("the connection was lost: the rebind is on the live connection")
	}
}

func exchangeExists(t *testing.T, name string) bool {
	t.Helper()
	ch, err := admin.Channel()
	if err != nil {
		t.Fatalf("admin channel: %v", err)
	}
	defer ch.Close()
	return ch.ExchangeDeclarePassive(name, amqp.ExchangeTopic, true, false, false, false, nil) == nil
}
