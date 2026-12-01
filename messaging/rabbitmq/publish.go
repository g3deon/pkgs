package rabbitmq

import (
	"context"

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
func (b *Broker) Publish(ctx context.Context, msg messaging.Message) error {
	msg, err := messaging.PrepareMessage(msg)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return endedContext("publish", err)
	}
	s, err := b.current(ctx, "publish")
	if err != nil {
		return err
	}
	confirmation, err := s.pub.PublishWithDeferredConfirmWithContext(ctx, b.cfg.Exchange, msg.Topic, false, false, toPublishing(msg))
	if err != nil {
		return b.publishFailed(ctx, err)
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		return endedContext("publish", err)
	}
	if acked {
		return nil
	}
	if s.pub.IsClosed() {
		// amqp091 marks every pending confirmation as not acked when its channel closes, so this is
		// a lost connection and not a refusal. Task 7 sends the message again on the next connection.
		return b.publishFailed(ctx, amqp.ErrClosed)
	}
	return fault.New(messaging.ErrPublish, "topic", msg.Topic, "reason", reasonNacked)
}

// publishFailed is the fault of a publish the connection could not carry: the broker's own Close, a
// context that ended, or a lost connection.
func (b *Broker) publishFailed(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return endedContext("publish", ctxErr)
	}
	if b.isClosed() {
		return fault.New(messaging.ErrClosed, "op", "publish")
	}
	return b.unavailable(err)
}

// reasonNacked is the only reason of ErrPublish: the broker refused the message.
const reasonNacked = "nacked"
