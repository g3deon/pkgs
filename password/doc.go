// Package password stores passwords as a slow, salted, memory-hard hash, so a stolen database is
// expensive to attack. The hash is Argon2id (RFC 9106, the winner of the Password Hashing
// Competition) on golang.org/x/crypto/argon2.
//
// The stored text is the standard PHC string, so another tool can read it:
//
//	$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>
//
// with m in KiB, t the iterations and p the threads, and the salt (16 random bytes) and the key (32
// bytes) in standard base64 without padding. Verify reads the parameters from the stored text, so
// hashes made with older settings keep working, and NeedsRehash says which of them are weaker than
// the current settings.
//
// Config is the hasher's section of a program's configuration: it has env, yaml and default tags, so
// config fills it with the rest of the settings (PASSWORD_MEMORY_KIB, PASSWORD_ITERATIONS,
// PASSWORD_THREADS and PASSWORD_MAX_CONCURRENT). A zero field, including an explicit 0 in the
// environment or the YAML file, takes the default. The defaults are OWASP's minimum profile (19 MiB,
// 2 iterations, 1 thread) and at most 4 hashes at once. New refuses a setting out of range with
// ErrInvalidConfig, whose "setting" pair is "Memory", "Iterations" or "MaxConcurrent" and whose
// "reason" pair is one of: "above the maximum", "below the minimum" or "below the minimum for the
// threads".
//
// Hash and Verify share MaxConcurrent slots of Memory KiB each, so a burst of logins spends at most
// MaxConcurrent × Memory (76 MiB with the defaults). Verify follows the parameters stored in the hash,
// up to the ranges New accepts (4 GiB and 64 iterations per hash), and holds one slot per Memory KiB
// of the stored hash, rounded up: a hash made with older, higher settings still verifies, waiting for
// as many slots as it needs, and one costlier than every slot together takes them all and runs alone,
// the only case in which the process spends more (that hash's memory). Iterations make a hash slower,
// not heavier, so they do not count. Lowering Memory therefore lowers how many logins on older hashes
// run at once (NeedsRehash never lowers a hash, so they keep their weight): from 19 MiB to 16 MiB, a
// hash made with the defaults weighs two slots and only half as many verify at once. Raise
// MaxConcurrent with it to keep the old pace.
//
// A password over 1024 bytes is refused (ErrPasswordTooLong) before it waits for a slot, and the
// empty one is hashed like any other. Verify accepts only the canonical PHC spelling of an Argon2id
// hash: the scheme argon2id, version 19, the parameters m, t and p in that order with the ranges New
// accepts, a salt of 8 to 64 bytes and a key of 16 to 64, in canonical base64 without padding. Anything
// else is ErrInvalidHash, whose "reason" pair is one of: "Malformed hash", "Too long", "Not Argon2id",
// "Unsupported version", "Malformed parameters", "Parameter out of range", "Malformed salt",
// "Malformed key", "Salt length out of range" or "Key length out of range".
//
// Every failure is a fault of module 906, and none carries the password, a stored hash or the value
// of a setting.
//
// # Usage
//
// A program makes one Hasher at startup. After a successful Verify, while it has the password, it
// asks NeedsRehash and stores a new hash when the settings have been raised since.
//
//	h, err := password.New(password.Config{})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	ctx := context.Background()
//
//	encoded, err := h.Hash(ctx, "correct horse battery staple")
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(strings.HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$"))
//	fmt.Println(h.Verify(ctx, "Tr0ub4dor&3", encoded))
//	fmt.Println(h.Verify(ctx, "correct horse battery staple", encoded))
//	// Output:
//	// true
//	// 90603 The password does not match
//	// <nil>
//
// Runnable examples: tests/units/password/example_test.go.
package password
