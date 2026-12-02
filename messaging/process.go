package messaging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime/debug"
	"strconv"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// Action is what an implementation does with a delivery once its handler has run.
type Action int

const (
	Ack        Action = iota + 1 // the handler succeeded
	Retry                        // send Outcome.Message to the queue again after Outcome.Delay
	DeadLetter                   // send Outcome.Message to the queue's dead-letter queue
	Requeue                      // shutdown interrupted the handler: give the delivery back, uncounted
)

// String is "ack", "retry", "deadLetter" or "requeue", the words a log line uses for the action.
func (a Action) String() string {
	switch a {
	case Ack:
		return "ack"
	case Retry:
		return "retry"
	case DeadLetter:
		return "deadLetter"
	case Requeue:
		return "requeue"
	}
	return "Action(" + strconv.Itoa(int(a)) + ")"
}

// The values of HeaderReason.
const (
	reasonPermanent = "permanent"
	reasonExhausted = "exhausted"
)

// Outcome is Process's decision about one delivery.
type Outcome struct {
	Action  Action
	Delay   time.Duration // Retry only
	Message Message       // Retry and DeadLetter: what to send, Attempt and headers already set
	Err     error         // what the handler's failure is logged as (nil for Ack)
}

// Process runs sub's handler on one delivery and says what to do with it, so every implementation
// applies the same rules. ctx is the subscriber's: it is canceled when Close's deadline passes. cfg
// must come from Config.Resolve. It panics on a subscription without a handler, a wiring bug.
//
// Process returns only after the handler does, whatever happens, so an implementation that starts
// Process in Concurrency goroutines never runs more handlers than that. The handler runs in the
// calling goroutine, with a deadline of cfg.HandlerTimeout and a recover.
//
// The decision, in this order:
//
//   - The handler returned nil: Ack, even when ctx ended meanwhile, since the work is done.
//   - It failed and ctx is done: Requeue. The shutdown caused the failure, not the message, so it is
//     neither counted nor dead-lettered.
//   - It failed after its own deadline, with ctx alive: the error is wrapped in ErrHandlerTimeout,
//     unless it is permanent (below) or the recovered panic, which keep their meaning: a late
//     Permanent still dead-letters and a late panic still reports 90810.
//   - The error is permanent (see Permanent) or an InvalidArgument fault: DeadLetter, reason
//     "permanent".
//   - Attempt is below the number of attempts, len(delays)+1: Retry after delays[Attempt-1], with
//     Attempt+1. The delays are sub.RetryDelays, or cfg.RetryDelays when the subscription has none.
//   - Otherwise DeadLetter, reason "exhausted".
//
// A message whose Attempt is below 1 (a foreign producer) is taken as attempt 1. A panic is
// ErrPanic and is retried like any error. The handler gets its own copy of Headers, never nil even for a
// message without headers, so its edits never reach the Outcome; Body is shared with it, not copied, and a handler must not write to it. The
// Message of an Outcome never shares Headers or Body with msg. A dead letter carries msg as delivered
// plus HeaderReason, HeaderQueue and HeaderError, the number of the error's fault code (12 for a
// plain error): only the number, never the text, the pairs or a stack, which stay in Outcome.Err for
// the log. A Retry carries none of those three, even when the delivery arrived with them.
func Process(ctx context.Context, cfg Config, sub Subscription, msg Message) Outcome {
	if sub.Handler == nil {
		panic("messaging: Process needs a handler")
	}
	attempt := max(msg.Attempt, 1)
	msg.Attempt = attempt
	delays := cfg.RetryDelays
	if len(sub.RetryDelays) > 0 {
		delays = sub.RetryDelays
	}

	// The handler gets its own Headers, so what it edits never reaches the retry or the dead letter.
	// Body is shared, not copied, to save up to 1 MiB per delivery: a handler must not write to it.
	given := msg
	given.Headers = maps.Clone(msg.Headers)
	if given.Headers == nil {
		// Never nil in a handler: a write to a nil map panics, and only on the implementations that
		// delivered it so.
		given.Headers = make(map[string]string)
	}
	timedOut, err := runHandler(ctx, cfg.HandlerTimeout, sub.Handler, given)
	switch {
	case err == nil:
		return Outcome{Action: Ack}
	case ctx.Err() != nil:
		return Outcome{Action: Requeue, Err: err}
	case timedOut && !isPermanent(err) && fault.CodeOf(err) != ErrPanic:
		// A failure that says more than "ran out of time" keeps its meaning when it comes back late.
		err = fault.Wrap(err, ErrHandlerTimeout, "timeout", cfg.HandlerTimeout.String())
	}

	switch {
	case isPermanent(err):
		return deadLetter(sub, msg, reasonPermanent, err)
	case attempt <= len(delays):
		next := copyMessage(msg)
		next.Attempt = attempt + 1
		// Dead-letter headers that came with the delivery are not this message's: it is not dead.
		delete(next.Headers, HeaderReason)
		delete(next.Headers, HeaderError)
		delete(next.Headers, HeaderQueue)
		return Outcome{Action: Retry, Delay: delays[attempt-1], Message: next, Err: err}
	}
	return deadLetter(sub, msg, reasonExhausted, err)
}

// runHandler calls h with a deadline of timeout. A panic comes back as an ErrPanic fault. timedOut
// says the handler's own deadline had passed when it returned, which is not the same as the parent
// context ending.
func runHandler(ctx context.Context, timeout time.Duration, h Handler, msg Message) (timedOut bool, err error) {
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			err = fault.New(ErrPanic, "panic", fmt.Sprint(v), "stack", string(debug.Stack()))
		}
		// Read the deadline after the handler's return and before cancel runs.
		timedOut = err != nil && errors.Is(hctx.Err(), context.DeadlineExceeded)
	}()
	err = h(hctx, msg)
	return
}

func deadLetter(sub Subscription, msg Message, reason string, err error) Outcome {
	dead := copyMessage(msg)
	if dead.Headers == nil {
		dead.Headers = make(map[string]string, 3)
	}
	dead.Headers[HeaderReason] = reason
	dead.Headers[HeaderQueue] = sub.Queue
	dead.Headers[HeaderError] = strconv.Itoa(fault.CodeOf(err).Number())
	return Outcome{Action: DeadLetter, Message: dead, Err: err}
}

// copyMessage shares neither Headers nor Body with msg. A nil map stays nil: a dead letter makes its own.
func copyMessage(msg Message) Message {
	msg.Headers = maps.Clone(msg.Headers)
	msg.Body = bytes.Clone(msg.Body)
	return msg
}
