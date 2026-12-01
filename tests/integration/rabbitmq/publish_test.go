//go:build integration

package rabbitmq_test

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

// secret is the password the wrong-password URL carries: it must never reach an error or a log.
const secret = "s3cr3t"

func TestOpen_WrongPassword(t *testing.T) {
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("RABBITMQ_TEST_URL is not a URL: %v", err)
	}
	u.User = url.UserPassword(u.User.Username(), secret+"-wrong")
	logger, logs := jsonLogger()
	cfg := testConfig(t, func(c *rabbitmq.Config) { c.URL = u.String() })

	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	b, err := rabbitmq.Open(ctx, cfg, logger)
	if err == nil {
		b.Close(ctx)
		t.Fatal("Open() = nil error with a wrong password")
	}
	if !fault.Is(err, messaging.ErrUnavailable) {
		t.Fatalf("Open() error = %v, want ErrUnavailable", err)
	}
	if want := "username or password not allowed"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to read %q", err, want)
	}
	for what, text := range map[string]string{"error": err.Error(), "log line": logLine(err), "logs": logs.String()} {
		if strings.Contains(text, secret) {
			t.Errorf("the %s holds the password: %q", what, text)
		}
	}
}

func TestOpen_LogsOpened(t *testing.T) {
	logger, logs := jsonLogger()
	open(t, nil, logger)

	text := logs.String()
	for _, want := range []string{`"msg":"messaging.broker.opened"`, `"host":"`, `"exchange":"pkgs-test-`} {
		if !strings.Contains(text, want) {
			t.Errorf("logs = %q, want %s", text, want)
		}
	}
	if strings.Contains(text, "test:test") {
		t.Errorf("logs hold the credentials: %q", text)
	}
}

func TestOpen_ExchangeConflict(t *testing.T) {
	exchange := uniqueExchange()
	cfg := testConfig(t, func(c *rabbitmq.Config) { c.Exchange = exchange })
	// A fanout exchange of the same name: declaring it as a topic exchange is refused.
	if err := adminChannel(t).ExchangeDeclare(exchange, amqp.ExchangeFanout, true, false, false, false, nil); err != nil {
		t.Fatalf("declare the fanout exchange: %v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	b, err := rabbitmq.Open(ctx, cfg, discard())
	if err == nil {
		b.Close(ctx)
		t.Fatal("Open() = nil error on a fanout exchange")
	}
	if !fault.Is(err, messaging.ErrTopology) {
		t.Fatalf("Open() error = %v, want ErrTopology", err)
	}
	if want := "exchange=" + exchange; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %s", err, want)
	}
}

func TestPublish_WireFormat(t *testing.T) {
	b := open(t, nil, nil)
	ch, queue := rawQueue(t, b.exchange, "order.paid")

	err := b.Publish(t.Context(), messaging.Message{
		ID:      "id-1",
		Topic:   "order.paid",
		Body:    []byte(`{"orderID":"7"}`),
		Headers: map[string]string{"x-correlation-id": "c1"},
	})
	if err != nil {
		t.Fatalf("Publish() error = %v", err)
	}

	d, ok, err := ch.Get(queue, true)
	if err != nil || !ok {
		t.Fatalf("Get() = ok %v, error %v, want the message", ok, err)
	}
	if d.RoutingKey != "order.paid" {
		t.Errorf("RoutingKey = %q, want order.paid", d.RoutingKey)
	}
	if d.MessageId != "id-1" {
		t.Errorf("MessageId = %q, want id-1", d.MessageId)
	}
	if d.DeliveryMode != amqp.Persistent {
		t.Errorf("DeliveryMode = %d, want %d", d.DeliveryMode, amqp.Persistent)
	}
	for key, want := range map[string]string{"x-correlation-id": "c1", messaging.HeaderTopic: "order.paid"} {
		got, isString := d.Headers[key].(string)
		if !isString || got != want {
			t.Errorf("header %s = %#v, want the string %q", key, d.Headers[key], want)
		}
	}
	if string(d.Body) != `{"orderID":"7"}` {
		t.Errorf("Body = %q, want the published one", d.Body)
	}
}

func TestPublish_NoSubscriber(t *testing.T) {
	b := open(t, nil, nil)
	if err := b.Publish(t.Context(), messaging.Message{Topic: "nobody.listens"}); err != nil {
		t.Errorf("Publish() error = %v, want nil: a topic with no queue accepts and drops", err)
	}
}

func TestPublish_Concurrent(t *testing.T) {
	const n = 50
	b := open(t, nil, nil)
	ch, queue := rawQueue(t, b.exchange, "order.paid")

	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			errs <- b.Publish(t.Context(), messaging.Message{ID: fmt.Sprintf("id-%d", i), Topic: "order.paid"})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Publish() error = %v", err)
		}
	}

	var ids []string
	for {
		d, ok, err := ch.Get(queue, true)
		if err != nil {
			t.Fatalf("Get() error = %v", err)
		}
		if !ok {
			break
		}
		ids = append(ids, d.MessageId)
	}
	slices.Sort(ids)
	if got := len(slices.Compact(ids)); got != n || len(ids) != n {
		t.Errorf("the queue got %d messages, %d distinct, want %d distinct", len(ids), got, n)
	}
}

func TestPublish_RefusesBeforeSending(t *testing.T) {
	b := open(t, nil, nil)
	ch, queue := rawQueue(t, b.exchange, "order.paid")

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	err := b.Publish(ended, messaging.Message{Topic: "order.paid"})
	if !fault.Is(err, messaging.ErrCanceled) || !strings.Contains(err.Error(), "op=publish") {
		t.Errorf("Publish(canceled) error = %v, want ErrCanceled with op=publish", err)
	}
	if err := b.Publish(t.Context(), messaging.Message{Topic: "Order Paid"}); !fault.Is(err, messaging.ErrInvalidMessage) {
		t.Errorf("Publish(bad topic) error = %v, want ErrInvalidMessage", err)
	}
	if _, ok, err := ch.Get(queue, true); err != nil || ok {
		t.Errorf("Get() = ok %v, error %v, want an empty queue", ok, err)
	}
}

func TestClose_ThenPublish(t *testing.T) {
	logger, logs := jsonLogger()
	b := open(t, nil, logger)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := b.Close(ctx); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	err := b.Publish(ctx, messaging.Message{Topic: "order.paid"})
	if !fault.Is(err, messaging.ErrClosed) || !strings.Contains(err.Error(), "op=publish") {
		t.Errorf("Publish() error = %v, want ErrClosed with op=publish", err)
	}
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close() error = %v, want nil", err)
	}
	if !strings.Contains(logs.String(), `"msg":"messaging.broker.closed"`) {
		t.Errorf("logs = %q, want messaging.broker.closed", logs.String())
	}
}
