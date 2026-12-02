package messagingtest

import (
	"bytes"
	"context"
	"maps"
	"sync"

	"go.g3deon.com/pkgs/messaging"
)

// Recorder is a Publisher that keeps what is published, for a use case's unit tests. Err, when set, is
// returned by Publish instead, and nothing is kept. Its zero value is ready to use, and it is safe for
// concurrent use, but Err must be set before the first Publish.
//
// It keeps the message exactly as given: it does not validate it or fill an empty ID, since what a
// test wants to see is what its use case published.
type Recorder struct {
	Err error

	mu       sync.Mutex
	messages []messaging.Message
}

// Publish keeps a copy of msg, or returns Err when it is set. It ignores ctx: a recorder never waits.
func (r *Recorder) Publish(_ context.Context, msg messaging.Message) error {
	if r.Err != nil {
		return r.Err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, cloneMessage(msg))
	return nil
}

// Messages returns what was published, in publish order. They are copies: changing one changes
// nothing the recorder holds.
func (r *Recorder) Messages() []messaging.Message {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]messaging.Message, len(r.messages))
	for i, msg := range r.messages {
		out[i] = cloneMessage(msg)
	}
	return out
}

// cloneMessage shares neither the body nor the headers with msg. A nil stays nil.
func cloneMessage(msg messaging.Message) messaging.Message {
	msg.Body = bytes.Clone(msg.Body)
	msg.Headers = maps.Clone(msg.Headers)
	return msg
}
