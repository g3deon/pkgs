// Package redis is the kvstore.Store driver for Redis and Valkey. It targets the protocol (RESP),
// not a vendor: it is tested against Redis 8.12.0 and Valkey 9.2.1, and its test suite was run once
// on Redis 6.2.24. It needs the commands it sends, SET with PX and NX (Redis 2.6.12) and Lua
// scripting with EVALSHA (2.6.0); servers older than 6.2 were not run. It talks to one server
// through github.com/valkey-io/valkey-go v1.0.80, which a benchmark chose over rueidis and go-redis
// (docs/superpowers/specs/2026-12-01-kvstore-design.md, "Results"). Cluster and Sentinel are not
// supported: the client is set to talk to the one server the URL names (ForceSingleClient), so Open
// never asks it for a cluster's slots, and a URL that names a cluster node is still one server.
// Importing kvstore alone never pulls the client in.
//
// It follows every rule in the kvstore package documentation and passes kvstoretest.Run on both
// servers. Open returns a *Store, which implements kvstore.Store, is safe for concurrent use and
// keeps one pipelined connection set, so a program opens one and shares it.
//
// # Settings
//
// Config has one field, URL, read from the environment variable REDIS_URL and required. It is a
// secret (it may hold a password), so it comes from the environment only and has no yaml tag. The
// forms are
//
//	redis://[user:password@]host[:port][/db]
//	rediss://[user:password@]host[:port][/db]
//
// where rediss is TLS, the port defaults to 6379 and db to 0. There are no timeouts or retries in
// Config: the context of each call is the timeout, and the client retries nothing but what it does
// by itself: it retries a Get, which only reads, after a lost connection, with a back-off of up to
// a second, while the next back-off fits before the context's deadline. When it does not, the Get
// returns the connection error as 91006 at once, so it may fail before its deadline (with a 1.5 s
// deadline, after about 0.75 s). A Get whose context has no deadline therefore waits for the server
// to come back instead of failing, so give every call a deadline. Set, SetIfAbsent, Increment and
// Delete are never retried: a write whose answer was lost fails, and is never done twice. There is
// no key prefix: services that share a server use different database numbers or ACL users.
//
// # Open
//
// Open panics, naming the logger, when logger is nil. It checks the URL with net/url and then with
// the client's parser, connects and sends PING with ctx, and returns *Store after logging one line,
// "kvstore.opened" at info level, with the attributes host (the address Open dials: the URL's host
// and port, with 6379 added when the URL has no port, for redis and rediss alike) and database (the
// database number, as a string). Nothing else is logged: no call logs, because the edge logs a
// failure once. The URL is checked first, so an invalid URL is 91008 even when ctx has ended; when
// ctx has ended and the URL is valid, Open returns at once and makes no connection; when ctx ends
// before the connection is made, Open returns at once, and the connection that arrives later is
// closed.
//
// # Commands
//
//	Get          GET
//	Set          SET key value PX ms
//	SetIfAbsent  SET key value NX PX ms
//	Increment    the script below, by EVALSHA (EVAL when the server answers NOSCRIPT)
//	Delete       DEL
//
// A TTL is rounded up to whole milliseconds, as in memory. The script is one step on the server, so
// a crash or a lost connection cannot leave a counter without an expiry; it gives a TTL to a
// counter that has none (one another tool wrote) and never extends one that has it. It starts with
// redis.replicate_commands() because, on Redis 5.0 to 6.2 with lua-replicate-commands no, PTTL
// makes the PEXPIRE after it a refused write, after INCR has run; on Redis 7.0 or later and on
// Valkey the call changes nothing, and the `if` keeps a server that drops it from breaking
// Increment:
//
//	if redis.replicate_commands then redis.replicate_commands() end
//	local n = redis.call('INCR', KEYS[1])
//	if redis.call('PTTL', KEYS[1]) == -1 then redis.call('PEXPIRE', KEYS[1], ARGV[1]) end
//	return n
//
// A flushed script cache (SCRIPT FLUSH) costs one EVAL, not an error. A value sent to the server is
// copied first, so a caller may reuse its buffer as soon as a call returns, even one that failed.
//
// # Faults
//
// Every failure is a fault of module 910, defined in package kvstore. None holds a key, a value,
// the URL, a user name or a password, and a server's error text is never kept as a cause: only its
// error code, as the pair reply, and only when the code is on the list below. A failure is
// classified in this order:
//
//  1. The context has ended, or the client reports that the call ran out of its context's time (its
//     connection deadline can fire an instant before the context's own timer): 91004 ErrCanceled
//     (wraps context.Canceled) or 91005 ErrTimeout (wraps context.DeadlineExceeded), pair op.
//  2. The store is closed: 91003 ErrClosed, pair op.
//  3. The server refused an Increment because the value is not an integer or would overflow:
//     91002 ErrNotCounter, pairs op ("increment") and reason ("Not an integer" or "Overflow"). The
//     value and its expiry are unchanged.
//  4. The server's reply is one of OOM, LOADING, BUSY, MASTERDOWN, READONLY, TRYAGAIN, CLUSTERDOWN,
//     NOAUTH or WRONGPASS: 91006 ErrUnavailable, pairs op and reply. A network or connection error
//     (including end of file) is also 91006, pair op, with the network error as the cause: its text
//     names the address and never the password.
//  5. Any other server reply (WRONGTYPE, NOPERM, ERR...): 91007 ErrCommand, pairs op and reply (the
//     reply's code); no cause.
//  6. Anything else from the client (a reply it cannot parse, or one of a type the command never
//     gets: every method checks it, so a SetIfAbsent never reads an array as "stored"): 91006
//     ErrUnavailable with op only (and host at Open) and no cause, because its text is the client's
//     and is not known to be free of arguments.
//
// The pair reply is always one of these server error codes, and ERR for anything else: ERR,
// WRONGTYPE, NOPERM, NOSCRIPT, EXECABORT, BUSYKEY, MISCONF, NOREPLICAS, NOTBUSY, UNBLOCKED,
// UNKILLABLE, NOGROUP, BUSYGROUP, NOPROTO, CROSSSLOT, MOVED, ASK (all 91007) and, the codes of
// 91006, OOM, LOADING, BUSY, MASTERDOWN, READONLY, TRYAGAIN, CLUSTERDOWN, NOAUTH and WRONGPASS. The
// list is closed because after its code a reply is free text that may repeat the command's
// arguments, and the client removes the code ERR itself: an ERR reply (a command the user may not
// run inside a script, a syntax error) is reported as ERR, never by the first word of its text, so
// "-ERR WRONGPASS x" is 91007 with reply=ERR. A reply with a code that is not on the list is ERR as
// well. The one exception is the connection's own handshake (HELLO, AUTH, SELECT), whose error
// reaches the driver with the code ERR already removed by the client: there an ERR reply whose text
// starts with a listed code is read as that code. The other exception is Increment on Redis 6.2,
// which wraps the error of the script's command in an ERR reply naming the script ("ERR Error
// running script ...: @user_script:2: WRONGTYPE ..."): the word after the script position is the
// reply when it is on the list, so Increment on a list is reply=WRONGTYPE on every server.
//
// Before anything is sent, the arguments, the closed store and the context are checked, in that
// order, as in memory; those refusals are 91001 ErrInvalidArgument (pairs op and reason: "Empty
// key", "Key too long", "Value too large" or "TTL not positive"), 91003 and 91004 or 91005, and
// nothing reaches the server.
//
// Open adds two more. A URL that is empty, does not parse, has a scheme other than redis or rediss,
// or that the client refuses is 91008 ErrInvalidConfig, pairs setting ("URL") and reason ("Empty"
// or "Invalid URL"), no cause; its text is "91008 Invalid key-value store setting setting=URL
// reason=Invalid URL". A connection or PING that fails is classified as above, with the extra pair
// host (the URL's host and port) after op on 91006 and 91007, so an unreachable server is, for
// example, "91006 The key-value store is unavailable op=open host=127.0.0.1:6379: dial tcp
// 127.0.0.1:6379: connect: connection refused" (the network error is the cause), and a wrong
// password is 91006 with reply=WRONGPASS. A TLS handshake that fails because the server's
// certificate is not trusted (the system's roots are used; there is no way to give a CA) is rule 6,
// "op=open host=..." with no cause; one that the server ends by closing the connection is a network
// error, with the cause (EOF). A context that ends first gives 91004 or 91005 with the pair op
// ("open") only, and no host. A failed Open closes the client and returns a nil store.
//
// # When the server is down
//
// Whether a program lets a request through or refuses it when it gets 91006 is its own choice, and
// a revocation check should treat ErrUnavailable as "revoked": fail closed. The call returns by the
// context's deadline, and the store works again once the server is back, with no action from the
// program.
//
// # Usage
//
// A program opens one Store at start-up and passes it as a kvstore.Store, for the three uses the
// kvstore package describes. Here the URL comes from a test run; a program reads it through config
// (REDIS_URL), and passes its own logger.
//
//	ctx := context.Background()
//	// REDIS_URL is the setting a program reads through config; the test run takes a server's URL.
//	url := os.Getenv("REDIS_TEST_URL")
//	if url == "" {
//		url = os.Getenv("VALKEY_TEST_URL")
//	}
//	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
//	store, err := redis.Open(ctx, redis.Config{URL: url}, logger)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer store.Close()
//	id := fmt.Sprint(time.Now().UnixNano()) // a server keeps its keys between runs
//
//	// A rate limit: the window starts at the first attempt and is not extended by the others.
//	for range 3 {
//		n, _ := store.Increment(ctx, "rate:login:"+id, time.Minute)
//		fmt.Println(n)
//	}
//
//	// An idempotency marker: only the first caller with a key does the work.
//	first, _ := store.SetIfAbsent(ctx, "idem:order-"+id, []byte{1}, 24*time.Hour)
//	again, _ := store.SetIfAbsent(ctx, "idem:order-"+id, []byte{1}, 24*time.Hour)
//	fmt.Println(first)
//	fmt.Println(again)
//
//	// A revocation lasts as long as the token would have.
//	_ = store.Set(ctx, "revoked:"+id, []byte{1}, 15*time.Minute)
//	_, revoked, _ := store.Get(ctx, "revoked:"+id)
//	fmt.Println(revoked)
//	// Output:
//	// 1
//	// 2
//	// 3
//	// true
//	// false
//	// true
//
// Runnable example: tests/integration/redis/example_test.go.
package redis
