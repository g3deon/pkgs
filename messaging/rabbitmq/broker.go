package rabbitmq

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	// expiredCloseTimeout bounds Close when its context has already ended: the caller said
	// it has no time left, so the connection's goodbye gets a moment, not closeTimeout.
	expiredCloseTimeout = 100 * time.Millisecond
)

// The reasons of a refused URL or exchange, fixed words: the parser's own error may quote the URL, and
// the URL holds the password.
const (
	reasonEmpty          = "empty"
	reasonMalformed      = "malformed"
	reasonReservedPrefix = "reserved prefix"
)

// session is a live connection and the one channel, in confirm mode, that every Publish uses. It never
// changes: a new connection, or only a new publishing channel on the same connection (the broker closed
// the old one), is a new session, and a call that failed on one waits for another.
type session struct {
	conn *amqp.Connection
	pub  *amqp.Channel

	// connClosed and pubClosed are the NotifyClose of the connection and of pub. Only the supervisor
	// reads them, so a notification is read once.
	connClosed chan *amqp.Error
	pubClosed  chan *amqp.Error

	// pubGone closes once pubErr says why pub closed (nil: no error came with it). A publish whose
	// confirmation was lost waits on it to tell a refusal from a lost connection.
	pubGone chan struct{}
	pubErr  *amqp.Error
	gone    sync.Once
}

// newSession registers the close notifications before anyone can lose them: a connection or channel
// already closed closes the channel it is given.
func newSession(conn *amqp.Connection, pub *amqp.Channel) *session {
	return &session{
		conn:       conn,
		pub:        pub,
		connClosed: conn.NotifyClose(make(chan *amqp.Error, 1)),
		pubClosed:  pub.NotifyClose(make(chan *amqp.Error, 1)),
		pubGone:    make(chan struct{}),
	}
}

// pubWentAway records why the publishing channel closed, once.
func (s *session) pubWentAway(err *amqp.Error) {
	s.gone.Do(func() {
		s.pubErr = err
		close(s.pubGone)
	})
}

// state is where the broker is in its life; it only moves forward.
type state int

const (
	open    state = iota // Publish and Subscribe work and handlers are fed
	closing              // Close began: Subscribe is refused, Publish is accepted, nothing is taken
	closed               // Close finished: Publish and Subscribe are refused
)

// Broker is a messaging.Broker on RabbitMQ. It is safe for concurrent use.
type Broker struct {
	cfg    Config // resolved: no zero field
	logger *slog.Logger
	// host (host:port) and vhost name the broker in faults and logs; they are never secret.
	host, vhost string
	uri         amqp.URI // parsed once: the supervisor dials with it again

	// stop is the handlers' context. It ends only when a Close deadline passes: a handler never sees
	// the shutdown otherwise, since Close waits for it.
	stop     context.Context
	stopFunc context.CancelFunc
	workers  sync.WaitGroup
	inFlight atomic.Int64 // deliveries a worker holds: from its receipt to its last ack, nack or reject

	// closingCtx ends when Close begins: the subscriptions' keepers stop restoring consumers. supCtx ends
	// when Close has finished with the handlers: the supervisor stops redialing and a dial in progress is
	// cut. loops counts the goroutines that are not workers (supervisor, keepers, the declarations of a
	// Subscribe), which Close waits for.
	closingCtx  context.Context
	closingFunc context.CancelFunc
	supCtx      context.Context
	supFunc     context.CancelFunc
	loops       sync.WaitGroup

	mu    sync.Mutex
	state state
	sess  *session                 // nil while the connection is down
	moved chan struct{}            // closed, and replaced, whenever sess changes or the broker closes
	subs  map[string]*subscription // by queue; nil while its Subscribe is still declaring

	// Set by the first Close and read by the calls that overlap it: done closes when that Close has
	// finished, cut when a deadline ended the handlers, and cutErr is then what every Close returns.
	done   chan struct{}
	cut    chan struct{}
	cutErr error
}

var _ messaging.Broker = (*Broker)(nil)

// Open connects to the broker cfg.URL names (amqp or amqps), declares the durable topic exchange and
// returns a Broker. A zero field of cfg takes its default; a setting out of range is ErrInvalidConfig
// with the pair "setting" ("URL", "Exchange", "Concurrency", "HandlerTimeout" or "RetryDelays") and a
// fixed "reason", never the value. A broker that cannot be reached, or refuses the login, is
// ErrUnavailable with the pairs "host" and "vhost", wrapping a network error as it came and a refusal of
// the handshake as a fixed reason (never the broker's text, which may name the user); an exchange that exists
// with other arguments is ErrTopology with the pair "exchange". An ended ctx is ErrCanceled or
// ErrTimeout (pair "op" "open"), also while the exchange is being declared. The URL, the user and the password never appear in an error or a log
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
		uri:    uri,
		subs:   make(map[string]*subscription),
		moved:  make(chan struct{}),
	}
	b.stop, b.stopFunc = context.WithCancel(context.Background())
	b.closingCtx, b.closingFunc = context.WithCancel(context.Background())
	b.supCtx, b.supFunc = context.WithCancel(context.Background())
	sess, err := b.connect(ctx)
	if err != nil {
		b.stopFunc()
		b.closingFunc()
		b.supFunc()
		return nil, err
	}
	b.sess = sess
	b.loops.Add(1)
	go b.supervise(sess)
	logger.InfoContext(ctx, "messaging.broker.opened", "host", b.host, "exchange", cfg.Exchange)
	return b, nil
}

// connect dials, declares the exchange and switches to confirm mode, bounded by ctx the way Open
// documents; on success the session is ready, and on failure nothing stays open. The supervisor calls it
// again after a loss, with a ctx that Close cancels.
func (b *Broker) connect(ctx context.Context) (*session, error) {
	conn, disarm, err := b.dial(ctx, b.uri)
	if err != nil {
		return nil, err
	}
	// ctx keeps its hold on the socket until the exchange is declared and confirm mode is on, so a broker
	// that goes silent after the handshake still lets ctx end Open. It is released before the caller's
	// cancel can close the connection that is returned.
	pub, err := b.declare(conn)
	interrupted := !disarm() // after this ctx no longer closes the connection: Close does
	if ctxErr := endedBy(ctx); err != nil && ctxErr != nil {
		// The socket was closed under the declaration, which surfaces as a closed-connection error.
		_ = conn.Close()
		return nil, endedContext("open", ctxErr)
	}
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if interrupted {
		_ = conn.Close()
		return nil, endedContext("open", ctx.Err())
	}
	return newSession(conn, pub), nil
}

// Close stops taking messages, waits for the deliveries in flight until ctx ends, and releases the
// connection.
//
//   - Closing: Subscribe is refused (ErrClosed) and Publish is still accepted, since a running handler
//     may publish a follow-up event. The consumers are canceled, and the deliveries already prefetched
//     but not started go back to their queues, uncounted.
//   - A delivery is in flight from the moment a worker receives it to its last acknowledgement, nack
//     or reject: its handler, its move to a delay queue or the dead-letter queue and the acknowledgement
//     after it, or the nack of one given back. Close waits for every delivery in flight, and their
//     handlers' contexts end only if ctx does first.
//   - If ctx ends before they have returned, their contexts are canceled, the connection is released and
//     Close returns ErrShutdownTimeout wrapping ctx's error, with the pair "inFlight" (the deliveries in
//     flight; with none, an ended ctx is no failure, and Close never returns nil while one is). RabbitMQ
//     redelivers what was left unacknowledged; a handler that ignores its context runs on, and its late
//     acknowledgement is lost and logged (messaging.message.ackFailed).
//   - Closes that overlap: the earliest deadline ends the handlers, and every Close call that overlaps
//     returns ErrShutdownTimeout (the same fault, wrapping the context error of the call whose deadline
//     it was) if any handler was interrupted, also one whose own ctx has not ended. A call never returns
//     nil for handlers another call's deadline cut. The connection is released, and the closing line
//     logged, once.
//   - Closed: Publish and Subscribe return ErrClosed. A Close that does not overlap one in progress,
//     made after the first returned, returns nil.
//
// Releasing the connection ends by ctx's deadline. Without a deadline in ctx it takes at most 5 s, and
// when ctx has already ended (canceled, or past its deadline), at most 100 ms.
func (b *Broker) Close(ctx context.Context) error {
	b.mu.Lock()
	switch b.state {
	case closed:
		b.mu.Unlock()
		return nil
	case closing:
		done := b.done
		b.mu.Unlock()
		return b.joinClose(ctx, done)
	}
	b.state = closing
	b.done, b.cut = make(chan struct{}), make(chan struct{})
	subs := make([]*subscription, 0, len(b.subs))
	for _, s := range b.subs {
		if s != nil { // nil: a Subscribe still declaring, which notices the state and starts nothing
			subs = append(subs, s)
		}
	}
	b.mu.Unlock()
	b.closingFunc() // the keepers stop restoring consumers

	for _, s := range subs {
		s.stopTaking()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for _, s := range subs {
			s.cancel()
		}
		b.workers.Wait()
	}()

	select {
	case <-drained:
	case <-b.cut: // another Close call's deadline ended the handlers
	case <-ctx.Done():
		b.cutHandlers(ctx)
	}
	b.mu.Lock()
	b.state = closed
	shutdown := b.cutErr
	sess := b.sess // the latest: the supervisor installs none once the state is closed
	b.changedLocked()
	b.mu.Unlock()
	b.stopFunc()
	b.supFunc() // the supervisor stops, and a redial in progress is cut

	deadline := closeDeadline(ctx)
	// The connection is released whether or not its goodbye is answered, so a failure here, after the
	// handlers drained, is not Close's. A connection that is down has nothing to release.
	if sess != nil {
		_ = sess.conn.CloseDeadline(deadline)
	}
	b.waitLoops(deadline)
	b.logger.InfoContext(ctx, "messaging.broker.closed", "host", b.host, "exchange", b.cfg.Exchange)
	close(b.done)
	return shutdown
}

// closeDeadline is when releasing the connection must be over: ctx's deadline; a moment from now when
// ctx has ended (canceled, or its deadline passed); closeTimeout from now when ctx has neither.
func closeDeadline(ctx context.Context) time.Time {
	now := time.Now()
	if ctx.Err() != nil {
		// A canceled context without a deadline (a signal's) has no time left either.
		return now.Add(expiredCloseTimeout)
	}
	d, ok := ctx.Deadline()
	switch {
	case !ok:
		return now.Add(closeTimeout)
	case d.After(now):
		return d
	}
	return now.Add(expiredCloseTimeout)
}

// waitLoops waits for the supervisor, the keepers and the declarations of a Subscribe to end, which they
// do once the connection is closed, until deadline: a goroutine stuck past it ends with the process and
// is not Close's to wait for.
func (b *Broker) waitLoops(deadline time.Time) {
	ended := make(chan struct{})
	go func() {
		b.loops.Wait()
		close(ended)
	}()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-ended:
	case <-timer.C:
	}
}

// joinClose is a Close that began while another one was waiting. It returns when that one has
// finished, with what it found; if its own ctx ends first, its deadline may be the one that ends the
// handlers.
func (b *Broker) joinClose(ctx context.Context, done <-chan struct{}) error {
	select {
	case <-done:
	case <-ctx.Done():
		b.cutHandlers(ctx)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cutErr
}

// cutHandlers is what a Close deadline does: cancel the handlers' contexts and, if any delivery is in
// flight, record ErrShutdownTimeout for every Close call to return. Only the first deadline records.
// With none in flight there is nothing the deadline cut short: the workers are idle or leaving.
func (b *Broker) cutHandlers(ctx context.Context) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopFunc()
	if inFlight := b.inFlight.Load(); inFlight > 0 && b.cutErr == nil {
		b.cutErr = fault.Wrap(ctx.Err(), messaging.ErrShutdownTimeout, "inFlight", inFlight)
		close(b.cut)
	}
}

// errBrokerClosed is what session returns for a broker whose Close finished.
var errBrokerClosed = errors.New("the broker is closed")

// reasonWaiting is the pair "reason" of a call whose ctx ended while it waited for the connection.
const reasonWaiting = "waiting for the broker"

// session is a live session other than after (nil: any), waiting for the supervisor to make one while the
// connection is down. It returns ctx's error when ctx ends first and errBrokerClosed once Close finished.
// A caller that failed on a session passes it as after: the supervisor may not have noticed the loss yet,
// and the same dead session must not be handed back.
func (b *Broker) session(ctx context.Context, after *session) (*session, error) {
	for {
		b.mu.Lock()
		if b.state == closed {
			b.mu.Unlock()
			return nil, errBrokerClosed
		}
		if b.sess != nil && b.sess != after {
			s := b.sess
			b.mu.Unlock()
			return s, nil
		}
		changed := b.moved
		b.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// liveSession is session for a call of the API: the broker's closing and the end of ctx are faults of op.
func (b *Broker) liveSession(ctx context.Context, op string, after *session) (*session, error) {
	s, err := b.session(ctx, after)
	if err == nil {
		return s, nil
	}
	if errors.Is(err, errBrokerClosed) {
		return nil, fault.New(messaging.ErrClosed, "op", op)
	}
	return nil, endedWaiting(op, err)
}

// install makes s the live session, unless Close finished: then it reports false and s is the caller's
// to release.
func (b *Broker) install(s *session) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == closed {
		return false
	}
	b.sess = s
	b.changedLocked()
	return true
}

// down marks the connection as lost: calls wait for the next session. It does nothing if s is no longer
// the live one.
func (b *Broker) down(s *session) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sess == s {
		b.sess = nil
		b.changedLocked()
	}
}

// changedLocked wakes everyone waiting in session. The mutex is held.
func (b *Broker) changedLocked() {
	close(b.moved)
	b.moved = make(chan struct{})
}

// liveConn is the connection a move or a redeclaration uses now, not the one a subscription began on.
func (b *Broker) liveConn() (*amqp.Connection, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sess == nil {
		return nil, b.unavailable(amqp.ErrClosed)
	}
	return b.sess.conn, nil
}

func (b *Broker) isClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state == closed
}

// unavailable is the fault of a connection that failed or was refused.
func (b *Broker) unavailable(err error) error {
	return fault.Wrap(err, messaging.ErrUnavailable, "host", b.host, "vhost", b.vhost)
}

// dial opens the connection, bounded by ctx for both the TCP connect and the AMQP handshake. The
// library's recovery stays off: the broker has its own loop. On success it also returns disarm, which
// ends ctx's hold on the socket (a canceled ctx closes it until then) and reports whether ctx had not
// fired yet; the caller calls it once the connection is set up.
func (b *Broker) dial(ctx context.Context, uri amqp.URI) (*amqp.Connection, func() bool, error) {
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
	if err != nil {
		if stop != nil {
			stop()
		}
		if ctxErr := endedBy(ctx); ctxErr != nil {
			return nil, nil, endedContext("open", ctxErr)
		}
		return nil, nil, b.unavailable(handshakeCause(err))
	}
	return conn, stop, nil
}

// The reasons of a refused handshake, fixed words: the broker's own text may name the user ("access to
// vhost refused for user ...").
const (
	reasonCredentials = "username or password not allowed"
	reasonMechanism   = "no shared authentication mechanism"
	reasonVhost       = "no access to this vhost"
	reasonRefused     = "refused by the broker"
)

// handshakeCause is the cause an unavailable fault carries for err, the failure of the dial. An AMQP
// refusal of the handshake becomes a fixed reason; a network error carries no secret and stays.
func handshakeCause(err error) error {
	var amqpErr *amqp.Error
	if !errors.As(err, &amqpErr) {
		return err
	}
	switch {
	case errors.Is(err, amqp.ErrCredentials):
		return errors.New(reasonCredentials)
	case errors.Is(err, amqp.ErrSASL):
		return errors.New(reasonMechanism)
	case errors.Is(err, amqp.ErrVhost), amqpErr.Code == amqp.NotAllowed:
		return errors.New(reasonVhost)
	}
	return errors.New(reasonRefused)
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
		return nil, b.topologyError(err, "exchange", b.cfg.Exchange)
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

// endedWaiting is the fault of a call whose ctx ended while it waited for the connection: like
// endedContext, with the pair "reason" "waiting for the broker".
func endedWaiting(op string, err error) error {
	code := messaging.ErrCanceled
	if errors.Is(err, context.DeadlineExceeded) {
		code = messaging.ErrTimeout
	}
	return fault.Wrap(err, code, "op", op, "reason", reasonWaiting)
}
