package redis

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/valkey-io/valkey-go"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/kvstore"
)

// incrScript is one step on the server: a crash or a lost connection between INCR and PEXPIRE
// cannot leave a counter that never expires. PTTL -1 means "no expiry": the script gives a TTL to a
// counter that lacks one and never extends one that has it, so a window is fixed from its first
// increment. PEXPIRE's NX option would say the same but fails on Redis 6, after INCR has already
// run. replicate_commands comes first because on Redis 5.0 to 6.2 with lua-replicate-commands no,
// PTTL (a "random" command) makes the PEXPIRE after it a refused write, again after INCR has run;
// it is a no-op on Redis 7.0 or later and on Valkey, and the `if` keeps a server that drops the
// deprecated call from breaking every Increment.
const incrScript = `if redis.replicate_commands then redis.replicate_commands() end
local n = redis.call('INCR', KEYS[1])
if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
return n`

// Config is the driver's settings; config fills it.
type Config struct {
	URL string `env:"REDIS_URL" required:"true"` // secret: environment only
}

// Store is a kvstore.Store on a Redis or Valkey server.
type Store struct {
	client valkey.Client
	// incr is built once: it holds the script's SHA-1 for EVALSHA.
	incr   *valkey.Lua
	closed atomic.Bool
}

var _ kvstore.Store = (*Store)(nil)

// Open connects to the server cfg.URL names, checks that it answers and logs kvstore.opened.
func Open(ctx context.Context, cfg Config, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		panic("redis: Open needs a logger")
	}
	opt, host, err := parseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	// A context that has ended makes no connection: the dial would only be closed again.
	if err := ctx.Err(); err != nil {
		return nil, ctxFault(err, "open")
	}
	client, err := connect(ctx, opt)
	if err != nil {
		return nil, classify(ctx, "open", false, err, "", "host", host)
	}
	if _, err := reply(ctx, "open", false, client.Do(ctx, client.B().Ping().Build()), "host", host); err != nil {
		client.Close()
		return nil, err
	}
	logger.InfoContext(ctx, "kvstore.opened", "host", host, "database", strconv.Itoa(opt.SelectDB))
	return &Store{client: client, incr: valkey.NewLuaScript(incrScript)}, nil
}

// parseURL checks the URL with net/url first and then with the client's parser. Neither error is a
// cause: both quote the URL, password included.
func parseURL(raw string) (opt valkey.ClientOption, host string, err error) {
	if raw == "" {
		return opt, "", invalidURL("Empty")
	}
	u, perr := url.Parse(raw)
	if perr != nil || (u.Scheme != "redis" && u.Scheme != "rediss") {
		return opt, "", invalidURL("Invalid URL")
	}
	opt, perr = valkey.ParseURL(raw)
	if perr != nil {
		return opt, "", invalidURL("Invalid URL")
	}
	// Client-side caching is a feature the store does not use.
	opt.DisableCache = true
	// One server, as the package says: without this the client first asks for a cluster's slots, and
	// would run a URL that names a cluster node as a cluster client.
	opt.ForceSingleClient = true
	// The address the client dials, not u.Host: it has the default port 6379 filled in (redis and
	// rediss alike), so the host pair says where the connection went.
	return opt, opt.InitAddress[0], nil
}

func invalidURL(reason string) error {
	return fault.New(kvstore.ErrInvalidConfig, "setting", "URL", "reason", reason)
}

// connect makes the client, which dials and authenticates but takes no context, so ctx is raced
// against it. The goroutine ends when NewClient returns (the client's dial timeout plus its
// handshake at the latest), and closes a client that arrives after ctx has ended.
func connect(ctx context.Context, opt valkey.ClientOption) (valkey.Client, error) {
	type result struct {
		client valkey.Client
		err    error
	}
	done := make(chan result, 1)
	go func() {
		c, err := valkey.NewClient(opt)
		done <- result{c, err}
	}()
	select {
	case r := <-done:
		return r.client, r.err
	case <-ctx.Done():
		go func() {
			if r := <-done; r.err == nil {
				r.client.Close()
			}
		}()
		return nil, ctx.Err()
	}
}

// Close makes every later call fail with kvstore.ErrClosed and closes the connections. Closing
// twice is not an error.
func (s *Store) Close() error {
	if !s.closed.Swap(true) {
		s.client.Close()
	}
	return nil
}

// Get implements kvstore.Store.
func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	const op = "get"
	if err := checkKey(op, key); err != nil {
		return nil, false, err
	}
	if err := s.ready(ctx, op); err != nil {
		return nil, false, err
	}
	// AsBytes does not copy: it views the reply's string, which the client allocated for this reply
	// alone and keeps no other reference to, so the caller owns the bytes in effect and may change
	// them; a copy would cost an allocation for nothing.
	msg, err := s.reply(ctx, op, s.client.Do(ctx, s.client.B().Get().Key(key).Build()))
	if err != nil {
		return nil, false, err
	}
	if msg.IsNil() {
		return nil, false, nil
	}
	if !msg.IsString() {
		return nil, false, s.unexpected(ctx, op)
	}
	v, _ := msg.AsBytes()
	if v == nil {
		v = []byte{}
	}
	return v, true, nil
}

// Set implements kvstore.Store.
func (s *Store) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	const op = "set"
	if err := checkWrite(op, key, value, ttl); err != nil {
		return err
	}
	if err := s.ready(ctx, op); err != nil {
		return err
	}
	// string(value) copies on purpose. valkey.BinaryString would not: a call whose context ends
	// returns while its command is still queued for the writer, so a caller that reuses its buffer
	// then could change what the server stores, and race with the writer.
	cmd := s.client.B().Set().Key(key).Value(string(value)).PxMilliseconds(millis(ttl)).Build()
	msg, err := s.reply(ctx, op, s.client.Do(ctx, cmd))
	if err != nil {
		return err
	}
	if !isOK(msg) {
		return s.unexpected(ctx, op)
	}
	return nil
}

// SetIfAbsent implements kvstore.Store.
func (s *Store) SetIfAbsent(ctx context.Context, key string, value []byte, ttl time.Duration) (bool, error) {
	const op = "setIfAbsent"
	if err := checkWrite(op, key, value, ttl); err != nil {
		return false, err
	}
	if err := s.ready(ctx, op); err != nil {
		return false, err
	}
	// A copy, as in Set.
	cmd := s.client.B().Set().Key(key).Value(string(value)).Nx().PxMilliseconds(millis(ttl)).Build()
	msg, err := s.reply(ctx, op, s.client.Do(ctx, cmd))
	switch {
	case err != nil:
		return false, err
	case msg.IsNil():
		return false, nil
	case isOK(msg):
		return true, nil
	}
	return false, s.unexpected(ctx, op)
}

// Increment implements kvstore.Store.
func (s *Store) Increment(ctx context.Context, key string, ttl time.Duration) (int64, error) {
	const op = "increment"
	if err := checkKey(op, key); err != nil {
		return 0, err
	}
	if err := checkTTL(op, ttl); err != nil {
		return 0, err
	}
	if err := s.ready(ctx, op); err != nil {
		return 0, err
	}
	res := s.incr.Exec(ctx, s.client, []string{key}, []string{strconv.FormatInt(millis(ttl), 10)})
	msg, err := s.reply(ctx, op, res)
	if err != nil {
		return 0, err
	}
	// A string such as "3" would parse, but the script returns an integer and nothing else is its
	// answer.
	n, perr := msg.AsInt64()
	if perr != nil || !msg.IsInt64() {
		return 0, s.unexpected(ctx, op)
	}
	return n, nil
}

// Delete implements kvstore.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	const op = "delete"
	if err := checkKey(op, key); err != nil {
		return err
	}
	if err := s.ready(ctx, op); err != nil {
		return err
	}
	msg, err := s.reply(ctx, op, s.client.Do(ctx, s.client.B().Del().Key(key).Build()))
	if err != nil {
		return err
	}
	if !msg.IsInt64() {
		return s.unexpected(ctx, op)
	}
	return nil
}

// ready is nil when the store is open and the context has not ended, checked in that order.
func (s *Store) ready(ctx context.Context, op string) error {
	if s.closed.Load() {
		return fault.New(kvstore.ErrClosed, "op", op)
	}
	if err := ctx.Err(); err != nil {
		return ctxFault(err, op)
	}
	return nil
}

func (s *Store) reply(ctx context.Context, op string, res valkey.ValkeyResult) (valkey.ValkeyMessage, error) {
	return reply(ctx, op, s.closed.Load(), res)
}

// unexpected is the fault for a reply of a type the command never gets (rule 6), so that no method
// takes a reply it did not understand for success: a SetIfAbsent that did would say "you are
// first".
func (s *Store) unexpected(ctx context.Context, op string) error {
	return classify(ctx, op, s.closed.Load(), errUnexpectedReply, "")
}

// isOK is the simple string a successful SET answers.
func isOK(msg valkey.ValkeyMessage) bool {
	v, err := msg.ToString()
	return err == nil && msg.IsString() && v == "OK"
}

// millis is ttl in whole milliseconds, rounded up: the server keeps milliseconds and refuses PX 0.
// It divides first and adds on a remainder, so it cannot overflow near the longest Duration.
func millis(ttl time.Duration) int64 {
	ms := int64(ttl / time.Millisecond)
	if ttl%time.Millisecond != 0 {
		ms++
	}
	return ms
}

func checkWrite(op, key string, value []byte, ttl time.Duration) error {
	if err := checkKey(op, key); err != nil {
		return err
	}
	if len(value) > kvstore.MaxValueBytes {
		return invalid(op, "Value too large")
	}
	return checkTTL(op, ttl)
}

func checkKey(op, key string) error {
	switch {
	case len(key) == 0:
		return invalid(op, "Empty key")
	case len(key) > kvstore.MaxKeyBytes:
		return invalid(op, "Key too long")
	}
	return nil
}

func checkTTL(op string, ttl time.Duration) error {
	if ttl <= 0 {
		return invalid(op, "TTL not positive")
	}
	return nil
}

func invalid(op, reason string) error {
	return fault.New(kvstore.ErrInvalidArgument, "op", op, "reason", reason)
}
