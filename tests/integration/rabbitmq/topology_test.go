//go:build integration

package rabbitmq_test

import (
	"context"
	"strings"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// nothing is a handler that succeeds, for the tests that look at the topology only.
func nothing(context.Context, messaging.Message) error { return nil }

func subscribeOK(t *testing.T, b testBroker, queue string, topics ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: topics, Handler: nothing}); err != nil {
		t.Fatalf("Subscribe(%s) error = %v", queue, err)
	}
}

// quorumDeclare redeclares a queue the way the spec's topology table says it was declared. A declare
// of an existing queue succeeds only when every argument matches, so a success proves the arguments.
func quorumDeclare(ch *amqp.Channel, name string, args amqp.Table) error {
	args["x-queue-type"] = "quorum"
	_, err := ch.QueueDeclare(name, true, false, false, false, args)
	return err
}

func TestTopology_NamesAndArguments(t *testing.T) {
	const queue = "topo.names"
	deleteQueues(t, queue)
	b := open(t, func(c *rabbitmq.Config) {
		c.RetryDelays = []time.Duration{100 * time.Millisecond, time.Second, time.Second}
	}, nil)
	subscribeOK(t, b, queue, "topo.created")

	retry := func(ms int32, to string) amqp.Table {
		return amqp.Table{
			"x-message-ttl":             ms,
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": to,
			"x-dead-letter-strategy":    "at-least-once",
			"x-overflow":                "reject-publish",
		}
	}
	tests := []struct {
		name string
		args amqp.Table
	}{
		{queue + ".dlq", amqp.Table{"x-delivery-limit": int32(-1)}},
		{queue + ".retry.1", retry(100, queue)},
		{queue + ".retry.2", retry(1000, queue)},
		{queue + ".retry.3", retry(1000, queue)}, // the same delay twice is still a queue per step
		{queue, amqp.Table{
			"x-dead-letter-exchange":    "",
			"x-dead-letter-routing-key": queue + ".dlq",
			"x-delivery-limit":          int32(20),
		}},
	}
	for _, tt := range tests {
		// A failed declare closes the channel, so each gets its own.
		if err := quorumDeclare(adminChannel(t), tt.name, tt.args); err != nil {
			t.Errorf("redeclaring %s with the spec's arguments: %v", tt.name, err)
		}
	}

	// One delay queue per step, no more: three delays made three.
	if queueExists(t, queue+".retry.4") {
		t.Errorf("queue %s.retry.4 exists, want only the three steps", queue)
	}
}

// delayQueueArgs are the arguments of a delay queue of queue with a TTL of ms.
func delayQueueArgs(ms int32, queue string) amqp.Table {
	return amqp.Table{
		"x-message-ttl":             ms,
		"x-dead-letter-exchange":    "",
		"x-dead-letter-routing-key": queue,
		"x-dead-letter-strategy":    "at-least-once",
		"x-overflow":                "reject-publish",
	}
}

// queueExists is a passive declare on a channel of its own, which the broker closes when it answers
// that the queue does not exist.
func queueExists(t *testing.T, name string) bool {
	t.Helper()
	_, err := adminChannel(t).QueueDeclarePassive(name, true, false, false, false, nil)
	return err == nil
}

// A subscription's own RetryDelays decide its delay queues: it declares those and not the broker's
// default ones, and two subscriptions on one broker each get their own.
func TestTopology_SubscriptionRetryDelays(t *testing.T) {
	const (
		own      = "topo.owndelays"
		other    = "topo.otherdelays"
		fallback = "topo.defaultdelays"
	)
	deleteQueues(t, own)
	deleteQueues(t, other)
	deleteQueues(t, fallback)
	// The broker's default is 100ms and 200ms (testConfig).
	b := open(t, nil, nil)

	subscribe := func(queue string, delays []time.Duration) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
		defer cancel()
		err := b.Subscribe(ctx, messaging.Subscription{
			Queue: queue, Topics: []string{"topo.created"}, Handler: nothing, RetryDelays: delays,
		})
		if err != nil {
			t.Fatalf("Subscribe(%s) error = %v", queue, err)
		}
	}
	subscribe(own, []time.Duration{500 * time.Millisecond, 2 * time.Second, 2 * time.Second})
	subscribe(other, []time.Duration{3 * time.Second})
	subscribe(fallback, nil)

	// A declare of an existing queue succeeds only when every argument matches, so a success proves
	// the TTL.
	declared := []struct {
		name string
		ms   int32
		to   string
	}{
		{own + ".retry.1", 500, own},
		{own + ".retry.2", 2000, own},
		{own + ".retry.3", 2000, own},
		{other + ".retry.1", 3000, other},
		{fallback + ".retry.1", 100, fallback},
		{fallback + ".retry.2", 200, fallback},
	}
	for _, tt := range declared {
		if err := quorumDeclare(adminChannel(t), tt.name, delayQueueArgs(tt.ms, tt.to)); err != nil {
			t.Errorf("redeclaring %s with the spec's arguments: %v", tt.name, err)
		}
	}

	// Nothing the subscription did not ask for: neither the broker's default under a queue that has its
	// own, nor another queue's delays.
	absent := []string{own + ".retry.4", other + ".retry.2", fallback + ".retry.3"}
	for _, name := range absent {
		if queueExists(t, name) {
			t.Errorf("queue %s exists, want it undeclared", name)
		}
	}
}

func TestTopology_Conflict(t *testing.T) {
	const queue = "topo.conflict"
	deleteQueues(t, queue)
	deleteQueues(t, "topo.conflict2")
	// The queue exists as a classic queue, so declaring it as a quorum queue is refused.
	if _, err := adminChannel(t).QueueDeclare(queue, true, false, false, false, nil); err != nil {
		t.Fatalf("declare the classic queue: %v", err)
	}
	b := open(t, nil, nil)

	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	err := b.Subscribe(ctx, messaging.Subscription{Queue: queue, Topics: []string{"topo.created"}, Handler: nothing})
	if !fault.Is(err, messaging.ErrTopology) {
		t.Fatalf("Subscribe() error = %v, want ErrTopology", err)
	}
	if want := "queue=" + queue; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %s", err, want)
	}
	// The broker's own text quotes the arguments and the vhost: only a fixed reason may reach the error.
	if !strings.Contains(err.Error(), "topology conflict") {
		t.Errorf("error = %q, want the fixed reason \"topology conflict\"", err)
	}
	for _, text := range []string{"PRECONDITION_FAILED", "inequivalent", "received the value", "vhost"} {
		if strings.Contains(err.Error(), text) || strings.Contains(logLine(err), text) {
			t.Errorf("error or log line holds the broker's text %q: %q", text, err)
		}
	}
	// The broker is still usable after a refused subscription.
	subscribeOK(t, b, "topo.conflict2", "topo.created")
}

// A delay queue is named by its step and not by its delay: "<queue>.retry.<step>" from 1, with the
// delay in its TTL and no unit in the name.
func TestTopology_RetryNames(t *testing.T) {
	const queue = "topo.retrynames"
	deleteQueues(t, queue)
	b := open(t, func(c *rabbitmq.Config) {
		c.RetryDelays = []time.Duration{2500 * time.Millisecond, 600 * time.Second}
	}, nil)
	subscribeOK(t, b, queue, "topo.created")

	for _, tt := range []struct {
		name string
		ms   int32
	}{{queue + ".retry.1", 2500}, {queue + ".retry.2", 600000}} {
		// A declare of an existing queue succeeds only when every argument matches, so it proves the TTL.
		if err := quorumDeclare(adminChannel(t), tt.name, delayQueueArgs(tt.ms, queue)); err != nil {
			t.Errorf("redeclaring %s with a TTL of %d ms: %v", tt.name, tt.ms, err)
		}
	}
	for _, old := range []string{queue + ".retry.2500ms", queue + ".retry.600s"} {
		if queueExists(t, old) {
			t.Errorf("queue %s exists: a delay queue is named by step, with no unit", old)
		}
	}
}

// Changing a queue's delays between deployments: a longer list only adds delay queues, but a step whose
// delay changed is refused as a topology conflict naming that queue, with the fixed reason, and the
// queues already declared are untouched.
func TestTopology_ChangedDelays(t *testing.T) {
	const queue = "topo.changed"
	deleteQueues(t, queue)
	subscribe := func(delays ...time.Duration) error {
		b := open(t, nil, nil)
		ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
		defer cancel()
		return b.Subscribe(ctx, messaging.Subscription{
			Queue: queue, Topics: []string{"topo.created"}, Handler: nothing, RetryDelays: delays,
		})
	}
	if err := subscribe(time.Second, 2*time.Second); err != nil {
		t.Fatalf("first Subscribe() error = %v", err)
	}
	// Another step added: fine, and the first two are the same.
	if err := subscribe(time.Second, 2*time.Second, 3*time.Second); err != nil {
		t.Fatalf("Subscribe() with a step added: %v", err)
	}
	if !queueExists(t, queue+".retry.3") {
		t.Errorf("queue %s.retry.3 does not exist after a step was added", queue)
	}
	// A step with another delay.
	err := subscribe(time.Second, 5*time.Second)
	if !fault.Is(err, messaging.ErrTopology) {
		t.Fatalf("Subscribe() with a changed delay error = %v, want ErrTopology", err)
	}
	if want := "queue=" + queue + ".retry.2"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %s", err, want)
	}
	if !strings.Contains(err.Error(), "topology conflict") {
		t.Errorf("error = %q, want the fixed reason \"topology conflict\"", err)
	}
	// A shorter list is fine: the last step is just unused.
	if err := subscribe(time.Second); err != nil {
		t.Errorf("Subscribe() with a step removed: %v", err)
	}
}
