package rabbitmq

import (
	"context"
	"errors"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging"
)

// moveTimeout bounds one move, so a broker that stops answering fails the delivery back to the queue
// instead of holding a worker forever.
const moveTimeout = 30 * time.Second

var (
	errUnroutable = errors.New("the move was not routed to a queue")
	errNacked     = errors.New("the broker refused the move")
)

// mover sends a delivery's copy to a delay queue or the dead-letter queue. It has a channel of its own,
// in confirm mode with a return notification, and moves one at a time: the return of a move is read
// after its confirmation, so two moves at once could not tell whose return it was.
type mover struct {
	b   *Broker
	sub messaging.Subscription // what its topology is declared from again

	mu      sync.Mutex // serializes moves, and guards the fields below
	ch      *amqp.Channel
	returns chan amqp.Return
}

func newMover(b *Broker, sub messaging.Subscription, conn *amqp.Connection) (*mover, error) {
	m := &mover{b: b, sub: sub}
	if err := m.open(conn); err != nil {
		return nil, err
	}
	return m, nil
}

// open makes the channel on conn. The mutex is held, or the mover is not shared yet.
func (m *mover) open(conn *amqp.Connection) error {
	ch, err := conn.Channel()
	if err != nil {
		return m.b.unavailable(err)
	}
	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return m.b.unavailable(err)
	}
	m.ch = ch
	// RabbitMQ sends basic.return before basic.ack, and amqp091-go hands the return to this buffered
	// channel before it processes the ack, so after a confirmation a non-blocking read says whether
	// the move was routed.
	m.returns = ch.NotifyReturn(make(chan amqp.Return, 1))
	return nil
}

// discard closes the channel after an attempt that did not end cleanly, so a late return or
// confirmation of it can never be taken for the next move's. The next attempt opens a new one.
func (m *mover) discard() {
	if m.ch != nil {
		_ = m.ch.Close()
		m.ch, m.returns = nil, nil
	}
}

func (m *mover) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.discard()
}

// move sends msg to the default exchange with the routing key key (the name of a delay queue or of
// the dead-letter queue), mandatory and persistent, and returns once the broker confirmed it and
// routed it to a queue. When it was refused or not routed (its queue was deleted), it declares the
// subscription's topology again and tries once more; when that fails too, the error says why and the
// caller gives the delivery back to the work queue, which still holds it.
func (m *mover) move(key string, msg messaging.Message) error {
	ctx, cancel := context.WithTimeout(context.Background(), moveTimeout)
	defer cancel()
	m.mu.Lock()
	defer m.mu.Unlock()

	first := m.send(ctx, key, msg)
	if first == nil {
		return nil
	}
	conn, err := m.b.liveConn()
	if err != nil {
		return err
	}
	if err := m.b.declareTopology(conn, m.sub); err != nil {
		return err
	}
	return m.send(ctx, key, msg)
}

// send is one attempt. The mutex is held.
func (m *mover) send(ctx context.Context, key string, msg messaging.Message) error {
	if m.ch == nil || m.ch.IsClosed() {
		m.discard()
		// The connection of now, not the one the subscription began on: that one may be gone.
		conn, err := m.b.liveConn()
		if err != nil {
			return err
		}
		if err := m.open(conn); err != nil {
			return err
		}
	}
	// Nothing from an earlier move may be taken for this one's return. A closed returns channel is not
	// an empty one: amqp091-go v1.17.0 marks a channel closed before it closes its NotifyReturn
	// channels, so the channel can close after the IsClosed check above, and a read of a closed channel
	// never blocks, so it would spin here forever with the mutex held.
	for drained := false; !drained; {
		select {
		case _, ok := <-m.returns:
			if !ok {
				return m.closedChannel()
			}
		default:
			drained = true
		}
	}
	confirmation, err := m.ch.PublishWithDeferredConfirmWithContext(ctx, "", key, true, false, toPublishing(msg))
	if err != nil {
		m.discard()
		return m.b.unavailable(err)
	}
	acked, err := confirmation.WaitContext(ctx)
	if err != nil {
		m.discard()
		return m.b.unavailable(err)
	}
	if !acked {
		m.discard()
		return errNacked
	}
	select {
	case _, ok := <-m.returns:
		if !ok {
			// Closed, not returned: the channel went down after the confirmation, and nothing says
			// whether the move was routed. The caller gives the delivery back, which may leave a copy.
			return m.closedChannel()
		}
		return errUnroutable
	default:
		return nil
	}
}

// closedChannel discards the channel whose returns closed under a move and is the move's failure. The
// mutex is held.
func (m *mover) closedChannel() error {
	m.discard()
	return m.b.unavailable(amqp.ErrClosed)
}
