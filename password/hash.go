package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"

	"golang.org/x/crypto/argon2"

	"go.g3deon.com/pkgs/fault"
)

// maxPasswordLen is checked before a slot is taken, so a client cannot make the process hash
// megabytes, nor queue them behind real logins.
const maxPasswordLen = 1024

// Hash returns the PHC string of the password with a fresh random salt:
//
//	$argon2id$v=19$m=19456,t=2,p=1$<salt>$<key>
//
// with the settings the Hasher was made with. A password over 1024 bytes is ErrPasswordTooLong; the
// empty one is hashed like any other, refusing it is the domain's rule. A context that is over, or that
// ends while Hash waits for or takes a slot, is ErrCanceled or ErrTimeout and nothing was hashed; once
// the hash starts it runs to its end, since Argon2 cannot be interrupted. Hash panics on a Hasher not
// made by New.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	if err := checkContext(ctx); err != nil {
		return "", err
	}
	if err := checkLength(password); err != nil {
		return "", err
	}
	release, err := h.acquire(ctx, 1)
	if err != nil {
		return "", err
	}
	defer release()

	salt := make([]byte, saltLen)
	// Since Go 1.24 rand.Read never returns an error: if the system's source fails, Go stops the
	// program itself, so there is nothing to check.
	_, _ = rand.Read(salt)
	p := phc{memory: h.memory, iterations: h.iterations, threads: h.threads, salt: salt}
	p.key = argon2.IDKey([]byte(password), salt, p.iterations, p.memory, p.threads, keyLen)
	return p.encode(), nil
}

// Verify is nil when the password made the stored hash and ErrMismatch when it did not. The
// parameters come from the stored text, so a hash made with older settings still verifies; one that
// does not parse is ErrInvalidHash, whose reason never quotes it. The key is compared in constant time.
// The context and the password's length are treated as in Hash, and on a Hasher not made by New it
// panics as Hash does once the stored hash parses.
func (h *Hasher) Verify(ctx context.Context, password, encoded string) error {
	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := checkLength(password); err != nil {
		return err
	}
	// Decoded before a slot is taken: a corrupt hash is refused without waiting, and every parameter
	// is known to be within the ranges New accepts before argon2 allocates for it. Within those ranges
	// the stored hash decides the cost, up to 4 GiB and 64 iterations, not the Hasher's settings; its
	// memory decides how many slots it holds, so the cap of MaxConcurrent × Memory holds for it too.
	p, err := decode(encoded)
	if err != nil {
		return err
	}
	release, err := h.acquire(ctx, h.weight(p.memory))
	if err != nil {
		return err
	}
	defer release()

	got := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.threads, uint32(len(p.key)))
	// A timing test of this compare would be flaky and prove little, so no unit test covers it: that
	// it is constant time is covered by review.
	if subtle.ConstantTimeCompare(got, p.key) != 1 {
		return fault.New(ErrMismatch)
	}
	return nil
}

// NeedsRehash is true when the stored hash parses and any of its memory, iterations or threads is
// lower than the Hasher's: the program rehashes after a successful Verify, when it has the password.
// A hash that does not parse is false, since Verify already reports it, and a hash with higher
// settings is false, since lowering them would only weaken it. It takes no slot: it hashes nothing.
func (h *Hasher) NeedsRehash(encoded string) bool {
	p, err := decode(encoded)
	if err != nil {
		return false
	}
	return p.memory < h.memory || p.iterations < h.iterations || p.threads < h.threads
}

// weight is how many slots a hash of memory KiB holds: one slot per Memory KiB of the Hasher, rounded
// up, and never more than every slot. A hash costlier than all the slots together takes them all and
// runs alone, so a stored hash made with higher settings than today's still verifies.
func (h *Hasher) weight(memory uint32) int {
	if h.memory == 0 {
		return 1 // a Hasher not made by New: acquire panics with the reason
	}
	n := int((uint64(memory) + uint64(h.memory) - 1) / uint64(h.memory))
	return max(1, min(n, cap(h.slots)))
}

// acquire takes n slots, waiting for them while the context lasts, and returns the function that gives
// them back. Taking more than one is done under gather, one caller at a time; a caller that needs one
// slot does not wait for gather, since it can never hold part of what another one needs and wait.
// A gatherer is not starved by single-slot callers: blocked senders on a channel are served in arrival
// order (the runtime's behavior, not a promise of the spec), so it waits about one queue per slot.
func (h *Hasher) acquire(ctx context.Context, n int) (release func(), err error) {
	if h.slots == nil {
		// A Hasher declared as a value has no semaphore, and sending to a nil channel blocks forever.
		panic("password: a Hasher must be made by New")
	}
	if n > 1 {
		select {
		case h.gather <- struct{}{}:
		case <-ctx.Done():
			return nil, checkContext(ctx)
		}
		defer func() { <-h.gather }()
	}
	free := func(taken int) {
		for range taken {
			<-h.slots
		}
	}
	for taken := 0; taken < n; taken++ {
		select {
		case h.slots <- struct{}{}:
		case <-ctx.Done():
			free(taken)
			return nil, checkContext(ctx)
		}
	}
	// select picks at random when a slot is free and the context is over, and the context can also end
	// between the caller's first check and the select: the caller gave up either way, so nothing is
	// hashed. A context that ends after this point is too late: a started hash runs to its end.
	if err := checkContext(ctx); err != nil {
		free(n) // every slot taken, not one: a hasher that lost some would shrink until it hangs
		return nil, err
	}
	return func() { free(n) }, nil
}

// checkContext is nil while the context lasts. It is also asked before the slot, so a call whose
// context is already over is refused without waiting.
func checkContext(ctx context.Context) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, ErrTimeout)
	default:
		return fault.Wrap(err, ErrCanceled)
	}
}

func checkLength(password string) error {
	if len(password) > maxPasswordLen {
		return fault.New(ErrPasswordTooLong, "maxBytes", maxPasswordLen)
	}
	return nil
}
