package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	backoffMin = 100 * time.Millisecond
	backoffMax = 15 * time.Second
	// backoffJitter spreads the redials of many processes that lost the same broker at the same moment.
	backoffJitter = 0.2
)

// backoffBase is the wait before attempt n (0 is the first) without its jitter: 100 ms, doubling up to 15 s.
func backoffBase(attempt int) time.Duration {
	d := backoffMin
	for range attempt {
		d *= 2
		if d >= backoffMax {
			return backoffMax
		}
	}
	return d
}

// backoff is the wait before attempt n: backoffBase, each ±20%.
func backoff(attempt int) time.Duration {
	return time.Duration(float64(backoffBase(attempt)) * (1 - backoffJitter + 2*backoffJitter*rand.Float64()))
}

// atCap reports whether attempt n waits the slowest pace. A refusal that lasts is logged only from there,
// so it is a line every 15 s or so and never a flood.
func atCap(attempt int) bool { return backoffBase(attempt) >= backoffMax }

// retryCause is the error a retrying line carries: a close or refusal the broker sent is told by its code,
// since its text may name the user; any other failure is told as it came (a network error names an
// address, never the URL).
func retryCause(err error) error {
	var amqpErr *amqp.Error
	if errors.As(err, &amqpErr) && amqpErr.Server {
		return fmt.Errorf("closed by the broker (code %d)", amqpErr.Code)
	}
	return err
}

// errLostWhileDeclaring is the failed attempt of a connection that fell again before it was installed.
var errLostWhileDeclaring = errors.New("connection lost while declaring the topology")

// sleep waits d, and reports false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// supervise is the one goroutine that owns the connection. It runs from Open to Close: it watches the
// session, and when the connection is lost it marks the broker down (calls wait), logs the loss, redials
// with the backoff until it succeeds, and installs the new session. It keeps going while Close waits for
// handlers, so a handler's follow-up Publish can still get through; Close ends it.
//
// The backoff starts over only after a connection lived at least as long as its slowest wait: a broker
// that accepts and drops at once would otherwise be redialed every 100 ms, with a lost and a restored line
// each time.
func (b *Broker) supervise(sess *session) {
	defer b.loops.Done()
	connectedAt := time.Now() // of the connection: reopening the publishing channel does not change it
	attempt := 0
	for {
		cur, cause, ok := b.watch(sess)
		if !ok {
			return
		}
		lostAt := time.Now()
		if lostAt.Sub(connectedAt) >= backoffMax {
			attempt = 0
		}
		cur.pubWentAway(nil) // whoever waits to tell a refusal from a loss: it was a loss
		b.down(cur)
		b.logger.LogAttrs(context.Background(), slog.LevelWarn, "messaging.connection.lost",
			slog.String("host", b.host), slog.Any("error", cause))

		sess, attempt = b.reconnect(attempt)
		if sess == nil {
			return
		}
		connectedAt = time.Now()
		b.logger.LogAttrs(context.Background(), slog.LevelInfo, "messaging.connection.restored",
			slog.String("host", b.host), slog.Duration("downFor", time.Since(lostAt)))
	}
}

// watch waits while the session lives. A publishing channel the broker closed on its own (the exchange was
// deleted, say) is reopened on the same connection, which makes a new session; it returns when the
// connection is lost, with the session it was on and why, or with ok false when Close ended it.
func (b *Broker) watch(sess *session) (cur *session, cause error, ok bool) {
	pubClosed := sess.pubClosed
	reopen := false // the publishing channel is gone and the connection is not
	var retry *time.Timer
	var retryC <-chan time.Time // a failed reopen waits here, so the connection's own loss is still heard
	attempt := 0
	defer func() {
		if retry != nil {
			retry.Stop()
		}
	}()
	for {
		if reopen && retryC == nil {
			if next, err := b.reopenPub(sess); err == nil {
				sess, pubClosed, reopen, attempt = next, next.pubClosed, false, 0
			} else if !sess.conn.IsClosed() {
				retry = time.NewTimer(backoff(attempt))
				retryC = retry.C
				attempt++
			}
		}
		select {
		case <-b.supCtx.Done():
			return sess, nil, false
		case err := <-sess.connClosed:
			return sess, lostCause(err), b.supCtx.Err() == nil
		case err := <-pubClosed:
			sess.pubWentAway(err)
			pubClosed = nil
			reopen = true
		case <-retryC:
			retryC = nil
		}
	}
}

// reopenPub opens the publishing channel again on the live connection, declares the exchange and makes
// every subscription's topology again: the exchange's deletion took its bindings with it, and a publish
// that works while the queues are unbound would be dropped without a word.
func (b *Broker) reopenPub(old *session) (*session, error) {
	pub, err := b.declare(old.conn)
	if err != nil {
		return nil, err
	}
	if err := b.redeclareSubscriptions(old.conn); err != nil {
		_ = pub.Close()
		return nil, err
	}
	next := newSession(old.conn, pub)
	if !b.install(next) {
		_ = pub.Close()
		return nil, errBrokerClosed
	}
	return next, nil
}

// redeclareSubscriptions declares again the topology of every subscription that is running. It declares
// every one, never stopping at a subscription the broker refuses (a queue that was swapped from outside):
// that one is only itself's problem, which its keeper mends or leaves refused, and the others must be bound
// before a publish is let through. It fails only when the connection itself is lost.
func (b *Broker) redeclareSubscriptions(conn *amqp.Connection) error {
	b.mu.Lock()
	subs := make([]*subscription, 0, len(b.subs))
	for _, s := range b.subs {
		if s != nil {
			subs = append(subs, s)
		}
	}
	b.mu.Unlock()
	for _, s := range subs {
		if err := b.declareTopology(conn, s.sub.Queue, s.sub.Topics); err != nil && conn.IsClosed() {
			return err
		}
	}
	return nil
}

// reconnect redials until it has a session installed or Close ended it (nil). attempt is where the backoff
// stands, and the one it reached is returned. The wait before each attempt is the backoff, so a broker that
// is restarting is not hammered; a refusal that lasts (a changed password) is retried at the slowest pace
// and logged once per attempt from there (messaging.connection.retrying).
func (b *Broker) reconnect(attempt int) (*session, int) {
	for ; ; attempt++ {
		if !sleep(b.supCtx, backoff(attempt)) {
			return nil, attempt
		}
		ctx, cancel := context.WithCancel(b.supCtx)
		sess, err := b.connect(ctx)
		cancel() // connect released the socket from ctx: the connection it returned outlives this
		if err != nil {
			b.logRetrying(attempt, err)
			continue
		}
		// Close ends a connection that is dialed and not yet installed, however long it takes to declare.
		stop := context.AfterFunc(b.supCtx, func() { _ = sess.conn.Close() })
		// Every queue's topology before the first Publish: a broker that lost its state would accept a message
		// no queue is bound to, and drop it. A refusal by the broker is left to the keepers, which retry it, so
		// the publishers are not held for it; a connection that fell again is a failed attempt.
		if err := b.redeclareSubscriptions(sess.conn); err != nil {
			stop()
			_ = sess.conn.Close()
			b.logRetrying(attempt, errLostWhileDeclaring)
			continue
		}
		installed := b.install(sess)
		stop()
		if !installed {
			_ = sess.conn.Close()
			return nil, attempt
		}
		return sess, attempt + 1
	}
}

// logRetrying logs a failed redial that waited the slowest pace, unless Close ended the supervisor.
func (b *Broker) logRetrying(attempt int, err error) {
	if !atCap(attempt) || b.supCtx.Err() != nil {
		return
	}
	b.logger.LogAttrs(context.Background(), slog.LevelWarn, "messaging.connection.retrying",
		slog.String("host", b.host), slog.Int("attempt", attempt+1), slog.Any("error", retryCause(err)))
}

// lostCause is the error the lost line carries: a close the broker sent is told by its code, since the
// text it wrote may name the user; a failure of the connection itself is told as it came.
func lostCause(err *amqp.Error) error {
	switch {
	case err == nil:
		return errors.New("connection closed")
	case err.Server:
		return fmt.Errorf("closed by the broker (code %d)", err.Code)
	}
	return err
}
