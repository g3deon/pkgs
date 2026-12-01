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
	deleteQueues(t, queue, queue+".retry.1s")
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
		{queue + ".retry.100ms", retry(100, queue)},
		{queue + ".retry.1s", retry(1000, queue)},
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

	// One delay queue per distinct delay: the second 1s did not make another.
	if _, err := adminChannel(t).QueueDeclarePassive(queue+".retry.1s", true, false, false, false, nil); err != nil {
		t.Errorf("passive declare of %s.retry.1s: %v", queue, err)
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

func TestTopology_RetryNames(t *testing.T) {
	const queue = "topo.retrynames"
	deleteQueues(t, queue, queue+".retry.2500ms", queue+".retry.600s")
	b := open(t, func(c *rabbitmq.Config) {
		c.RetryDelays = []time.Duration{2500 * time.Millisecond, 600 * time.Second}
	}, nil)
	subscribeOK(t, b, queue, "topo.created")

	for _, name := range []string{queue + ".retry.2500ms", queue + ".retry.600s"} {
		if _, err := adminChannel(t).QueueDeclarePassive(name, true, false, false, false, nil); err != nil {
			t.Errorf("passive declare of %s: %v", name, err)
		}
	}
}
