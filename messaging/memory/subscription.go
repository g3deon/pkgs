package memory

import (
	"slices"
	"sync"

	"go.g3deon.com/pkgs/messaging"
)

// queue is one subscription: the messages waiting for a worker, and the workers. Everything in it is
// guarded by the broker's mutex, which is also the lock of ready.
type queue struct {
	sub   messaging.Subscription
	items []messaging.Message // oldest first
	ready *sync.Cond          // signaled when items gains a message, broadcast when the broker stops
}

func newQueue(b *Broker, sub messaging.Subscription) *queue {
	return &queue{sub: sub, ready: sync.NewCond(&b.mu)}
}

// push adds msg at the tail, or at the head for a requeue, and wakes one worker. The broker's mutex
// is held.
func (q *queue) push(b *Broker, msg messaging.Message, head bool) {
	if head {
		q.items = slices.Insert(q.items, 0, msg)
	} else {
		q.items = append(q.items, msg)
	}
	b.queued++
	q.ready.Signal()
}

// next blocks until a message is waiting and takes it, counting it as running. It returns false once
// the broker is no longer open: consumption ends at the start of Close, not at its end.
func (q *queue) next(b *Broker) (messaging.Message, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for len(q.items) == 0 && b.state == open {
		q.ready.Wait()
	}
	if b.state != open {
		return messaging.Message{}, false
	}
	msg := q.items[0]
	q.items[0] = messaging.Message{} // do not keep the body alive through the slice's backing array
	q.items = q.items[1:]
	b.queued--
	b.running++
	return msg, true
}

// work is one of the subscription's Concurrency workers. Process returns only after the handler does,
// so the number of workers is the cap on running handlers.
func (q *queue) work(b *Broker) {
	defer b.workers.Done()
	for {
		msg, ok := q.next(b)
		if !ok {
			return
		}
		out := messaging.Process(b.stop, b.cfg, q.sub, msg)
		b.settle(q, msg, out)
	}
}
