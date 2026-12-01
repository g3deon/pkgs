package notify_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
	"go.g3deon.com/pkgs/notify/notifytest"
)

var (
	_ notify.EmailSender    = (*notifytest.Recorder)(nil)
	_ notify.TemplateSender = (*notifytest.Recorder)(nil)
)

func recEmail(subject string) notify.Email {
	return notify.Email{
		To:      []notify.Address{{Name: "Ana", Email: "ana@example.com"}},
		Subject: subject,
		Text:    "hello",
	}
}

func recTemplate() notify.Template {
	return notify.Template{
		To:       "+5215512345678",
		Name:     "welcome",
		Language: "es_MX",
		Body:     []notify.Parameter{{Text: "Ana"}},
		Buttons:  []notify.URLButton{{Index: 0, Text: "abc"}},
	}
}

func TestRecorder_RecordsInOrder(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	ctx := context.Background()

	r1, err := r.SendEmail(ctx, recEmail("one"))
	if err != nil {
		t.Fatalf("SendEmail #1: %v", err)
	}
	r2, err := r.SendTemplate(ctx, recTemplate())
	if err != nil {
		t.Fatalf("SendTemplate: %v", err)
	}
	r3, err := r.SendEmail(ctx, recEmail("two"))
	if err != nil {
		t.Fatalf("SendEmail #2: %v", err)
	}

	// The counter is shared by both kinds, in the order the sends happened.
	if got := []string{r1.ID, r2.ID, r3.ID}; got[0] != "recorded-1" || got[1] != "recorded-2" || got[2] != "recorded-3" {
		t.Errorf("receipts = %v, want recorded-1, recorded-2, recorded-3", got)
	}
	emails := r.Emails()
	if len(emails) != 2 || emails[0].Subject != "one" || emails[1].Subject != "two" {
		t.Errorf("Emails() = %+v, want subjects one, two in order", emails)
	}
	templates := r.Templates()
	if len(templates) != 1 || templates[0].Name != "welcome" || templates[0].To != "+5215512345678" {
		t.Errorf("Templates() = %+v, want the one template", templates)
	}
}

func TestRecorder_ZeroValueHasNothing(t *testing.T) {
	t.Parallel()
	var r notifytest.Recorder
	if got := len(r.Emails()); got != 0 {
		t.Errorf("len(Emails()) = %d, want 0", got)
	}
	if got := len(r.Templates()); got != 0 {
		t.Errorf("len(Templates()) = %d, want 0", got)
	}
}

func TestRecorder_EndedContext(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()

	tests := []struct {
		name      string
		giveCtx   context.Context
		wantCode  fault.Code
		wantCause error
	}{
		{name: "canceled", giveCtx: canceled, wantCode: notify.ErrCanceled, wantCause: context.Canceled},
		{name: "expired", giveCtx: expired, wantCode: notify.ErrTimeout, wantCause: context.DeadlineExceeded},
	}
	sends := []struct {
		name string
		send func(*notifytest.Recorder, context.Context, bool) error
	}{
		{name: "email", send: func(r *notifytest.Recorder, ctx context.Context, valid bool) error {
			msg := recEmail("s")
			if !valid {
				msg = notify.Email{}
			}
			_, err := r.SendEmail(ctx, msg)
			return err
		}},
		{name: "template", send: func(r *notifytest.Recorder, ctx context.Context, valid bool) error {
			msg := recTemplate()
			if !valid {
				msg = notify.Template{}
			}
			_, err := r.SendTemplate(ctx, msg)
			return err
		}},
	}
	for _, tt := range tests {
		for _, s := range sends {
			for _, valid := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/valid=%t", tt.name, s.name, valid), func(t *testing.T) {
					t.Parallel()
					var r notifytest.Recorder
					err := s.send(&r, tt.giveCtx, valid)
					if !fault.Is(err, tt.wantCode) {
						t.Fatalf("error = %v, want code %d", err, tt.wantCode.Number())
					}
					if !errors.Is(err, tt.wantCause) {
						t.Errorf("errors.Is(err, %v) = false, want true", tt.wantCause)
					}
					if len(r.Emails())+len(r.Templates()) != 0 {
						t.Error("something was recorded after the context ended")
					}
				})
			}
		}
	}
}

func TestRecorder_RefusesWhatValidateRefuses(t *testing.T) {
	t.Parallel()
	longSubject := make([]byte, 513)
	for i := range longSubject {
		longSubject[i] = 'a'
	}
	emails := []struct {
		name string
		give notify.Email
	}{
		{name: "zero", give: notify.Email{}},
		{name: "no recipient", give: notify.Email{Subject: "s", Text: "t"}},
		{name: "bad address", give: notify.Email{To: []notify.Address{{Email: "not-an-address"}}, Subject: "s", Text: "t"}},
		{name: "injection in name", give: notify.Email{To: []notify.Address{{Name: "Ana\r\nBcc: x@y.com", Email: "a@b.co"}}, Subject: "s", Text: "t"}},
		{name: "empty subject", give: notify.Email{To: []notify.Address{{Email: "a@b.co"}}, Text: "t"}},
		{name: "long subject", give: notify.Email{To: []notify.Address{{Email: "a@b.co"}}, Subject: string(longSubject), Text: "t"}},
		{name: "no body", give: notify.Email{To: []notify.Address{{Email: "a@b.co"}}, Subject: "s"}},
	}
	templates := []struct {
		name string
		give notify.Template
	}{
		{name: "zero", give: notify.Template{}},
		{name: "not E.164", give: notify.Template{To: "5215512345678", Name: "n", Language: "es"}},
		{name: "space in name", give: notify.Template{To: "+5215512345678", Name: "a b", Language: "es"}},
		{name: "mixed parameters", give: notify.Template{To: "+5215512345678", Name: "n", Language: "es",
			Body: []notify.Parameter{{Text: "a"}, {Name: "b", Text: "c"}}}},
		{name: "button out of range", give: notify.Template{To: "+5215512345678", Name: "n", Language: "es",
			Buttons: []notify.URLButton{{Index: 10, Text: "x"}}}},
	}

	for _, tt := range emails {
		t.Run("email/"+tt.name, func(t *testing.T) {
			t.Parallel()
			var r notifytest.Recorder
			want := tt.give.Validate()
			if want == nil {
				t.Fatal("case is valid, want invalid")
			}
			_, got := r.SendEmail(context.Background(), tt.give)
			if !fault.Is(got, notify.ErrInvalidMessage) || got.Error() != want.Error() {
				t.Errorf("SendEmail error = %v, want %v", got, want)
			}
			if len(r.Emails()) != 0 {
				t.Error("an invalid email was recorded")
			}
		})
	}
	for _, tt := range templates {
		t.Run("template/"+tt.name, func(t *testing.T) {
			t.Parallel()
			var r notifytest.Recorder
			want := tt.give.Validate()
			if want == nil {
				t.Fatal("case is valid, want invalid")
			}
			_, got := r.SendTemplate(context.Background(), tt.give)
			if !fault.Is(got, notify.ErrInvalidMessage) || got.Error() != want.Error() {
				t.Errorf("SendTemplate error = %v, want %v", got, want)
			}
			if len(r.Templates()) != 0 {
				t.Error("an invalid template was recorded")
			}
		})
	}
}

func TestRecorder_FailWith(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("returned unchanged and nothing recorded", func(t *testing.T) {
		t.Parallel()
		var r notifytest.Recorder
		failure := fault.New(notify.ErrUnavailable, "stage", "dial")
		r.FailWith(failure)

		// The very value, not one that wraps it: errors.Is would also accept a wrapper.
		_, err := r.SendEmail(ctx, recEmail("s"))
		if err != failure {
			t.Errorf("SendEmail error = %v, want the value given to FailWith", err)
		}
		_, err = r.SendTemplate(ctx, recTemplate())
		if err != failure {
			t.Errorf("SendTemplate error = %v, want the value given to FailWith", err)
		}
		if len(r.Emails())+len(r.Templates()) != 0 {
			t.Error("something was recorded while failing")
		}
	})

	t.Run("validation comes first", func(t *testing.T) {
		t.Parallel()
		var r notifytest.Recorder
		r.FailWith(fault.New(notify.ErrUnavailable))
		if _, err := r.SendEmail(ctx, notify.Email{}); !fault.Is(err, notify.ErrInvalidMessage) {
			t.Errorf("SendEmail error = %v, want ErrInvalidMessage", err)
		}
		if _, err := r.SendTemplate(ctx, notify.Template{}); !fault.Is(err, notify.ErrInvalidMessage) {
			t.Errorf("SendTemplate error = %v, want ErrInvalidMessage", err)
		}
	})

	t.Run("nil restores recording", func(t *testing.T) {
		t.Parallel()
		var r notifytest.Recorder
		r.FailWith(fault.New(notify.ErrUnavailable))
		r.FailWith(nil)
		if _, err := r.SendEmail(ctx, recEmail("s")); err != nil {
			t.Fatalf("SendEmail after FailWith(nil): %v", err)
		}
		if got := len(r.Emails()); got != 1 {
			t.Errorf("len(Emails()) = %d, want 1", got)
		}
	})

	t.Run("a failed send does not use a receipt number", func(t *testing.T) {
		t.Parallel()
		var r notifytest.Recorder
		r.FailWith(fault.New(notify.ErrUnavailable))
		_, _ = r.SendEmail(ctx, recEmail("s"))
		r.FailWith(nil)
		receipt, err := r.SendEmail(ctx, recEmail("s"))
		if err != nil {
			t.Fatal(err)
		}
		if receipt.ID != "recorded-1" {
			t.Errorf("receipt = %q, want recorded-1", receipt.ID)
		}
	})
}

func TestRecorder_DeepCopies(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var r notifytest.Recorder

	email := recEmail("s")
	email.Cc = []notify.Address{{Email: "cc@example.com"}}
	tmpl := recTemplate()
	if _, err := r.SendEmail(ctx, email); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SendTemplate(ctx, tmpl); err != nil {
		t.Fatal(err)
	}

	// The caller reuses its slices after the send.
	email.To[0].Email = "changed@example.com"
	email.Cc[0].Email = "changed@example.com"
	tmpl.Body[0].Text = "changed"
	tmpl.Buttons[0].Text = "changed"

	// What a read returned is the caller's too.
	first := r.Emails()
	first[0].To[0].Email = "mutated@example.com"
	first[0].Cc[0].Email = "mutated@example.com"
	first[0].Subject = "mutated"
	firstT := r.Templates()
	firstT[0].Body[0].Text = "mutated"
	firstT[0].Buttons[0].Text = "mutated"
	firstT[0].Name = "mutated"

	gotE := r.Emails()[0]
	if gotE.To[0].Email != "ana@example.com" || gotE.Cc[0].Email != "cc@example.com" || gotE.Subject != "s" {
		t.Errorf("Emails()[0] = %+v, want what was sent", gotE)
	}
	gotT := r.Templates()[0]
	if gotT.Body[0].Text != "Ana" || gotT.Buttons[0].Text != "abc" || gotT.Name != "welcome" {
		t.Errorf("Templates()[0] = %+v, want what was sent", gotT)
	}
}

func TestRecorder_Reset(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var r notifytest.Recorder

	if _, err := r.SendEmail(ctx, recEmail("s")); err != nil {
		t.Fatal(err)
	}
	r.FailWith(fault.New(notify.ErrUnavailable))
	r.Reset()

	if len(r.Emails())+len(r.Templates()) != 0 {
		t.Error("Reset kept messages")
	}
	receipt, err := r.SendTemplate(ctx, recTemplate())
	if err != nil {
		t.Fatalf("send after Reset: %v (Reset must forget the failure)", err)
	}
	// IDs stay unique across a Reset, so a test that mixes phases never sees one twice.
	if receipt.ID != "recorded-2" {
		t.Errorf("receipt = %q, want recorded-2", receipt.ID)
	}
}

func TestRecorder_Concurrent(t *testing.T) {
	t.Parallel()
	const goroutines, sends = 16, 50
	var r notifytest.Recorder
	ctx := context.Background()

	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		ids = make(map[string]bool)
	)
	for range goroutines {
		wg.Go(func() {
			for range sends {
				e, err := r.SendEmail(ctx, recEmail("s"))
				if err != nil {
					t.Errorf("SendEmail: %v", err)
					return
				}
				m, err := r.SendTemplate(ctx, recTemplate())
				if err != nil {
					t.Errorf("SendTemplate: %v", err)
					return
				}
				mu.Lock()
				ids[e.ID], ids[m.ID] = true, true
				mu.Unlock()
				_ = r.Emails() // reads race with writes under -race when unguarded
			}
		})
	}
	wg.Wait()

	if got := len(r.Emails()) + len(r.Templates()); got != goroutines*sends*2 {
		t.Errorf("records = %d, want %d", got, goroutines*sends*2)
	}
	if len(ids) != goroutines*sends*2 {
		t.Errorf("distinct IDs = %d, want %d", len(ids), goroutines*sends*2)
	}
}
