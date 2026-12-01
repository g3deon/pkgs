package password_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/argon2"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
)

// fastHasher is the cheapest hasher New accepts, for tests that are not about the cost.
func fastHasher(t *testing.T) *password.Hasher {
	t.Helper()
	return newHasher(t, password.Config{Memory: 8, Iterations: 1})
}

func newHasher(t *testing.T, cfg password.Config) *password.Hasher {
	t.Helper()
	h, err := password.New(cfg)
	if err != nil {
		t.Fatalf("New(%+v) error = %v", cfg, err)
	}
	return h
}

func mustHash(t *testing.T, h *password.Hasher, pw string) string {
	t.Helper()
	encoded, err := h.Hash(context.Background(), pw)
	if err != nil {
		t.Fatalf("Hash error = %v", err)
	}
	return encoded
}

var defaultFormat = regexp.MustCompile(`^\$argon2id\$v=19\$m=19456,t=2,p=1\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)

func TestHash_Format(t *testing.T) {
	t.Parallel()
	h := newHasher(t, password.Config{})
	got := mustHash(t, h, "correct horse battery staple")
	if !defaultFormat.MatchString(got) {
		t.Errorf("Hash = %q, want the PHC string of the default settings", got)
	}
}

func TestHash_KeyMatchesTheReference(t *testing.T) {
	t.Parallel()
	const pw = "correct horse battery staple"
	h := newHasher(t, password.Config{})
	got := mustHash(t, h, pw)

	parts := strings.Split(got, "$")
	if len(parts) != 6 {
		t.Fatalf("Hash = %q, want six $-separated parts", got)
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		t.Fatalf("salt %q is not base64 without padding: %v", parts[4], err)
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		t.Fatalf("key %q is not base64 without padding: %v", parts[5], err)
	}
	if len(salt) != 16 || len(key) != 32 {
		t.Errorf("salt is %d bytes and key %d, want 16 and 32", len(salt), len(key))
	}
	want := argon2.IDKey([]byte(pw), salt, 2, 19456, 1, 32)
	if !bytes.Equal(key, want) {
		t.Errorf("key = %x, want %x from argon2.IDKey", key, want)
	}
}

func TestHash_TwoHashesOfOnePasswordDiffer(t *testing.T) {
	t.Parallel()
	h := fastHasher(t)
	first := mustHash(t, h, "same password")
	second := mustHash(t, h, "same password")
	if first == second {
		t.Errorf("two hashes of one password are both %q, want different salts", first)
	}
}

// The vectors are the ones of the Argon2 reference project's own test suite (src/test.c in
// github.com/P-H-C/phc-winner-argon2, the Argon2id block of "Multiple test cases for various input
// values"): each stored text is what the reference makes of the password and the salt "somesalt" (or
// "diffsalt"), so Verify reads and checks hashes made by an independent implementation.
func TestVerify_ReferenceVector(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		givePassword string
		giveHash     string
		wantMatch    bool
	}{
		{"m=65536 t=2 p=1", "password", "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc", true},
		{"m=256 t=2 p=1", "password", "$argon2id$v=19$m=256,t=2,p=1$c29tZXNhbHQ$nf65EOgLrQMR/uIPnA4rEsF5h7TKyQwu9U1bMCHGi/4", true},
		{"m=256 t=2 p=2", "password", "$argon2id$v=19$m=256,t=2,p=2$c29tZXNhbHQ$bQk8UB/VmZZF4Oo79iDXuL5/0ttZwg2f/5U52iv1cDc", true},
		{"m=65536 t=1 p=1", "password", "$argon2id$v=19$m=65536,t=1,p=1$c29tZXNhbHQ$9qWtwbpyPd3vm1rB1GThgPzZ3/ydHL92zKL+15XZypg", true},
		{"m=65536 t=4 p=1", "password", "$argon2id$v=19$m=65536,t=4,p=1$c29tZXNhbHQ$kCXUjmjvc5XMqQedpMTsOv+zyJEf5PhtGiUghW9jFyw", true},
		{"other password", "differentpassword", "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$C4TWUs9rDEvq7w3+J4umqA32aWKB1+DSiRuBfYxFj94", true},
		{"other salt", "password", "$argon2id$v=19$m=65536,t=2,p=1$ZGlmZnNhbHQ$vfMrBczELrFdWP0ZsfhWsRPaHppYdP3MVEMIVlqoFBw", true},
		{"other password's hash", "password", "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$C4TWUs9rDEvq7w3+J4umqA32aWKB1+DSiRuBfYxFj94", false},
	}
	h := newHasher(t, password.Config{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := h.Verify(context.Background(), tt.givePassword, tt.giveHash)
			if tt.wantMatch && err != nil {
				t.Errorf("Verify error = %v, want nil", err)
			}
			if !tt.wantMatch && !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify error = %v, want ErrMismatch", err)
			}
		})
	}
}

func TestVerify_RoundTrip(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		givePassword string
	}{
		{"empty", ""},
		{"ascii", "correct horse battery staple"},
		{"NUL byte", "a\x00b"},
		{"only NUL bytes", "\x00\x00\x00"},
		{"invalid UTF-8", "\xff\xfe"},
		{"emoji", "pässwörd \U0001F510\U0001F511"},
		{"72 bytes", strings.Repeat("a", 72)},
		{"73 bytes", strings.Repeat("a", 73)},
		{"exactly 1024 bytes", strings.Repeat("é", 512)},
	}
	h := fastHasher(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			encoded := mustHash(t, h, tt.givePassword)
			if err := h.Verify(context.Background(), tt.givePassword, encoded); err != nil {
				t.Errorf("Verify error = %v, want nil", err)
			}
		})
	}
}

// Each pair differs only where a careless implementation stops reading: at a NUL, at the 72 bytes
// bcrypt cuts at, or where invalid UTF-8 would be replaced.
func TestVerify_DistinctPasswords_DoNotVerify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		giveHashed string
		giveTried  string
	}{
		{"cut at a NUL", "a\x00b", "a"},
		{"after a NUL", "a\x00b", "a\x00c"},
		{"invalid UTF-8 byte", "\xff\xfe", "\xff\xfd"},
		{"invalid UTF-8 is not replaced", "\xff\xfe", "��"},
		{"73rd byte", strings.Repeat("a", 72), strings.Repeat("a", 72) + "b"},
		{"72nd byte", strings.Repeat("a", 71) + "x", strings.Repeat("a", 71) + "y"},
		{"emoji", "\U0001F510", "\U0001F511"},
		{"empty against a space", "", " "},
		{"case", "Password", "password"},
	}
	h := fastHasher(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			encoded := mustHash(t, h, tt.giveHashed)
			if err := h.Verify(context.Background(), tt.giveTried, encoded); !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify error = %v, want ErrMismatch", err)
			}
		})
	}
}

func TestVerify_WrongPassword_ErrMismatch(t *testing.T) {
	t.Parallel()
	h := fastHasher(t)
	encoded := mustHash(t, h, "right")
	err := h.Verify(context.Background(), "wrong", encoded)
	if !fault.Is(err, password.ErrMismatch) {
		t.Fatalf("Verify error = %v, want ErrMismatch", err)
	}
	if !fault.Is(err, fault.Unauthenticated) {
		t.Errorf("Verify error = %v, want the kind Unauthenticated", err)
	}
}

func TestVerify_HashFromOlderSettings_StillVerifies(t *testing.T) {
	t.Parallel()
	old := newHasher(t, password.Config{Memory: 8, Iterations: 1})
	encoded := mustHash(t, old, "old password")
	current := newHasher(t, password.Config{})
	if err := current.Verify(context.Background(), "old password", encoded); err != nil {
		t.Errorf("Verify error = %v, want nil", err)
	}
	if err := current.Verify(context.Background(), "other", encoded); !fault.Is(err, password.ErrMismatch) {
		t.Errorf("Verify error = %v, want ErrMismatch", err)
	}
}

func TestPasswordLimit(t *testing.T) {
	t.Parallel()
	h := fastHasher(t)
	atLimit := strings.Repeat("x", 1024)
	overLimit := strings.Repeat("x", 1025)
	encoded := mustHash(t, h, atLimit)
	ctx := context.Background()

	if err := h.Verify(ctx, atLimit, encoded); err != nil {
		t.Errorf("Verify of 1024 bytes error = %v, want nil", err)
	}

	_, err := h.Hash(ctx, overLimit)
	if !fault.Is(err, password.ErrPasswordTooLong) {
		t.Fatalf("Hash of 1025 bytes error = %v, want ErrPasswordTooLong", err)
	}
	if !strings.Contains(err.Error(), "maxBytes=1024") {
		t.Errorf("Hash of 1025 bytes error = %q, want the pair maxBytes=1024", err)
	}

	err = h.Verify(ctx, overLimit, encoded)
	if !fault.Is(err, password.ErrPasswordTooLong) {
		t.Fatalf("Verify of 1025 bytes error = %v, want ErrPasswordTooLong", err)
	}
	if !strings.Contains(err.Error(), "maxBytes=1024") {
		t.Errorf("Verify of 1025 bytes error = %q, want the pair maxBytes=1024", err)
	}
	if !fault.Is(err, fault.InvalidArgument) {
		t.Errorf("Verify of 1025 bytes error = %v, want the kind InvalidArgument", err)
	}
}

// A refusal must come before the wait: a hasher whose only slot is held answers at once, so a client
// that sends megabytes never queues behind real logins.
func TestPasswordLimit_DoesNotWaitForASlot(t *testing.T) {
	t.Parallel()
	h := newHasher(t, slowConfig)
	wait := holdSlot(t, h)
	defer wait()

	ctx, cancel := withShortDeadline(t)
	defer cancel()
	overLimit := strings.Repeat("x", 1025)

	if _, err := h.Hash(ctx, overLimit); !fault.Is(err, password.ErrPasswordTooLong) {
		t.Errorf("Hash error = %v, want ErrPasswordTooLong without waiting", err)
	}
	if err := h.Verify(ctx, overLimit, validStored); !fault.Is(err, password.ErrPasswordTooLong) {
		t.Errorf("Verify error = %v, want ErrPasswordTooLong without waiting", err)
	}
}

// validStored is a hash that parses, for tests that only need Verify to get past the decoder.
var validStored = "$argon2id$v=19$m=256,t=2,p=1$c29tZXNhbHQ$nf65EOgLrQMR/uIPnA4rEsF5h7TKyQwu9U1bMCHGi/4"

func TestErrors_NeverHoldThePasswordOrTheHash(t *testing.T) {
	t.Parallel()
	const secret = "S3cret-Passw0rd"
	h := fastHasher(t)
	stored := mustHash(t, h, secret)
	pieces := strings.Split(stored, "$")
	salt, key := pieces[4], pieces[5]

	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	tooLong := strings.Repeat(secret, 100)
	_, hashErr := h.Hash(context.Background(), tooLong)
	tests := []struct {
		name string
		give error
	}{
		{"Hash too long", hashErr},
		{"Verify too long", h.Verify(context.Background(), tooLong, stored)},
		{"Verify mismatch", h.Verify(context.Background(), "wrong-"+secret, stored)},
		{"Verify invalid hash", h.Verify(context.Background(), secret, stored+"x")},
		{"Verify truncated hash", h.Verify(context.Background(), secret, strings.TrimSuffix(stored, key))},
		{"Verify canceled", h.Verify(canceled, secret, stored)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.give == nil {
				t.Fatal("error = nil, want a refusal")
			}
			var logged bytes.Buffer
			slog.New(slog.NewJSONHandler(&logged, nil)).Error("failed", "error", tt.give, slog.Any("again", tt.give))
			renderings := map[string]string{
				"Error()":   tt.give.Error(),
				"slog JSON": logged.String(),
				"%v":        fmt.Sprintf("%v", tt.give),
				"%+v":       fmt.Sprintf("%+v", tt.give),
				"%#v":       fmt.Sprintf("%#v", tt.give),
			}
			for how, text := range renderings {
				for _, leak := range []string{secret, stored, salt, key} {
					if strings.Contains(text, leak) {
						t.Errorf("%s of %v holds %q", how, tt.name, leak)
					}
				}
			}
		})
	}
}

func TestConcurrentUse(t *testing.T) {
	t.Parallel()
	h := newHasher(t, password.Config{Memory: 8192, Iterations: 1, MaxConcurrent: 4})
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pw := fmt.Sprintf("password %d", i)
			encoded, err := h.Hash(ctx, pw)
			if err != nil {
				t.Errorf("Hash error = %v", err)
				return
			}
			if err := h.Verify(ctx, pw, encoded); err != nil {
				t.Errorf("Verify error = %v", err)
			}
			if err := h.Verify(ctx, pw+"!", encoded); !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify of a wrong password error = %v, want ErrMismatch", err)
			}
			if h.NeedsRehash(encoded) {
				t.Errorf("NeedsRehash of a fresh hash = true, want false")
			}
		}()
	}
	wg.Wait()
}
