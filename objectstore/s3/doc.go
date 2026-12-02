// Package s3 is an objectstore.Store that keeps objects in an S3-compatible bucket: AWS S3,
// Cloudflare R2 or MinIO, any server that speaks the S3 protocol. It is built on minio-go, which a
// benchmark chose (the AWS SDK's uploader holds more of a stream in memory than the 32 MiB the
// conformance suite allows); no minio-go type appears in the API.
//
// # Usage
//
// The example in tests/units/objectstore/s3/example_test.go needs a server, so it is compiled and
// never run (it has no output):
//
//	ctx := context.Background()
//	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
//
//	store, err := s3.Open(ctx, s3.Config{
//		Endpoint:        "http://127.0.0.1:9000",
//		Bucket:          "uploads",
//		AccessKeyID:     "minioadmin",
//		SecretAccessKey: s3.NewSecret("minioadmin"),
//		PathStyle:       true,
//	}, logger)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer store.Close()
//
//	info, err := store.Put(ctx, "reports/2026-12.csv", strings.NewReader("id,total\n1,10\n"), objectstore.PutOptions{ContentType: "text/csv"})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(info.Key, info.Size)
//
// Open validates the settings, builds the client and checks the bucket with one HEAD request; it
// never creates the bucket. A bucket that does not exist, a refused credential or a server that
// cannot be reached is objectstore.ErrOpen with the pairs "bucket" and "host", wrapping the fault of
// the cause (objectstore.ErrAccessDenied, ErrUnavailable, ErrCanceled, ErrTimeout, or ErrStorage for
// a missing bucket). A nil logger panics. Open logs objectstore.opened (info: driver s3, bucket, host)
// and nothing per call; host is the endpoint's host and port only (s3.amazonaws.com for an empty
// Endpoint). Close drops the idle connections and never fails; calls after it still work, on new
// connections.
//
// # Memory
//
// A Put does not know the length of its body. It reads up to one part (PartSizeMiB) into a buffer that
// grows from 32 KiB and never beyond one part. If the body ends within it, the object goes in a
// single PUT; so an object under one part costs about its own size in memory and one request. A
// longer body becomes a multipart upload of parts of PartSizeMiB, Concurrency of them in flight. The
// library allocates all Concurrency part buffers in one piece when the upload starts, while the first
// part is still in memory until it has been copied into them, so a large Put holds up to
// Concurrency + 1 parts for that moment and Concurrency parts after it, never the object. Measured
// with the defaults (8 MiB and 2) on a 64 MiB Put: 16.4 MiB of live heap after a collection, and up
// to 24 MiB when the heap is sampled without one. PartSizeMiB x Concurrency is at most 256 MiB (the
// allocation is not bounded by what the body needs). A body of exactly one part cannot be told from a
// longer one until it is read, and becomes a multipart upload of one part. An object of unknown length
// is at most PartSizeMiB x 10 000 bytes (S3's limit of parts): about 78 GiB with the default part. A
// failed Put aborts its multipart upload, also when the context ended; the library gives the abort a
// minute of its own, so a canceled Put against a store that hangs may return up to a minute after its
// deadline. The bytes of an upload that was cut by a crash stay in the bucket, so give the bucket a
// lifecycle rule that aborts incomplete multipart uploads after a day or two.
//
// A Get is one GET request whose answer holds both the Info and the body, so they are of the same
// version of the object even if a Put replaces the key meanwhile, and a missing key is ErrNotFound
// from Get itself. The reader streams the body from the connection and is bound to the context of
// the Get; the caller closes it. A failed Read is a fault with the pair "op" Read, never
// ErrNotFound. A List pages through ListObjectsV2 in the caller's
// goroutine, so breaking out of the loop stops the paging at once and leaves nothing running; a
// listing whose context ends between two pages yields the context's fault, never a short listing that
// looks complete. A List skips an object whose key objectstore.ValidateKey refuses, which another
// writer may have put in the bucket (the AWS console's "Create folder" writes a zero-byte "dir/"):
// every key it yields is one Get, Stat and Delete accept, as local skips a file no key escapes to. The
// skipped objects stay in the bucket, and a program that must see them lists the bucket with the
// library or a console. A prefix whose last segment is "." or ".." ("a/.", which lists "a/.hidden"),
// which MinIO refuses, is listed from the prefix cut at its last "/" and filtered here by the whole
// prefix, so it yields the same keys in the same order as any other.
//
// The ETag is the store's own, without quotes: an MD5 in hex for an object stored in one PUT, and
// "<md5>-<parts>" for a multipart one. The ContentType of Get and Stat is what the store holds; an
// object that was not stored by this driver and has none reports DefaultContentType. List fills no
// ContentType or ETag. Modified is UTC to the second in every call (S3 keeps seconds): Get and Stat
// take the store's Last-Modified header, and List cuts the listing's timestamp, which MinIO gives in
// milliseconds.
//
// # Retries
//
// A request is tried 3 times in all, waiting up to one second between tries, and the caller's context
// bounds it anyway. What is tried again is minio-go's own rule, which the driver does not change: an
// answer with the status 408, 429, 499, 500, 502, 503, 504 or 520, or with one of the codes
// RequestError, RequestTimeout, Throttling, ThrottlingException, RequestLimitExceeded,
// RequestThrottled, InternalError, ExpiredToken, ExpiredTokenException, SlowDown, SlowDownWrite or
// SlowDownRead, and a request that failed before an answer (a refused or dropped connection, a
// timeout of the request itself) unless the caller's context ended. ExpiredToken is in the list
// although it ends as objectstore.ErrAccessDenied. Nothing else is tried again, and a request whose
// body cannot be rewound is sent once. The mapping to faults below does not depend on it.
//
// # Errors
//
// The context's own fault (objectstore.ErrCanceled, ErrTimeout) wins over what the store said; in a
// Put the body's error (objectstore.ErrBodyRead) comes next and the store's last. What the store
// answers becomes:
//
//	NoSuchKey, NotFound, a 404 without a code (Get, Stat)  objectstore.ErrNotFound, pair key
//	AccessDenied, SignatureDoesNotMatch, InvalidAccessKeyId,
//	  ExpiredToken, InvalidToken, any 401 or 403           objectstore.ErrAccessDenied
//	SlowDown, ServiceUnavailable, InternalError,
//	  RequestTimeout, any 500, 502, 503 or 504, a network
//	  failure, a body cut short                            objectstore.ErrUnavailable
//	KeyTooLongError, InvalidObjectName,
//	  XMinioInvalidObjectName, XMinioInvalidResourceName   objectstore.ErrInvalidKey, reason "Refused by the store"
//	anything else (NoSuchBucket after Open, EntityTooLarge...)  objectstore.ErrStorage
//
// ErrCanceled, ErrTimeout, ErrAccessDenied, ErrUnavailable and ErrStorage carry the pair "op" (Put,
// Get, Stat, Delete, List or Read) and "key" or "prefix"; inside ErrOpen they carry "op" Open and no
// key. The others carry only their own pairs: ErrNotFound "key", ErrInvalidKey "argument" and
// "reason", ErrBodyRead "key", ErrOpen "bucket" and "host", ErrInvalidConfig "setting" and "reason".
// ErrAccessDenied, ErrUnavailable and ErrStorage add "errorCode" (the store's code) and "status" when the server
// answered. The pair is not named "code" because fault keeps that key for its own number. Delete of a
// key the store does not have is nil. A HEAD answer (a Stat's, and Open's check of the bucket) has no
// body, so it has "status" and no "errorCode", its cause is a fixed text, and it is mapped by the
// status alone: 404 is ErrNotFound for a Stat and a missing bucket (ErrStorage) for Open, 401 and 403
// are ErrAccessDenied, 500, 502, 503 and 504 are ErrUnavailable, any other is ErrStorage; the library's
// own code and message for a HEAD answer, which it makes up, are dropped, a Stat's ErrNotFound
// included. An answer whose body is not an S3 error document (a proxy's HTML page, which may echo the
// request's headers) has "status" and no "errorCode", and its cause is a fixed text, never the body.
// Neither the secret nor the access key ID is ever in an error or a log, and a key the store refuses is
// not in the fault.
//
// # Servers
//
// Tested against MinIO. AWS S3 and Cloudflare R2 (Region "auto", Endpoint
// "https://<account>.r2.cloudflarestorage.com") speak the same protocol and are untested. The store
// does not check that a key and a key under it ("a" and "a/b") do not coexist: S3 has no directories,
// so both are objects; never rely on it.
//
// # Settings
//
// Config is the store's section of a program's configuration and carries the tags config reads. Each
// setting has an environment variable and a key in the stage file's YAML:
//
//	Endpoint         OBJECTSTORE_S3_ENDPOINT           endpoint         (empty: AWS S3 for the region)
//	Region           OBJECTSTORE_S3_REGION             region           (default us-east-1)
//	Bucket           OBJECTSTORE_S3_BUCKET             bucket           (required)
//	AccessKeyID      OBJECTSTORE_S3_ACCESS_KEY_ID      accessKeyID      (required)
//	SecretAccessKey  OBJECTSTORE_S3_SECRET_ACCESS_KEY  secretAccessKey  (required)
//	PathStyle        OBJECTSTORE_S3_PATH_STYLE         pathStyle        (default false: the library chooses)
//	PartSizeMiB      OBJECTSTORE_S3_PART_SIZE_MIB      partSizeMiB      (default 8)
//	Concurrency      OBJECTSTORE_S3_CONCURRENCY        concurrency      (default 2)
//
// PathStyle true puts the bucket in the URL's path ("host/bucket/key"), which MinIO and most
// self-hosted stores need. False leaves the choice to the library: the bucket in the host name for AWS,
// Google and Aliyun, except a bucket with dots over https (a wildcard certificate does not cover it),
// and in the path for any other server.
//
// The tags are fixed, so one program cannot load two Config sections from the environment (to use
// two buckets, load the second from the stage file only, or build its Config by hand).
//
// # The secret
//
// SecretAccessKey is a Secret, which prints "[REDACTED]" through every fmt verb except %p (which prints
// only an address), json, and log/slog's
// JSON and text handlers, whether it is printed alone or as a field of a struct, exported or not
// (a Config kept in a server's unexported field is safe to log whole). Secret is a struct around a
// pointer to the text, not a string type, for that last case: fmt cannot call a method on an
// unexported field and prints what is inside, which here is an address. A program builds one with
// NewSecret, and the driver reads it with Reveal; config fills it from the environment, or from the
// stage file where it is sealed (enc:v1:..., made by `g3 seal` under the purpose
// config.Purpose("storage.secretAccessKey") for a Config under the key storage) and opened by config.
// A Secret refuses a sealed text that reaches it from the environment, as config refuses one in a
// string field: objectstore.ErrInvalidConfig with "setting" SecretAccessKey and "reason" Sealed text,
// whoever calls UnmarshalText, and never the text; Open refuses the same text in a Secret that
// NewSecret built, before any request. A plain secret in a stage file is forbidden by the repository's rules.
//
// # Validation
//
// A zero Region, PartSizeMiB or Concurrency takes its default; then a setting out of range is
// objectstore.ErrInvalidConfig with the pairs "setting" (the Go field's name) and "reason", never the
// value. The reasons:
//
//	Endpoint         Not a URL, Not http or https, Has credentials, Has a path
//	                 (empty, or a scheme and a host with no user info, no path but "/", no query, no fragment)
//	Region           Not a region                         ([a-z0-9-], 1 to 32 bytes)
//	Bucket           Empty, Not a bucket name             (3 to 63 bytes of [a-z0-9.-], a letter or digit at both ends)
//	AccessKeyID      Empty, Too long, Not printable ASCII (1 to 128 bytes)
//	SecretAccessKey  Empty, Sealed text                   (a text holding "enc:", which only a stage file may seal)
//	PartSizeMiB      below the minimum, above the maximum (5 to 5120, S3's part limits)
//	Concurrency      below the minimum, above the maximum (1 to 64), and
//	                 Part size times concurrency above 256 MiB (PartSizeMiB x Concurrency at most 256, checked last)
package s3
