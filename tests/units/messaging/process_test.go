package messaging_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// errTest is a code of this test package alone; 30800-30899 is the range the messaging tests use, and
// fault.Define panics on a repeated number, so every code is a package variable.
var errTest = fault.Define(30801, fault.NotFound, "Test failure")

// failure is a plain fault of errTest, for a handler to return.
var failure = fault.New(errTest)

// processConfig allows 3 attempts: two delays, then the last one dead-letters.
func processConfig(t *testing.T) messaging.Config {
	t.Helper()
	cfg, err := messaging.Config{
		Concurrency:    1,
		HandlerTimeout: time.Second,
		RetryDelays:    []time.Duration{10 * time.Millisecond, 20 * time.Millisecond},
	}.Resolve()
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	return cfg
}

func failWith(err error) messaging.Handler {
	return func(context.Context, messaging.Message) error { return err }
}

func deliveredMessage(attempt int) messaging.Message {
	return messaging.Message{
		ID:      "evt-1",
		Topic:   "order.paid",
		Body:    []byte(`{"orderID":"7"}`),
		Headers: map[string]string{"x-correlation-id": "corr-1"},
		Attempt: attempt,
	}
}

func TestProcess(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		giveAttempt     int
		giveErr         error
		wantAction      messaging.Action
		wantDelay       time.Duration
		wantAttempt     int // of out.Message; 0 when the action sends nothing
		wantReason      string
		wantErrorHeader string
	}{
		{"success", 1, nil, messaging.Ack, 0, 0, "", ""},
		{"first failure", 1, failure, messaging.Retry, 10 * time.Millisecond, 2, "", ""},
		{"second failure", 2, failure, messaging.Retry, 20 * time.Millisecond, 3, "", ""},
		{"last failure", 3, failure, messaging.DeadLetter, 0, 3, "exhausted", "30801"},
		{"attempt 0 counts as 1", 0, failure, messaging.Retry, 10 * time.Millisecond, 2, "", ""},
		{"attempt above the maximum", 7, failure, messaging.DeadLetter, 0, 7, "exhausted", "30801"},
		{"permanent", 1, messaging.Permanent(failure), messaging.DeadLetter, 0, 1, "permanent", "30801"},
		{"invalid argument kind", 1, fault.New(fault.InvalidArgument), messaging.DeadLetter, 0, 1, "permanent", "2"},
		{"plain error", 3, errors.New("x"), messaging.DeadLetter, 0, 3, "exhausted", "12"},
		{
			// The outermost fault decides: a use case that wraps a validation error in its own
			// retryable code asked for a retry.
			"invalid argument wrapped by a retryable fault",
			1, fault.Wrap(fault.New(fault.InvalidArgument), errTest),
			messaging.Retry, 10 * time.Millisecond, 2, "", "",
		},
	}
	cfg := processConfig(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: failWith(tt.giveErr)}
			msg := deliveredMessage(tt.giveAttempt)

			out := messaging.Process(context.Background(), cfg, sub, msg)

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v (Err = %v)", out.Action, tt.wantAction, out.Err)
			}
			if out.Delay != tt.wantDelay {
				t.Errorf("Delay = %v, want %v", out.Delay, tt.wantDelay)
			}
			if (out.Err == nil) != (tt.giveErr == nil) {
				t.Errorf("Err = %v, want a failure only when the handler failed", out.Err)
			}
			if tt.wantAction == messaging.Ack {
				return
			}
			if out.Message.Attempt != tt.wantAttempt {
				t.Errorf("Message.Attempt = %d, want %d", out.Message.Attempt, tt.wantAttempt)
			}
			if out.Message.ID != msg.ID || out.Message.Topic != msg.Topic || string(out.Message.Body) != string(msg.Body) {
				t.Errorf("Message = %+v, want the ID, topic and body as delivered", out.Message)
			}
			if got := out.Message.Headers["x-correlation-id"]; got != "corr-1" {
				t.Errorf("x-correlation-id = %q, want the caller's header kept", got)
			}
			if tt.wantAction == messaging.Retry {
				for _, key := range []string{messaging.HeaderReason, messaging.HeaderError, messaging.HeaderQueue} {
					if v, ok := out.Message.Headers[key]; ok {
						t.Errorf("a retry carries %s = %q, want only dead letters to", key, v)
					}
				}
				return
			}
			if got := out.Message.Headers[messaging.HeaderReason]; got != tt.wantReason {
				t.Errorf("%s = %q, want %q", messaging.HeaderReason, got, tt.wantReason)
			}
			if got := out.Message.Headers[messaging.HeaderError]; got != tt.wantErrorHeader {
				t.Errorf("%s = %q, want %q", messaging.HeaderError, got, tt.wantErrorHeader)
			}
			if got := out.Message.Headers[messaging.HeaderQueue]; got != sub.Queue {
				t.Errorf("%s = %q, want %q", messaging.HeaderQueue, got, sub.Queue)
			}
		})
	}
}

func TestAction_String(t *testing.T) {
	t.Parallel()
	tests := []struct {
		give messaging.Action
		want string
	}{
		{messaging.Ack, "ack"},
		{messaging.Retry, "retry"},
		{messaging.DeadLetter, "deadLetter"},
		{messaging.Requeue, "requeue"},
	}
	for _, tt := range tests {
		if got := tt.give.String(); got != tt.want {
			t.Errorf("Action(%d).String() = %q, want %q", int(tt.give), got, tt.want)
		}
	}
	if messaging.Ack != 1 || messaging.Retry != 2 || messaging.DeadLetter != 3 || messaging.Requeue != 4 {
		t.Errorf("the actions are %d %d %d %d, want 1 2 3 4",
			messaging.Ack, messaging.Retry, messaging.DeadLetter, messaging.Requeue)
	}
}

func TestProcess_Panic(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	sub := messaging.Subscription{
		Queue:   "orders.markPaid",
		Handler: func(context.Context, messaging.Message) error { panic("boom") },
	}

	out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(1))

	if out.Action != messaging.Retry {
		t.Fatalf("Action = %v, want retry", out.Action)
	}
	if !fault.Is(out.Err, messaging.ErrPanic) {
		t.Fatalf("Err = %v, want ErrPanic", out.Err)
	}
	if !strings.Contains(out.Err.Error(), "panic=boom") {
		t.Errorf("Err = %q, want the pair panic=boom", out.Err)
	}

	last := messaging.Process(context.Background(), cfg, sub, deliveredMessage(3))
	if last.Action != messaging.DeadLetter {
		t.Fatalf("last attempt: Action = %v, want deadLetter", last.Action)
	}
	if got := last.Message.Headers[messaging.HeaderError]; got != "90810" {
		t.Errorf("%s = %q, want 90810", messaging.HeaderError, got)
	}
}

func TestProcess_HandlerTimeout(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	cfg.HandlerTimeout = 20 * time.Millisecond
	sub := messaging.Subscription{
		Queue: "orders.markPaid",
		Handler: func(ctx context.Context, _ messaging.Message) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}

	out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(1))

	if out.Action != messaging.Retry {
		t.Fatalf("Action = %v, want retry (Err = %v)", out.Action, out.Err)
	}
	if !fault.Is(out.Err, messaging.ErrHandlerTimeout) {
		t.Errorf("Err = %v, want ErrHandlerTimeout", out.Err)
	}
	if !errors.Is(out.Err, context.DeadlineExceeded) {
		t.Errorf("Err = %v, want it to wrap context.DeadlineExceeded", out.Err)
	}
	if !strings.Contains(out.Err.Error(), "timeout=20ms") {
		t.Errorf("Err = %q, want the pair timeout=20ms", out.Err)
	}
}

func TestProcess_WaitsForTheHandler(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	cfg.HandlerTimeout = 10 * time.Millisecond
	var finished atomic.Bool
	sub := messaging.Subscription{
		Queue: "orders.markPaid",
		// A handler that ignores its context keeps its slot until it returns: Process may not return
		// first, or Concurrency would stop being a cap.
		Handler: func(context.Context, messaging.Message) error {
			time.Sleep(100 * time.Millisecond)
			finished.Store(true)
			return failure
		},
	}

	out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(1))

	if !finished.Load() {
		t.Error("Process returned before the handler did")
	}
	if !fault.Is(out.Err, messaging.ErrHandlerTimeout) {
		t.Errorf("Err = %v, want ErrHandlerTimeout", out.Err)
	}
}

func TestProcess_ShutdownRequeues(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	tests := []struct {
		name       string
		handler    func(ctx context.Context) error
		wantAction messaging.Action
	}{
		{"the handler fails with the shutdown", func(ctx context.Context) error { return ctx.Err() }, messaging.Requeue},
		{"the handler fails with another error", func(context.Context) error { return failure }, messaging.Requeue},
		{"the handler succeeded anyway", func(context.Context) error { return nil }, messaging.Ack},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sub := messaging.Subscription{
				Queue: "orders.markPaid",
				Handler: func(hctx context.Context, _ messaging.Message) error {
					cancel()
					<-hctx.Done()
					return tt.handler(hctx)
				},
			}

			// Attempt 3 is the last: a counted failure would dead-letter it.
			out := messaging.Process(ctx, cfg, sub, deliveredMessage(3))

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v (Err = %v)", out.Action, tt.wantAction, out.Err)
			}
			if out.Delay != 0 {
				t.Errorf("Delay = %v, want 0", out.Delay)
			}
		})
	}
}

func TestProcess_DeadLetterHoldsOnlyTheCode(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	tests := []struct {
		name string
		give messaging.Handler
	}{
		{"permanent with a context pair", failWith(messaging.Permanent(fault.New(errTest, "secret", "s3cr3t")))},
		{"panic with a secret value", func(context.Context, messaging.Message) error { panic("s3cr3t") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: tt.give}

			out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(3))

			if out.Action != messaging.DeadLetter {
				t.Fatalf("Action = %v, want deadLetter", out.Action)
			}
			for key, value := range out.Message.Headers {
				if strings.Contains(value, "s3cr3t") {
					t.Errorf("header %s = %q, want no error context", key, value)
				}
			}
			if got := out.Message.Headers["x-correlation-id"]; got != "corr-1" {
				t.Errorf("x-correlation-id = %q, want the caller's header kept", got)
			}
			if !strings.Contains(out.Err.Error(), "s3cr3t") {
				t.Errorf("Err = %q, want the context kept for the log", out.Err)
			}
		})
	}
}

func TestProcess_DoesNotShareTheMessage(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	tests := []struct {
		name        string
		giveAttempt int
	}{
		{"retry", 1},
		{"dead letter", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: failWith(failure)}
			msg := deliveredMessage(tt.giveAttempt)

			out := messaging.Process(context.Background(), cfg, sub, msg)

			out.Message.Headers["x-correlation-id"] = "changed"
			out.Message.Headers["x-extra"] = "added"
			out.Message.Body[0] = 'X'
			if got := msg.Headers["x-correlation-id"]; got != "corr-1" {
				t.Errorf("msg.Headers[x-correlation-id] = %q, want it untouched", got)
			}
			if _, ok := msg.Headers["x-extra"]; ok {
				t.Error("msg.Headers gained a key, want it untouched")
			}
			if msg.Body[0] != '{' {
				t.Errorf("msg.Body[0] = %q, want it untouched", msg.Body[0])
			}
		})
	}
}

func TestProcess_DeadLetterWithoutHeaders(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	sub := messaging.Subscription{Queue: "orders.markPaid", Handler: failWith(messaging.Permanent(failure))}
	msg := deliveredMessage(1)
	msg.Headers = nil

	out := messaging.Process(context.Background(), cfg, sub, msg)

	if got := out.Message.Headers[messaging.HeaderReason]; got != "permanent" {
		t.Errorf("%s = %q, want permanent", messaging.HeaderReason, got)
	}
}

// A message with no headers (nil or empty) reaches the handler with a map it may write to, so a handler
// that adds a key behaves the same on every implementation; the edit still goes nowhere.
func TestProcess_HandlerGetsAHeadersMap(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	for name, give := range map[string]map[string]string{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var seenNil bool
			sub := messaging.Subscription{
				Queue: "orders.markPaid",
				Handler: func(_ context.Context, msg messaging.Message) error {
					seenNil = msg.Headers == nil
					msg.Headers["x-added"] = "v"
					return failure
				},
			}
			msg := deliveredMessage(1)
			msg.Headers = give

			out := messaging.Process(context.Background(), cfg, sub, msg)

			if seenNil {
				t.Error("the handler saw nil Headers, want a map")
			}
			if out.Action != messaging.Retry {
				t.Fatalf("Action = %v, want retry", out.Action)
			}
			if _, ok := out.Message.Headers["x-added"]; ok {
				t.Error("the handler's added header reached the outcome")
			}
			if _, ok := msg.Headers["x-added"]; ok {
				t.Error("the handler's added header reached the caller's map")
			}
		})
	}
}

func TestProcess_NilHandlerPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Error("Process with a nil handler did not panic")
		}
	}()
	messaging.Process(context.Background(), processConfig(t), messaging.Subscription{Queue: "orders.markPaid"}, deliveredMessage(1))
}

func TestPermanent(t *testing.T) {
	t.Parallel()
	if got := messaging.Permanent(nil); got != nil {
		t.Errorf("Permanent(nil) = %v, want nil", got)
	}
	inner := fault.New(errTest, "orderID", "7")
	got := messaging.Permanent(inner)
	if got.Error() != inner.Error() {
		t.Errorf("Error() = %q, want %q", got.Error(), inner.Error())
	}
	if !errors.Is(got, inner) {
		t.Error("errors.Is does not see through Permanent")
	}
	if !fault.Is(got, errTest) {
		t.Error("fault.Is does not see through Permanent")
	}
	if code := fault.CodeOf(got); code != errTest {
		t.Errorf("fault.CodeOf() = %v, want %v", code, errTest)
	}
}

// errWrapper is a retryable code a use case wraps its failures in.
var errWrapper = fault.Define(30802, fault.Unavailable, "Test wrapper")

// A handler works on its own copy of the headers: whatever it edits before failing never reaches the
// message that is sent on, and never the caller's map.
func TestProcess_HandlerEditsStayWithTheHandler(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	tests := []struct {
		name        string
		giveAttempt int
		wantAction  messaging.Action
	}{
		{"retry", 1, messaging.Retry},
		{"dead letter", 3, messaging.DeadLetter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{
				Queue: "orders.markPaid",
				Handler: func(_ context.Context, msg messaging.Message) error {
					msg.Headers["x-correlation-id"] = "edited"
					msg.Headers["x-added"] = "v"
					delete(msg.Headers, "x-missing")
					return failure
				},
			}
			msg := deliveredMessage(tt.giveAttempt)
			msg.Headers["x-missing"] = "kept"

			out := messaging.Process(context.Background(), cfg, sub, msg)

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v", out.Action, tt.wantAction)
			}
			if got := out.Message.Headers["x-correlation-id"]; got != "corr-1" {
				t.Errorf("x-correlation-id = %q, want the delivered %q", got, "corr-1")
			}
			if got := out.Message.Headers["x-missing"]; got != "kept" {
				t.Errorf("x-missing = %q, want the delivered %q", got, "kept")
			}
			if _, ok := out.Message.Headers["x-added"]; ok {
				t.Error("the handler's added header reached the outcome")
			}
			if got := msg.Headers["x-correlation-id"]; got != "corr-1" {
				t.Errorf("the caller's x-correlation-id = %q, want it untouched", got)
			}
			if _, ok := msg.Headers["x-added"]; ok {
				t.Error("the handler's added header reached the caller's map")
			}
		})
	}
}

// A message that comes back from the dead-letter queue, or from a foreign producer, may already carry
// dead-letter headers: a retry must not send them on as if it were dead, and a dead letter overwrites
// them with its own.
func TestProcess_StaleDeadLetterHeaders(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	stale := map[string]string{
		"x-correlation-id":     "corr-1",
		messaging.HeaderReason: "exhausted",
		messaging.HeaderError:  "99999",
		messaging.HeaderQueue:  "other.queue",
	}
	tests := []struct {
		name        string
		giveAttempt int
		giveErr     error
		wantAction  messaging.Action
		wantReason  string
		wantError   string
	}{
		{"retry drops them", 1, failure, messaging.Retry, "", ""},
		{"exhausted overwrites them", 3, failure, messaging.DeadLetter, "exhausted", "30801"},
		{"permanent overwrites them", 1, messaging.Permanent(failure), messaging.DeadLetter, "permanent", "30801"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: failWith(tt.giveErr)}
			msg := deliveredMessage(tt.giveAttempt)
			msg.Headers = maps.Clone(stale)

			out := messaging.Process(context.Background(), cfg, sub, msg)

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v", out.Action, tt.wantAction)
			}
			got := out.Message.Headers
			if got["x-correlation-id"] != "corr-1" {
				t.Errorf("x-correlation-id = %q, want the caller's header kept", got["x-correlation-id"])
			}
			if tt.wantAction == messaging.Retry {
				for _, key := range []string{messaging.HeaderReason, messaging.HeaderError, messaging.HeaderQueue} {
					if v, ok := got[key]; ok {
						t.Errorf("a retry carries %s = %q, want none", key, v)
					}
				}
				if !maps.Equal(msg.Headers, stale) {
					t.Errorf("the caller's headers = %v, want them untouched", msg.Headers)
				}
				return
			}
			if got[messaging.HeaderReason] != tt.wantReason || got[messaging.HeaderError] != tt.wantError || got[messaging.HeaderQueue] != sub.Queue {
				t.Errorf("dead-letter headers = %v, want reason %q, error %q, queue %q", got, tt.wantReason, tt.wantError, sub.Queue)
			}
		})
	}
}

// A failure that comes back after the handler's deadline keeps what it was: marking it as a timeout
// would turn a permanent failure into a retry and a panic into a timeout.
func TestProcess_LateFailuresKeepTheirMeaning(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	cfg.HandlerTimeout = 10 * time.Millisecond
	late := func(f func() error) messaging.Handler {
		return func(ctx context.Context, _ messaging.Message) error {
			<-ctx.Done()
			return f()
		}
	}
	tests := []struct {
		name            string
		give            messaging.Handler
		giveAttempt     int
		wantAction      messaging.Action
		wantCode        fault.Code
		wantReason      string
		wantErrorHeader string
	}{
		{
			"late permanent", late(func() error { return messaging.Permanent(failure) }), 1,
			messaging.DeadLetter, errTest, "permanent", "30801",
		},
		{
			"late invalid argument", late(func() error { return fault.New(fault.InvalidArgument) }), 1,
			messaging.DeadLetter, fault.InvalidArgument, "permanent", "2",
		},
		{
			"late decode failure", late(func() error { return messaging.Permanent(fault.New(messaging.ErrDecode)) }), 1,
			messaging.DeadLetter, messaging.ErrDecode, "permanent", "90812",
		},
		{
			"late panic retried", func(ctx context.Context, _ messaging.Message) error { <-ctx.Done(); panic("late") }, 1,
			messaging.Retry, messaging.ErrPanic, "", "",
		},
		{
			"late panic on the last attempt", func(ctx context.Context, _ messaging.Message) error { <-ctx.Done(); panic("late") }, 3,
			messaging.DeadLetter, messaging.ErrPanic, "exhausted", "90810",
		},
		{
			"late plain failure is still a timeout", late(func() error { return failure }), 3,
			messaging.DeadLetter, messaging.ErrHandlerTimeout, "exhausted", "90811",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: tt.give}

			out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(tt.giveAttempt))

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v (Err = %v)", out.Action, tt.wantAction, out.Err)
			}
			if got := fault.CodeOf(out.Err); got != tt.wantCode {
				t.Errorf("code of Err = %v, want %v", got, tt.wantCode)
			}
			if tt.wantAction == messaging.Retry {
				return
			}
			if got := out.Message.Headers[messaging.HeaderReason]; got != tt.wantReason {
				t.Errorf("%s = %q, want %q", messaging.HeaderReason, got, tt.wantReason)
			}
			if got := out.Message.Headers[messaging.HeaderError]; got != tt.wantErrorHeader {
				t.Errorf("%s = %q, want %q", messaging.HeaderError, got, tt.wantErrorHeader)
			}
		})
	}
}

// Permanent is a mark, not a new error: a use case that wraps it in a fault of its own still asked
// for the dead-letter queue, and the dead letter names the outermost code.
func TestProcess_PermanentInsideAnotherFault(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t)
	sub := messaging.Subscription{
		Queue:   "orders.markPaid",
		Handler: failWith(fault.Wrap(messaging.Permanent(failure), errWrapper, "orderID", "7")),
	}

	out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(1))

	if out.Action != messaging.DeadLetter {
		t.Fatalf("Action = %v, want deadLetter (Err = %v)", out.Action, out.Err)
	}
	if got := out.Message.Headers[messaging.HeaderReason]; got != "permanent" {
		t.Errorf("%s = %q, want permanent", messaging.HeaderReason, got)
	}
	if got := out.Message.Headers[messaging.HeaderError]; got != "30802" {
		t.Errorf("%s = %q, want 30802, the outermost code", messaging.HeaderError, got)
	}
}

// A log line must read the same with the mark as without it: the fault's code and pairs stay fields.
func TestPermanent_KeepsStructuredLogs(t *testing.T) {
	t.Parallel()
	logOf := func(err error) string {
		var buf bytes.Buffer
		slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{
			ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
				if len(groups) == 0 && (a.Key == slog.TimeKey) {
					return slog.Attr{}
				}
				return a
			},
		})).Error("failed", "error", err)
		return buf.String()
	}
	inner := fault.New(errTest, "orderID", "7")

	got, want := logOf(messaging.Permanent(inner)), logOf(inner)

	if got != want {
		t.Errorf("log line = %s, want %s", got, want)
	}
	if !strings.Contains(got, `"code":30801`) || !strings.Contains(got, `"orderID":"7"`) {
		t.Errorf("log line = %s, want the code and the pair as fields", got)
	}

	plain := errors.New("plain failure")
	if got, want := logOf(messaging.Permanent(plain)), `"error":"plain failure"`; !strings.Contains(got, want) {
		t.Errorf("log line = %s, want %s", got, want)
	}
}

// A subscription's own RetryDelays decide its backoff and its number of attempts, whatever the broker's
// default is.
func TestProcess_SubscriptionRetryDelays(t *testing.T) {
	t.Parallel()
	cfg := processConfig(t) // 10ms, 20ms: three attempts
	tests := []struct {
		name        string
		giveDelays  []time.Duration
		giveAttempt int
		wantAction  messaging.Action
		wantDelay   time.Duration
		wantAttempt int
	}{
		{"first failure uses its own first delay", []time.Duration{time.Hour}, 1, messaging.Retry, time.Hour, 2},
		{"its own list ends before the broker's", []time.Duration{time.Hour}, 2, messaging.DeadLetter, 0, 2},
		{"a longer list than the broker's", []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}, 4, messaging.Retry, 4 * time.Second, 5},
		{"its list is exhausted after len+1 attempts", []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, 4 * time.Second}, 5, messaging.DeadLetter, 0, 5},
		{"nil takes the broker's delays", nil, 2, messaging.Retry, 20 * time.Millisecond, 3},
		{"empty takes the broker's attempts", []time.Duration{}, 3, messaging.DeadLetter, 0, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sub := messaging.Subscription{Queue: "orders.markPaid", Handler: failWith(failure), RetryDelays: tt.giveDelays}

			out := messaging.Process(context.Background(), cfg, sub, deliveredMessage(tt.giveAttempt))

			if out.Action != tt.wantAction {
				t.Fatalf("Action = %v, want %v", out.Action, tt.wantAction)
			}
			if out.Delay != tt.wantDelay {
				t.Errorf("Delay = %v, want %v", out.Delay, tt.wantDelay)
			}
			if out.Message.Attempt != tt.wantAttempt {
				t.Errorf("Message.Attempt = %d, want %d", out.Message.Attempt, tt.wantAttempt)
			}
			if tt.wantAction == messaging.DeadLetter {
				if got := out.Message.Headers[messaging.HeaderReason]; got != "exhausted" {
					t.Errorf("%s = %q, want exhausted", messaging.HeaderReason, got)
				}
			}
		})
	}
}
