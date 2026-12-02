// Package objectstore keeps bytes under a key behind one interface, Store, so a use case depends on
// the port and never on a library or on where the files are: memory in tests, a directory on a
// developer's machine or a single server, an S3-compatible bucket in production. Both directions
// stream: a Put reads a body of unknown length, a Get returns a reader, and no driver but memory
// holds a whole object in RAM.
//
// # Modules
//
// This module holds the interface, the key and content-type rules, the faults, the in-memory store
// (objectstore/memory) and the conformance suite every driver passes (objectstore/objectstoretest).
// The drivers are modules of their own, so importing this one pulls in no driver's library:
// go.g3deon.com/pkgs/objectstore/local keeps objects in a directory, and
// go.g3deon.com/pkgs/objectstore/s3 in any S3-compatible store.
//
// # Keys
//
// Every method of every driver validates its key with ValidateKey (the order of checks is under
// Behaviour). A key is refused with ErrInvalidKey, whose "argument" pair is "key" and whose "reason" pair is the first rule broken, in
// this order: "Empty"; "Too long" (over MaxKeyBytes, 1024 bytes); "Invalid UTF-8"; "Control
// character" (U+0000 to U+001F, U+007F, U+0080 to U+009F); "Backslash"; "Leading slash"; "Trailing
// slash"; "Empty segment" (a //); "Dot segment" (a segment . or ..); "Segment too long" (a segment
// over MaxSegmentBytes, 255 bytes). Drivers add two reasons of their own: "Segment too long for a
// directory" (local) and "Refused by the store" (s3).
//
// Everything else is allowed: spaces, %, #, ?, ~, uppercase and any Unicode. Keys are compared as
// bytes, so "A" and "a" are two keys, and so are "é" written in NFC and in NFD.
//
// ValidatePrefix applies the same rules to a List prefix ("" is every object) with "argument"
// "prefix", except that the last segment may be partial: it is not checked for . and .., and "Empty"
// and "Trailing slash" do not apply. A prefix matches keys by bytes: "a/b" matches "a/bc".
//
// A key appears in error pairs and logs, because debugging needs it, so a key never holds personal
// data (an email, a name, a user's file name): use IDs. A key that fails validation never appears.
//
// A key and a key under it ("a" and "a/b") are not meant to coexist: memory and local refuse the
// second with ErrKeyConflict, and s3 does not check. Never rely on either behaviour.
//
// # Content types
//
// A Put without a content type stores DefaultContentType (application/octet-stream). Any other must be
// at most MaxContentTypeBytes (255) bytes of printable ASCII (0x20 to 0x7E), not starting or ending
// with a space, that mime.ParseMediaType reads as type/subtype. It is stored and returned as given,
// parameters included ("text/plain; charset=utf-8"); surrounding spaces are refused because HTTP
// drops them from a header, so a driver over HTTP could not return them. Nothing is sniffed from the bytes: guessing a type from an upload is
// how HTML ends up served from one. A refusal is ErrInvalidContentType with the "reason" pair "Too
// long", "Not printable ASCII" or "Not a media type", never the value.
//
// # Info
//
// Put returns the Key, the Size (the bytes read), the ContentType and the ETag; Modified is zero.
// Get and Stat fill every field. List fills Key, Size and Modified, and leaves ContentType and ETag
// empty. The ETag is opaque: it is not empty, has no quotes, and changes when the content changes
// (it may change when it does not). Modified is UTC; S3 keeps seconds, so never compare it below a
// second.
//
// # Behaviour
//
// Put replaces what a key held atomically: readers see the old object or the new one, never part of
// either, and a failed Put leaves the old one. Get reports ErrNotFound itself, never from the first
// Read. Delete of a key that holds nothing is not an error. List yields in byte order of the keys, at
// any depth, as an iter.Seq2[Info, error]: an invalid prefix or a finished context yields one error and
// stops, and a store that changes while it is listed yields every key that stays exactly once. A
// driver skips objects whose keys its rules refuse (a "folder" object "dir/" that another writer put
// in a bucket, a file no key escapes to), so every key List yields is one the other methods accept.
//
// Order of checks: every call validates its arguments first (the key or prefix, then the content
// type) and only then checks the context, so an invalid key with a canceled context is ErrInvalidKey.
// A context that ends during a call returns ErrCanceled or ErrTimeout, wrapping the context's error
// whatever the driver's library said, and the reader Get returns stays bound to the context. When the body of a Put fails, Put returns ErrBodyRead wrapping
// the reader's error and stores nothing.
//
// # Usage
//
// A program depends on Store and is handed a driver at startup; memory is the fake of its tests.
// The same code is in tests/units/objectstore/example_test.go, which runs with the unit suite.
//
//	ctx := context.Background()
//	store := memory.New()
//
//	info, err := store.Put(ctx, "invoices/2127372066616274945.pdf", strings.NewReader("%PDF-1.7"), objectstore.PutOptions{ContentType: "application/pdf"})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(info.Size, info.ContentType)
//
//	body, _, err := store.Get(ctx, "invoices/2127372066616274945.pdf")
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer body.Close()
//	text, err := io.ReadAll(body)
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(string(text))
//
//	_, err = store.Stat(ctx, "invoices/missing.pdf")
//	fmt.Println(fault.Is(err, objectstore.ErrNotFound))
//
//	for info, err := range store.List(ctx, "invoices/") {
//		if err != nil {
//			fmt.Println(err)
//			return
//		}
//		fmt.Println(info.Key)
//	}
//	// Output:
//	// 8 application/pdf
//	// %PDF-1.7
//	// true
//	// invoices/2127372066616274945.pdf
//
// # Faults
//
// Every failure is a fault of module 914. The pairs are those of each line below, and no line has
// more. "op" is one of Put, Get, Stat, Delete, List or Read (a failed Read of a Get's reader), or
// Open for a failure inside ErrOpen; "key" or "prefix" names what the call was about, and an
// "op" of Open has neither. "errorCode" is the S3 server's own code, present only when the server
// answered with one; "status" is its HTTP status, present only when it answered. The pair is not
// called "code" because fault keeps that key for its own number. None carries a refused key, a
// refused content type, a setting's value, a secret, an access key ID or object bytes; a valid key
// does appear.
//
//	91401 ErrInvalidKey         InvalidArgument     pairs argument ("key" or "prefix"), reason; never the key
//	91402 ErrInvalidContentType InvalidArgument     pair reason; never the value
//	91403 ErrNotFound           NotFound            pair key
//	91404 ErrKeyConflict        FailedPrecondition  pair key
//	91405 ErrBodyRead           InvalidArgument     pair key; wraps the body's error
//	91406 ErrCanceled           Canceled            pairs op, key or prefix; wraps the context's error
//	91407 ErrTimeout            DeadlineExceeded    pairs op, key or prefix; wraps the context's error
//	91408 ErrUnavailable        Unavailable         pairs op, key or prefix, and errorCode, status when the server answered (s3); wraps
//	91409 ErrAccessDenied       Internal            pairs op, key or prefix, and errorCode, status when the server answered (s3); wraps; the program's credentials or permissions were refused
//	91410 ErrStorage            Internal            pairs op, key or prefix, and reason (local) or errorCode, status when the server answered (s3); wraps; anything else
//	91411 ErrInvalidConfig      InvalidArgument     pairs setting (the Go field's name), reason; never the value
//	91412 ErrOpen               Internal            local: pairs root, reason (when it has one); s3: pairs bucket, host; wraps the cause
//
// The first five can come from a client's input and may reach it as they are. ErrCanceled and
// ErrTimeout come from the caller's own context. ErrInvalidConfig and ErrOpen stop startup and never
// reach a client. ErrUnavailable, ErrAccessDenied and ErrStorage are the program's and reach clients as
// Unavailable or Internal. ErrAccessDenied is Internal on purpose: refused credentials are a
// misconfiguration, never a client's 403.
package objectstore
