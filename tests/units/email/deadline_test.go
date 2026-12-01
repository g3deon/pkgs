package email_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/email"
)

// stallConfig is a sender that reaches every stage up to the final dot: STARTTLS and credentials.
func stallConfig(f *fakeSMTP, timeout time.Duration) email.Config {
	cfg := testConfig(f)
	cfg.Timeout = timeout
	return cfg
}

func TestSendEmail_StallInImplicitTLSHandshake_IsStageTLS(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{implicitTLS: true, stall: stageHandshake})
	cfg := stallConfig(f, 200*time.Millisecond)
	cfg.Security = "tls"
	sender := newTestSender(t, cfg, trusting())

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrTimeout) {
		t.Fatalf("err = %v, want ErrTimeout", err)
	}
	if _, group := logged(t, err); group["stage"] != "tls" {
		t.Errorf("stage = %v, want tls", group["stage"])
	}
}

func TestSendEmail_StallEndsAtDeadline(t *testing.T) {
	t.Parallel()

	const timeout = 200 * time.Millisecond
	for _, stage := range []string{stageGreeting, stageEHLO, stageStartTLS, stageAuth, stageMail, stageRcpt, stageData} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, stall: stage})
			sender := newTestSender(t, stallConfig(f, timeout), trusting())

			start := time.Now()
			_, err := sender.SendEmail(context.Background(), textEmail())
			elapsed := time.Since(start)
			if !fault.Is(err, notify.ErrTimeout) {
				t.Fatalf("err = %v, want ErrTimeout", err)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want it to wrap context.DeadlineExceeded", err)
			}
			if _, group := logged(t, err); group["stage"] != stage {
				t.Errorf("stage = %v, want %s", group["stage"], stage)
			}
			if elapsed > timeout+time.Second {
				t.Errorf("the send took %v, want about %v", elapsed, timeout)
			}
		})
	}
}

func TestSendEmail_AfterFinalDot_MaybeSent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		give        fakeOptions
		cancelAfter bool // cancel the context once the fake stalls
		wantCause   error
	}{
		{name: "stall until the deadline", give: fakeOptions{stall: stageDataEnd}, wantCause: context.DeadlineExceeded},
		{name: "cancel during the stall", give: fakeOptions{stall: stageDataEnd}, cancelAfter: true, wantCause: context.Canceled},
		{name: "drop", give: fakeOptions{dropAt: stageDataEnd}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.give.startTLS = true
			tt.give.authMechs = []string{"PLAIN"}
			f := newFakeSMTP(t, tt.give)
			timeout := 200 * time.Millisecond
			if tt.cancelAfter {
				timeout = 10 * time.Second
			}
			sender := newTestSender(t, stallConfig(f, timeout), trusting())

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelAfter {
				f.cancelOnStall(t, cancel)
			}
			start := time.Now()
			_, err := sender.SendEmail(ctx, textEmail())
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("the send took %v", elapsed)
			}
			if !fault.Is(err, notify.ErrMaybeSent) {
				t.Fatalf("err = %v, want ErrMaybeSent", err)
			}
			for _, not := range []fault.Code{notify.ErrTimeout, notify.ErrCanceled, notify.ErrUnavailable} {
				if fault.Is(err, not) {
					t.Errorf("err is also %v: %v", not, err)
				}
			}
			if tt.wantCause != nil && !errors.Is(err, tt.wantCause) {
				t.Errorf("err = %v, want it to wrap %v", err, tt.wantCause)
			}
			line, group := logged(t, err)
			if group["stage"] != "dataEnd" {
				t.Errorf("stage = %v, want dataEnd", group["stage"])
			}
			assertNoEcho(t, err, line)
			if n := len(f.messagesSeen()); n != 1 {
				t.Errorf("messages = %d: the fake should have received the whole message", n)
			}
		})
	}
}

func TestSendEmail_AfterFinalDot_GarbageReply_MaybeSent(t *testing.T) {
	t.Parallel()

	// An answer that cannot be read is no definite outcome either.
	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, line: map[string]string{stageDataEnd: "?? " + leakRcpt}})
	sender := newTestSender(t, testConfig(f), trusting())

	_, err := sender.SendEmail(context.Background(), textEmail())
	if !fault.Is(err, notify.ErrMaybeSent) {
		t.Fatalf("err = %v, want ErrMaybeSent", err)
	}
	line, _ := logged(t, err)
	assertNoEcho(t, err, line)
}

func TestSendEmail_ContextDeadlineShorterThanTimeout(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, stall: stageRcpt})
	sender := newTestSender(t, stallConfig(f, 30*time.Second), trusting())

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := sender.SendEmail(ctx, textEmail())
	elapsed := time.Since(start)
	if !fault.Is(err, notify.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want ErrTimeout wrapping DeadlineExceeded", err)
	}
	if elapsed > time.Second {
		t.Errorf("a 100ms context ended after %v", elapsed)
	}
}

func TestSendEmail_CanceledMidSend(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{startTLS: true, authMechs: []string{"PLAIN"}, stall: stageRcpt})
	sender := newTestSender(t, stallConfig(f, 30*time.Second), trusting())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.cancelOnStall(t, cancel)
	start := time.Now()
	_, err := sender.SendEmail(ctx, textEmail())
	if !fault.Is(err, notify.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want ErrCanceled wrapping Canceled", err)
	}
	if fault.Is(err, notify.ErrTimeout) {
		t.Error("a cancellation is not a timeout")
	}
	if _, group := logged(t, err); group["stage"] != "rcpt" {
		t.Errorf("stage = %v, want rcpt", group["stage"])
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("the cancellation took %v to be seen", elapsed)
	}
}

func TestSendEmail_EndedContextNeverDials(t *testing.T) {
	t.Parallel()

	f := newFakeSMTP(t, fakeOptions{})
	sender := newTestSender(t, email.Config{Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com"})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithTimeout(context.Background(), -time.Second)
	defer cancelExpired()

	if _, err := sender.SendEmail(canceled, textEmail()); !fault.Is(err, notify.ErrCanceled) || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled: err = %v, want ErrCanceled wrapping Canceled", err)
	}
	if _, err := sender.SendEmail(expired, textEmail()); !fault.Is(err, notify.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("expired: err = %v, want ErrTimeout wrapping DeadlineExceeded", err)
	}
	if n := f.connections(); n != 0 {
		t.Errorf("connections = %d, want none", n)
	}
}

// Not parallel: runtime.NumGoroutine counts the whole process, and a parallel test would add its own.
func TestSendEmail_NoGoroutineLeft(t *testing.T) {
	failures := []struct {
		name     string
		give     fakeOptions
		cancel   bool
		security string // "none" when empty
	}{
		{name: "refused recipient", give: fakeOptions{reply: map[string]int{stageRcpt: 550}}},
		{name: "deadline at rcpt", give: fakeOptions{stall: stageRcpt}},
		{name: "cancel at mail", give: fakeOptions{stall: stageMail}, cancel: true},
		{name: "drop at data", give: fakeOptions{dropAt: stageData}},
		{name: "stall after the final dot", give: fakeOptions{stall: stageDataEnd}},
		{name: "stall in the STARTTLS handshake", give: fakeOptions{startTLS: true, stall: stageHandshake}, security: "starttls"},
		{name: "stall in the TLS handshake", give: fakeOptions{implicitTLS: true, stall: stageHandshake}, security: "tls"},
		{name: "cancel in the TLS handshake", give: fakeOptions{implicitTLS: true, stall: stageHandshake}, security: "tls", cancel: true},
	}
	var fakes []*fakeSMTP
	senders := make([]*email.Sender, len(failures))
	for i, tt := range failures {
		f := newFakeSMTP(t, tt.give)
		fakes = append(fakes, f)
		cfg := email.Config{Host: f.host(), Port: f.port(), Security: "none", From: "from@example.com", Timeout: 50 * time.Millisecond}
		if tt.security != "" {
			cfg.Security = tt.security
		}
		senders[i] = newTestSender(t, cfg, trusting())
	}

	baseline := runtime.NumGoroutine()
	for round := 0; round < 4; round++ {
		for i, tt := range failures {
			ctx, cancel := context.WithCancel(context.Background())
			if tt.cancel {
				fakes[i].cancelOnStall(t, cancel)
			}
			if _, err := senders[i].SendEmail(ctx, textEmail()); err == nil {
				t.Errorf("%s: no error", tt.name)
			}
			cancel()
		}
	}
	for _, f := range fakes {
		f.waitIdle(t)
	}

	// A goroutine may take a moment to see its connection closed: a bounded wait, not a sleep.
	deadline := time.Now().Add(3 * time.Second)
	for {
		now := runtime.NumGoroutine()
		if now <= baseline {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("goroutines = %d after 20 failing sends, was %d before", now, baseline)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
