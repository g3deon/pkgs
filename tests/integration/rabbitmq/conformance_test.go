//go:build integration

package rabbitmq_test

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/messagingtest"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// harness is the broker of one conformance subtest and what it needs to read dead letters.
type harness struct {
	testBroker
	t *testing.T

	mu      sync.Mutex
	queues  []string                       // every queue name Subscribe was called with, to delete them
	delays  []time.Duration                // every subscription's own RetryDelays, whose delay queues go too
	letters map[string][]messaging.Message // by work queue
}

// Subscribe records the queue before the call, so a queue the broker half-declared is deleted too, and
// starts reading the queue's dead letters once the broker has declared them.
func (h *harness) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	h.mu.Lock()
	h.queues = append(h.queues, sub.Queue)
	h.delays = append(h.delays, sub.RetryDelays...)
	h.mu.Unlock()
	if err := h.testBroker.Subscribe(ctx, sub); err != nil {
		return err
	}
	return h.watchDeadLetters(sub.Queue)
}

// watchDeadLetters keeps a copy of every message that reaches queue.dlq. It is a consumer that never
// acknowledges, so the messages stay in the queue and a read never consumes them: the suite reads
// dead letters again after Close, and polls them while it waits. The consumer ends with its channel,
// when the queue is deleted or the cleanup closes it.
func (h *harness) watchDeadLetters(queue string) error {
	ch, err := admin.Channel()
	if err != nil {
		return fmt.Errorf("dead-letter channel: %w", err)
	}
	h.t.Cleanup(func() { ch.Close() })
	deliveries, err := ch.Consume(queue+".dlq", "", false, false, false, false, nil)
	if err != nil {
		return fmt.Errorf("consume %s.dlq: %w", queue, err)
	}
	go func() {
		for d := range deliveries {
			msg := deadLetterMessage(d)
			h.mu.Lock()
			h.letters[queue] = append(h.letters[queue], msg)
			h.mu.Unlock()
		}
	}()
	return nil
}

// deadLetters is the copy the harness keeps: oldest first.
func (h *harness) deadLetters(_ context.Context, queue string) ([]messaging.Message, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]messaging.Message, len(h.letters[queue]))
	for i, msg := range h.letters[queue] {
		msg.Body = append([]byte(nil), msg.Body...)
		headers := make(map[string]string, len(msg.Headers))
		for k, v := range msg.Headers {
			headers[k] = v
		}
		msg.Headers = headers
		out[i] = msg
	}
	return out, nil
}

// deadLetterMessage reads a delivery of a dead-letter queue as the spec's wire section says: the topic
// and the attempt from their headers, the text headers kept (the dead-letter ones too, which a handler
// never sees), the broker's bookkeeping dropped.
func deadLetterMessage(d amqp.Delivery) messaging.Message {
	msg := messaging.Message{ID: d.MessageId, Topic: d.RoutingKey, Body: d.Body, Headers: map[string]string{}, Attempt: 1}
	for key, value := range d.Headers {
		text, ok := value.(string)
		if !ok || key == "x-death" || strings.HasPrefix(key, "x-first-death-") || strings.HasPrefix(key, "x-last-death-") {
			continue
		}
		switch key {
		case messaging.HeaderTopic:
			msg.Topic = text
		case messaging.HeaderAttempt:
			if n, err := strconv.Atoi(text); err == nil {
				msg.Attempt = n
			}
		}
		msg.Headers[key] = text
	}
	return msg
}

func TestConformance(t *testing.T) {
	messagingtest.RunConformance(t, func(t *testing.T, cfg messaging.Config) messagingtest.Harness {
		h := &harness{t: t, letters: make(map[string][]messaging.Message)}
		// Cleanups run last to first: this one, registered before open's, runs after the broker is
		// closed and its exchange deleted.
		t.Cleanup(func() { h.deleteQueues(cfg.RetryDelays) })
		h.testBroker = open(t, func(c *rabbitmq.Config) { c.Config = cfg }, nil)
		return messagingtest.Harness{Broker: h, DeadLetters: h.deadLetters}
	})
}

// deleteQueues deletes every queue the harness subscribed, with its dead-letter queue and its delay
// queues. Deleting a queue that does not exist is not an error in AMQP, so a subscription that failed
// before declaring it needs no special case.
func (h *harness) deleteQueues(delays []time.Duration) {
	ch, err := admin.Channel()
	if err != nil {
		h.t.Errorf("cleanup: admin channel: %v", err)
		return
	}
	defer ch.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, queue := range h.queues {
		if queue == "" {
			continue // a subscription refused for its empty queue declared nothing
		}
		names := []string{queue, queue + ".dlq"}
		for _, d := range append(slices.Clone(delays), h.delays...) {
			names = append(names, retryQueueName(queue, d))
		}
		for _, name := range names {
			if _, err := ch.QueueDelete(name, false, false, false); err != nil {
				h.t.Errorf("cleanup: delete queue %s: %v", name, err)
				return
			}
		}
	}
}

// retryQueueName is the delay queue's name as the spec's topology table writes it: whole seconds as
// <n>s, any other delay as <n>ms.
func retryQueueName(queue string, d time.Duration) string {
	if d%time.Second == 0 {
		return fmt.Sprintf("%s.retry.%ds", queue, d/time.Second)
	}
	return fmt.Sprintf("%s.retry.%dms", queue, d/time.Millisecond)
}
