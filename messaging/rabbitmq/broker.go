package rabbitmq

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/messaging"
)

const (
	// defaultHandshakeTimeout is amqp091-go's own bound for the TCP and AMQP handshakes. A custom Dial
	// gets no bound from the library, so Open sets one from ctx and, without a deadline, this.
	defaultHandshakeTimeout = 30 * time.Second
	// closeTimeout bounds Close when its context has no deadline.
	closeTimeout = 5 * time.Second
)

// The reasons of a refused URL or exchange, fixed words: the parser's own error may quote the URL, and
// the URL holds the password.
const (
	reasonEmpty          = "empty"
	reasonMalformed      = "malformed"
	reasonReservedPrefix = "reserved prefix"
)

// session is the live connection and the one channel, in confirm mode, that every Publish uses.
type session struct {
	conn *amqp.Connection
	pub  *amqp.Channel
}

// Broker is a messaging.Broker on RabbitMQ. It is safe for concurrent use.
type Broker struct {
	cfg    Config // resolved: no zero field
	logger *slog.Logger
	// host (host:port) and vhost name the broker in faults and logs; they are never secret.
	host, vhost string

	mu     sync.Mutex
	closed bool
	sess   *session
}

var _ messaging.Broker = (*Broker)(nil)

// Open connects to the broker cfg.URL names (amqp or amqps), declares the durable topic exchange and
// returns a Broker. A zero field of cfg takes its default; a setting out of range is ErrInvalidConfig
// with the pair "setting" ("URL", "Exchange", "Concurrency", "HandlerTimeout" or "RetryDelays") and a
// fixed "reason", never the value. A broker that cannot be reached, or refuses the login, is
// ErrUnavailable with the pairs "host" and "vhost" wrapping the dial's error; an exchange that exists
// with other arguments is ErrTopology with the pair "exchange". An ended ctx is ErrCanceled or
// ErrTimeout (pair "op" "open"). The URL, the user and the password never appear in an error or a log
// line, and nothing stays open when Open fails. It panics on a nil logger, a wiring bug.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Broker, error) {
	if logger == nil {
		panic("rabbitmq: Open needs a *slog.Logger")
	}
	resolved, err := cfg.Config.Resolve()
	if err != nil {
		return nil, err
	}
	cfg.Config = resolved
	uri, err := parseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	if cfg.Exchange == "" {
		cfg.Exchange = defaultExchange
	}
	if err := checkExchange(cfg.Exchange); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, endedContext("open", err)
	}

	b := &Broker{
		cfg:    cfg,
		logger: logger,
		host:   net.JoinHostPort(uri.Host, strconv.Itoa(uri.Port)),
		vhost:  uri.Vhost,
	}
	conn, err := b.dial(ctx, uri)
	if err != nil {
		return nil, err
	}
	pub, err := b.declare(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	b.sess = &session{conn: conn, pub: pub}
	logger.InfoContext(ctx, "messaging.broker.opened", "host", b.host, "exchange", cfg.Exchange)
	return b, nil
}

// Subscribe is not built yet.
func (b *Broker) Subscribe(ctx context.Context, sub messaging.Subscription) error {
	return fault.New(fault.Unimplemented)
}

// Close marks the broker closed, so Publish and Subscribe return ErrClosed, and releases the
// connection, which ends its channels. ctx bounds the connection's closing; without a deadline it takes
// at most 5 s. A Close after the first returns nil.
func (b *Broker) Close(ctx context.Context) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	s := b.sess
	b.mu.Unlock()

	deadline := time.Now().Add(closeTimeout)
	if d, ok := ctx.Deadline(); ok {
		deadline = d
	}
	// A connection that is already gone answers ErrClosed, which is what Close wants anyway.
	err := s.conn.CloseDeadline(deadline)
	b.logger.InfoContext(ctx, "messaging.broker.closed", "host", b.host, "exchange", b.cfg.Exchange)
	if err != nil && !errors.Is(err, amqp.ErrClosed) {
		return b.unavailable(err)
	}
	return nil
}

// current is the live session, or the fault of the call that cannot have one. ctx is for the wait that
// a lost connection will need.
func (b *Broker) current(_ context.Context, op string) (*session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, fault.New(messaging.ErrClosed, "op", op)
	}
	return b.sess, nil
}

func (b *Broker) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

// unavailable is the fault of a connection that failed or was refused.
func (b *Broker) unavailable(err error) error {
	return fault.Wrap(err, messaging.ErrUnavailable, "host", b.host, "vhost", b.vhost)
}

// dial opens the connection, bounded by ctx for both the TCP connect and the AMQP handshake. The
// library's recovery stays off: the broker has its own loop.
func (b *Broker) dial(ctx context.Context, uri amqp.URI) (*amqp.Connection, error) {
	timeout := defaultHandshakeTimeout
	if uri.ConnectionTimeout > 0 {
		timeout = time.Duration(uri.ConnectionTimeout) * time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	// Dial runs inside DialConfig, on this goroutine, so stop needs no lock.
	var stop func() bool
	config := amqp.Config{Dial: func(network, addr string) (net.Conn, error) {
		dialCtx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		var dialer net.Dialer
		c, err := dialer.DialContext(dialCtx, network, addr)
		if err != nil {
			return nil, err
		}
		// The deadline covers the handshakes; the library clears it once the connection is open.
		if err := c.SetDeadline(deadline); err != nil {
			_ = c.Close()
			return nil, err
		}
		// A canceled ctx mid-handshake closes the socket, which fails the handshake at once.
		stop = context.AfterFunc(ctx, func() { _ = c.Close() })
		return c, nil
	}}
	conn, err := amqp.DialConfig(b.cfg.URL, config)
	// After the handshake ctx no longer closes the connection: Close does.
	interrupted := stop != nil && !stop()
	if err != nil {
		if ctxErr := endedBy(ctx); ctxErr != nil {
			return nil, endedContext("open", ctxErr)
		}
		return nil, b.unavailable(err)
	}
	if interrupted {
		_ = conn.Close()
		return nil, endedContext("open", ctx.Err())
	}
	return conn, nil
}

// declare opens the publishing channel, declares the exchange and puts the channel in confirm mode.
func (b *Broker) declare(conn *amqp.Connection) (*amqp.Channel, error) {
	pub, err := conn.Channel()
	if err != nil {
		return nil, b.unavailable(err)
	}
	if err := pub.ExchangeDeclare(b.cfg.Exchange, amqp.ExchangeTopic, true, false, false, false, nil); err != nil {
		// The broker answered with a refusal (the exchange exists with another type, or the user may not
		// declare it); anything else is the connection.
		if amqpErr := (*amqp.Error)(nil); errors.As(err, &amqpErr) && amqpErr.Server {
			return nil, fault.Wrap(err, messaging.ErrTopology, "exchange", b.cfg.Exchange)
		}
		return nil, b.unavailable(err)
	}
	if err := pub.Confirm(false); err != nil {
		return nil, b.unavailable(err)
	}
	return pub, nil
}

// parseURL checks the URL as amqp091-go reads it and returns the parsed form. ParseURI itself refuses a
// scheme other than amqp and amqps. A refusal has a fixed reason and no cause.
func parseURL(rawURL string) (amqp.URI, error) {
	if rawURL == "" {
		return amqp.URI{}, invalidSetting("URL", reasonEmpty)
	}
	uri, err := amqp.ParseURI(rawURL)
	if err != nil {
		return amqp.URI{}, invalidSetting("URL", reasonMalformed)
	}
	return uri, nil
}

// checkExchange refuses a name the broker cannot use: one that breaks messaging's name rule, or the
// "amq." prefix RabbitMQ reserves.
func checkExchange(name string) error {
	switch {
	case !messaging.ValidName(name):
		return invalidSetting("Exchange", reasonMalformed)
	case strings.HasPrefix(name, "amq."):
		return invalidSetting("Exchange", reasonReservedPrefix)
	}
	return nil
}

func invalidSetting(setting, reason string) error {
	return fault.New(messaging.ErrInvalidConfig, "setting", setting, "reason", reason)
}

// endedBy is ctx's error, also when its deadline has passed but its timer has not fired yet: an I/O
// timeout set from that deadline can land a moment first.
func endedBy(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d, ok := ctx.Deadline(); ok && !time.Now().Before(d) {
		return context.DeadlineExceeded
	}
	return nil
}

// endedContext is the fault of a call whose ctx ended: canceled or timed out, wrapping ctx's error.
func endedContext(op string, err error) error {
	code := messaging.ErrCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		code = messaging.ErrTimeout
	}
	return fault.Wrap(err, code, "op", op)
}
