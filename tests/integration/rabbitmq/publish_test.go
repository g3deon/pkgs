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
	if !strings.Contains(err.Error(), "topology conflict") {
		t.Errorf("error = %q, want the fixed reason \"topology conflict\"", err)
	}
	for _, text := range []string{"PRECONDITION_FAILED", "inequivalent", "received the value", "vhost"} {
		if strings.Contains(err.Error(), text) || strings.Contains(logLine(err), text) {
			t.Errorf("error or log line holds the broker's text %q: %q", text, err)
		}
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

// A vhost the user may not open: RabbitMQ's refusal names the user, which an error must not carry.
func TestOpen_WrongVhost(t *testing.T) {
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("RABBITMQ_TEST_URL is not a URL: %v", err)
	}
	user := u.User.Username()
	u.Path, u.RawPath = "/no-such-vhost", ""
	logger, logs := jsonLogger()
	cfg := testConfig(t, func(c *rabbitmq.Config) { c.URL = u.String() })

	ctx, cancel := context.WithTimeout(t.Context(), callTimeout)
	defer cancel()
	b, err := rabbitmq.Open(ctx, cfg, logger)
	if err == nil {
		b.Close(ctx)
		t.Fatal("Open() = nil error with a vhost the user cannot open")
	}
	if !fault.Is(err, messaging.ErrUnavailable) {
		t.Fatalf("Open() error = %v, want ErrUnavailable", err)
	}
	if want := "vhost=no-such-vhost"; !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want the pair %s", err, want)
	}
	t.Logf("error = %q", err)
	for what, text := range map[string]string{"error": err.Error(), "log line": logLine(err), "logs": logs.String()} {
		if strings.Contains(text, user) {
			t.Errorf("the %s names the user %q: %q", what, user, text)
		}
		if strings.Contains(text, "NOT_ALLOWED") {
			t.Errorf("the %s carries the broker's text: %q", what, text)
		}
	}
}

// A queue that refuses what is published to it: the broker nacks, and Publish says so.
func TestPublish_Nacked(t *testing.T) {
	b := open(t, nil, nil)
	ch := adminChannel(t)
	queue := fmt.Sprintf("pkgs-test-%d-nack", exchangeCount.Add(1))
	// A queue that holds no message and rejects what it is sent, instead of dropping the oldest.
	if _, err := ch.QueueDeclare(queue, false, false, true, false, amqp.Table{"x-max-length": int32(0), "x-overflow": "reject-publish"}); err != nil {
		t.Fatalf("declare the full queue: %v", err)
	}
	if err := ch.QueueBind(queue, "order.paid", b.exchange, false, nil); err != nil {
		t.Fatalf("bind the full queue: %v", err)
	}

	err := b.Publish(t.Context(), messaging.Message{ID: "id-1", Topic: "order.paid"})
	if !fault.Is(err, messaging.ErrPublish) {
		t.Fatalf("Publish() error = %v, want ErrPublish", err)
	}
	for _, want := range []string{"topic=order.paid", "reason=nacked"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want the pair %s", err, want)
		}
	}
}

// A broker that completes the handshake and then goes silent: ctx must still end Open, since the
// exchange declaration waits for an answer that never comes.
func TestOpen_BrokerStallsAfterHandshake(t *testing.T) {
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("RABBITMQ_TEST_URL is not a URL: %v", err)
	}
	u.Host = newStallingProxy(t, u.Host).Addr()
	cfg := testConfig(t, func(c *rabbitmq.Config) { c.URL = u.String() })

	cases := []struct {
		name string
		ctx  func() (context.Context, context.CancelFunc)
		code fault.Code
	}{
		{"deadline", func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(t.Context(), 300*time.Millisecond)
		}, messaging.ErrTimeout},
		{"cancel", func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(300*time.Millisecond, cancel)
			return ctx, cancel
		}, messaging.ErrCanceled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := c.ctx()
			defer cancel()
			start := time.Now()
			b, err := rabbitmq.Open(ctx, cfg, discard())
			if err == nil {
				b.Close(ctx)
				t.Fatal("Open() = nil error on a broker that went silent")
			}
			if !fault.Is(err, c.code) || !strings.Contains(err.Error(), "op=open") {
				t.Errorf("Open() error = %v, want code %d with op=open", err, c.code.Number())
			}
			if elapsed := time.Since(start); elapsed > 5*time.Second {
				t.Errorf("Open() took %v, want it to return soon after ctx ended", elapsed)
			}
		})
	}
}
