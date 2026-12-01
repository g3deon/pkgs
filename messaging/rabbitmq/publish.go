package rabbitmq

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

// Publish returns nil once the broker confirmed the message, which for a quorum queue means a majority
// of replicas have it. A topic no queue is bound to is accepted and dropped by the broker, so Publish
// returns nil for it too: the producer's request does not depend on a consumer being deployed.
//
// The checks run in this order: the message as messaging.PrepareMessage says (ErrInvalidMessage), ctx
// (ErrCanceled or ErrTimeout, pair "op" "publish"), the broker's state (ErrClosed). When ctx ends while
// the confirmation is awaited, the message may still reach the queues. ctx is not consulted by a write
// the broker's flow control (a memory alarm) holds back: that wait is bound only by the connection.
//
// A lost connection is not a failure of the call. While the broker is disconnected Publish waits for the
// next connection until ctx ends (ErrCanceled or ErrTimeout with the pair "reason" "waiting for the
// broker"), and a message whose confirmation was lost with the connection is sent again on the next one,
// with the same ID: it may reach the queues twice, which a consumer that deduplicates on the ID absorbs.
//
// A publishing channel the broker closes while the connection lives is not the connection's loss. The
// publish that was waiting for its confirmation then fails with the broker's refusal, in fixed words and
// never the broker's text: ErrTopology with the pair "exchange" and the reason "not found" for a deleted
// exchange; ErrPublish with the pair "reason" "access refused" or "refused by the broker" for the rest. The
// broker opens the channel again, redeclares the exchange and the subscriptions' queues, and the next
// Publish works.
func (b *Broker) Publish(ctx context.Context, msg messaging.Message) error {
	msg, err := messaging.PrepareMessage(msg)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return endedContext("publish", err)
	}
	var failed *session
	for {
		s, err := b.liveSession(ctx, "publish", failed)
		if err != nil {
			return err
		}
		resend, err := b.publishOn(ctx, s, msg)
		if !resend {
			return err
		}
		failed = s
	}
}

// publishOn is one attempt on s. resend says the message did not get a verdict because s was lost, so the
// caller sends it again on another session.
func (b *Broker) publishOn(ctx context.Context, s *session, msg messaging.Message) (resend bool, err error) {
	confirmation, err := s.pub.PublishWithDeferredConfirmWithContext(ctx, b.cfg.Exchange, msg.Topic, false, false, toPublishing(msg))
	if err != nil {
		return b.notSent(ctx, s, err)
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		return false, endedContext("publish", err)
	}
	if acked {
		return false, nil
	}
	return b.notAcked(ctx, s, msg)
}

// notSent classifies a publish that failed before the broker had it: nothing was written, or the write
// failed, so sending it again cannot duplicate it.
func (b *Broker) notSent(ctx context.Context, s *session, err error) (bool, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, endedContext("publish", ctxErr)
	}
	if b.isClosed() {
		return false, fault.New(messaging.ErrClosed, "op", "publish")
	}
	// A failed write tells the connection to shut down from another goroutine, so the flags may lag the
	// error: a network error is a lost connection that is about to be seen.
	if s.conn.IsClosed() || s.pub.IsClosed() || networkError(err) {
		return true, nil
	}
	return false, b.unavailable(err)
}

// notAcked classifies a confirmation that came back not acked. amqp091 marks every pending confirmation
// as not acked when its channel closes, so it is a nack only if the channel is still open. A closed
// connection is a lost one. A channel closed under a live connection says why: by the broker (a refusal)
// or not (a loss all the same).
func (b *Broker) notAcked(ctx context.Context, s *session, msg messaging.Message) (bool, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, endedContext("publish", ctxErr)
	}
	if b.isClosed() {
		return false, fault.New(messaging.ErrClosed, "op", "publish")
	}
	// The connection is marked closed before its channels are, so this order cannot take a loss for a
	// refusal.
	if s.conn.IsClosed() {
		return true, nil
	}
	if !s.pub.IsClosed() {
		return false, fault.New(messaging.ErrPublish, "topic", msg.Topic, "reason", reasonNacked)
	}
	select {
	case <-s.pubGone:
	case <-ctx.Done():
		return false, endedContext("publish", ctx.Err())
	}
	if s.pubErr == nil || !s.pubErr.Server {
		return true, nil
	}
	return false, b.refused(msg.Topic, s.pubErr)
}

// refused is the fault of a publish the broker answered by closing the channel, in fixed words.
func (b *Broker) refused(topic string, err *amqp.Error) error {
	switch err.Code {
	case amqp.NotFound:
		return b.topologyError(err, "exchange", b.cfg.Exchange)
	case amqp.AccessRefused:
		return fault.New(messaging.ErrPublish, "topic", topic, "reason", reasonAccessRefused)
	}
	return fault.New(messaging.ErrPublish, "topic", topic, "reason", reasonRefused)
}

// networkError reports whether err is the network's: the write failed, which closes the connection.
func networkError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET)
}

// reasonNacked is the reason of an ErrPublish for a message the broker nacked, on a channel that stayed open.
// The others are reasonAccessRefused and reasonRefused.
const reasonNacked = "nacked"
