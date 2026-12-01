package password_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
)

// The reasons are a closed set, documented in doc.go: a program may switch on them.
const (
	reasonMalformed  = "Malformed hash"
	reasonTooLong    = "Too long"
	reasonScheme     = "Not Argon2id"
	reasonVersion    = "Unsupported version"
	reasonParameters = "Malformed parameters"
	reasonRange      = "Parameter out of range"
	reasonSalt       = "Malformed salt"
	reasonKey        = "Malformed key"
	reasonSaltLength = "Salt length out of range"
	reasonKeyLength  = "Key length out of range"
)

// The pieces of a valid stored hash, and the sizes the decoder accepts for the salt and the key.
const (
	validScheme  = "argon2id"
	validVersion = "v=19"
	validParams  = "m=19456,t=2,p=1"

	saltBytes = 16
	keyLen    = 32
	minSalt   = 8
	maxSalt   = 64
	minKey    = 16
	maxKey    = 64
)

// b64 is n zero bytes in the encoding a stored hash uses: canonical, so only the length varies.
func b64(n int) string { return base64.RawStdEncoding.EncodeToString(make([]byte, n)) }

func phc(scheme, version, params, salt, key string) string {
	return "$" + strings.Join([]string{scheme, version, params, salt, key}, "$")
}

func validPHC() string {
	return phc(validScheme, validVersion, validParams, b64(saltBytes), b64(keyLen))
}

func TestVerify_MalformedHash_ErrInvalidHash(t *testing.T) {
	t.Parallel()
	salt, key := b64(saltBytes), b64(keyLen)
	valid := validPHC()
	tests := []struct {
		name       string
		giveHash   string
		wantReason string
	}{
		{"empty", "", reasonMalformed},
		{"a lone dollar", "$", reasonMalformed},
		{"argon2i", phc("argon2i", validVersion, validParams, salt, key), reasonScheme},
		{"argon2d", phc("argon2d", validVersion, validParams, salt, key), reasonScheme},
		{"bcrypt", "$2b$12$abcdefghijklmnopqrstuuABCDEFGHIJKLMNOPQRSTUVWXYZ01234", reasonMalformed},
		{"uppercase scheme", phc("ARGON2ID", validVersion, validParams, salt, key), reasonScheme},
		{"version 18", phc(validScheme, "v=18", validParams, salt, key), reasonVersion},
		{"version 16", phc(validScheme, "v=16", validParams, salt, key), reasonVersion},
		{"version with a sign", phc(validScheme, "v=+19", validParams, salt, key), reasonVersion},
		{"version missing", "$argon2id$" + validParams + "$" + salt + "$" + key, reasonMalformed},
		{"parameters without p", phc(validScheme, validVersion, "m=19456,t=2", salt, key), reasonParameters},
		{"parameters out of order", phc(validScheme, validVersion, "t=2,m=19456,p=1", salt, key), reasonParameters},
		{"parameters with an extra one", phc(validScheme, validVersion, validParams+",x=3", salt, key), reasonParameters},
		{"parameter without a number", phc(validScheme, validVersion, "m=,t=2,p=1", salt, key), reasonParameters},
		{"parameter with a sign", phc(validScheme, validVersion, "m=+19456,t=2,p=1", salt, key), reasonParameters},
		{"memory with a leading zero", phc(validScheme, validVersion, "m=019456,t=2,p=1", salt, key), reasonParameters},
		{"iterations with a leading zero", phc(validScheme, validVersion, "m=19456,t=02,p=1", salt, key), reasonParameters},
		{"threads with a leading zero", phc(validScheme, validVersion, "m=19456,t=2,p=01", salt, key), reasonParameters},
		{"parameter with a space", phc(validScheme, validVersion, "m=19456, t=2,p=1", salt, key), reasonParameters},
		{"parameter that is not a number", phc(validScheme, validVersion, "m=lots,t=2,p=1", salt, key), reasonParameters},
		{"memory 4294967295", phc(validScheme, validVersion, "m=4294967295,t=2,p=1", salt, key), reasonRange},
		{"memory beyond 32 bits", phc(validScheme, validVersion, "m=99999999999999999999,t=2,p=1", salt, key), reasonRange},
		{"memory 4194305", phc(validScheme, validVersion, "m=4194305,t=2,p=1", salt, key), reasonRange},
		{"memory 7", phc(validScheme, validVersion, "m=7,t=2,p=1", salt, key), reasonRange},
		{"memory 15 on 2 threads", phc(validScheme, validVersion, "m=15,t=2,p=2", salt, key), reasonRange},
		{"iterations 0", phc(validScheme, validVersion, "m=19456,t=0,p=1", salt, key), reasonRange},
		{"iterations 65", phc(validScheme, validVersion, "m=19456,t=65,p=1", salt, key), reasonRange},
		{"threads 0", phc(validScheme, validVersion, "m=19456,t=2,p=0", salt, key), reasonRange},
		{"threads 256", phc(validScheme, validVersion, "m=19456,t=2,p=256", salt, key), reasonRange},
		{"salt of 7 bytes", phc(validScheme, validVersion, validParams, b64(minSalt-1), key), reasonSaltLength},
		{"salt of 65 bytes", phc(validScheme, validVersion, validParams, b64(maxSalt+1), key), reasonSaltLength},
		{"empty salt", phc(validScheme, validVersion, validParams, "", key), reasonSaltLength},
		{"key of 15 bytes", phc(validScheme, validVersion, validParams, salt, b64(minKey-1)), reasonKeyLength},
		{"key of 65 bytes", phc(validScheme, validVersion, validParams, salt, b64(maxKey+1)), reasonKeyLength},
		{"empty key", phc(validScheme, validVersion, validParams, salt, ""), reasonKeyLength},
		{"salt with padding", phc(validScheme, validVersion, validParams, base64.StdEncoding.EncodeToString(make([]byte, saltBytes)), key), reasonSalt},
		{"key with padding", phc(validScheme, validVersion, validParams, salt, base64.StdEncoding.EncodeToString(make([]byte, keyLen))), reasonKey},
		{"salt in the URL alphabet", phc(validScheme, validVersion, validParams, salt[:3]+"-"+salt[4:], key), reasonSalt},
		{"key in the URL alphabet", phc(validScheme, validVersion, validParams, salt, key[:3]+"_"+key[4:]), reasonKey},
		{"salt with a newline", phc(validScheme, validVersion, validParams, salt[:5]+"\n"+salt[5:], key), reasonSalt},
		{"key with a newline", phc(validScheme, validVersion, validParams, salt, key+"\n"), reasonKey},
		{"salt with trailing bits set", phc(validScheme, validVersion, validParams, salt[:len(salt)-1]+"B", key), reasonSalt},
		{"key with a space inside", phc(validScheme, validVersion, validParams, salt, key[:10]+" "+key[11:]), reasonKey},
		{"trailing dollar", valid + "$", reasonMalformed},
		{"two trailing dollars", valid + "$$", reasonMalformed},
		{"leading space", " " + valid, reasonMalformed},
		{"trailing space", valid + " ", reasonKey},
		{"trailing newline", valid + "\n", reasonKey},
		{"no leading dollar", strings.TrimPrefix(valid, "$"), reasonMalformed},
		{"too long", valid + strings.Repeat("A", 600), reasonTooLong},
	}

	// Truncated at each dollar: the text up to, not including, every "$".
	dollars := 0
	for i := 0; i < len(valid); i++ {
		if valid[i] != '$' {
			continue
		}
		dollars++
		tests = append(tests, struct {
			name       string
			giveHash   string
			wantReason string
		}{fmt.Sprintf("truncated before dollar %d", dollars), valid[:i], reasonMalformed})
	}

	h := fastHasher(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := h.Verify(context.Background(), "any password", tt.giveHash)
			if !fault.Is(err, password.ErrInvalidHash) {
				t.Fatalf("Verify error = %v, want ErrInvalidHash", err)
			}
			text := err.Error()
			if want := "reason=" + tt.wantReason; !strings.Contains(text, want) {
				t.Errorf("Verify error = %q, want the pair %q", text, want)
			}
			// Nothing of the input may come back: the whole text, or any part long enough to be a
			// parameter set, a salt or a key.
			if tt.giveHash != "" && strings.Contains(text, tt.giveHash) {
				t.Errorf("Verify error = %q, holds the whole stored text", text)
			}
			for _, piece := range strings.Split(tt.giveHash, "$") {
				if len(piece) >= 11 && strings.Contains(text, piece) {
					t.Errorf("Verify error = %q, holds the part %q of the stored text", text, piece)
				}
			}
			if h.NeedsRehash(tt.giveHash) {
				t.Errorf("NeedsRehash(%q) = true, want false for a hash that does not parse", tt.name)
			}
		})
	}
}

// A hash that parses at the edge of every range is accepted by the decoder: it is refused here only
// because it is not the hash of the password.
func TestVerify_HashAtTheEdgeOfEachRange_Parses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveHash string
	}{
		{"smallest memory", phc(validScheme, validVersion, "m=8,t=1,p=1", b64(minSalt), b64(minKey))},
		{"most iterations", phc(validScheme, validVersion, "m=8,t=64,p=1", b64(maxSalt), b64(maxKey))},
		{"threads 255 and the memory they need", phc(validScheme, validVersion, "m=2040,t=1,p=255", b64(saltBytes), b64(keyLen))},
		{"one thread, 8 MiB", phc(validScheme, validVersion, "m=8192,t=1,p=1", b64(saltBytes), b64(keyLen))},
	}
	h := fastHasher(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := h.Verify(context.Background(), "any password", tt.giveHash)
			if !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify error = %v, want ErrMismatch (it parsed)", err)
			}
		})
	}
}

func TestNeedsRehash(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		giveHasher   password.Config
		giveMadeWith password.Config
		want         bool
	}{
		{"same settings", password.Config{}, password.Config{}, false},
		{"memory lower", password.Config{}, password.Config{Memory: 8192}, true},
		{"iterations lower", password.Config{}, password.Config{Iterations: 1}, true},
		{"threads lower", password.Config{Threads: 2}, password.Config{Threads: 1}, true},
		{"memory lower, the rest higher", password.Config{}, password.Config{Memory: 8192, Iterations: 3, Threads: 2}, true},
		{"memory higher", password.Config{}, password.Config{Memory: 32768}, false},
		{"iterations higher", password.Config{}, password.Config{Iterations: 3}, false},
		{"threads higher", password.Config{}, password.Config{Threads: 2}, false},
		{"everything higher", password.Config{Memory: 8192, Iterations: 1}, password.Config{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			encoded := mustHash(t, newHasher(t, tt.giveMadeWith), "a password")
			if got := newHasher(t, tt.giveHasher).NeedsRehash(encoded); got != tt.want {
				t.Errorf("NeedsRehash(hash made with %+v) with %+v = %v, want %v",
					tt.giveMadeWith, tt.giveHasher, got, tt.want)
			}
		})
	}

	t.Run("unparsable", func(t *testing.T) {
		t.Parallel()
		h := newHasher(t, password.Config{})
		for _, give := range []string{"", "garbage", "$argon2id$", "$argon2i$v=19$m=8,t=1,p=1$" + b64(8) + "$" + b64(16)} {
			if h.NeedsRehash(give) {
				t.Errorf("NeedsRehash(%q) = true, want false", give)
			}
		}
	})
}
