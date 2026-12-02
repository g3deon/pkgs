//go:build integration

package rabbitmq_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/messagingtest"
	"go.g3deon.com/pkgs/messaging/rabbitmq"
)

var blindErrInternal = fault.Define(39911, fault.Internal, "Blind rabbitmq internal failure")

const blindWaitLimit = 15 * time.Second

var blindHex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

func blindURL(t *testing.T) string {
	t.Helper()
	u := blindEnvURL()
	if u == "" {
		t.Skip("RABBITMQ_TEST_URL is not set")
	}
	return u
}

func blindEnvURL() string {
	return strings.TrimSpace(os.Getenv("RABBITMQ_TEST_URL"))
}

func blindRandHex() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// blindNames are a test's own exchange, queue and topic.
type blindNames struct {
	exchange, queue, topic string
}

func blindNewNames() blindNames {
	h := blindRandHex()
	return blindNames{exchange: "blind-" + h + ".events", queue: "blind" + h + ".svc", topic: "blind" + h + ".happened"}
}

func blindQueuesOf(queue string, delays []time.Duration) []string {
	out := []string{queue, queue + ".dlq"}
	for step := range delays {
		out = append(out, fmt.Sprintf("%s.retry.%d", queue, step+1))
	}
	return out
}

func blindHasPair(err error, key, value string) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	for _, form := range []string{key + "=" + value, key + "=" + strconv.Quote(value)} {
		for i := 0; ; {
			j := strings.Index(text[i:], form)
			if j < 0 {
				break
			}
			start, end := i+j, i+j+len(form)
			if (start == 0 || text[start-1] == ' ') && (end == len(text) || text[end] == ' ' || text[end] == ':') {
				return true
			}
			i = end
		}
	}
	return false
}

func blindHasKey(err error, key string) bool {
	return err != nil && strings.Contains(err.Error(), " "+key+"=")
}

func blindWantPair(t *testing.T, err error, key, value string) {
	t.Helper()
	if !blindHasPair(err, key, value) {
		t.Errorf("error %v: want the pair %s=%q", err, key, value)
	}
}

func blindWantCode(t *testing.T, err error, code fault.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("error is nil, want %v", code)
	}
	if !fault.Is(err, code) || fault.CodeOf(err) != code {
		t.Fatalf("error %v: want the outermost code %v, got %v", err, code, fault.CodeOf(err))
	}
}

func blindWaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(blindWaitLimit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func blindHold(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !cond() {
			t.Fatalf("%s did not hold", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func blindRecv[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(blindWaitLimit):
		t.Fatalf("timed out waiting for %s", what)
	}
	var zero T
	return zero
}

type blindGate struct {
	ch   chan struct{}
	once sync.Once
}

func blindNewGate(t *testing.T) *blindGate {
	g := &blindGate{ch: make(chan struct{})}
	t.Cleanup(g.open)
	return g
}

func (g *blindGate) open() { g.once.Do(func() { close(g.ch) }) }

type blindLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *blindLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *blindLogs) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *blindLogs) events(msg string) []map[string]any {
	var out []map[string]any
	for _, line := range strings.Split(l.text(), "\n") {
		var rec map[string]any
		if line == "" || json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

func (l *blindLogs) logger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(l, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// blindSecrets are the pieces of the URL no error or log line may hold.
func blindSecrets(raw string) []string {
	out := []string{raw}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return out
	}
	if pw, ok := u.User.Password(); ok {
		out = append(out, u.User.Username()+":"+pw+"@")
		if len(pw) >= 6 {
			out = append(out, pw)
		}
	}
	return out
}

func blindNoSecret(t *testing.T, where, text string, secrets []string) {
	t.Helper()
	for _, s := range secrets {
		if s != "" && strings.Contains(text, s) {
			t.Errorf("%s holds a secret of the URL (%q): %s", where, s, text)
		}
	}
}

// blindAdmin opens a plain amqp091 connection for the test's own declarations and reads.
func blindAdmin(t *testing.T) *amqp.Connection {
	t.Helper()
	conn, err := amqp.Dial(blindURL(t))
	if err != nil {
		t.Fatalf("amqp dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func blindChannel(t *testing.T, conn *amqp.Connection) *amqp.Channel {
	t.Helper()
	ch, err := conn.Channel()
	if err != nil {
		t.Fatalf("amqp channel: %v", err)
	}
	return ch
}

// blindRemove deletes queues and an exchange when the test ends; each on its own channel, since a
// failure closes the channel.
func blindRemove(t *testing.T, exchange string, queues func() []string) {
	t.Cleanup(func() {
		conn, err := amqp.Dial(blindEnvURL())
		if err != nil {
			t.Logf("cleanup dial: %v", err)
			return
		}
		defer conn.Close()
		for _, q := range queues() {
			if ch, err := conn.Channel(); err == nil {
				_, _ = ch.QueueDelete(q, false, false, false)
				_ = ch.Close()
			}
		}
		if exchange != "" {
			if ch, err := conn.Channel(); err == nil {
				_ = ch.ExchangeDelete(exchange, false, false)
				_ = ch.Close()
			}
		}
	})
}

func blindOpen(t *testing.T, names blindNames, cfg messaging.Config) (*rabbitmq.Broker, *blindLogs) {
	t.Helper()
	logs := &blindLogs{}
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: blindURL(t), Exchange: names.exchange, Config: cfg}, logs.logger())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
		defer cancel()
		_ = b.Close(ctx)
	})
	return b, logs
}

func blindFastConfig() messaging.Config {
	return messaging.Config{Concurrency: 4, HandlerTimeout: 5 * time.Second, RetryDelays: []time.Duration{100 * time.Millisecond, 200 * time.Millisecond}}
}

func blindNop(context.Context, messaging.Message) error { return nil }

func blindQueueCount(t *testing.T, conn *amqp.Connection, queue string) int {
	t.Helper()
	ch := blindChannel(t, conn)
	defer ch.Close()
	q, err := ch.QueueDeclarePassive(queue, true, false, false, false, nil)
	if err != nil {
		t.Fatalf("passive declare %s: %v", queue, err)
	}
	return q.Messages
}

// blindGetOne takes one message from queue, polling until one is there.
func blindGetOne(t *testing.T, conn *amqp.Connection, queue string) amqp.Delivery {
	t.Helper()
	ch := blindChannel(t, conn)
	defer ch.Close()
	var got amqp.Delivery
	blindWaitFor(t, "a message in "+queue, func() bool {
		d, ok, err := ch.Get(queue, true)
		if err != nil {
			t.Fatalf("get %s: %v", queue, err)
		}
		got = d
		return ok
	})
	return got
}

func blindHeaderText(h amqp.Table, key string) string {
	v, ok := h[key]
	if !ok {
		return ""
	}
	switch s := v.(type) {
	case string:
		return s
	case []byte:
		return string(s)
	default:
		return fmt.Sprint(s)
	}
}

type blindSeen struct {
	mu   sync.Mutex
	msgs []messaging.Message
	ends []time.Time
	beg  []time.Time
}

func (s *blindSeen) add(m messaging.Message, begin time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := m
	cp.Body = append([]byte(nil), m.Body...)
	cp.Headers = map[string]string{}
	for k, v := range m.Headers {
		cp.Headers[k] = v
	}
	s.msgs = append(s.msgs, cp)
	s.beg = append(s.beg, begin)
	s.ends = append(s.ends, time.Now())
}

func (s *blindSeen) all() []messaging.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]messaging.Message(nil), s.msgs...)
}

func (s *blindSeen) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.msgs)
}

// ---------------------------------------------------------------------------------------------
// Open

func TestBlindRabbitOpenConfig(t *testing.T) {
	real := blindURL(t)
	secretURL := "amqp://blinduser:s3cretPassw0rd@localhost:5672/"
	tests := []struct {
		name        string
		give        rabbitmq.Config
		wantSetting string
		wantReason  string
	}{
		{"URL empty", rabbitmq.Config{}, "URL", "empty"},
		{"URL http", rabbitmq.Config{URL: "http://blinduser:s3cretPassw0rd@localhost:5672/"}, "URL", "malformed"},
		{"URL no scheme", rabbitmq.Config{URL: "blinduser:s3cretPassw0rd@localhost"}, "URL", "malformed"},
		{"URL garbage", rabbitmq.Config{URL: "amqp://blinduser:s3cretPassw0rd@[::1"}, "URL", "malformed"},
		{"exchange reserved", rabbitmq.Config{URL: secretURL, Exchange: "amq.blind"}, "Exchange", "reserved prefix"},
		{"exchange malformed", rabbitmq.Config{URL: secretURL, Exchange: "a..b"}, "Exchange", "malformed"},
		{"exchange wildcard", rabbitmq.Config{URL: secretURL, Exchange: "events.*"}, "Exchange", "malformed"},
		{"URL before exchange", rabbitmq.Config{URL: "http://x", Exchange: "amq.blind"}, "URL", "malformed"},
		{"concurrency before URL", rabbitmq.Config{Config: messaging.Config{Concurrency: 300}}, "Concurrency", "above the maximum"},
		{"timeout before URL", rabbitmq.Config{Config: messaging.Config{HandlerTimeout: time.Hour}}, "HandlerTimeout", "above the maximum"},
		{"delays before URL", rabbitmq.Config{Config: messaging.Config{RetryDelays: []time.Duration{1500 * time.Microsecond}}}, "RetryDelays", "not whole milliseconds"},
		{"delays too many", rabbitmq.Config{URL: real, Config: messaging.Config{RetryDelays: make([]time.Duration, 11)}}, "RetryDelays", "too many"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &blindLogs{}
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			b, err := rabbitmq.Open(ctx, tt.give, logs.logger())
			if b != nil {
				_ = b.Close(ctx)
			}
			blindWantCode(t, err, messaging.ErrInvalidConfig)
			blindWantPair(t, err, "setting", tt.wantSetting)
			blindWantPair(t, err, "reason", tt.wantReason)
			secrets := []string{"s3cretPassw0rd", "blinduser"}
			blindNoSecret(t, "the error", err.Error(), secrets)
			blindNoSecret(t, "the log", logs.text(), secrets)
		})
	}
}

func TestBlindRabbitOpenNilLoggerPanics(t *testing.T) {
	names := blindNewNames()
	blindRemove(t, names.exchange, func() []string { return nil })
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	defer func() {
		if recover() == nil {
			t.Error("Open did not panic on a nil logger")
		}
	}()
	b, _ := rabbitmq.Open(ctx, rabbitmq.Config{URL: blindURL(t), Exchange: names.exchange}, nil)
	if b != nil {
		_ = b.Close(ctx)
	}
}

func TestBlindRabbitOpenRefused(t *testing.T) {
	real := blindURL(t)
	u, err := url.Parse(real)
	if err != nil {
		t.Fatal(err)
	}
	wrongUser := *u
	wrongUser.User = url.UserPassword("blindNoSuchUser", "blindWrongPassw0rd")
	noVhost := *u
	noVhost.Path = "/blindNoVhost" + blindRandHex()
	unreachable := "amqp://blindNoSuchUser:blindWrongPassw0rd@127.0.0.1:1/"
	tests := []struct {
		name      string
		giveURL   string
		wantCause string // "" when the network error is wrapped as it came
		wantHost  string
	}{
		{"wrong password", wrongUser.String(), "username or password not allowed", u.Host},
		{"no such vhost", noVhost.String(), "no access to this vhost", u.Host},
		{"unreachable", unreachable, "", "127.0.0.1:1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := &blindLogs{}
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: tt.giveURL, Exchange: "blind-" + blindRandHex() + ".events"}, logs.logger())
			if b != nil {
				_ = b.Close(ctx)
			}
			blindWantCode(t, err, messaging.ErrUnavailable)
			if tt.wantHost != "" {
				blindWantPair(t, err, "host", tt.wantHost)
			}
			if !blindHasKey(err, "vhost") {
				t.Errorf("error %q lacks the pair vhost", err)
			}
			if tt.wantCause != "" && !strings.Contains(err.Error(), tt.wantCause) {
				t.Errorf("error %q lacks the fixed reason %q", err, tt.wantCause)
			}
			secrets := []string{"blindWrongPassw0rd", "blindNoSuchUser", tt.giveURL}
			blindNoSecret(t, "the error", err.Error(), secrets)
			blindNoSecret(t, "the log", logs.text(), secrets)
		})
	}
}

func TestBlindRabbitOpenEndedContext(t *testing.T) {
	real := blindURL(t)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	tests := []struct {
		name     string
		giveCtx  context.Context
		wantCode fault.Code
	}{
		{"canceled", canceled, messaging.ErrCanceled},
		{"expired", expired, messaging.ErrTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := rabbitmq.Open(tt.giveCtx, rabbitmq.Config{URL: real, Exchange: "blind-" + blindRandHex() + ".events"}, slog.New(slog.DiscardHandler))
			if b != nil {
				_ = b.Close(context.Background())
			}
			blindWantCode(t, err, tt.wantCode)
			blindWantPair(t, err, "op", "open")
		})
	}
	t.Run("invalid config before ctx", func(t *testing.T) {
		_, err := rabbitmq.Open(canceled, rabbitmq.Config{}, slog.New(slog.DiscardHandler))
		blindWantCode(t, err, messaging.ErrInvalidConfig)
	})
}

func TestBlindRabbitOpenTopologyConflict(t *testing.T) {
	names := blindNewNames()
	blindRemove(t, names.exchange, func() []string { return nil })
	conn := blindAdmin(t)
	ch := blindChannel(t, conn)
	if err := ch.ExchangeDeclare(names.exchange, "fanout", true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	_ = ch.Close()
	logs := &blindLogs{}
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: blindURL(t), Exchange: names.exchange}, logs.logger())
	if b != nil {
		_ = b.Close(ctx)
	}
	blindWantCode(t, err, messaging.ErrTopology)
	blindWantPair(t, err, "exchange", names.exchange)
	if !strings.Contains(err.Error(), "topology conflict") {
		t.Errorf("error %q lacks the fixed reason", err)
	}
	if strings.Contains(err.Error(), "PRECONDITION_FAILED") || strings.Contains(err.Error(), "inequivalent") {
		t.Errorf("error %q holds the broker's text", err)
	}
}

func TestBlindRabbitOpenDeclaresAndLogs(t *testing.T) {
	names := blindNewNames()
	blindRemove(t, names.exchange, func() []string { return nil })
	real := blindURL(t)
	u, _ := url.Parse(real)
	b, logs := blindOpen(t, names, messaging.Config{})

	conn := blindAdmin(t)
	ch := blindChannel(t, conn)
	if err := ch.ExchangeDeclare(names.exchange, "topic", true, false, false, false, nil); err != nil {
		t.Errorf("the exchange is not a durable topic exchange: %v", err)
	}
	_ = ch.Close()

	opened := logs.events("messaging.broker.opened")
	if len(opened) != 1 {
		t.Fatalf("%d opened lines, want 1: %s", len(opened), logs.text())
	}
	if opened[0]["level"] != "INFO" || opened[0]["host"] != u.Host || opened[0]["exchange"] != names.exchange {
		t.Errorf("opened line %v, want INFO host %s exchange %s", opened[0], u.Host, names.exchange)
	}
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	if err := b.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close: %v", err)
	}
	closed := logs.events("messaging.broker.closed")
	if len(closed) != 1 {
		t.Fatalf("%d closed lines, want 1 (logged once)", len(closed))
	}
	if closed[0]["host"] != u.Host || closed[0]["exchange"] != names.exchange {
		t.Errorf("closed line %v", closed[0])
	}
	blindNoSecret(t, "the log", logs.text(), blindSecrets(real))
}

// ---------------------------------------------------------------------------------------------
// Publish

func TestBlindRabbitPublishOnTheWire(t *testing.T) {
	names := blindNewNames()
	own := "blind" + blindRandHex() + ".wire"
	blindRemove(t, names.exchange, func() []string { return []string{own} })
	b, _ := blindOpen(t, names, messaging.Config{})
	conn := blindAdmin(t)
	ch := blindChannel(t, conn)
	if _, err := ch.QueueDeclare(own, true, false, false, false, nil); err != nil {
		t.Fatal(err)
	}
	if err := ch.QueueBind(own, names.topic, names.exchange, false, nil); err != nil {
		t.Fatal(err)
	}
	_ = ch.Close()

	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	headers := map[string]string{"x-correlation-id": "c-1", "traceparent": "tp"}
	if err := b.Publish(ctx, messaging.Message{ID: "evt-wire", Topic: names.topic, Body: []byte("BODY"), Headers: headers, Attempt: 9}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	d := blindGetOne(t, conn, own)
	if d.RoutingKey != names.topic || d.Exchange != names.exchange {
		t.Errorf("routing key %q exchange %q", d.RoutingKey, d.Exchange)
	}
	if d.DeliveryMode != amqp.Persistent {
		t.Errorf("delivery mode %d, want persistent", d.DeliveryMode)
	}
	if d.MessageId != "evt-wire" || string(d.Body) != "BODY" {
		t.Errorf("MessageId %q body %q", d.MessageId, d.Body)
	}
	want := map[string]string{"x-correlation-id": "c-1", "traceparent": "tp", messaging.HeaderTopic: names.topic}
	if len(d.Headers) != len(want) {
		t.Errorf("headers %v, want %v", d.Headers, want)
	}
	for k, v := range want {
		if blindHeaderText(d.Headers, k) != v {
			t.Errorf("header %s = %v, want %q", k, d.Headers[k], v)
		}
	}

	if err := b.Publish(ctx, messaging.Message{Topic: names.topic}); err != nil {
		t.Fatal(err)
	}
	if d := blindGetOne(t, conn, own); !blindHex32.MatchString(d.MessageId) {
		t.Errorf("generated MessageId %q", d.MessageId)
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "blind" + blindRandHex() + ".unbound"}); err != nil {
		t.Errorf("Publish to an unbound topic = %v, want nil", err)
	}
}

func TestBlindRabbitPublishChecks(t *testing.T) {
	names := blindNewNames()
	blindRemove(t, names.exchange, func() []string { return nil })
	b, _ := blindOpen(t, names, messaging.Config{})
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expired, cancel2 := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel2()

	err := b.Publish(canceled, messaging.Message{Topic: "a..b"})
	blindWantCode(t, err, messaging.ErrInvalidMessage)
	blindWantPair(t, err, "field", "Topic")

	err = b.Publish(canceled, messaging.Message{Topic: names.topic})
	blindWantCode(t, err, messaging.ErrCanceled)
	blindWantPair(t, err, "op", "publish")
	err = b.Publish(expired, messaging.Message{Topic: names.topic})
	blindWantCode(t, err, messaging.ErrTimeout)
	blindWantPair(t, err, "op", "publish")

	closeCtx, cancel3 := context.WithTimeout(ctx, blindWaitLimit)
	defer cancel3()
	if err := b.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	blindWantCode(t, b.Publish(canceled, messaging.Message{Topic: names.topic}), messaging.ErrCanceled)
	err = b.Publish(ctx, messaging.Message{Topic: names.topic})
	blindWantCode(t, err, messaging.ErrClosed)
	blindWantPair(t, err, "op", "publish")
}

// ---------------------------------------------------------------------------------------------
// Subscribe and topology

func TestBlindRabbitTopology(t *testing.T) {
	names := blindNewNames()
	delays := []time.Duration{100 * time.Millisecond, 2 * time.Second, 1500 * time.Millisecond, 100 * time.Millisecond}
	queues := blindQueuesOf(names.queue, delays)
	blindRemove(t, names.exchange, func() []string { return queues })
	b, _ := blindOpen(t, names, messaging.Config{RetryDelays: delays})
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic, names.topic + "2"}, Handler: blindNop}); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	wantNames := []string{names.queue, names.queue + ".dlq", names.queue + ".retry.1", names.queue + ".retry.2", names.queue + ".retry.3", names.queue + ".retry.4"}
	if fmt.Sprint(queues) != fmt.Sprint(wantNames) {
		t.Fatalf("test bug: %v", queues)
	}
	conn := blindAdmin(t)
	tests := []struct {
		name string
		args amqp.Table
	}{
		{names.queue + ".dlq", amqp.Table{"x-queue-type": "quorum", "x-delivery-limit": int64(-1)}},
		{names.queue + ".retry.1", amqp.Table{"x-queue-type": "quorum", "x-message-ttl": int64(100), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": names.queue, "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish"}},
		{names.queue + ".retry.3", amqp.Table{"x-queue-type": "quorum", "x-message-ttl": int64(1500), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": names.queue, "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish"}},
		{names.queue + ".retry.2", amqp.Table{"x-queue-type": "quorum", "x-message-ttl": int64(2000), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": names.queue, "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish"}},
		{names.queue + ".retry.4", amqp.Table{"x-queue-type": "quorum", "x-message-ttl": int64(100), "x-dead-letter-exchange": "", "x-dead-letter-routing-key": names.queue, "x-dead-letter-strategy": "at-least-once", "x-overflow": "reject-publish"}},
		{names.queue, amqp.Table{"x-queue-type": "quorum", "x-dead-letter-exchange": "", "x-dead-letter-routing-key": names.queue + ".dlq", "x-delivery-limit": int64(20)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ch := blindChannel(t, conn)
			defer ch.Close()
			if _, err := ch.QueueDeclarePassive(tt.name, true, false, false, false, nil); err != nil {
				t.Fatalf("queue %s does not exist: %v", tt.name, err)
			}
			ch2 := blindChannel(t, conn)
			defer ch2.Close()
			// A redeclaration with the documented arguments succeeds only if they are equivalent.
			if _, err := ch2.QueueDeclare(tt.name, true, false, false, false, tt.args); err != nil {
				t.Errorf("queue %s is not declared with %v: %v", tt.name, tt.args, err)
			}
		})
	}
	t.Run("no other delay queue", func(t *testing.T) {
		for _, extra := range []string{names.queue + ".retry.0", names.queue + ".retry.5", names.queue + ".retry.100ms", names.queue + ".retry.1s", names.queue + ".retry.1.dlq"} {
			ch := blindChannel(t, conn)
			if _, err := ch.QueueDeclarePassive(extra, true, false, false, false, nil); err == nil {
				t.Errorf("unexpected queue %s", extra)
				_, _ = ch.QueueDelete(extra, false, false, false)
			}
			_ = ch.Close()
		}
	})
	t.Run("both topics are bound", func(t *testing.T) {
		// Close the broker's consumers first, so the messages stay in the queue.
		closeCtx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
		defer cancel()
		if err := b.Close(closeCtx); err != nil {
			t.Fatal(err)
		}
		ch := blindChannel(t, conn)
		defer ch.Close()
		for _, topic := range []string{names.topic, names.topic + "2"} {
			if err := ch.PublishWithContext(closeCtx, names.exchange, topic, false, false, amqp.Publishing{Body: []byte("x")}); err != nil {
				t.Fatal(err)
			}
		}
		blindWaitFor(t, "two messages in the queue", func() bool { return blindQueueCount(t, conn, names.queue) == 2 })
	})
}

func TestBlindRabbitSubscribeChecks(t *testing.T) {
	names := blindNewNames()
	var mu sync.Mutex
	var declared []string
	blindRemove(t, names.exchange, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return declared
	})
	cfg := blindFastConfig()
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	valid := func(q string) messaging.Subscription {
		mu.Lock()
		declared = append(declared, blindQueuesOf(q, cfg.RetryDelays)...)
		mu.Unlock()
		return messaging.Subscription{Queue: q, Topics: []string{names.topic}, Handler: blindNop}
	}
	if err := b.Subscribe(ctx, valid(names.queue)); err != nil {
		t.Fatal(err)
	}
	err := b.Subscribe(canceled, messaging.Subscription{Queue: names.queue + ".dlq", Topics: []string{names.topic}, Handler: blindNop})
	blindWantCode(t, err, messaging.ErrInvalidSubscription)
	blindWantPair(t, err, "reason", "reserved name")

	err = b.Subscribe(canceled, valid(names.queue))
	blindWantCode(t, err, messaging.ErrInvalidSubscription)
	blindWantPair(t, err, "field", "Queue")
	blindWantPair(t, err, "reason", "already subscribed")

	err = b.Subscribe(canceled, valid(names.queue+"2"))
	blindWantCode(t, err, messaging.ErrCanceled)
	blindWantPair(t, err, "op", "subscribe")

	if err := b.Close(ctx); err != nil {
		t.Fatal(err)
	}
	err = b.Subscribe(canceled, valid(names.queue+"3"))
	blindWantCode(t, err, messaging.ErrClosed)
	blindWantPair(t, err, "op", "subscribe")
}

func TestBlindRabbitSubscribeTopologyConflict(t *testing.T) {
	names := blindNewNames()
	cfg := blindFastConfig()
	queues := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string { return queues })
	conn := blindAdmin(t)
	ch := blindChannel(t, conn)
	if _, err := ch.QueueDeclare(names.queue, true, false, false, false, amqp.Table{"x-queue-type": "classic"}); err != nil {
		t.Fatal(err)
	}
	_ = ch.Close()
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: blindNop})
	blindWantCode(t, err, messaging.ErrTopology)
	blindWantPair(t, err, "queue", names.queue)
	if !strings.Contains(err.Error(), "topology conflict") {
		t.Errorf("error %q lacks the fixed reason", err)
	}
	if strings.Contains(err.Error(), "PRECONDITION_FAILED") || strings.Contains(err.Error(), "inequivalent") {
		t.Errorf("error %q holds the broker's text", err)
	}
}

func TestBlindRabbitDeliveryRead(t *testing.T) {
	names := blindNewNames()
	cfg := blindFastConfig()
	queues := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string { return queues })
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	var seen blindSeen
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(_ context.Context, m messaging.Message) error {
		seen.add(m, time.Now())
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	conn := blindAdmin(t)
	ch := blindChannel(t, conn)
	defer ch.Close()
	raw := []amqp.Publishing{
		{MessageId: "raw-1", Body: []byte("one"), Headers: amqp.Table{
			"keep":                 "text",
			messaging.HeaderReason: "permanent",
			"X-Messaging-Queue":    "some.queue",
			"X-Death":              "d",
			"x-first-death-queue":  "q",
			"X-Last-Death-Reason":  "r",
			"number":               int32(5),
			"flag":                 true,
		}},
		{MessageId: "raw-2", Body: []byte("two"), Headers: amqp.Table{
			messaging.HeaderTopic:   "blind.other.topic",
			messaging.HeaderAttempt: "2",
		}},
	}
	for _, p := range raw {
		if err := ch.PublishWithContext(ctx, names.exchange, names.topic, false, false, p); err != nil {
			t.Fatal(err)
		}
	}
	blindWaitFor(t, "two deliveries", func() bool { return seen.count() == 2 })
	for _, m := range seen.all() {
		switch m.ID {
		case "raw-1":
			if m.Topic != names.topic || m.Attempt != 1 || string(m.Body) != "one" {
				t.Errorf("raw-1 read as %+v", m)
			}
			if fmt.Sprint(m.Headers) != "map[keep:text]" {
				t.Errorf("raw-1 headers %v, want only keep:text", m.Headers)
			}
		case "raw-2":
			if m.Topic != "blind.other.topic" || m.Attempt != 2 || len(m.Headers) != 0 {
				t.Errorf("raw-2 read as %+v", m)
			}
		default:
			t.Errorf("unexpected delivery %+v", m)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// Deliveries, retries and dead letters

func TestBlindRabbitRoundTripAndRetry(t *testing.T) {
	names := blindNewNames()
	cfg := blindFastConfig()
	queues := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string { return queues })
	b, logs := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	var seen blindSeen
	var mu sync.Mutex
	var ends []time.Time
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(_ context.Context, m messaging.Message) error {
		seen.add(m, time.Now())
		var err error
		if m.Attempt < 3 {
			err = errors.New("not yet")
		}
		mu.Lock()
		ends = append(ends, time.Now())
		mu.Unlock()
		return err
	}}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"x-correlation-id": "HEADERSECRET"}
	if err := b.Publish(ctx, messaging.Message{ID: "evt-rt", Topic: names.topic, Body: []byte("BODYSECRET"), Headers: headers}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	blindWaitFor(t, "three attempts", func() bool { return seen.count() >= 3 })
	got := seen.all()
	seen.mu.Lock()
	begins := append([]time.Time(nil), seen.beg...)
	seen.mu.Unlock()
	mu.Lock()
	endTimes := append([]time.Time(nil), ends...)
	mu.Unlock()
	for i, m := range got[:3] {
		if m.Attempt != i+1 || m.ID != "evt-rt" || m.Topic != names.topic || string(m.Body) != "BODYSECRET" || fmt.Sprint(m.Headers) != fmt.Sprint(headers) {
			t.Errorf("call %d: %+v", i, m)
		}
		if i > 0 && len(endTimes) >= i {
			step := cfg.RetryDelays[i-1]
			if gap := begins[i].Sub(endTimes[i-1]); gap < step*8/10 {
				t.Errorf("attempt %d began %v after the failure, want at least 80%% of %v", i+1, gap, step)
			}
		}
	}
	conn := blindAdmin(t)
	closeCtx, cancel2 := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel2()
	if err := b.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if n := seen.count(); n != 3 {
		t.Errorf("%d calls, want 3", n)
	}
	for _, q := range queues {
		if n := blindQueueCount(t, conn, q); n != 0 {
			t.Errorf("%s holds %d messages, want 0", q, n)
		}
	}
	retried := logs.events("messaging.message.retried")
	if len(retried) != 2 {
		t.Fatalf("%d retried lines, want 2", len(retried))
	}
	for i, rec := range retried {
		for _, k := range []string{"queue", "topic", "messageID", "attempt", "delay", "error"} {
			if _, ok := rec[k]; !ok {
				t.Errorf("retried line lacks %s: %v", k, rec)
			}
		}
		if rec["level"] != "WARN" || rec["queue"] != names.queue || rec["topic"] != names.topic || rec["messageID"] != "evt-rt" || fmt.Sprint(rec["attempt"]) != strconv.Itoa(i+1) {
			t.Errorf("retried line %v", rec)
		}
	}
	text := logs.text()
	if strings.Contains(text, "BODYSECRET") || strings.Contains(text, "HEADERSECRET") {
		t.Errorf("a log line holds a body or a header value")
	}
	blindNoSecret(t, "the log", text, blindSecrets(blindURL(t)))
}

func TestBlindRabbitDeadLetter(t *testing.T) {
	tests := []struct {
		name        string
		giveErr     error
		wantCalls   int
		wantAttempt string
		wantReason  string
		wantError   string
	}{
		{"exhausted", fault.New(blindErrInternal, "detail", "s3cretDetail"), 3, "3", "exhausted", "39911"},
		{"permanent", messaging.Permanent(errors.New("s3cretDetail")), 1, "1", "permanent", "12"},
		{"invalid argument", fault.New(fault.InvalidArgument, "detail", "s3cretDetail"), 1, "1", "permanent", "2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			names := blindNewNames()
			cfg := blindFastConfig()
			queues := blindQueuesOf(names.queue, cfg.RetryDelays)
			blindRemove(t, names.exchange, func() []string { return queues })
			b, logs := blindOpen(t, names, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			var calls atomic.Int32
			if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(context.Context, messaging.Message) error {
				calls.Add(1)
				return tt.giveErr
			}}); err != nil {
				t.Fatal(err)
			}
			if err := b.Publish(ctx, messaging.Message{ID: "evt-dl", Topic: names.topic, Body: []byte("BODYSECRET"), Headers: map[string]string{"x-correlation-id": "HEADERSECRET"}}); err != nil {
				t.Fatal(err)
			}
			conn := blindAdmin(t)
			d := blindGetOne(t, conn, names.queue+".dlq")
			want := map[string]string{
				messaging.HeaderReason:  tt.wantReason,
				messaging.HeaderError:   tt.wantError,
				messaging.HeaderQueue:   names.queue,
				messaging.HeaderAttempt: tt.wantAttempt,
				messaging.HeaderTopic:   names.topic,
				"x-correlation-id":      "HEADERSECRET",
			}
			for k, v := range want {
				if got := blindHeaderText(d.Headers, k); got != v {
					t.Errorf("dead letter header %s = %q, want %q", k, got, v)
				}
			}
			for k, v := range d.Headers {
				if strings.Contains(fmt.Sprint(v), "s3cretDetail") {
					t.Errorf("dead letter header %s holds the error's text", k)
				}
			}
			if d.MessageId != "evt-dl" || string(d.Body) != "BODYSECRET" || d.DeliveryMode != amqp.Persistent {
				t.Errorf("dead letter MessageId %q body %q mode %d", d.MessageId, d.Body, d.DeliveryMode)
			}
			closeCtx, cancel2 := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel2()
			if err := b.Close(closeCtx); err != nil {
				t.Fatal(err)
			}
			if n := int(calls.Load()); n != tt.wantCalls {
				t.Errorf("%d calls, want %d", n, tt.wantCalls)
			}
			deadLines := logs.events("messaging.message.deadLettered")
			if len(deadLines) != 1 {
				t.Fatalf("%d deadLettered lines, want 1", len(deadLines))
			}
			rec := deadLines[0]
			if rec["level"] != "ERROR" || rec["queue"] != names.queue || rec["topic"] != names.topic || rec["messageID"] != "evt-dl" || fmt.Sprint(rec["attempt"]) != tt.wantAttempt || rec["reason"] != tt.wantReason {
				t.Errorf("deadLettered line %v", rec)
			}
			if _, ok := rec["error"]; !ok {
				t.Errorf("deadLettered line lacks error")
			}
			text := logs.text()
			if strings.Contains(text, "BODYSECRET") || strings.Contains(text, "HEADERSECRET") {
				t.Errorf("a log line holds a body or a header value")
			}
		})
	}
}

func TestBlindRabbitPanicAndTimeoutDeadLetter(t *testing.T) {
	tests := []struct {
		name        string
		giveHandler messaging.Handler
		giveTimeout time.Duration
		wantError   string
	}{
		{"panic", func(context.Context, messaging.Message) error { panic("boom") }, 5 * time.Second, "90810"},
		{"timeout", func(ctx context.Context, _ messaging.Message) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(blindWaitLimit):
				return nil
			}
		}, 150 * time.Millisecond, "90811"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			names := blindNewNames()
			cfg := blindFastConfig()
			cfg.HandlerTimeout = tt.giveTimeout
			queues := blindQueuesOf(names.queue, cfg.RetryDelays)
			blindRemove(t, names.exchange, func() []string { return queues })
			b, _ := blindOpen(t, names, cfg)
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			var good atomic.Int32
			if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(c context.Context, m messaging.Message) error {
				if m.ID == "ok" {
					good.Add(1)
					return nil
				}
				return tt.giveHandler(c, m)
			}}); err != nil {
				t.Fatal(err)
			}
			if err := b.Publish(ctx, messaging.Message{ID: "evt", Topic: names.topic}); err != nil {
				t.Fatal(err)
			}
			conn := blindAdmin(t)
			d := blindGetOne(t, conn, names.queue+".dlq")
			if blindHeaderText(d.Headers, messaging.HeaderError) != tt.wantError || blindHeaderText(d.Headers, messaging.HeaderReason) != "exhausted" || blindHeaderText(d.Headers, messaging.HeaderAttempt) != "3" {
				t.Errorf("dead letter headers %v", d.Headers)
			}
			if err := b.Publish(ctx, messaging.Message{ID: "ok", Topic: names.topic}); err != nil {
				t.Fatal(err)
			}
			blindWaitFor(t, "the queue to go on working", func() bool { return good.Load() == 1 })
		})
	}
}

func TestBlindRabbitConcurrencyCap(t *testing.T) {
	names := blindNewNames()
	cfg := messaging.Config{Concurrency: 2, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{100 * time.Millisecond}}
	queues := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string { return queues })
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	gate := blindNewGate(t)
	var running, maxRunning, handled atomic.Int32
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(context.Context, messaging.Message) error {
		n := running.Add(1)
		for {
			m := maxRunning.Load()
			if n <= m || maxRunning.CompareAndSwap(m, n) {
				break
			}
		}
		<-gate.ch
		running.Add(-1)
		handled.Add(1)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := b.Publish(ctx, messaging.Message{Topic: names.topic}); err != nil {
			t.Fatal(err)
		}
	}
	blindWaitFor(t, "2 handlers", func() bool { return running.Load() == 2 })
	blindHold(t, "at most 2 handlers", 300*time.Millisecond, func() bool { return running.Load() <= 2 })
	gate.open()
	blindWaitFor(t, "6 handled", func() bool { return handled.Load() == 6 })
	if maxRunning.Load() != 2 {
		t.Errorf("max %d running, want 2", maxRunning.Load())
	}
}

// ---------------------------------------------------------------------------------------------
// Close

// blindWaitClosing subscribes probe queues until Subscribe says ErrClosed, which proves Close began.
func blindWaitClosing(t *testing.T, b messaging.Broker, names blindNames, declared *[]string, mu *sync.Mutex) {
	t.Helper()
	n := 0
	blindWaitFor(t, "Close to begin", func() bool {
		n++
		q := fmt.Sprintf("%s.probe%d", names.queue, n)
		mu.Lock()
		*declared = append(*declared, blindQueuesOf(q, []time.Duration{100 * time.Millisecond})...)
		mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := b.Subscribe(ctx, messaging.Subscription{Queue: q, Topics: []string{names.topic + ".probe"}, Handler: blindNop})
		return fault.Is(err, messaging.ErrClosed)
	})
}

func TestBlindRabbitCloseDrains(t *testing.T) {
	names := blindNewNames()
	cfg := messaging.Config{Concurrency: 2, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{100 * time.Millisecond}}
	var mu sync.Mutex
	declared := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return declared
	})
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	gate := blindNewGate(t)
	started := make(chan struct{}, 1)
	var handlerCtxErr, followUpErr error
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(c context.Context, m messaging.Message) error {
		if m.ID != "running" {
			return nil
		}
		started <- struct{}{}
		<-gate.ch
		handlerCtxErr = c.Err()
		followUpErr = b.Publish(c, messaging.Message{Topic: names.topic + ".followed"})
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "running", Topic: names.topic}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)
	closed := make(chan error, 1)
	go func() { closed <- b.Close(context.Background()) }()
	blindWaitClosing(t, b, names, &declared, &mu)
	select {
	case err := <-closed:
		t.Fatalf("Close returned %v while a handler ran", err)
	default:
	}
	if err := b.Publish(ctx, messaging.Message{Topic: names.topic + ".other"}); err != nil {
		t.Errorf("Publish while closing = %v, want nil", err)
	}
	gate.open()
	if err := blindRecv(t, "Close", closed); err != nil {
		t.Fatalf("Close = %v, want nil", err)
	}
	if handlerCtxErr != nil {
		t.Errorf("the handler's context ended while Close waited: %v", handlerCtxErr)
	}
	if followUpErr != nil {
		t.Errorf("a handler's Publish during Close = %v, want nil", followUpErr)
	}
	conn := blindAdmin(t)
	if n := blindQueueCount(t, conn, names.queue); n != 0 {
		t.Errorf("%s holds %d messages after a drained Close, want 0 (acknowledged)", names.queue, n)
	}
	err := b.Publish(ctx, messaging.Message{Topic: names.topic})
	blindWantCode(t, err, messaging.ErrClosed)
	blindWantCode(t, b.Subscribe(ctx, messaging.Subscription{Queue: names.queue + "late", Topics: []string{names.topic}, Handler: blindNop}), messaging.ErrClosed)
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
}

func TestBlindRabbitCloseDeadline(t *testing.T) {
	names := blindNewNames()
	cfg := messaging.Config{Concurrency: 1, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{100 * time.Millisecond}}
	queues := blindQueuesOf(names.queue, cfg.RetryDelays)
	blindRemove(t, names.exchange, func() []string { return queues })
	b, _ := blindOpen(t, names, cfg)
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	started := make(chan struct{}, 1)
	handlerErr := make(chan error, 1)
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: names.queue, Topics: []string{names.topic}, Handler: func(c context.Context, _ messaging.Message) error {
		started <- struct{}{}
		select {
		case <-c.Done():
		case <-time.After(blindWaitLimit):
		}
		handlerErr <- c.Err()
		return c.Err()
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "evt-cut", Topic: names.topic}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)
	closeCtx, cancel2 := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel2()
	err := b.Close(closeCtx)
	blindWantCode(t, err, messaging.ErrShutdownTimeout)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Close error %v does not wrap context.DeadlineExceeded", err)
	}
	blindWantPair(t, err, "inFlight", "1")
	if herr := blindRecv(t, "the handler's context to end", handlerErr); herr == nil {
		t.Error("the handler's context did not end")
	}
	blindWantCode(t, b.Publish(ctx, messaging.Message{Topic: names.topic}), messaging.ErrClosed)
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	conn := blindAdmin(t)
	blindWaitFor(t, "the cut delivery back in its queue", func() bool { return blindQueueCount(t, conn, names.queue) == 1 })
	if n := blindQueueCount(t, conn, names.queue+".dlq"); n != 0 {
		t.Errorf("a shutdown dead-lettered %d messages", n)
	}
	d := blindGetOne(t, conn, names.queue)
	if d.MessageId != "evt-cut" {
		t.Errorf("requeued MessageId %q", d.MessageId)
	}
	if a := blindHeaderText(d.Headers, messaging.HeaderAttempt); a != "" && a != "1" {
		t.Errorf("a shutdown counted an attempt: %s=%s", messaging.HeaderAttempt, a)
	}
}

// ---------------------------------------------------------------------------------------------
// Conformance

// blindTracking records the queues a conformance subtest subscribes, so the harness can delete them.
type blindTracking struct {
	*rabbitmq.Broker
	mu     sync.Mutex
	queues []string
	delays []time.Duration
}

func (b *blindTracking) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	b.mu.Lock()
	b.queues = append(b.queues, blindQueuesOf(sub.Queue, b.delays)...)
	b.mu.Unlock()
	return b.Broker.Subscribe(ctx, sub)
}

func (b *blindTracking) declared() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.queues...)
}

// blindBrowse reads q.dlq without consuming: it gets without acknowledging and closes the channel,
// which gives every message back.
func blindBrowse(conn *amqp.Connection, queue string) ([]messaging.Message, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, err
	}
	defer ch.Close()
	if _, err := ch.QueueDeclarePassive(queue+".dlq", true, false, false, false, nil); err != nil {
		return nil, nil // not declared yet
	}
	var out []messaging.Message
	for {
		d, ok, err := ch.Get(queue+".dlq", false)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		m := messaging.Message{ID: d.MessageId, Body: d.Body, Headers: map[string]string{}, Topic: d.RoutingKey, Attempt: 1}
		for k, v := range d.Headers {
			s, isText := v.(string)
			if !isText {
				continue
			}
			switch k {
			case messaging.HeaderTopic:
				m.Topic = s
			case messaging.HeaderAttempt:
				if n, err := strconv.Atoi(s); err == nil {
					m.Attempt = n
				}
			default:
				m.Headers[k] = s
			}
		}
		out = append(out, m)
	}
	return out, nil
}

func TestBlindRabbitConformance(t *testing.T) {
	real := blindURL(t)
	messagingtest.RunConformance(t, func(t *testing.T, cfg messaging.Config) messagingtest.Harness {
		names := blindNewNames()
		resolved, err := cfg.Resolve()
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		tracked := &blindTracking{delays: resolved.RetryDelays}
		blindRemove(t, names.exchange, tracked.declared)
		admin, err := amqp.Dial(real)
		if err != nil {
			t.Fatalf("amqp dial: %v", err)
		}
		t.Cleanup(func() { _ = admin.Close() })
		ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
		defer cancel()
		b, err := rabbitmq.Open(ctx, rabbitmq.Config{URL: real, Exchange: names.exchange, Config: cfg}, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		tracked.Broker = b
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			if err := b.Close(ctx); err != nil {
				t.Errorf("cleanup Close = %v, want nil", err)
			}
		})
		return messagingtest.Harness{
			Broker: tracked,
			DeadLetters: func(_ context.Context, queue string) ([]messaging.Message, error) {
				return blindBrowse(admin, queue)
			},
		}
	})
}
