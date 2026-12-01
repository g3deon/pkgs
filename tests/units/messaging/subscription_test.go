package messaging_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/messaging"
)

func noop(context.Context, messaging.Message) error { return nil }

func topics(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("order.event%dd", i)
	}
	return out
}

func TestSubscriptionValidate(t *testing.T) {
	t.Parallel()
	ok := []string{"order.paid"}

	refused := []struct {
		name       string
		give       messaging.Subscription
		wantField  string
		wantReason string
	}{
		{"queue empty", messaging.Subscription{Queue: "", Topics: ok, Handler: noop}, "Queue", "empty"},
		{"queue ends in dlq", messaging.Subscription{Queue: "orders.dlq", Topics: ok, Handler: noop}, "Queue", "reserved name"},
		{"queue is dlq", messaging.Subscription{Queue: "dlq", Topics: ok, Handler: noop}, "Queue", "reserved name"},
		{"queue has a retry segment", messaging.Subscription{Queue: "orders.retry.x", Topics: ok, Handler: noop}, "Queue", "reserved name"},
		{"queue is retry", messaging.Subscription{Queue: "retry", Topics: ok, Handler: noop}, "Queue", "reserved name"},
		{"queue starts with retry", messaging.Subscription{Queue: "retry.orders", Topics: ok, Handler: noop}, "Queue", "reserved name"},
		{"queue with a star", messaging.Subscription{Queue: "a*", Topics: ok, Handler: noop}, "Queue", "malformed"},
		{"queue with a hash", messaging.Subscription{Queue: "a#", Topics: ok, Handler: noop}, "Queue", "malformed"},
		{"queue with an empty segment", messaging.Subscription{Queue: "a..b", Topics: ok, Handler: noop}, "Queue", "malformed"},
		{"queue of 201 bytes", messaging.Subscription{Queue: strings.Repeat("a", 201), Topics: ok, Handler: noop}, "Queue", "too long"},
		{"topics nil", messaging.Subscription{Queue: "orders.markPaid", Handler: noop}, "Topics", "missing"},
		{"topics empty", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{}, Handler: noop}, "Topics", "missing"},
		{"65 topics", messaging.Subscription{Queue: "orders.markPaid", Topics: topics(65), Handler: noop}, "Topics", "too many"},
		{"a topic empty", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"a.b", ""}, Handler: noop}, "Topics", "empty"},
		{"a topic malformed", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"a b"}, Handler: noop}, "Topics", "malformed"},
		{"a topic with a wildcard", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"order.*"}, Handler: noop}, "Topics", "malformed"},
		{"a topic too long", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{strings.Repeat("a", 201)}, Handler: noop}, "Topics", "too long"},
		{"handler nil", messaging.Subscription{Queue: "orders.markPaid", Topics: ok}, "Handler", "missing"},
		{"handler nil comes first", messaging.Subscription{}, "Handler", "missing"},
	}
	for _, tt := range refused {
		t.Run("refused/"+tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.give.Validate()
			requireRefusal(t, err, messaging.ErrInvalidSubscription, "field", tt.wantField, tt.wantReason)
		})
	}

	twice := append(topics(63), "order.paid", "order.paid")
	accepted := []struct {
		name string
		give messaging.Subscription
	}{
		{"64 topics", messaging.Subscription{Queue: "orders.markPaid", Topics: topics(64), Handler: noop}},
		{"a topic listed twice", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"a.b", "a.b"}, Handler: noop}},
		{"64 distinct topics with a duplicate", messaging.Subscription{Queue: "orders.markPaid", Topics: twice, Handler: noop}},
		{"queue of 200 bytes", messaging.Subscription{Queue: strings.Repeat("a", 200), Topics: ok, Handler: noop}},
		{"queue with dlq inside", messaging.Subscription{Queue: "dlq.orders", Topics: ok, Handler: noop}},
		{"queue like retry", messaging.Subscription{Queue: "orders.retries", Topics: ok, Handler: noop}},
	}
	for _, tt := range accepted {
		t.Run("accepted/"+tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.give.Validate(); err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestSubscriptionValidate_NeverQuotesValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		give messaging.Subscription
	}{
		{"queue", messaging.Subscription{Queue: "s3cr3t*", Topics: []string{"a"}, Handler: noop}},
		{"reserved queue", messaging.Subscription{Queue: "s3cr3t.dlq", Topics: []string{"a"}, Handler: noop}},
		{"topic", messaging.Subscription{Queue: "q", Topics: []string{"s3cr3t#"}, Handler: noop}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := tt.give.Validate()
			if err == nil {
				t.Fatal("Validate() error = nil, want a refusal")
			}
			if strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("error text = %q, must not hold the value", err.Error())
			}
		})
	}
}
