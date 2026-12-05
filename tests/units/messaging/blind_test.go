package messaging_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
	"go.g3deon.com/pkgs/messaging/memory"
	"go.g3deon.com/pkgs/messaging/messagingtest"
)

// Codes of the test's own, module 399.
var (
	blindErrInternal = fault.Define(39901, fault.Internal, "Blind internal failure")
	blindErrInvalid  = fault.Define(39902, fault.InvalidArgument, "Blind invalid input")
	blindErrOuter    = fault.Define(39903, fault.Internal, "Blind outer failure")
)

const blindWaitLimit = 10 * time.Second

var blindHex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)

// blindHasPair reports whether err's text holds the pair key=value, as fault writes it.
func blindHasPair(err error, key, value string) bool {
	if err == nil {
		return false
	}
	text := err.Error()
	for _, form := range []string{key + "=" + value, key + "=" + fmt.Sprintf("%q", value)} {
		for i := 0; ; {
			j := strings.Index(text[i:], form)
			if j < 0 {
				break
			}
			end := i + j + len(form)
			start := i + j
			if (start == 0 || text[start-1] == ' ') && (end == len(text) || text[end] == ' ' || text[end] == ':') {
				return true
			}
			i = end
		}
	}
	return false
}

func blindHasKey(err error, key string) bool {
	return err != nil && (strings.Contains(err.Error(), " "+key+"="))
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
		time.Sleep(5 * time.Millisecond)
	}
}

// blindHold checks for d that cond stays true: a poll, used only after the broker has decided.
func blindHold(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if !cond() {
			t.Fatalf("%s did not hold", what)
		}
		time.Sleep(2 * time.Millisecond)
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

// blindGate is a channel closed once, at the latest when the test ends.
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

// blindLogs is a JSON log sink safe for concurrent writes.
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
		if line == "" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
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

func blindNewMemory(t *testing.T, cfg messaging.Config) (*memory.Broker, *blindLogs) {
	t.Helper()
	logs := &blindLogs{}
	b, err := memory.New(cfg, logs.logger())
	if err != nil {
		t.Fatalf("memory.New: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
		defer cancel()
		_ = b.Close(ctx)
	})
	return b, logs
}

func blindWait(t *testing.T, b *memory.Broker) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
	defer cancel()
	if err := b.Wait(ctx); err != nil {
		t.Fatalf("Wait: %v", err)
	}
}

func blindFastConfig() messaging.Config {
	return messaging.Config{Concurrency: 4, HandlerTimeout: 2 * time.Second, RetryDelays: []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}}
}

func blindNop(context.Context, messaging.Message) error { return nil }

// ---------------------------------------------------------------------------------------------
// messaging: codes, constants, names

func TestBlindCodes(t *testing.T) {
	tests := []struct {
		name       string
		give       fault.Code
		wantNumber int
		wantKind   fault.Code
	}{
		{"ErrInvalidConfig", messaging.ErrInvalidConfig, 90801, fault.InvalidArgument},
		{"ErrInvalidMessage", messaging.ErrInvalidMessage, 90802, fault.InvalidArgument},
		{"ErrInvalidSubscription", messaging.ErrInvalidSubscription, 90803, fault.InvalidArgument},
		{"ErrClosed", messaging.ErrClosed, 90804, fault.FailedPrecondition},
		{"ErrCanceled", messaging.ErrCanceled, 90805, fault.Canceled},
		{"ErrTimeout", messaging.ErrTimeout, 90806, fault.DeadlineExceeded},
		{"ErrUnavailable", messaging.ErrUnavailable, 90807, fault.Unavailable},
		{"ErrPublish", messaging.ErrPublish, 90808, fault.Internal},
		{"ErrTopology", messaging.ErrTopology, 90809, fault.Internal},
		{"ErrPanic", messaging.ErrPanic, 90810, fault.Internal},
		{"ErrHandlerTimeout", messaging.ErrHandlerTimeout, 90811, fault.DeadlineExceeded},
		{"ErrDecode", messaging.ErrDecode, 90812, fault.InvalidArgument},
		{"ErrShutdownTimeout", messaging.ErrShutdownTimeout, 90813, fault.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
		})
	}
}

func TestBlindHeaderNames(t *testing.T) {
	tests := []struct{ give, want string }{
		{messaging.HeaderTopic, "x-messaging-topic"},
		{messaging.HeaderAttempt, "x-messaging-attempt"},
		{messaging.HeaderReason, "x-messaging-reason"},
		{messaging.HeaderError, "x-messaging-error"},
		{messaging.HeaderQueue, "x-messaging-queue"},
	}
	for _, tt := range tests {
		if tt.give != tt.want {
			t.Errorf("header %q, want %q", tt.give, tt.want)
		}
	}
}

func TestBlindActionString(t *testing.T) {
	tests := []struct {
		give      messaging.Action
		wantInt   int
		wantWords string
	}{
		{messaging.Ack, 1, "ack"},
		{messaging.Retry, 2, "retry"},
		{messaging.DeadLetter, 3, "deadLetter"},
		{messaging.Requeue, 4, "requeue"},
	}
	for _, tt := range tests {
		if int(tt.give) != tt.wantInt {
			t.Errorf("%v = %d, want %d", tt.give, int(tt.give), tt.wantInt)
		}
		if got := tt.give.String(); got != tt.wantWords {
			t.Errorf("String() = %q, want %q", got, tt.wantWords)
		}
	}
}

func TestBlindValidName(t *testing.T) {
	tests := []struct {
		give string
		want bool
	}{
		{"order.paid", true},
		{"user.emailUpdated", true},
		{"a", true},
		{"A-Z_09.x-y_z", true},
		{strings.Repeat("a", 200), true},
		{strings.Repeat("a.", 99) + "ab", true}, // 200 bytes
		{"", false},
		{"a..b", false},
		{".a", false},
		{"a.", false},
		{"a b", false},
		{"order.*", false},
		{"order.#", false},
		{"*", false},
		{strings.Repeat("a", 201), false},
		{"órder.paid", false},
		{"order/paid", false},
		{"order:paid", false},
	}
	for _, tt := range tests {
		if got := messaging.ValidName(tt.give); got != tt.want {
			t.Errorf("ValidName(%q) = %v, want %v", tt.give, got, tt.want)
		}
	}
}

// ---------------------------------------------------------------------------------------------
// messaging: PrepareMessage

func TestBlindPrepareMessageRefusals(t *testing.T) {
	valid := func() messaging.Message {
		return messaging.Message{ID: "evt-1", Topic: "order.paid", Body: []byte("{}")}
	}
	with := func(f func(*messaging.Message)) messaging.Message {
		m := valid()
		f(&m)
		return m
	}
	tests := []struct {
		name       string
		give       messaging.Message
		wantField  string
		wantReason string
	}{
		{"topic empty", with(func(m *messaging.Message) { m.Topic = "" }), "Topic", "empty"},
		{"topic too long", with(func(m *messaging.Message) { m.Topic = strings.Repeat("a", 201) }), "Topic", "too long"},
		{"topic star", with(func(m *messaging.Message) { m.Topic = "order.*" }), "Topic", "wildcard"},
		{"topic hash", with(func(m *messaging.Message) { m.Topic = "order.#" }), "Topic", "wildcard"},
		{"topic double dot", with(func(m *messaging.Message) { m.Topic = "a..b" }), "Topic", "malformed"},
		{"topic space", with(func(m *messaging.Message) { m.Topic = "a b" }), "Topic", "malformed"},
		{"topic trailing dot", with(func(m *messaging.Message) { m.Topic = "a." }), "Topic", "malformed"},
		{"topic long wildcard is too long first", with(func(m *messaging.Message) { m.Topic = strings.Repeat("a", 200) + "*" }), "Topic", "too long"},
		{"ID too long", with(func(m *messaging.Message) { m.ID = strings.Repeat("x", 256) }), "ID", "too long"},
		{"ID with space", with(func(m *messaging.Message) { m.ID = "a b" }), "ID", "not printable ASCII"},
		{"ID with tab", with(func(m *messaging.Message) { m.ID = "a\tb" }), "ID", "not printable ASCII"},
		{"ID with DEL", with(func(m *messaging.Message) { m.ID = "a\x7f" }), "ID", "not printable ASCII"},
		{"ID non ASCII", with(func(m *messaging.Message) { m.ID = "é" }), "ID", "not printable ASCII"},
		{"body too large", with(func(m *messaging.Message) { m.Body = make([]byte, 1048577) }), "Body", "too large"},
		{"header empty key", with(func(m *messaging.Message) { m.Headers = map[string]string{"": "v"} }), "Headers", "empty"},
		{"header x-messaging-", with(func(m *messaging.Message) { m.Headers = map[string]string{"x-messaging-foo": "v"} }), "Headers", "reserved prefix"},
		{"header X-Messaging- upper", with(func(m *messaging.Message) { m.Headers = map[string]string{"X-Messaging-Topic": "v"} }), "Headers", "reserved prefix"},
		{"header x-messaging-attempt", with(func(m *messaging.Message) { m.Headers = map[string]string{messaging.HeaderAttempt: "3"} }), "Headers", "reserved prefix"},
		{"header x-death", with(func(m *messaging.Message) { m.Headers = map[string]string{"x-death": "v"} }), "Headers", "reserved prefix"},
		{"header X-DEATH", with(func(m *messaging.Message) { m.Headers = map[string]string{"X-DEATH": "v"} }), "Headers", "reserved prefix"},
		{"header x-first-death-", with(func(m *messaging.Message) { m.Headers = map[string]string{"x-first-death-queue": "v"} }), "Headers", "reserved prefix"},
		{"header X-Last-Death-", with(func(m *messaging.Message) { m.Headers = map[string]string{"X-Last-Death-Reason": "v"} }), "Headers", "reserved prefix"},
		{"header key too long", with(func(m *messaging.Message) { m.Headers = map[string]string{strings.Repeat("k", 256): "v"} }), "Headers", "too long"},
		{"reserved before too long", with(func(m *messaging.Message) {
			m.Headers = map[string]string{"x-messaging-" + strings.Repeat("k", 250): "v"}
		}), "Headers", "reserved prefix"},
		{"headers too large", with(func(m *messaging.Message) { m.Headers = map[string]string{"k": strings.Repeat("v", 65536)} }), "Headers", "too large"},
		{"headers too large across keys", with(func(m *messaging.Message) {
			m.Headers = map[string]string{"a": strings.Repeat("v", 40000), "b": strings.Repeat("v", 30000)}
		}), "Headers", "too large"},
		{"topic before ID", with(func(m *messaging.Message) { m.Topic = ""; m.ID = "a b" }), "Topic", "empty"},
		{"ID before body", with(func(m *messaging.Message) { m.ID = "a b"; m.Body = make([]byte, 1048577) }), "ID", "not printable ASCII"},
		{"body before headers", with(func(m *messaging.Message) {
			m.Body = make([]byte, 1048577)
			m.Headers = map[string]string{"": "v"}
		}), "Body", "too large"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := messaging.PrepareMessage(tt.give)
			blindWantCode(t, err, messaging.ErrInvalidMessage)
			blindWantPair(t, err, "field", tt.wantField)
			blindWantPair(t, err, "reason", tt.wantReason)
		})
	}
}

func TestBlindPrepareMessageNeverQuotesTheValue(t *testing.T) {
	tests := []struct {
		name   string
		give   messaging.Message
		secret string
	}{
		{"topic", messaging.Message{Topic: "s3cretTopicValue.*"}, "s3cretTopicValue"},
		{"id", messaging.Message{Topic: "a.b", ID: "s3cretIDvalue with space"}, "s3cretIDvalue"},
		{"header key", messaging.Message{Topic: "a.b", Headers: map[string]string{"x-messaging-s3cretKey": "v"}}, "s3cretKey"},
		{"header value", messaging.Message{Topic: "a.b", Headers: map[string]string{"k": "s3cretValue" + strings.Repeat("v", 65536)}}, "s3cretValue"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := messaging.PrepareMessage(tt.give)
			if err == nil {
				t.Fatal("want a refusal")
			}
			if strings.Contains(err.Error(), tt.secret) {
				t.Errorf("error %q quotes the refused value", err)
			}
		})
	}
}

func TestBlindPrepareMessageAccepts(t *testing.T) {
	tests := []struct {
		name string
		give messaging.Message
	}{
		{"ID of 255 bytes", messaging.Message{Topic: "a.b", ID: strings.Repeat("~", 255)}},
		{"ID of every printable", messaging.Message{Topic: "a.b", ID: "!\"#$%&'()*+,-./09:;<=>?@AZ[\\]^_`az{|}~"}},
		{"body of 1 MiB", messaging.Message{Topic: "a.b", Body: make([]byte, 1048576)}},
		{"header key of 255", messaging.Message{Topic: "a.b", Headers: map[string]string{strings.Repeat("k", 255): "v"}}},
		{"headers of 65536", messaging.Message{Topic: "a.b", Headers: map[string]string{"k": strings.Repeat("v", 65535)}}},
		{"x-messagingfoo is not the prefix", messaging.Message{Topic: "a.b", Headers: map[string]string{"x-messagingfoo": "v"}}},
		{"x-deaths is not x-death", messaging.Message{Topic: "a.b", Headers: map[string]string{"x-deaths": "v"}}},
		{"topic of 200", messaging.Message{Topic: strings.Repeat("a", 200)}},
		{"empty body", messaging.Message{Topic: "a.b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := messaging.PrepareMessage(tt.give); err != nil {
				t.Fatalf("PrepareMessage: %v", err)
			}
		})
	}
}

func TestBlindPrepareMessageIDAndAttempt(t *testing.T) {
	got1, err := messaging.PrepareMessage(messaging.Message{Topic: "order.paid", Attempt: 7})
	if err != nil {
		t.Fatal(err)
	}
	got2, err := messaging.PrepareMessage(messaging.Message{Topic: "order.paid"})
	if err != nil {
		t.Fatal(err)
	}
	if !blindHex32.MatchString(got1.ID) || !blindHex32.MatchString(got2.ID) {
		t.Errorf("generated IDs %q, %q: want 32 lowercase hex characters", got1.ID, got2.ID)
	}
	if got1.ID == got2.ID {
		t.Errorf("two generated IDs are equal: %q", got1.ID)
	}
	if got1.Attempt != 0 {
		t.Errorf("Attempt = %d, want 0", got1.Attempt)
	}
	kept, err := messaging.PrepareMessage(messaging.Message{ID: "evt-9", Topic: "order.paid", Attempt: -4})
	if err != nil {
		t.Fatal(err)
	}
	if kept.ID != "evt-9" || kept.Attempt != 0 {
		t.Errorf("got ID %q Attempt %d, want evt-9 and 0", kept.ID, kept.Attempt)
	}
}

// ---------------------------------------------------------------------------------------------
// messaging: Config

func TestBlindConfigResolveDefaults(t *testing.T) {
	tests := []struct {
		name string
		give messaging.Config
	}{
		{"zero", messaging.Config{}},
		{"empty list", messaging.Config{RetryDelays: []time.Duration{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.give.Resolve()
			if err != nil {
				t.Fatal(err)
			}
			if got.Concurrency != 8 {
				t.Errorf("Concurrency = %d, want 8", got.Concurrency)
			}
			if got.HandlerTimeout != 30*time.Second {
				t.Errorf("HandlerTimeout = %v, want 30s", got.HandlerTimeout)
			}
			want := []time.Duration{time.Second, 10 * time.Second, time.Minute, 10 * time.Minute}
			if fmt.Sprint(got.RetryDelays) != fmt.Sprint(want) {
				t.Errorf("RetryDelays = %v, want %v", got.RetryDelays, want)
			}
		})
	}
}

func TestBlindConfigResolveKeepsSetFields(t *testing.T) {
	give := messaging.Config{Concurrency: 3, HandlerTimeout: time.Second, RetryDelays: []time.Duration{5 * time.Millisecond}}
	got, err := give.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if got.Concurrency != 3 || got.HandlerTimeout != time.Second || len(got.RetryDelays) != 1 || got.RetryDelays[0] != 5*time.Millisecond {
		t.Fatalf("Resolve changed set fields: %+v", got)
	}
	got.RetryDelays[0] = time.Hour
	if give.RetryDelays[0] != 5*time.Millisecond {
		t.Errorf("the result shares RetryDelays with the input")
	}
	give.RetryDelays[0] = 7 * time.Millisecond
	got2, _ := give.Resolve()
	give.RetryDelays[0] = 9 * time.Millisecond
	if got2.RetryDelays[0] != 7*time.Millisecond {
		t.Errorf("the result shares RetryDelays with the input (input edit seen)")
	}
}

func TestBlindConfigResolveBounds(t *testing.T) {
	ten := make([]time.Duration, 10)
	for i := range ten {
		ten[i] = time.Millisecond
	}
	tests := []struct {
		name        string
		give        messaging.Config
		wantSetting string // "" means accepted
		wantReason  string
	}{
		{"concurrency 1", messaging.Config{Concurrency: 1}, "", ""},
		{"concurrency 256", messaging.Config{Concurrency: 256}, "", ""},
		{"concurrency 257", messaging.Config{Concurrency: 257}, "Concurrency", "above the maximum"},
		{"concurrency -1", messaging.Config{Concurrency: -1}, "Concurrency", "below the minimum"},
		{"timeout 1ms", messaging.Config{HandlerTimeout: time.Millisecond}, "", ""},
		{"timeout 15m", messaging.Config{HandlerTimeout: 15 * time.Minute}, "", ""},
		{"timeout below 1ms", messaging.Config{HandlerTimeout: 999 * time.Microsecond}, "HandlerTimeout", "below the minimum"},
		{"timeout negative", messaging.Config{HandlerTimeout: -time.Second}, "HandlerTimeout", "below the minimum"},
		{"timeout above 15m", messaging.Config{HandlerTimeout: 15*time.Minute + time.Millisecond}, "HandlerTimeout", "above the maximum"},
		{"ten delays", messaging.Config{RetryDelays: ten}, "", ""},
		{"delay 24h", messaging.Config{RetryDelays: []time.Duration{24 * time.Hour}}, "", ""},
		{"eleven delays", messaging.Config{RetryDelays: append(append([]time.Duration{}, ten...), time.Millisecond)}, "RetryDelays", "too many"},
		{"delay below 1ms", messaging.Config{RetryDelays: []time.Duration{time.Second, 500 * time.Microsecond}}, "RetryDelays", "below the minimum"},
		{"delay negative", messaging.Config{RetryDelays: []time.Duration{-time.Second}}, "RetryDelays", "below the minimum"},
		{"delay above 24h", messaging.Config{RetryDelays: []time.Duration{24*time.Hour + time.Millisecond}}, "RetryDelays", "above the maximum"},
		{"delay not whole ms", messaging.Config{RetryDelays: []time.Duration{1500 * time.Microsecond}}, "RetryDelays", "not whole milliseconds"},
		{"above before not whole", messaging.Config{RetryDelays: []time.Duration{24*time.Hour + 500*time.Microsecond}}, "RetryDelays", "above the maximum"},
		{"too many before each delay", messaging.Config{RetryDelays: append(append([]time.Duration{}, ten...), 500*time.Microsecond)}, "RetryDelays", "too many"},
		{"concurrency first", messaging.Config{Concurrency: -1, HandlerTimeout: -1, RetryDelays: []time.Duration{-1}}, "Concurrency", "below the minimum"},
		{"timeout before delays", messaging.Config{HandlerTimeout: time.Hour, RetryDelays: []time.Duration{-1}}, "HandlerTimeout", "above the maximum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.give.Resolve()
			if tt.wantSetting == "" {
				if err != nil {
					t.Fatalf("Resolve: %v", err)
				}
				return
			}
			blindWantCode(t, err, messaging.ErrInvalidConfig)
			blindWantPair(t, err, "setting", tt.wantSetting)
			blindWantPair(t, err, "reason", tt.wantReason)
		})
	}
}

func TestBlindConfigResolveNeverQuotesTheValue(t *testing.T) {
	tests := []struct {
		name   string
		give   messaging.Config
		secret string
	}{
		{"concurrency", messaging.Config{Concurrency: 987654321}, "987654321"},
		{"timeout", messaging.Config{HandlerTimeout: 987654321 * time.Second}, "987654321"},
		{"delay", messaging.Config{RetryDelays: []time.Duration{1234567 * time.Microsecond}}, "1.234567"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.give.Resolve()
			if err == nil {
				t.Fatal("want a refusal")
			}
			if strings.Contains(err.Error(), tt.secret) {
				t.Errorf("error %q quotes the value", err)
			}
		})
	}
}

// ---------------------------------------------------------------------------------------------
// messaging: Subscription.Validate

func TestBlindSubscriptionValidate(t *testing.T) {
	topics := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("t%d.happened", i)
		}
		return out
	}
	tests := []struct {
		name       string
		give       messaging.Subscription
		wantField  string // "" means valid
		wantReason string
	}{
		{"valid", messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"payment.captured"}, Handler: blindNop}, "", ""},
		{"64 topics", messaging.Subscription{Queue: "orders.markPaid", Topics: topics(64), Handler: blindNop}, "", ""},
		{"65 with a repeat", messaging.Subscription{Queue: "orders.markPaid", Topics: append(topics(64), "t0.happened"), Handler: blindNop}, "", ""},
		{"dlq not last", messaging.Subscription{Queue: "dlq.orders", Topics: []string{"a.b"}, Handler: blindNop}, "", ""},
		{"retrying is not retry", messaging.Subscription{Queue: "orders.retrying", Topics: []string{"a.b"}, Handler: blindNop}, "", ""},
		{"nil handler first", messaging.Subscription{Queue: "", Topics: nil}, "Handler", "missing"},
		{"queue empty", messaging.Subscription{Queue: "", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "empty"},
		{"queue too long", messaging.Subscription{Queue: strings.Repeat("q", 201), Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "too long"},
		{"queue malformed", messaging.Subscription{Queue: "a..b", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "malformed"},
		{"queue wildcard", messaging.Subscription{Queue: "orders.*", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "malformed"},
		{"queue hash", messaging.Subscription{Queue: "orders.#", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "malformed"},
		{"queue ends in dlq", messaging.Subscription{Queue: "orders.dlq", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "reserved name"},
		{"queue is dlq", messaging.Subscription{Queue: "dlq", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "reserved name"},
		{"queue has retry", messaging.Subscription{Queue: "orders.retry.1s", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "reserved name"},
		{"queue ends in retry", messaging.Subscription{Queue: "orders.retry", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "reserved name"},
		{"queue starts with retry", messaging.Subscription{Queue: "retry.orders", Topics: []string{"a.b"}, Handler: blindNop}, "Queue", "reserved name"},
		{"queue before topics", messaging.Subscription{Queue: "", Handler: blindNop}, "Queue", "empty"},
		{"no topics", messaging.Subscription{Queue: "orders.x", Handler: blindNop}, "Topics", "missing"},
		{"empty topic list", messaging.Subscription{Queue: "orders.x", Topics: []string{}, Handler: blindNop}, "Topics", "missing"},
		{"topic empty", messaging.Subscription{Queue: "orders.x", Topics: []string{"a.b", ""}, Handler: blindNop}, "Topics", "empty"},
		{"topic too long", messaging.Subscription{Queue: "orders.x", Topics: []string{strings.Repeat("t", 201)}, Handler: blindNop}, "Topics", "too long"},
		{"topic malformed", messaging.Subscription{Queue: "orders.x", Topics: []string{"a..b"}, Handler: blindNop}, "Topics", "malformed"},
		{"topic wildcard", messaging.Subscription{Queue: "orders.x", Topics: []string{"order.*"}, Handler: blindNop}, "Topics", "malformed"},
		{"65 topics", messaging.Subscription{Queue: "orders.x", Topics: topics(65), Handler: blindNop}, "Topics", "too many"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.give.Validate()
			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			blindWantCode(t, err, messaging.ErrInvalidSubscription)
			blindWantPair(t, err, "field", tt.wantField)
			blindWantPair(t, err, "reason", tt.wantReason)
		})
	}
}

func TestBlindSubscriptionValidateNeverQuotesTheValue(t *testing.T) {
	err := messaging.Subscription{Queue: "s3cretQueue.dlq", Topics: []string{"a.b"}, Handler: blindNop}.Validate()
	if err == nil || strings.Contains(err.Error(), "s3cretQueue") {
		t.Errorf("error %v: want a refusal that does not quote the queue", err)
	}
	err = messaging.Subscription{Queue: "a.b", Topics: []string{"s3cretTopic.*"}, Handler: blindNop}.Validate()
	if err == nil || strings.Contains(err.Error(), "s3cretTopic") {
		t.Errorf("error %v: want a refusal that does not quote the topic", err)
	}
}

// ---------------------------------------------------------------------------------------------
// messaging: Permanent

func TestBlindPermanent(t *testing.T) {
	if messaging.Permanent(nil) != nil {
		t.Error("Permanent(nil) is not nil")
	}
	plain := errors.New("plain")
	if p := messaging.Permanent(plain); !errors.Is(p, plain) {
		t.Error("errors.Is does not see through Permanent")
	}
	f := fault.New(blindErrInternal, "k", "v")
	p := messaging.Permanent(f)
	if !fault.Is(p, blindErrInternal) {
		t.Error("fault.Is does not see through Permanent")
	}
	if fault.CodeOf(p) != blindErrInternal {
		t.Errorf("CodeOf = %v, want %v", fault.CodeOf(p), blindErrInternal)
	}
}

// ---------------------------------------------------------------------------------------------
// messaging: Process

func blindResolved(t *testing.T, c messaging.Config) messaging.Config {
	t.Helper()
	r, err := c.Resolve()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func blindDelivery(attempt int) messaging.Message {
	return messaging.Message{
		ID:      "evt-1",
		Topic:   "order.paid",
		Body:    []byte(`{"orderID":"7"}`),
		Headers: map[string]string{"x-correlation-id": "c-1"},
		Attempt: attempt,
	}
}

func blindSub(h messaging.Handler) messaging.Subscription {
	return messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"order.paid"}, Handler: h}
}

func blindFails(err error) messaging.Handler {
	return func(context.Context, messaging.Message) error { return err }
}

func TestBlindProcessDecisions(t *testing.T) {
	plain := errors.New("plain failure")
	tests := []struct {
		name        string
		giveErr     error
		giveAttempt int
		wantAction  messaging.Action
		wantDelay   time.Duration
		wantAttempt int    // the Outcome message's
		wantReason  string // dead letters only
		wantError   string // dead letters only
	}{
		{"nil acks", nil, 1, messaging.Ack, 0, 0, "", ""},
		{"plain on 1 retries after 1s", plain, 1, messaging.Retry, time.Second, 2, "", ""},
		{"plain on 2 retries after 10s", plain, 2, messaging.Retry, 10 * time.Second, 3, "", ""},
		{"plain on 3 retries after 1m", plain, 3, messaging.Retry, time.Minute, 4, "", ""},
		{"plain on 4 retries after 10m", plain, 4, messaging.Retry, 10 * time.Minute, 5, "", ""},
		{"plain on 5 is exhausted", plain, 5, messaging.DeadLetter, 0, 5, "exhausted", "12"},
		{"attempt 0 is 1", plain, 0, messaging.Retry, time.Second, 2, "", ""},
		{"attempt -3 is 1", plain, -3, messaging.Retry, time.Second, 2, "", ""},
		{"fault on last attempt", fault.New(blindErrInternal), 5, messaging.DeadLetter, 0, 5, "exhausted", "39901"},
		{"permanent plain", messaging.Permanent(plain), 1, messaging.DeadLetter, 0, 1, "permanent", "12"},
		{"permanent fault", messaging.Permanent(fault.New(blindErrInternal)), 2, messaging.DeadLetter, 0, 2, "permanent", "39901"},
		{"invalid argument kind", fault.New(fault.InvalidArgument), 1, messaging.DeadLetter, 0, 1, "permanent", "2"},
		{"invalid argument code", fault.New(blindErrInvalid), 3, messaging.DeadLetter, 0, 3, "permanent", "39902"},
		{"wrapped permanent keeps outer number", fault.Wrap(messaging.Permanent(plain), blindErrOuter), 1, messaging.DeadLetter, 0, 1, "permanent", "39903"},
		{"invalid argument wrapped in retryable", fault.Wrap(fault.New(blindErrInvalid), blindErrOuter), 1, messaging.Retry, time.Second, 2, "", ""},
		{"not found retried", fault.New(fault.NotFound), 1, messaging.Retry, time.Second, 2, "", ""},
		{"failed precondition retried", fault.New(fault.FailedPrecondition), 1, messaging.Retry, time.Second, 2, "", ""},
		{"already exists retried", fault.New(fault.AlreadyExists), 1, messaging.Retry, time.Second, 2, "", ""},
		{"decode is permanent", messaging.Permanent(fault.New(messaging.ErrDecode)), 1, messaging.DeadLetter, 0, 1, "permanent", "90812"},
	}
	cfg := blindResolved(t, messaging.Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			delivery := blindDelivery(tt.giveAttempt)
			out := messaging.Process(context.Background(), cfg, blindSub(blindFails(tt.giveErr)), delivery)
			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v (err %v)", out.Action, tt.wantAction, out.Err)
			}
			switch tt.wantAction {
			case messaging.Ack:
				if out.Err != nil {
					t.Errorf("Err = %v, want nil on Ack", out.Err)
				}
			case messaging.Retry:
				if out.Delay != tt.wantDelay {
					t.Errorf("Delay = %v, want %v", out.Delay, tt.wantDelay)
				}
				if out.Message.Attempt != tt.wantAttempt {
					t.Errorf("Attempt = %d, want %d", out.Message.Attempt, tt.wantAttempt)
				}
				for _, h := range []string{messaging.HeaderReason, messaging.HeaderError, messaging.HeaderQueue} {
					if _, ok := out.Message.Headers[h]; ok {
						t.Errorf("a retry carries %s", h)
					}
				}
				if out.Message.Headers["x-correlation-id"] != "c-1" || out.Message.ID != "evt-1" || out.Message.Topic != "order.paid" || string(out.Message.Body) != string(delivery.Body) {
					t.Errorf("a retry lost the delivery: %+v", out.Message)
				}
				if !errors.Is(out.Err, tt.giveErr) {
					t.Errorf("Err %v does not hold the handler's error", out.Err)
				}
			case messaging.DeadLetter:
				if out.Message.Attempt != tt.wantAttempt {
					t.Errorf("Attempt = %d, want %d", out.Message.Attempt, tt.wantAttempt)
				}
				h := out.Message.Headers
				if h[messaging.HeaderReason] != tt.wantReason {
					t.Errorf("HeaderReason = %q, want %q", h[messaging.HeaderReason], tt.wantReason)
				}
				if h[messaging.HeaderError] != tt.wantError {
					t.Errorf("HeaderError = %q, want %q", h[messaging.HeaderError], tt.wantError)
				}
				if h[messaging.HeaderQueue] != "orders.markPaid" {
					t.Errorf("HeaderQueue = %q, want orders.markPaid", h[messaging.HeaderQueue])
				}
				if h["x-correlation-id"] != "c-1" || out.Message.ID != "evt-1" || out.Message.Topic != "order.paid" || string(out.Message.Body) != string(delivery.Body) {
					t.Errorf("a dead letter lost the delivery: %+v", out.Message)
				}
				if !errors.Is(out.Err, tt.giveErr) {
					t.Errorf("Err %v does not hold the handler's error", out.Err)
				}
			}
		})
	}
}

func TestBlindProcessRequeueWhenSubscriberContextDone(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	tests := []struct {
		name       string
		giveErr    error
		wantAction messaging.Action
	}{
		{"nil still acks", nil, messaging.Ack},
		{"plain requeues", errors.New("x"), messaging.Requeue},
		{"permanent requeues", messaging.Permanent(errors.New("x")), messaging.Requeue},
		{"invalid argument requeues", fault.New(fault.InvalidArgument), messaging.Requeue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			out := messaging.Process(ctx, cfg, blindSub(blindFails(tt.giveErr)), blindDelivery(5))
			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v", out.Action, tt.wantAction)
			}
		})
	}

	t.Run("cancel during the handler", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		started := make(chan struct{})
		done := make(chan messaging.Outcome, 1)
		go func() {
			done <- messaging.Process(ctx, cfg, blindSub(func(hctx context.Context, _ messaging.Message) error {
				close(started)
				select {
				case <-hctx.Done():
					return hctx.Err()
				case <-time.After(blindWaitLimit):
					return errors.New("handler context never ended")
				}
			}), blindDelivery(1))
		}()
		blindRecv(t, "the handler to start", started)
		cancel()
		out := blindRecv(t, "Process to return", done)
		if out.Action != messaging.Requeue {
			t.Fatalf("Action = %v, want requeue (err %v)", out.Action, out.Err)
		}
	})
}

func TestBlindProcessPanic(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	panics := func(context.Context, messaging.Message) error { panic("boom") }
	out := messaging.Process(context.Background(), cfg, blindSub(panics), blindDelivery(1))
	if out.Action != messaging.Retry {
		t.Fatalf("Action = %v, want retry", out.Action)
	}
	blindWantCode(t, out.Err, messaging.ErrPanic)
	if !blindHasKey(out.Err, "panic") || !blindHasKey(out.Err, "stack") {
		t.Errorf("Err %q lacks the pairs panic and stack", out.Err)
	}
	last := messaging.Process(context.Background(), cfg, blindSub(panics), blindDelivery(5))
	if last.Action != messaging.DeadLetter || last.Message.Headers[messaging.HeaderError] != "90810" || last.Message.Headers[messaging.HeaderReason] != "exhausted" {
		t.Fatalf("last attempt: %v %v", last.Action, last.Message.Headers)
	}
	for k, v := range last.Message.Headers {
		if strings.Contains(v, "boom") || strings.Contains(v, "goroutine") {
			t.Errorf("header %s holds the panic's text: %q", k, v)
		}
	}
}

func TestBlindProcessHandlerTimeout(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{HandlerTimeout: 30 * time.Millisecond})
	waitsOut := func(result func(ctx context.Context) error) messaging.Handler {
		return func(ctx context.Context, _ messaging.Message) error {
			select {
			case <-ctx.Done():
			case <-time.After(blindWaitLimit):
				return errors.New("no deadline")
			}
			return result(ctx)
		}
	}
	t.Run("its own error is wrapped", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(ctx context.Context) error { return ctx.Err() })), blindDelivery(1))
		if out.Action != messaging.Retry {
			t.Fatalf("Action = %v, want retry", out.Action)
		}
		blindWantCode(t, out.Err, messaging.ErrHandlerTimeout)
		if !errors.Is(out.Err, context.DeadlineExceeded) {
			t.Errorf("Err %v does not wrap the handler's error", out.Err)
		}
		if !blindHasKey(out.Err, "timeout") {
			t.Errorf("Err %q lacks the pair timeout", out.Err)
		}
	})
	t.Run("last attempt dead-letters 90811", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(ctx context.Context) error { return errors.New("late") })), blindDelivery(5))
		if out.Action != messaging.DeadLetter || out.Message.Headers[messaging.HeaderError] != "90811" || out.Message.Headers[messaging.HeaderReason] != "exhausted" {
			t.Fatalf("got %v %v, want deadLetter exhausted 90811", out.Action, out.Message.Headers)
		}
	})
	t.Run("late permanent keeps its code", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(context.Context) error {
			return messaging.Permanent(fault.New(blindErrInternal))
		})), blindDelivery(1))
		if out.Action != messaging.DeadLetter || out.Message.Headers[messaging.HeaderReason] != "permanent" || out.Message.Headers[messaging.HeaderError] != "39901" {
			t.Fatalf("got %v %v, want deadLetter permanent 39901", out.Action, out.Message.Headers)
		}
	})
	t.Run("late invalid argument keeps its code", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(context.Context) error {
			return fault.New(blindErrInvalid)
		})), blindDelivery(1))
		if out.Action != messaging.DeadLetter || out.Message.Headers[messaging.HeaderReason] != "permanent" || out.Message.Headers[messaging.HeaderError] != "39902" {
			t.Fatalf("got %v %v, want deadLetter permanent 39902", out.Action, out.Message.Headers)
		}
	})
	t.Run("late panic reports ErrPanic", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(context.Context) error { panic("late boom") })), blindDelivery(1))
		if out.Action != messaging.Retry {
			t.Fatalf("Action = %v, want retry", out.Action)
		}
		blindWantCode(t, out.Err, messaging.ErrPanic)
	})
	t.Run("late nil acks", func(t *testing.T) {
		out := messaging.Process(context.Background(), cfg, blindSub(waitsOut(func(context.Context) error { return nil })), blindDelivery(1))
		if out.Action != messaging.Ack {
			t.Fatalf("Action = %v, want ack", out.Action)
		}
	})
	t.Run("the deadline is HandlerTimeout", func(t *testing.T) {
		cfg := blindResolved(t, messaging.Config{HandlerTimeout: 5 * time.Second})
		var left time.Duration
		var had bool
		messaging.Process(context.Background(), cfg, blindSub(func(ctx context.Context, _ messaging.Message) error {
			var d time.Time
			d, had = ctx.Deadline()
			left = time.Until(d)
			return nil
		}), blindDelivery(1))
		if !had || left > 5*time.Second || left < 4*time.Second {
			t.Errorf("handler deadline in %v (set %v), want about 5s", left, had)
		}
	})
	t.Run("Process waits for a handler that ignores its context", func(t *testing.T) {
		gate := blindNewGate(t)
		sawDone := make(chan struct{})
		done := make(chan messaging.Outcome, 1)
		go func() {
			done <- messaging.Process(context.Background(), cfg, blindSub(func(ctx context.Context, _ messaging.Message) error {
				<-ctx.Done()
				close(sawDone)
				<-gate.ch
				return errors.New("late")
			}), blindDelivery(1))
		}()
		blindRecv(t, "the handler's deadline", sawDone)
		select {
		case <-done:
			t.Fatal("Process returned before its handler did")
		default:
		}
		gate.open()
		out := blindRecv(t, "Process", done)
		blindWantCode(t, out.Err, messaging.ErrHandlerTimeout)
	})
}

func TestBlindProcessCopies(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	tests := []struct {
		name        string
		giveErr     error
		giveAttempt int
		wantAction  messaging.Action
	}{
		{"retry", errors.New("x"), 1, messaging.Retry},
		{"dead letter", messaging.Permanent(errors.New("x")), 1, messaging.DeadLetter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			delivery := blindDelivery(tt.giveAttempt)
			body := delivery.Body
			var seenBody []byte
			out := messaging.Process(context.Background(), cfg, blindSub(func(_ context.Context, m messaging.Message) error {
				seenBody = m.Body
				m.Headers["x-correlation-id"] = "edited"
				m.Headers["added"] = "yes"
				return tt.giveErr
			}), delivery)
			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v", out.Action, tt.wantAction)
			}
			if delivery.Headers["x-correlation-id"] != "c-1" || len(delivery.Headers) != 1 {
				t.Errorf("the handler's edits reached the delivery: %v", delivery.Headers)
			}
			if out.Message.Headers["x-correlation-id"] != "c-1" {
				t.Errorf("the handler's edits reached the Outcome: %v", out.Message.Headers)
			}
			if _, ok := out.Message.Headers["added"]; ok {
				t.Errorf("the handler's added header reached the Outcome")
			}
			if unsafe.SliceData(seenBody) != unsafe.SliceData(body) {
				t.Errorf("the handler's Body is a copy, the doc says it is shared")
			}
			out.Message.Headers["x-correlation-id"] = "changed"
			if delivery.Headers["x-correlation-id"] != "c-1" {
				t.Errorf("the Outcome shares Headers with the delivery")
			}
			if len(out.Message.Body) > 0 {
				if unsafe.SliceData(out.Message.Body) == unsafe.SliceData(body) {
					t.Errorf("the Outcome shares Body with the delivery")
				}
				out.Message.Body[0] = 'X'
				if body[0] == 'X' {
					t.Errorf("editing the Outcome's Body changed the delivery's")
				}
			}
		})
	}
}

func TestBlindProcessRetryDropsDeadLetterHeaders(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	delivery := blindDelivery(1)
	delivery.Headers[messaging.HeaderReason] = "permanent"
	delivery.Headers[messaging.HeaderError] = "12"
	delivery.Headers[messaging.HeaderQueue] = "other.queue"
	out := messaging.Process(context.Background(), cfg, blindSub(blindFails(errors.New("x"))), delivery)
	if out.Action != messaging.Retry {
		t.Fatalf("Action = %v", out.Action)
	}
	for _, h := range []string{messaging.HeaderReason, messaging.HeaderError, messaging.HeaderQueue} {
		if _, ok := out.Message.Headers[h]; ok {
			t.Errorf("the retry kept %s", h)
		}
	}
	dl := messaging.Process(context.Background(), cfg, blindSub(blindFails(messaging.Permanent(errors.New("x")))), delivery)
	if dl.Message.Headers[messaging.HeaderQueue] != "orders.markPaid" {
		t.Errorf("the dead letter's HeaderQueue = %q, want this queue", dl.Message.Headers[messaging.HeaderQueue])
	}
}

func TestBlindProcessDeadLetterHoldsNoErrorContext(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	err := messaging.Permanent(fault.New(blindErrInternal, "card", "s3cretCard", "user", "s3cretUser"))
	out := messaging.Process(context.Background(), cfg, blindSub(blindFails(err)), blindDelivery(1))
	if out.Action != messaging.DeadLetter {
		t.Fatalf("Action = %v", out.Action)
	}
	for k, v := range out.Message.Headers {
		if strings.Contains(v, "s3cret") || strings.Contains(v, "Blind internal") {
			t.Errorf("header %s holds the error's context: %q", k, v)
		}
	}
	if !blindHasPair(out.Err, "card", "s3cretCard") {
		t.Errorf("Outcome.Err %v lost the pairs meant for the log", out.Err)
	}
}

func TestBlindProcessPanicsWithoutHandler(t *testing.T) {
	cfg := blindResolved(t, messaging.Config{})
	defer func() {
		if recover() == nil {
			t.Error("Process did not panic on a subscription without a handler")
		}
	}()
	messaging.Process(context.Background(), cfg, messaging.Subscription{Queue: "a.b", Topics: []string{"a.b"}}, blindDelivery(1))
}

// ---------------------------------------------------------------------------------------------
// messaging: JSON

type blindPayment struct {
	OrderID string
	Amount  int
	Inner   struct{ Count int }
	Items   []struct{ Qty int }
	Tags    map[string]struct{ N int }
}

func TestBlindJSONDecodes(t *testing.T) {
	var got blindPayment
	var gotMsg messaging.Message
	h := messaging.JSON(func(_ context.Context, m messaging.Message, v blindPayment) error {
		got, gotMsg = v, m
		return nil
	})
	msg := messaging.Message{ID: "e", Topic: "payment.captured", Body: []byte(`{"OrderID":"7","Amount":3,"Unknown":true}`), Attempt: 1}
	if err := h(context.Background(), msg); err != nil {
		t.Fatalf("handler: %v", err)
	}
	if got.OrderID != "7" || got.Amount != 3 || gotMsg.ID != "e" {
		t.Errorf("decoded %+v from %+v", got, gotMsg)
	}
	inner := errors.New("inner failure")
	h2 := messaging.JSON(func(context.Context, messaging.Message, blindPayment) error { return inner })
	if err := h2(context.Background(), msg); !errors.Is(err, inner) {
		t.Errorf("handler error %v not returned", err)
	}
}

func TestBlindJSONRefusals(t *testing.T) {
	tests := []struct {
		name       string
		giveBody   string
		wantReason string
		wantField  string // json v1; "" means no field pair (json v2 never names one)
		secret     string
	}{
		{"syntax", `{"OrderID": s3cretPayload`, "Malformed JSON", "", "s3cretPayload"},
		{"truncated", `{"OrderID":"s3cretPayload`, "Malformed JSON", "", "s3cretPayload"},
		{"empty", ``, "Malformed JSON", "", ""},
		{"wrong top field", `{"OrderID":12345678}`, "Wrong type", "OrderID", "12345678"},
		{"wrong nested field", `{"Inner":{"Count":"s3cretPayload"}}`, "Wrong type", "Inner.Count", "s3cretPayload"},
		{"wrong in slice", `{"Items":[{"Qty":"s3cretPayload"}]}`, "Wrong type", "Items.Qty", "s3cretPayload"},
		{"body itself", `"s3cretPayload"`, "Wrong type", "", "s3cretPayload"},
		{"body is an array", `[1,2]`, "Wrong type", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			h := messaging.JSON(func(context.Context, messaging.Message, blindPayment) error { called = true; return nil })
			err := h(context.Background(), messaging.Message{ID: "e", Topic: "payment.captured", Body: []byte(tt.giveBody), Attempt: 1})
			if called {
				t.Fatal("the handler ran on a body that does not decode")
			}
			blindWantCode(t, err, messaging.ErrDecode)
			blindWantPair(t, err, "topic", "payment.captured")
			blindWantPair(t, err, "reason", tt.wantReason)
			if !strings.Contains(err.Error(), "blindPayment") {
				t.Errorf("error %q does not name the type", err)
			}
			// json v2: the decoder's Field is not a reliable path; no field is named (lead engineer, 2026-12-05).
			if tt.wantField != "" && !jsonV2 {
				blindWantPair(t, err, "field", tt.wantField)
			} else if blindHasKey(err, "field") {
				t.Errorf("error %q has a field pair", err)
			}
			if tt.secret != "" && strings.Contains(err.Error(), tt.secret) {
				t.Errorf("error %q quotes the payload", err)
			}
			var syn *json.SyntaxError
			var typ *json.UnmarshalTypeError
			if errors.As(err, &syn) || errors.As(err, &typ) {
				t.Errorf("error wraps the decoder's own error")
			}
			cfg := blindResolved(t, messaging.Config{})
			out := messaging.Process(context.Background(), cfg, blindSub(h), messaging.Message{ID: "e", Topic: "payment.captured", Body: []byte(tt.giveBody), Attempt: 1})
			if out.Action != messaging.DeadLetter || out.Message.Headers[messaging.HeaderReason] != "permanent" || out.Message.Headers[messaging.HeaderError] != "90812" {
				t.Errorf("Process: %v %v, want deadLetter permanent 90812", out.Action, out.Message.Headers)
			}
		})
	}
}

func TestBlindJSONFieldNeverHoldsMapKey(t *testing.T) {
	h := messaging.JSON(func(context.Context, messaging.Message, blindPayment) error { return nil })
	err := h(context.Background(), messaging.Message{Topic: "a.b", Body: []byte(`{"Tags":{"s3cretKey":{"N":"x"}}}`), Attempt: 1})
	blindWantCode(t, err, messaging.ErrDecode)
	blindWantPair(t, err, "reason", "Wrong type")
	if strings.Contains(err.Error(), "s3cretKey") {
		t.Errorf("error %q holds a map key", err)
	}
}

// ---------------------------------------------------------------------------------------------
// memory

func TestBlindMemoryNew(t *testing.T) {
	_, err := memory.New(messaging.Config{Concurrency: 1000}, slog.New(slog.DiscardHandler))
	blindWantCode(t, err, messaging.ErrInvalidConfig)
	blindWantPair(t, err, "setting", "Concurrency")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("New did not panic on a nil logger")
			}
		}()
		_, _ = memory.New(messaging.Config{}, nil)
	}()
}

type blindSeen struct {
	mu   sync.Mutex
	msgs []messaging.Message
}

func (s *blindSeen) add(m messaging.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := m
	cp.Body = append([]byte(nil), m.Body...)
	cp.Headers = map[string]string{}
	for k, v := range m.Headers {
		cp.Headers[k] = v
	}
	s.msgs = append(s.msgs, cp)
}

func (s *blindSeen) all() []messaging.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]messaging.Message(nil), s.msgs...)
}

func (s *blindSeen) recorder(result error) messaging.Handler {
	return func(_ context.Context, m messaging.Message) error {
		s.add(m)
		return result
	}
}

func TestBlindMemoryRoundTrip(t *testing.T) {
	b, logs := blindNewMemory(t, blindFastConfig())
	ctx := context.Background()
	var seen blindSeen
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "orders.markPaid", Topics: []string{"payment.captured", "payment.captured"}, Handler: seen.recorder(nil)}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"x-correlation-id": "c-1", "traceparent": "tp"}
	if err := b.Publish(ctx, messaging.Message{ID: "evt-1", Topic: "payment.captured", Body: []byte("BODY"), Headers: headers, Attempt: 7}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "payment.captured"}); err != nil {
		t.Fatal(err)
	}
	blindWait(t, b)
	got := seen.all()
	if len(got) != 2 {
		t.Fatalf("handled %d messages, want 2 (a topic listed twice counts once)", len(got))
	}
	var first, second messaging.Message
	for _, m := range got {
		if m.ID == "evt-1" {
			first = m
		} else {
			second = m
		}
	}
	if first.Topic != "payment.captured" || string(first.Body) != "BODY" || first.Attempt != 1 {
		t.Errorf("delivery %+v", first)
	}
	if fmt.Sprint(first.Headers) != fmt.Sprint(headers) {
		t.Errorf("Headers = %v, want exactly %v", first.Headers, headers)
	}
	if !blindHex32.MatchString(second.ID) || second.Attempt != 1 {
		t.Errorf("generated ID %q attempt %d", second.ID, second.Attempt)
	}
	for _, m := range got {
		for k := range m.Headers {
			if strings.HasPrefix(strings.ToLower(k), "x-messaging-") {
				t.Errorf("a handler saw %s", k)
			}
		}
	}
	if strings.Contains(logs.text(), "evt-1") {
		t.Errorf("a success logged: %s", logs.text())
	}
}

func TestBlindMemoryRouting(t *testing.T) {
	b, _ := blindNewMemory(t, blindFastConfig())
	ctx := context.Background()
	var a, c, d blindSeen
	subs := []messaging.Subscription{
		{Queue: "svcA.on", Topics: []string{"order.paid"}, Handler: a.recorder(nil)},
		{Queue: "svcB.on", Topics: []string{"order.paid", "order.shipped"}, Handler: c.recorder(nil)},
		{Queue: "svcC.on", Topics: []string{"order.shipped"}, Handler: d.recorder(nil)},
	}
	for _, s := range subs {
		if err := b.Subscribe(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for _, topic := range []string{"order.paid", "order.shipped", "nobody.listens"} {
		if err := b.Publish(ctx, messaging.Message{Topic: topic}); err != nil {
			t.Fatalf("Publish %s: %v", topic, err)
		}
	}
	blindWait(t, b)
	tests := []struct {
		name       string
		give       *blindSeen
		wantTopics string
	}{
		{"A", &a, "[order.paid]"},
		{"B", &c, "[order.paid order.shipped]"},
		{"C", &d, "[order.shipped]"},
	}
	for _, tt := range tests {
		var topics []string
		for _, m := range tt.give.all() {
			topics = append(topics, m.Topic)
		}
		if len(topics) == 2 && topics[0] > topics[1] {
			topics[0], topics[1] = topics[1], topics[0]
		}
		if fmt.Sprint(topics) != tt.wantTopics {
			t.Errorf("queue %s got %v, want %s", tt.name, topics, tt.wantTopics)
		}
	}
}

func TestBlindMemoryManyMessagesOnce(t *testing.T) {
	b, _ := blindNewMemory(t, blindFastConfig())
	ctx := context.Background()
	var mu sync.Mutex
	counts := map[string]int{}
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.many", Topics: []string{"x.happened"}, Handler: func(_ context.Context, m messaging.Message) error {
		mu.Lock()
		counts[m.ID]++
		mu.Unlock()
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if err := b.Publish(ctx, messaging.Message{ID: fmt.Sprintf("m%d", i), Topic: "x.happened"}); err != nil {
			t.Fatal(err)
		}
	}
	blindWait(t, b)
	mu.Lock()
	defer mu.Unlock()
	if len(counts) != 200 {
		t.Fatalf("handled %d distinct messages, want 200", len(counts))
	}
	for id, n := range counts {
		if n != 1 {
			t.Errorf("%s handled %d times", id, n)
		}
	}
}

func TestBlindMemoryPublishCopies(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 1, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	gate := blindNewGate(t)
	started := make(chan struct{}, 1)
	var seen blindSeen
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.copies", Topics: []string{"x.happened"}, Handler: func(c context.Context, m messaging.Message) error {
		if m.ID == "first" {
			started <- struct{}{}
			<-gate.ch
		}
		seen.add(m)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "first", Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the first handler", started)
	body := []byte("original")
	headers := map[string]string{"k": "original"}
	if err := b.Publish(ctx, messaging.Message{ID: "second", Topic: "x.happened", Body: body, Headers: headers}); err != nil {
		t.Fatal(err)
	}
	copy(body, "CHANGED!")
	headers["k"] = "changed"
	headers["new"] = "x"
	gate.open()
	blindWait(t, b)
	for _, m := range seen.all() {
		if m.ID == "second" {
			if string(m.Body) != "original" || fmt.Sprint(m.Headers) != "map[k:original]" {
				t.Errorf("the delivery saw the publisher's later edits: %q %v", m.Body, m.Headers)
			}
			return
		}
	}
	t.Fatal("second message not handled")
}

func TestBlindMemoryRetryThenDeadLetter(t *testing.T) {
	delays := []time.Duration{30 * time.Millisecond, 60 * time.Millisecond}
	b, logs := blindNewMemory(t, messaging.Config{Concurrency: 2, HandlerTimeout: 2 * time.Second, RetryDelays: delays})
	ctx := context.Background()
	type call struct {
		attempt    int
		id         string
		headers    string
		start, end time.Time
	}
	var mu sync.Mutex
	var calls []call
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.fails", Topics: []string{"x.happened"}, Handler: func(_ context.Context, m messaging.Message) error {
		start := time.Now()
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call{attempt: m.Attempt, id: m.ID, headers: fmt.Sprint(m.Headers), start: start, end: time.Now()})
		return fault.New(blindErrInternal, "detail", "s3cretDetail")
	}}); err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"x-correlation-id": "HEADERSECRET"}
	if err := b.Publish(ctx, messaging.Message{ID: "evt-r", Topic: "x.happened", Body: []byte("BODYSECRET"), Headers: headers}); err != nil {
		t.Fatal(err)
	}
	blindWait(t, b)
	mu.Lock()
	got := append([]call(nil), calls...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("%d calls, want 3", len(got))
	}
	for i, c := range got {
		if c.attempt != i+1 || c.id != "evt-r" || c.headers != fmt.Sprint(headers) {
			t.Errorf("call %d: attempt %d id %q headers %s", i, c.attempt, c.id, c.headers)
		}
		if i > 0 {
			if gap := c.start.Sub(got[i-1].end); gap < delays[i-1] {
				t.Errorf("attempt %d began %v after attempt %d returned, want at least %v", c.attempt, gap, i, delays[i-1])
			}
		}
	}
	dead := b.DeadLetters("svc.fails")
	if len(dead) != 1 {
		t.Fatalf("%d dead letters, want 1", len(dead))
	}
	dl := dead[0]
	if dl.Attempt != 3 || dl.ID != "evt-r" || dl.Topic != "x.happened" || string(dl.Body) != "BODYSECRET" {
		t.Errorf("dead letter %+v", dl)
	}
	wantHeaders := map[string]string{
		"x-correlation-id":     "HEADERSECRET",
		messaging.HeaderReason: "exhausted",
		messaging.HeaderError:  "39901",
		messaging.HeaderQueue:  "svc.fails",
	}
	for k, v := range wantHeaders {
		if dl.Headers[k] != v {
			t.Errorf("dead letter header %s = %q, want %q", k, dl.Headers[k], v)
		}
	}
	for k, v := range dl.Headers {
		if strings.Contains(v, "s3cretDetail") {
			t.Errorf("dead letter header %s holds the error's pairs", k)
		}
	}

	retried := logs.events("messaging.message.retried")
	if len(retried) != 2 {
		t.Fatalf("%d retried lines, want 2: %s", len(retried), logs.text())
	}
	for i, rec := range retried {
		if rec["level"] != "WARN" {
			t.Errorf("retried level %v, want WARN", rec["level"])
		}
		for _, k := range []string{"queue", "topic", "messageID", "attempt", "delay", "error"} {
			if _, ok := rec[k]; !ok {
				t.Errorf("retried line lacks %s: %v", k, rec)
			}
		}
		if rec["queue"] != "svc.fails" || rec["topic"] != "x.happened" || rec["messageID"] != "evt-r" || fmt.Sprint(rec["attempt"]) != fmt.Sprint(i+1) {
			t.Errorf("retried line %v", rec)
		}
	}
	deadLines := logs.events("messaging.message.deadLettered")
	if len(deadLines) != 1 {
		t.Fatalf("%d deadLettered lines, want 1", len(deadLines))
	}
	rec := deadLines[0]
	if rec["level"] != "ERROR" || rec["queue"] != "svc.fails" || rec["topic"] != "x.happened" || rec["messageID"] != "evt-r" || fmt.Sprint(rec["attempt"]) != "3" || rec["reason"] != "exhausted" {
		t.Errorf("deadLettered line %v", rec)
	}
	if _, ok := rec["error"]; !ok {
		t.Errorf("deadLettered line lacks error")
	}
	if text := logs.text(); strings.Contains(text, "BODYSECRET") || strings.Contains(text, "HEADERSECRET") {
		t.Errorf("a log line holds a body or a header value: %s", text)
	}
}

func TestBlindMemoryRetryThenSuccessStaysInItsQueue(t *testing.T) {
	b, _ := blindNewMemory(t, blindFastConfig())
	ctx := context.Background()
	var failing, other blindSeen
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svcA.fails", Topics: []string{"x.happened"}, Handler: func(c context.Context, m messaging.Message) error {
		failing.add(m)
		if m.Attempt < 3 {
			return errors.New("not yet")
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svcB.works", Topics: []string{"x.happened"}, Handler: other.recorder(nil)}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "evt", Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindWait(t, b)
	if n := len(failing.all()); n != 3 {
		t.Errorf("failing queue ran %d times, want 3", n)
	}
	if n := len(other.all()); n != 1 {
		t.Errorf("the other queue ran %d times, want 1: a retry was fanned out", n)
	}
	if n := len(b.DeadLetters("svcA.fails")); n != 0 {
		t.Errorf("%d dead letters, want 0", n)
	}
}

func TestBlindMemoryDeadLetterCases(t *testing.T) {
	tests := []struct {
		name        string
		giveHandler messaging.Handler
		giveTimeout time.Duration
		wantCalls   int
		wantAttempt int
		wantReason  string
		wantError   string
	}{
		{"permanent plain", blindFails(messaging.Permanent(errors.New("x"))), 0, 1, 1, "permanent", "12"},
		{"invalid argument", blindFails(fault.New(fault.InvalidArgument)), 0, 1, 1, "permanent", "2"},
		{"plain exhausted", blindFails(errors.New("x")), 0, 3, 3, "exhausted", "12"},
		{"panic", func(context.Context, messaging.Message) error { panic("boom") }, 0, 3, 3, "exhausted", "90810"},
		{"timeout", func(ctx context.Context, _ messaging.Message) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(blindWaitLimit):
				return nil
			}
		}, 50 * time.Millisecond, 3, 3, "exhausted", "90811"},
		{"json decode", messaging.JSON(func(context.Context, messaging.Message, blindPayment) error { return nil }), 0, 1, 1, "permanent", "90812"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := blindFastConfig()
			if tt.giveTimeout > 0 {
				cfg.HandlerTimeout = tt.giveTimeout
			}
			b, _ := blindNewMemory(t, cfg)
			ctx := context.Background()
			var calls atomic.Int32
			if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.dl", Topics: []string{"x.happened"}, Handler: func(c context.Context, m messaging.Message) error {
				if m.ID == "ok" {
					return nil
				}
				calls.Add(1)
				return tt.giveHandler(c, m)
			}}); err != nil {
				t.Fatal(err)
			}
			if err := b.Publish(ctx, messaging.Message{ID: "evt", Topic: "x.happened", Body: []byte("{bad"), Headers: map[string]string{"h": "v"}}); err != nil {
				t.Fatal(err)
			}
			blindWait(t, b)
			if int(calls.Load()) != tt.wantCalls {
				t.Errorf("%d calls, want %d", calls.Load(), tt.wantCalls)
			}
			dead := b.DeadLetters("svc.dl")
			if len(dead) != 1 {
				t.Fatalf("%d dead letters, want 1", len(dead))
			}
			dl := dead[0]
			if dl.Attempt != tt.wantAttempt || dl.Headers[messaging.HeaderReason] != tt.wantReason || dl.Headers[messaging.HeaderError] != tt.wantError || dl.Headers[messaging.HeaderQueue] != "svc.dl" || dl.Headers["h"] != "v" || string(dl.Body) != "{bad" {
				t.Errorf("dead letter attempt %d headers %v body %q", dl.Attempt, dl.Headers, dl.Body)
			}
			// The queue goes on working.
			if err := b.Publish(ctx, messaging.Message{ID: "ok", Topic: "x.happened"}); err != nil {
				t.Fatal(err)
			}
			blindWait(t, b)
			if n := len(b.DeadLetters("svc.dl")); n != 1 {
				t.Errorf("%d dead letters after a good message, want 1", n)
			}
		})
	}
}

func TestBlindMemoryDeadLettersAreCopies(t *testing.T) {
	b, _ := blindNewMemory(t, blindFastConfig())
	ctx := context.Background()
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.dl", Topics: []string{"x.happened"}, Handler: blindFails(messaging.Permanent(errors.New("x")))}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "evt", Topic: "x.happened", Body: []byte("body")}); err != nil {
		t.Fatal(err)
	}
	blindWait(t, b)
	first := b.DeadLetters("svc.dl")
	if len(first) != 1 {
		t.Fatalf("%d dead letters", len(first))
	}
	first[0].Body[0] = 'X'
	first[0].Headers[messaging.HeaderReason] = "edited"
	first[0].ID = "edited"
	again := b.DeadLetters("svc.dl")
	if string(again[0].Body) != "body" || again[0].Headers[messaging.HeaderReason] != "permanent" || again[0].ID != "evt" {
		t.Errorf("editing a dead letter changed the broker's: %+v", again[0])
	}
	if n := len(b.DeadLetters("nobody.here")); n != 0 {
		t.Errorf("%d dead letters for an unknown queue", n)
	}
	closeCtx, cancel := context.WithTimeout(ctx, blindWaitLimit)
	defer cancel()
	if err := b.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if n := len(b.DeadLetters("svc.dl")); n != 1 {
		t.Errorf("%d dead letters after Close, want 1", n)
	}
}

func TestBlindMemoryConcurrencyCap(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 3, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	gate := blindNewGate(t)
	var running, maxRunning, handled atomic.Int32
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.cap", Topics: []string{"x.happened"}, Handler: func(c context.Context, _ messaging.Message) error {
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
	for i := 0; i < 10; i++ {
		if err := b.Publish(ctx, messaging.Message{Topic: "x.happened"}); err != nil {
			t.Fatal(err)
		}
	}
	blindWaitFor(t, "3 handlers to run", func() bool { return running.Load() == 3 })
	blindHold(t, "at most 3 handlers", 100*time.Millisecond, func() bool { return running.Load() <= 3 })
	gate.open()
	blindWait(t, b)
	if maxRunning.Load() != 3 || handled.Load() != 10 {
		t.Errorf("max %d running, %d handled; want 3 and 10", maxRunning.Load(), handled.Load())
	}
}

func TestBlindMemorySubscribeChecks(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expired, cancel2 := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel2()
	valid := func(q string) messaging.Subscription {
		return messaging.Subscription{Queue: q, Topics: []string{"x.happened"}, Handler: blindNop}
	}

	b, _ := blindNewMemory(t, blindFastConfig())
	if err := b.Subscribe(ctx, valid("svc.one")); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		giveCtx    context.Context
		giveSub    messaging.Subscription
		wantCode   fault.Code
		wantPairs  [][2]string
		wantCtxErr error
	}{
		{"invalid before ctx", canceled, messaging.Subscription{Queue: "svc.two"}, messaging.ErrInvalidSubscription, [][2]string{{"field", "Handler"}, {"reason", "missing"}}, nil},
		{"already subscribed before ctx", canceled, valid("svc.one"), messaging.ErrInvalidSubscription, [][2]string{{"reason", "already subscribed"}}, nil},
		{"canceled", canceled, valid("svc.two"), messaging.ErrCanceled, [][2]string{{"op", "subscribe"}}, context.Canceled},
		{"expired", expired, valid("svc.three"), messaging.ErrTimeout, [][2]string{{"op", "subscribe"}}, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := b.Subscribe(tt.giveCtx, tt.giveSub)
			blindWantCode(t, err, tt.wantCode)
			for _, p := range tt.wantPairs {
				blindWantPair(t, err, p[0], p[1])
			}
			if tt.wantCtxErr != nil && !errors.Is(err, tt.wantCtxErr) {
				t.Errorf("error %v does not wrap %v", err, tt.wantCtxErr)
			}
		})
	}

	t.Run("closed", func(t *testing.T) {
		closeCtx, cancel := context.WithTimeout(ctx, blindWaitLimit)
		defer cancel()
		if err := b.Close(closeCtx); err != nil {
			t.Fatal(err)
		}
		blindWantCode(t, b.Subscribe(ctx, messaging.Subscription{Queue: "svc.x"}), messaging.ErrInvalidSubscription)
		blindWantCode(t, b.Subscribe(canceled, valid("svc.four")), messaging.ErrClosed)
		blindWantCode(t, b.Subscribe(canceled, valid("svc.one")), messaging.ErrClosed)
	})
}

func TestBlindMemoryPublishChecks(t *testing.T) {
	ctx := context.Background()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expired, cancel2 := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel2()
	b, _ := blindNewMemory(t, blindFastConfig())

	err := b.Publish(canceled, messaging.Message{Topic: ""})
	blindWantCode(t, err, messaging.ErrInvalidMessage)

	err = b.Publish(canceled, messaging.Message{Topic: "x.happened"})
	blindWantCode(t, err, messaging.ErrCanceled)
	blindWantPair(t, err, "op", "publish")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error %v does not wrap context.Canceled", err)
	}
	err = b.Publish(expired, messaging.Message{Topic: "x.happened"})
	blindWantCode(t, err, messaging.ErrTimeout)
	blindWantPair(t, err, "op", "publish")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v does not wrap context.DeadlineExceeded", err)
	}

	closeCtx, cancel3 := context.WithTimeout(ctx, blindWaitLimit)
	defer cancel3()
	if err := b.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	blindWantCode(t, b.Publish(canceled, messaging.Message{Topic: "x.happened"}), messaging.ErrCanceled)
	blindWantCode(t, b.Publish(ctx, messaging.Message{Topic: ""}), messaging.ErrInvalidMessage)
	blindWantCode(t, b.Publish(ctx, messaging.Message{Topic: "x.happened"}), messaging.ErrClosed)
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
}

func TestBlindMemorySubscribeContextOnlyBoundsTheCall(t *testing.T) {
	b, _ := blindNewMemory(t, blindFastConfig())
	subCtx, cancel := context.WithCancel(context.Background())
	var seen blindSeen
	if err := b.Subscribe(subCtx, messaging.Subscription{Queue: "svc.q", Topics: []string{"x.happened"}, Handler: func(c context.Context, m messaging.Message) error {
		if c.Err() != nil {
			return c.Err()
		}
		seen.add(m)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := b.Publish(context.Background(), messaging.Message{Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindWait(t, b)
	if n := len(seen.all()); n != 1 {
		t.Errorf("%d handled after the Subscribe context ended, want 1", n)
	}
}

// blindWaitClosing subscribes probe queues until Subscribe says ErrClosed, which proves Close began.
func blindWaitClosing(t *testing.T, b messaging.Broker, prefix string) {
	t.Helper()
	n := 0
	blindWaitFor(t, "Close to begin", func() bool {
		n++
		err := b.Subscribe(context.Background(), messaging.Subscription{Queue: fmt.Sprintf("%s.probe%d", prefix, n), Topics: []string{prefix + ".probed"}, Handler: blindNop})
		return fault.Is(err, messaging.ErrClosed)
	})
}

func TestBlindMemoryCloseDrains(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 1, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	gate := blindNewGate(t)
	started := make(chan struct{}, 1)
	var handlerCtxErr, followUpErr error
	var followUps, queuedRuns atomic.Int32
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.drain", Topics: []string{"x.happened"}, Handler: func(c context.Context, m messaging.Message) error {
		if m.ID == "queued" {
			queuedRuns.Add(1)
			return nil
		}
		started <- struct{}{}
		<-gate.ch
		handlerCtxErr = c.Err()
		followUpErr = b.Publish(c, messaging.Message{Topic: "x.followed"})
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.follow", Topics: []string{"x.followed"}, Handler: func(context.Context, messaging.Message) error {
		followUps.Add(1)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{ID: "running", Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)
	if err := b.Publish(ctx, messaging.Message{ID: "queued", Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- b.Close(context.Background()) }()
	blindWaitClosing(t, b, "svc")
	select {
	case err := <-closed:
		t.Fatalf("Close returned %v while a handler ran", err)
	default:
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "x.happened"}); err != nil {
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
	if n := followUps.Load(); n != 0 {
		t.Errorf("the follow-up was delivered %d times while closing, want dropped", n)
	}
	if n := queuedRuns.Load(); n != 0 {
		t.Errorf("a queued message ran %d times after Close began, want dropped", n)
	}
	blindWantCode(t, b.Publish(ctx, messaging.Message{Topic: "x.happened"}), messaging.ErrClosed)
	blindWantCode(t, b.Subscribe(ctx, messaging.Subscription{Queue: "svc.late", Topics: []string{"x.happened"}, Handler: blindNop}), messaging.ErrClosed)
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, blindWaitLimit)
	defer cancel()
	if err := b.Wait(waitCtx); err != nil {
		t.Errorf("Wait after Close = %v, want nil", err)
	}
}

func TestBlindMemoryCloseDeadline(t *testing.T) {
	b, logs := blindNewMemory(t, messaging.Config{Concurrency: 2, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	started := make(chan struct{}, 1)
	handlerErr := make(chan error, 1)
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.cut", Topics: []string{"x.happened"}, Handler: func(c context.Context, _ messaging.Message) error {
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
	if err := b.Publish(ctx, messaging.Message{ID: "evt-cut", Topic: "x.happened", Body: []byte("BODYSECRET")}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)
	closeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	err := b.Close(closeCtx)
	blindWantCode(t, err, messaging.ErrShutdownTimeout)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Close error %v does not wrap context.DeadlineExceeded", err)
	}
	blindWantPair(t, err, "inFlight", "1")
	if herr := blindRecv(t, "the handler's context to end", handlerErr); !errors.Is(herr, context.Canceled) && !errors.Is(herr, context.DeadlineExceeded) {
		t.Errorf("the handler's context error = %v", herr)
	}
	blindWantCode(t, b.Publish(ctx, messaging.Message{Topic: "x.happened"}), messaging.ErrClosed)
	blindWantCode(t, b.Subscribe(ctx, messaging.Subscription{Queue: "svc.late", Topics: []string{"x.happened"}, Handler: blindNop}), messaging.ErrClosed)
	if err := b.Close(ctx); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
	blindWaitFor(t, "the requeued line", func() bool { return len(logs.events("messaging.message.requeued")) == 1 })
	rec := logs.events("messaging.message.requeued")[0]
	if rec["level"] != "DEBUG" || rec["queue"] != "svc.cut" || rec["topic"] != "x.happened" || rec["messageID"] != "evt-cut" {
		t.Errorf("requeued line %v", rec)
	}
	if n := len(b.DeadLetters("svc.cut")); n != 0 {
		t.Errorf("a shutdown dead-lettered %d messages", n)
	}
}

func TestBlindMemoryOverlappingCloses(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 1, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	started := make(chan struct{}, 1)
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.cut", Topics: []string{"x.happened"}, Handler: func(c context.Context, _ messaging.Message) error {
		started <- struct{}{}
		select {
		case <-c.Done():
		case <-time.After(blindWaitLimit):
		}
		return c.Err()
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)
	first := make(chan error, 1)
	go func() { first <- b.Close(context.Background()) }()
	blindWaitClosing(t, b, "svc")
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	second := b.Close(short)
	firstErr := blindRecv(t, "the first Close", first)
	for name, err := range map[string]error{"first (no deadline)": firstErr, "second (deadline)": second} {
		if !fault.Is(err, messaging.ErrShutdownTimeout) {
			t.Errorf("%s Close = %v, want ErrShutdownTimeout", name, err)
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s Close = %v, want it to wrap the deadline's error", name, err)
		}
	}
	if err := b.Close(ctx); err != nil {
		t.Errorf("a later Close = %v, want nil", err)
	}
}

func TestBlindMemoryWait(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 1, HandlerTimeout: 30 * time.Second, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	gate := blindNewGate(t)
	started := make(chan struct{}, 1)
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.wait", Topics: []string{"x.happened"}, Handler: func(context.Context, messaging.Message) error {
		started <- struct{}{}
		<-gate.ch // ignores its context
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	blindRecv(t, "the handler", started)

	short, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	err := b.Wait(short)
	blindWantCode(t, err, messaging.ErrTimeout)
	blindWantPair(t, err, "op", "wait")
	canceled, cancel2 := context.WithCancel(ctx)
	cancel2()
	err = b.Wait(canceled)
	blindWantCode(t, err, messaging.ErrCanceled)
	blindWantPair(t, err, "op", "wait")

	closeCtx, cancel3 := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel3()
	if err := b.Close(closeCtx); !fault.Is(err, messaging.ErrShutdownTimeout) {
		t.Fatalf("Close = %v, want ErrShutdownTimeout", err)
	}
	short2, cancel4 := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel4()
	if err := b.Wait(short2); !fault.Is(err, messaging.ErrTimeout) {
		t.Errorf("Wait after Close with a handler that outlived it = %v, want ErrTimeout", err)
	}
	gate.open()
	blindWait(t, b)
}

func TestBlindMemoryWaitFromAHandler(t *testing.T) {
	b, _ := blindNewMemory(t, messaging.Config{Concurrency: 1, HandlerTimeout: 100 * time.Millisecond, RetryDelays: []time.Duration{10 * time.Millisecond}})
	ctx := context.Background()
	got := make(chan error, 1)
	if err := b.Subscribe(ctx, messaging.Subscription{Queue: "svc.wait", Topics: []string{"x.happened"}, Handler: func(c context.Context, _ messaging.Message) error {
		got <- b.Wait(c)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, messaging.Message{Topic: "x.happened"}); err != nil {
		t.Fatal(err)
	}
	err := blindRecv(t, "the handler's Wait", got)
	blindWantCode(t, err, messaging.ErrTimeout)
	blindWantPair(t, err, "op", "wait")
	blindWait(t, b)
	if n := len(b.DeadLetters("svc.wait")); n != 0 {
		t.Errorf("%d dead letters, want 0", n)
	}
}

// ---------------------------------------------------------------------------------------------
// messagingtest

func TestBlindRecorder(t *testing.T) {
	var r messagingtest.Recorder
	ctx := context.Background()
	body := []byte("b1")
	headers := map[string]string{"k": "v"}
	if err := r.Publish(ctx, messaging.Message{Topic: "a.b", Body: body, Headers: headers, Attempt: 3}); err != nil {
		t.Fatal(err)
	}
	if err := r.Publish(ctx, messaging.Message{ID: "bad id", Topic: "not valid *"}); err != nil {
		t.Fatalf("a recorder validated: %v", err)
	}
	body[0] = 'X'
	headers["k"] = "changed"
	got := r.Messages()
	if len(got) != 2 {
		t.Fatalf("%d messages, want 2", len(got))
	}
	if got[0].ID != "" || got[0].Topic != "a.b" || got[0].Attempt != 3 {
		t.Errorf("not kept as given: %+v", got[0])
	}
	if string(got[0].Body) != "b1" || got[0].Headers["k"] != "v" {
		t.Errorf("the recorder shares the publisher's Body or Headers: %+v", got[0])
	}
	if got[1].ID != "bad id" || got[1].Topic != "not valid *" {
		t.Errorf("order or content: %+v", got[1])
	}
	got[0].Body[0] = 'Y'
	got[0].Headers["k"] = "edited"
	again := r.Messages()
	if string(again[0].Body) != "b1" || again[0].Headers["k"] != "v" {
		t.Errorf("Messages are not copies: %+v", again[0])
	}
}

func TestBlindRecorderErr(t *testing.T) {
	want := errors.New("broker down")
	r := messagingtest.Recorder{Err: want}
	if err := r.Publish(context.Background(), messaging.Message{Topic: "a.b"}); !errors.Is(err, want) {
		t.Errorf("Publish = %v, want %v", err, want)
	}
	if n := len(r.Messages()); n != 0 {
		t.Errorf("kept %d messages with Err set", n)
	}
}

func TestBlindRecorderConcurrent(t *testing.T) {
	var r messagingtest.Recorder
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Publish(context.Background(), messaging.Message{Topic: "a.b"})
			_ = r.Messages()
		}()
	}
	wg.Wait()
	if n := len(r.Messages()); n != 50 {
		t.Errorf("%d messages, want 50", n)
	}
}

func TestBlindConformanceMemory(t *testing.T) {
	messagingtest.RunConformance(t, func(t *testing.T, cfg messaging.Config) messagingtest.Harness {
		b, err := memory.New(cfg, slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatalf("memory.New: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), blindWaitLimit)
			defer cancel()
			if err := b.Close(ctx); err != nil {
				t.Errorf("cleanup Close = %v, want nil", err)
			}
		})
		return messagingtest.Harness{
			Broker: b,
			DeadLetters: func(_ context.Context, queue string) ([]messaging.Message, error) {
				return b.DeadLetters(queue), nil
			},
		}
	})
}
