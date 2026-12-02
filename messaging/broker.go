package messaging

import "context"

// Handler runs on one delivery. Returning nil acknowledges the message; an error sends it to a retry
// or, for a permanent one, to the dead-letter queue. msg.Body is read-only: it is shared with the retry
// or dead letter that may follow, not copied. msg.Headers is never nil, even for a message published
// without headers; it is the handler's own copy, and editing it changes nothing that is sent on.
type Handler func(ctx context.Context, msg Message) error

// Publisher is the sending side of a Broker.
type Publisher interface {
	// Publish returns nil once the broker has the message.
	Publish(ctx context.Context, msg Message) error
}

// Subscriber is the receiving side of a Broker.
type Subscriber interface {
	// Subscribe declares what the queue needs and starts its handlers; ctx bounds only that. The
	// handlers run until Close.
	Subscribe(ctx context.Context, sub Subscription) error
}

// Broker is what an implementation gives a program.
type Broker interface {
	Publisher
	Subscriber
	// Close stops taking messages, waits for running handlers until ctx ends, then releases the
	// connection. A delivery is in flight from the moment a worker takes it to its last acknowledgement
	// or hand-off (retry, dead letter or give-back), and Close waits for all of them. When calls overlap, the earliest deadline ends the handlers and every overlapping
	// call returns ErrShutdownTimeout if a handler was interrupted.
	Close(ctx context.Context) error
}
