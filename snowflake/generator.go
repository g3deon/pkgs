package snowflake

import (
	"sync"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// Config is the generator's section of a program's configuration; config fills it. The node has no
// default: two processes that both defaulted to 0 would make the same IDs.
type Config struct {
	Node int `env:"SNOWFLAKE_NODE" yaml:"node" required:"true"`
}

// Generator makes IDs for one node. Safe for concurrent use.
type Generator struct {
	mu   sync.Mutex
	node int64
	// epoch is the ID epoch as a time.Time that carries the monotonic reading of the instant New ran,
	// so time.Since(epoch) never reads the wall clock: a clock stepped back or forward by an operator
	// or NTP cannot repeat or skip a millisecond.
	epoch    time.Time
	last     int64
	sequence int64
}

// New refuses a node outside 0..1023 (ErrInvalidNode) and a clock outside the IDs' range (ErrClock).
func New(cfg Config) (*Generator, error) {
	if cfg.Node < 0 || cfg.Node > maxNode {
		return nil, fault.New(ErrInvalidNode, "node", cfg.Node, "max", maxNode)
	}
	start := time.Now()
	epoch := start.Add(time.UnixMilli(epochMillis).Sub(start))
	if now := time.Since(epoch).Milliseconds(); now < 0 || now > maxMillis {
		return nil, clockFault(start, epoch)
	}
	return &Generator{node: int64(cfg.Node), epoch: epoch, last: -1}, nil
}

// Next returns the next ID, greater than every ID this generator returned before. It panics with an
// ErrClock fault once the 41 bits of time run out (2080-07-10T17:30:30.208Z): the port has no error to
// return, and an ID that wrapped would collide with an old one.
func (g *Generator) Next() int64 {
	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Since(g.epoch).Milliseconds()
	if now < g.last { // a monotonic clock never goes back; kept so a bug never reuses a pair
		now = g.last
	}
	if now == g.last {
		g.sequence = (g.sequence + 1) & maxSequence
		if g.sequence == 0 {
			for now <= g.last { // sleep, never spin: the bubble's clock and the CPU both need it
				time.Sleep(time.Until(g.epoch.Add(time.Duration(g.last+1) * time.Millisecond)))
				now = time.Since(g.epoch).Milliseconds()
			}
		}
	} else {
		g.sequence = 0
	}
	if now > maxMillis {
		// The anchor's time, not a fresh time.Now(): the wall clock is read once, in New.
		panic(clockFault(g.epoch.Add(time.Duration(now)*time.Millisecond), g.epoch))
	}
	g.last = now
	return now<<timeShift | g.node<<sequenceBits | g.sequence
}

// clockFault is ErrClock with the time the generator saw and the range it can make IDs in.
func clockFault(now, epoch time.Time) error {
	until := epoch.Add(time.Duration(maxMillis) * time.Millisecond)
	return fault.New(ErrClock,
		"now", now.UTC().Format(time.RFC3339Nano),
		"from", epoch.UTC().Format(time.RFC3339Nano),
		"until", until.UTC().Format(time.RFC3339Nano),
	)
}
