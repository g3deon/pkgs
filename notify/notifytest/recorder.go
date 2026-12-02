// Package notifytest holds what a program's tests need to check what it sent: a Recorder that
// stands in for a driver. It lives in the notify module, so a test that uses it pulls in neither
// SMTP nor HTTP.
package notifytest

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/notify"
)

var (
	_ notify.EmailSender    = (*Recorder)(nil)
	_ notify.TemplateSender = (*Recorder)(nil)
)

// Recorder is an EmailSender and a TemplateSender that keeps what it is given instead of sending
// it. The zero Recorder is ready, and it is safe for concurrent use.
//
// A send goes through the same steps as a driver's, in the same order, so a test sees the outcome
// production would: an ended context, then Validate, then the failure set by FailWith, and only then
// the record. A message a real driver would refuse is refused here, and is never recorded.
type Recorder struct {
	mu        sync.Mutex
	emails    []notify.Email
	templates []notify.Template
	failure   error
	// counter is never reset, so a receipt ID is unique for the Recorder's whole life.
	counter int
}

// SendEmail records a deep copy of msg and returns the receipt "recorded-<n>", where n counts every
// recorded message of either kind, starting at 1.
func (r *Recorder) SendEmail(ctx context.Context, msg notify.Email) (notify.Receipt, error) {
	if err := endedBy(ctx); err != nil {
		return notify.Receipt{}, err
	}
	if err := msg.Validate(); err != nil {
		return notify.Receipt{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil {
		return notify.Receipt{}, r.failure
	}
	r.emails = append(r.emails, cloneEmail(msg))
	return r.nextReceipt(), nil
}

// SendTemplate records a deep copy of msg, as SendEmail does.
func (r *Recorder) SendTemplate(ctx context.Context, msg notify.Template) (notify.Receipt, error) {
	if err := endedBy(ctx); err != nil {
		return notify.Receipt{}, err
	}
	if err := msg.Validate(); err != nil {
		return notify.Receipt{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failure != nil {
		return notify.Receipt{}, r.failure
	}
	r.templates = append(r.templates, cloneTemplate(msg))
	return r.nextReceipt(), nil
}

// Emails returns the emails sent so far, in order. The result is a deep copy: changing it changes
// nothing the Recorder holds.
func (r *Recorder) Emails() []notify.Email {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]notify.Email, len(r.emails))
	for i, e := range r.emails {
		out[i] = cloneEmail(e)
	}
	return out
}

// Templates returns the templates sent so far, in order, as a deep copy.
func (r *Recorder) Templates() []notify.Template {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]notify.Template, len(r.templates))
	for i, m := range r.templates {
		out[i] = cloneTemplate(m)
	}
	return out
}

// FailWith makes every later valid send return err unchanged, recording nothing. A nil err restores
// recording.
func (r *Recorder) FailWith(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failure = err
}

// Reset forgets the messages and the failure. The receipt counter keeps counting, so no ID is given
// twice.
func (r *Recorder) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.emails, r.templates, r.failure = nil, nil, nil
}

// nextReceipt must be called with r.mu held.
func (r *Recorder) nextReceipt() notify.Receipt {
	r.counter++
	return notify.Receipt{ID: "recorded-" + strconv.Itoa(r.counter)}
}

// endedBy applies the drivers' rule for a context that has already ended. It is repeated here
// instead of exported by notify because only tests need it.
func endedBy(ctx context.Context) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, notify.ErrTimeout)
	default:
		return fault.Wrap(err, notify.ErrCanceled)
	}
}

func cloneEmail(e notify.Email) notify.Email {
	e.To = slices.Clone(e.To)
	e.Cc = slices.Clone(e.Cc)
	return e
}

func cloneTemplate(m notify.Template) notify.Template {
	m.Body = slices.Clone(m.Body)
	m.Buttons = slices.Clone(m.Buttons)
	return m
}
