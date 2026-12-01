package password_test

// Blind tests: written from the package's public header (go doc), docs/ERRORS.md and
// docs/CONVENTIONS.md only, never from the code. Each test asserts what the header promises;
// a failure means the code and its documented contract disagree.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/password"
	"golang.org/x/crypto/argon2"
)

// blindReasons are the "reason" values the header lists for ErrInvalidHash.
var blindReasons = []string{
	"Malformed hash", "Too long", "Not Argon2id", "Unsupported version", "Malformed parameters",
	"Parameter out of range", "Malformed salt", "Malformed key", "Salt length out of range",
	"Key length out of range",
}

var blindB64 = base64.RawStdEncoding

// blindPHCPattern is the shape the header documents for Hash's output.
var blindPHCPattern = regexp.MustCompile(
	`^\$argon2id\$v=19\$m=([1-9][0-9]*),t=([1-9][0-9]*),p=([1-9][0-9]*)\$([A-Za-z0-9+/]+)\$([A-Za-z0-9+/]+)$`)

// blindMarker is a high-entropy password: if it shows up in any error text, the error leaked it.
const blindMarker = "Wq8Zr3Lp6Xv1Nk4T"

type blindCost struct {
	m, t uint32
	p    uint8
}

func (c blindCost) config(maxConcurrent int) password.Config {
	return password.Config{Memory: c.m, Iterations: c.t, Threads: c.p, MaxConcurrent: maxConcurrent}
}

func blindRandom(n int) []byte {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b
}

func blindPHC(m, t, p uint64, salt, key []byte) string {
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		m, t, p, blindB64.EncodeToString(salt), blindB64.EncodeToString(key))
}

// blindExternal builds a stored hash the way another tool would: argon2.IDKey and plain base64,
// without going through Hash.
func blindExternal(pw string, c blindCost, saltLen int, keyLen uint32) string {
	salt := blindRandom(saltLen)
	key := argon2.IDKey([]byte(pw), salt, c.t, c.m, c.p, keyLen)
	return blindPHC(uint64(c.m), uint64(c.t), uint64(c.p), salt, key)
}

// blindCheapCost finds the cheapest cost New accepts, so the suite stays fast under -race without
// assuming a range the header does not give.
func blindCheapCost(t *testing.T) blindCost {
	t.Helper()
	for _, it := range []uint32{1, 2} {
		for _, m := range []uint32{8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192} {
			c := blindCost{m: m, t: it, p: 1}
			if _, err := password.New(c.config(1)); err == nil {
				return c
			}
		}
	}
	t.Fatalf("premise: New refused every cheap setting tried (m 8..8192 KiB, t 1..2, p 1)")
	return blindCost{}
}

func blindNew(t *testing.T, cfg password.Config) *password.Hasher {
	t.Helper()
	h, err := password.New(cfg)
	if err != nil {
		t.Fatalf("premise: New(%+v) = %v", cfg, err)
	}
	return h
}

func blindReasonsIn(err error) []string {
	var got []string
	for _, r := range blindReasons {
		if strings.Contains(err.Error(), r) {
			got = append(got, r)
		}
	}
	return got
}

type blindOutcome struct {
	err      error
	panicked any
	hung     bool
}

// blindVerifyGuarded runs Verify so that a panic (Argon2 panics on zero iterations or threads) or a
// hang is reported for the row instead of killing the whole run.
func blindVerifyGuarded(h *password.Hasher, pw, enc string) blindOutcome {
	done := make(chan blindOutcome, 1)
	go func() {
		var out blindOutcome
		defer func() {
			if r := recover(); r != nil {
				out.panicked = r
			}
			done <- out
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out.err = h.Verify(ctx, pw, enc)
	}()
	select {
	case o := <-done:
		return o
	case <-time.After(20 * time.Second):
		return blindOutcome{hung: true}
	}
}

func blindNeedsRehashGuarded(h *password.Hasher, enc string) (got bool, panicked any) {
	defer func() { panicked = recover() }()
	return h.NeedsRehash(enc), nil
}

// blindAssertNoLeak renders err every way a program would log it and fails if any secret appears.
func blindAssertNoLeak(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		return
	}
	var jsonOut, textOut bytes.Buffer
	slog.New(slog.NewJSONHandler(&jsonOut, nil)).Error("blind", "err", err)
	slog.New(slog.NewTextHandler(&textOut, nil)).Error("blind", "err", err)
	var chain strings.Builder
	for e := err; e != nil; e = errors.Unwrap(e) {
		chain.WriteString(e.Error())
		chain.WriteString("\n")
	}
	renders := map[string]string{
		"Error()":      err.Error(),
		"%v":           fmt.Sprintf("%v", err),
		"%+v":          fmt.Sprintf("%+v", err),
		"%#v":          fmt.Sprintf("%#v", err),
		"slog JSON":    jsonOut.String(),
		"slog text":    textOut.String(),
		"Unwrap chain": chain.String(),
	}
	for _, s := range secrets {
		if len(s) < 8 {
			continue
		}
		for name, r := range renders {
			if strings.Contains(r, s) {
				t.Errorf("header: \"none carries the password, a stored hash or the value of a setting\": "+
					"%s of the error carries a secret starting %q", name, s[:8])
			}
		}
	}
}

// blindSlow is a hasher cost slow enough to hold a slot for a measurable time.
type blindSlow struct {
	cfg password.Config
	d   time.Duration
	pw  string
	enc string
}

// blindSlowSetup raises the cost until one hash takes at least 600 ms, so timing tests hold
// whether or not -race is on and on a loaded host: iterations up to 8 (well inside any sane
// range), then memory up to 256 MiB.
func blindSlowSetup(t *testing.T) blindSlow {
	t.Helper()
	pw := "blind-slow-" + blindMarker
	m, it := uint32(16384), uint32(1)
	for ; ; m, it = blindNextSlow(m, it) {
		cfg := password.Config{Memory: m, Iterations: it, Threads: 1, MaxConcurrent: 1}
		h := blindNew(t, cfg)
		start := time.Now()
		enc, err := h.Hash(context.Background(), pw)
		d := time.Since(start)
		if err != nil {
			t.Fatalf("premise: slow Hash = %v", err)
		}
		if d >= 600*time.Millisecond || m >= 262144 {
			cfg.MaxConcurrent = 0
			return blindSlow{cfg: cfg, d: d, pw: pw, enc: enc}
		}
	}
}

func blindNextSlow(m, it uint32) (uint32, uint32) {
	if it < 8 {
		return m, it * 2
	}
	return m * 2, it
}

type blindHeld struct {
	err error
	end time.Time
}

// blindStartHolders runs n slow operations at once; the returned func waits for all of them.
func blindStartHolders(n int, op func() error) func() []blindHeld {
	out := make([]blindHeld, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := op()
			out[i] = blindHeld{err: err, end: time.Now()}
		}()
	}
	return func() []blindHeld {
		wg.Wait()
		return out
	}
}

// blindAttempts runs a timing check up to three times and reports only the last attempt's failures
// if every attempt failed: a loaded host can starve one attempt, a real defect fails all three.
func blindAttempts(t *testing.T, try func() []string) {
	t.Helper()
	var last []string
	for i := range 3 {
		last = try()
		if len(last) == 0 {
			return
		}
		t.Logf("attempt %d failed: %v", i+1, last)
	}
	for _, m := range last {
		t.Error(m)
	}
}

// blindNonCanonical sets a trailing bit base64 decoders ignore unless strict: the text decodes to
// the same bytes but is not what Hash writes.
func blindNonCanonical(enc string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	last := strings.IndexByte(alphabet, enc[len(enc)-1])
	return enc[:len(enc)-1] + string(alphabet[last|1])
}

func TestBlindConfigTags(t *testing.T) {
	// config fills the struct from these tags; a renamed tag silently drops a setting.
	tests := []struct {
		giveField   string
		wantKind    reflect.Kind
		wantEnv     string
		wantYAML    string
		wantDefault string
	}{
		{"Memory", reflect.Uint32, "PASSWORD_MEMORY_KIB", "memoryKiB", "19456"},
		{"Iterations", reflect.Uint32, "PASSWORD_ITERATIONS", "iterations", "2"},
		{"Threads", reflect.Uint8, "PASSWORD_THREADS", "threads", "1"},
		{"MaxConcurrent", reflect.Int, "PASSWORD_MAX_CONCURRENT", "maxConcurrent", "4"},
	}
	typ := reflect.TypeOf(password.Config{})
	if typ.NumField() != len(tests) {
		t.Errorf("Config has %d fields, the header shows %d", typ.NumField(), len(tests))
	}
	for i, tt := range tests {
		t.Run(tt.giveField, func(t *testing.T) {
			f, ok := typ.FieldByName(tt.giveField)
			if !ok {
				t.Fatalf("Config has no field %s", tt.giveField)
			}
			if f.Index[0] != i {
				t.Errorf("%s is field %d, the header shows it at %d", tt.giveField, f.Index[0], i)
			}
			if f.Type.Kind() != tt.wantKind {
				t.Errorf("%s is %s, want %s", tt.giveField, f.Type.Kind(), tt.wantKind)
			}
			for key, want := range map[string]string{"env": tt.wantEnv, "yaml": tt.wantYAML, "default": tt.wantDefault} {
				if got := f.Tag.Get(key); got != want {
					t.Errorf("%s tag %s = %q, want %q", tt.giveField, key, got, want)
				}
			}
		})
	}
}

func TestBlindDefaults(t *testing.T) {
	ctx := context.Background()
	salt, key := blindRandom(16), blindRandom(32)

	t.Run("zero Config hashes with OWASP's minimum profile", func(t *testing.T) {
		// Header usage: HasPrefix(encoded, "$argon2id$v=19$m=19456,t=2,p=1$") is true.
		h := blindNew(t, password.Config{})
		enc, err := h.Hash(ctx, "correct horse battery staple")
		if err != nil {
			t.Fatalf("Hash = %v", err)
		}
		if !strings.HasPrefix(enc, "$argon2id$v=19$m=19456,t=2,p=1$") {
			t.Errorf("Hash with Config{} = %q, want the prefix $argon2id$v=19$m=19456,t=2,p=1$", enc)
		}
		if err := h.Verify(ctx, "correct horse battery staple", enc); err != nil {
			t.Errorf("Verify of its own hash = %v", err)
		}
	})

	t.Run("one field set keeps it and fills the others", func(t *testing.T) {
		// "A field left zero takes the default in its tag": Memory set, t and p from the tags.
		h := blindNew(t, password.Config{Memory: 1024})
		enc, err := h.Hash(ctx, "x")
		if err != nil {
			t.Fatalf("Hash = %v", err)
		}
		if !strings.HasPrefix(enc, "$argon2id$v=19$m=1024,t=2,p=1$") {
			t.Errorf("Hash with Config{Memory: 1024} = %q, want prefix $argon2id$v=19$m=1024,t=2,p=1$", enc)
		}
	})

	// NeedsRehash hashes nothing, so it reads the filled settings back cheaply.
	tests := []struct {
		name     string
		giveCfg  password.Config
		giveCost [3]uint64
		want     bool
	}{
		{"defaults, same cost", password.Config{}, [3]uint64{19456, 2, 1}, false},
		{"defaults, memory one KiB lower", password.Config{}, [3]uint64{19455, 2, 1}, true},
		{"defaults, one iteration lower", password.Config{}, [3]uint64{19456, 1, 1}, true},
		{"defaults, memory higher", password.Config{}, [3]uint64{19457, 2, 1}, false},
		{"defaults, iterations higher", password.Config{}, [3]uint64{19456, 3, 1}, false},
		{"Threads 2 set, same cost", password.Config{Threads: 2}, [3]uint64{19456, 2, 2}, false},
		{"Threads 2 set, one thread lower", password.Config{Threads: 2}, [3]uint64{19456, 2, 1}, true},
		{"Threads 2 set, memory lower", password.Config{Threads: 2}, [3]uint64{19455, 2, 2}, true},
		{"Threads 2 set, iterations lower", password.Config{Threads: 2}, [3]uint64{19456, 1, 2}, true},
		{"Iterations 3 set, default iterations is lower", password.Config{Iterations: 3}, [3]uint64{19456, 2, 1}, true},
		{"Iterations 3 set, same cost", password.Config{Iterations: 3}, [3]uint64{19456, 3, 1}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := blindNew(t, tt.giveCfg)
			enc := blindPHC(tt.giveCost[0], tt.giveCost[1], tt.giveCost[2], salt, key)
			if got := h.NeedsRehash(enc); got != tt.want {
				t.Errorf("New(%+v).NeedsRehash(m=%d,t=%d,p=%d) = %v, want %v",
					tt.giveCfg, tt.giveCost[0], tt.giveCost[1], tt.giveCost[2], got, tt.want)
			}
		})
	}
}

func TestBlindNewRefusesSettings(t *testing.T) {
	// "New ... refuses a setting out of range (ErrInvalidConfig). The fault names the setting and
	// the reason, never the value." Only the negative cap is surely out of range; for the others the
	// header gives no range, so they are checked only when New does refuse them.
	tests := []struct {
		name         string
		give         password.Config
		wantRefused  bool
		wantSettings []string
		giveValue    string
	}{
		{"negative MaxConcurrent", password.Config{MaxConcurrent: -987654321}, true, []string{"MaxConcurrent"}, "987654321"},
		{"max memory", password.Config{Memory: math.MaxUint32}, false, []string{"Memory"}, "4294967295"},
		{"huge memory", password.Config{Memory: 3999999999}, false, []string{"Memory"}, "3999999999"},
		{"max iterations", password.Config{Iterations: math.MaxUint32}, false, []string{"Iterations"}, "4294967295"},
		{"huge iterations", password.Config{Iterations: 3999999999}, false, []string{"Iterations"}, "3999999999"},
		{"255 threads on 8 KiB", password.Config{Memory: 8, Threads: 255}, false, []string{"Memory", "Threads"}, ""},
		{"memory 1 KiB", password.Config{Memory: 1}, false, []string{"Memory"}, ""},
		{"max MaxConcurrent", password.Config{MaxConcurrent: math.MaxInt}, false, []string{"MaxConcurrent"}, "9223372036854775807"},
	}
	if _, err := password.New(password.Config{}); err != nil {
		t.Fatalf("New(Config{}) = %v, the header's usage shows it succeeding", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := password.New(tt.give)
			if err == nil {
				if tt.wantRefused {
					t.Errorf("New(%+v) = nil, want ErrInvalidConfig", tt.give)
				}
				return
			}
			if !fault.Is(err, password.ErrInvalidConfig) {
				t.Errorf("New(%+v) = %v, want ErrInvalidConfig", tt.give, err)
			}
			named := false
			for _, s := range tt.wantSettings {
				named = named || strings.Contains(err.Error(), s)
			}
			if !named {
				t.Errorf("header: \"The fault names the setting\": %v names none of %v", err, tt.wantSettings)
			}
			if !strings.Contains(err.Error(), "reason") {
				t.Errorf("header: \"names the setting and the reason\": %v has no reason", err)
			}
			if tt.giveValue != "" {
				blindAssertNoLeak(t, err, tt.giveValue)
				if strings.Contains(err.Error(), tt.giveValue) {
					t.Errorf("header: \"never the value\": %v", err)
				}
			}
		})
	}
}

func TestBlindFaultCodes(t *testing.T) {
	// The numbers and kinds are the header's; the edge maps kinds to statuses, so a wrong kind is a
	// wrong answer to the client.
	tests := []struct {
		name         string
		give         fault.Code
		wantNumber   int
		wantKind     fault.Code
		wantExpected bool
	}{
		{"ErrInvalidConfig", password.ErrInvalidConfig, 90601, fault.InvalidArgument, true},
		{"ErrPasswordTooLong", password.ErrPasswordTooLong, 90602, fault.InvalidArgument, true},
		{"ErrMismatch", password.ErrMismatch, 90603, fault.Unauthenticated, true},
		{"ErrInvalidHash", password.ErrInvalidHash, 90604, fault.Internal, false},
		{"ErrCanceled", password.ErrCanceled, 90605, fault.Canceled, true},
		{"ErrTimeout", password.ErrTimeout, 90606, fault.DeadlineExceeded, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected = %v, want %v", got, tt.wantExpected)
			}
		})
	}

	t.Run("a mismatch reads as the header's example", func(t *testing.T) {
		// Header usage output: "90603 The password does not match"; it reaches the client as is.
		h := blindNew(t, blindCheapCost(t).config(1))
		enc, err := h.Hash(context.Background(), "correct horse battery staple")
		if err != nil {
			t.Fatalf("Hash = %v", err)
		}
		err = h.Verify(context.Background(), "Tr0ub4dor&3", enc)
		if err == nil || err.Error() != "90603 The password does not match" {
			t.Errorf("Verify of a wrong password = %v, want exactly \"90603 The password does not match\"", err)
		}
		if fault.CodeOf(err) != password.ErrMismatch {
			t.Errorf("CodeOf = %v, want ErrMismatch as the outermost fault", fault.CodeOf(err))
		}
	})
}

func TestBlindHashFormat(t *testing.T) {
	// "The stored text is the standard PHC string, so another tool can read it": recomputing the
	// key with argon2.IDKey from the text alone must give the stored key, for any password bytes.
	cheap := blindCheapCost(t)
	costs := []blindCost{cheap, {m: 1024, t: 2, p: 2}}
	passwords := map[string]string{
		"empty":          "",
		"ascii":          blindMarker,
		"NUL bytes":      "a\x00b\x00c",
		"invalid UTF-8":  "\xff\xfe\xfd",
		"non-ASCII":      "contraseña-密码-пароль",
		"1024 bytes":     strings.Repeat("é", 512),
		"leading spaces": "  x  ",
	}
	ctx := context.Background()
	for _, c := range costs {
		h := blindNew(t, c.config(2))
		for name, pw := range passwords {
			t.Run(fmt.Sprintf("m=%d,t=%d,p=%d/%s", c.m, c.t, c.p, name), func(t *testing.T) {
				enc, err := h.Hash(ctx, pw)
				if err != nil {
					t.Fatalf("Hash = %v", err)
				}
				m := blindPHCPattern.FindStringSubmatch(enc)
				if m == nil {
					t.Fatalf("Hash = %q, not $argon2id$v=19$m=..,t=..,p=..$<salt>$<key>", enc)
				}
				want := []string{strconv.Itoa(int(c.m)), strconv.Itoa(int(c.t)), strconv.Itoa(int(c.p))}
				if m[1] != want[0] || m[2] != want[1] || m[3] != want[2] {
					t.Errorf("parameters m=%s,t=%s,p=%s, want the Hasher's %v", m[1], m[2], m[3], want)
				}
				salt, err := blindB64.Strict().DecodeString(m[4])
				if err != nil || len(salt) != 16 || blindB64.EncodeToString(salt) != m[4] {
					t.Errorf("salt is not 16 bytes of canonical unpadded base64 (len %d, err %v)", len(salt), err)
				}
				key, err := blindB64.Strict().DecodeString(m[5])
				if err != nil || len(key) != 32 || blindB64.EncodeToString(key) != m[5] {
					t.Errorf("key is not 32 bytes of canonical unpadded base64 (len %d, err %v)", len(key), err)
				}
				if len(salt) == 16 && len(key) == 32 {
					if got := argon2.IDKey([]byte(pw), salt, c.t, c.m, c.p, 32); !bytes.Equal(got, key) {
						t.Errorf("stored key is not argon2.IDKey(password, salt, t, m, p, 32): another tool could not verify it")
					}
				}
				if err := h.Verify(ctx, pw, enc); err != nil {
					t.Errorf("Verify of its own hash = %v", err)
				}
				if h.NeedsRehash(enc) {
					t.Errorf("NeedsRehash of its own fresh hash = true")
				}
			})
		}
	}
}

func TestBlindSaltsDiffer(t *testing.T) {
	// "with a fresh random salt": two equal passwords must not share a stored hash, or one cracked
	// row reveals every user with the same password.
	h := blindNew(t, blindCheapCost(t).config(4))
	seenSalt := map[string]bool{}
	seenEnc := map[string]bool{}
	for range 32 {
		enc, err := h.Hash(context.Background(), "same password")
		if err != nil {
			t.Fatalf("Hash = %v", err)
		}
		m := blindPHCPattern.FindStringSubmatch(enc)
		if m == nil {
			t.Fatalf("Hash = %q, not a PHC string", enc)
		}
		if seenSalt[m[4]] {
			t.Errorf("salt %s repeated across hashes of the same password", m[4])
		}
		if seenEnc[enc] {
			t.Errorf("Hash returned the same text twice for the same password")
		}
		seenSalt[m[4]], seenEnc[enc] = true, true
		if salt, _ := blindB64.DecodeString(m[4]); bytes.Equal(salt, make([]byte, 16)) {
			t.Errorf("salt is all zero bytes")
		}
	}
}

func TestBlindPasswordLength(t *testing.T) {
	// "A password over 1024 bytes is refused (ErrPasswordTooLong)": bytes, not characters, and the
	// same in Verify. A Verify that truncated would accept a 1025-byte password whose first 1024
	// bytes made the hash.
	h := blindNew(t, blindCheapCost(t).config(2))
	ctx := context.Background()
	ascii1024 := strings.Repeat("a", 1024)
	stored1024, err := h.Hash(ctx, ascii1024)
	if err != nil {
		t.Fatalf("Hash of 1024 bytes = %v, want accepted", err)
	}
	tests := []struct {
		name        string
		give        string
		wantTooLong bool
	}{
		{"1024 ASCII bytes", ascii1024, false},
		{"1025 ASCII bytes", ascii1024 + "a", true},
		{"1024 bytes in 512 runes", strings.Repeat("é", 512), false},
		{"1025 bytes in 513 runes", strings.Repeat("é", 512) + "a", true},
		{"1023 bytes", ascii1024[:1023], false},
		{"4096 bytes", strings.Repeat(blindMarker, 256), true},
		{"1 MiB", strings.Repeat(blindMarker, 1<<16), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc, err := h.Hash(ctx, tt.give)
			verr := h.Verify(ctx, tt.give, stored1024)
			if !tt.wantTooLong {
				if err != nil {
					t.Errorf("Hash(%d bytes) = %v, want accepted", len(tt.give), err)
				}
				if tt.give != ascii1024 && !fault.Is(verr, password.ErrMismatch) {
					t.Errorf("Verify(%d bytes) against another password's hash = %v, want ErrMismatch", len(tt.give), verr)
				}
				return
			}
			for op, e := range map[string]error{"Hash": err, "Verify": verr} {
				if !fault.Is(e, password.ErrPasswordTooLong) {
					t.Errorf("%s(%d bytes) = %v, want ErrPasswordTooLong", op, len(tt.give), e)
					continue
				}
				if !strings.Contains(e.Error(), "maxBytes") || !strings.Contains(e.Error(), "1024") {
					t.Errorf("ERRORS.md 90602 pairs maxBytes: %s error %q has no maxBytes=1024", op, e)
				}
				blindAssertNoLeak(t, e, tt.give[len(tt.give)-16:], stored1024)
			}
			if enc != "" {
				t.Errorf("Hash refused the password but returned %q", enc)
			}
		})
	}
}

func TestBlindExternalHashesVerify(t *testing.T) {
	// "Verify reads the parameters from the stored text, so hashes made with older settings keep
	// working", "a salt of 8 to 64 bytes and a key of 16 to 64": hashes another tool wrote, with
	// costs other than the Hasher's, verify; anything not made by the password does not.
	cheap := blindCheapCost(t)
	h := blindNew(t, cheap.config(2))
	ctx := context.Background()
	tests := []struct {
		name         string
		giveCost     blindCost
		giveSalt     int
		giveKey      uint32
		givePassword string
	}{
		{"hasher's own cost", cheap, 16, 32, blindMarker},
		{"two threads", blindCost{1024, 2, 2}, 16, 32, blindMarker},
		{"higher cost than the hasher", blindCost{2048, 3, 1}, 16, 32, blindMarker},
		{"four threads", blindCost{512, 1, 4}, 16, 32, blindMarker},
		{"salt of 8 bytes", cheap, 8, 32, blindMarker},
		{"salt of 64 bytes", cheap, 64, 32, blindMarker},
		{"key of 16 bytes", cheap, 16, 16, blindMarker},
		{"key of 64 bytes", cheap, 16, 64, blindMarker},
		{"salt 8 and key 64", cheap, 8, 64, blindMarker},
		{"empty password", cheap, 16, 32, ""},
		{"NUL bytes", cheap, 16, 32, "a\x00b\x00"},
		{"invalid UTF-8", cheap, 16, 32, "\xff\xfe\xfd"},
		{"non-ASCII", cheap, 16, 32, "contraseña-密码-пароль"},
		{"1024 bytes", cheap, 16, 32, strings.Repeat("é", 512)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := password.New(tt.giveCost.config(1)); err != nil {
				t.Fatalf("premise: New refuses m=%d,t=%d,p=%d: %v", tt.giveCost.m, tt.giveCost.t, tt.giveCost.p, err)
			}
			enc := blindExternal(tt.givePassword, tt.giveCost, tt.giveSalt, tt.giveKey)
			if o := blindVerifyGuarded(h, tt.givePassword, enc); o.err != nil || o.panicked != nil || o.hung {
				t.Errorf("Verify of the right password = %v (panic %v, hung %v), want nil", o.err, o.panicked, o.hung)
			}
			var wrong []string
			if len(tt.givePassword) < 1024 {
				wrong = append(wrong, tt.givePassword+"x", "x"+tt.givePassword)
			}
			if n := len(tt.givePassword); n > 0 {
				wrong = append(wrong, tt.givePassword[:n-1], tt.givePassword[:n-1]+string([]byte{tt.givePassword[n-1] ^ 0x01}))
			}
			if strings.Contains(tt.givePassword, "\x00") {
				wrong = append(wrong, tt.givePassword[:strings.IndexByte(tt.givePassword, 0)])
			}
			if tt.givePassword == "\xff\xfe\xfd" {
				wrong = append(wrong, "���")
			}
			for _, w := range wrong {
				if err := h.Verify(ctx, w, enc); !fault.Is(err, password.ErrMismatch) {
					t.Errorf("Verify of a near-miss password (%q) = %v, want ErrMismatch", w, err)
				}
			}
		})
	}

	// A stored hash changed in any part no longer matches: the key, salt and parameters all take
	// part, and a key is compared whole, not by a prefix.
	salt := blindRandom(16)
	key := argon2.IDKey([]byte(blindMarker), salt, cheap.t, cheap.m, cheap.p, 32)
	m, ti, p := uint64(cheap.m), uint64(cheap.t), uint64(cheap.p)
	flip := func(b []byte, i int) []byte {
		c := bytes.Clone(b)
		c[i] ^= 0x01
		return c
	}
	tampered := []struct {
		name string
		give string
	}{
		{"one key bit flipped", blindPHC(m, ti, p, salt, flip(key, 31))},
		{"first key bit flipped", blindPHC(m, ti, p, salt, flip(key, 0))},
		{"one salt bit flipped", blindPHC(m, ti, p, flip(salt, 5), key)},
		{"iterations raised", blindPHC(m, ti+1, p, salt, key)},
		{"memory raised", blindPHC(m*2, ti, p, salt, key)},
		{"threads raised", blindPHC(m*2, ti, p+1, salt, key)},
		{"key cut to its first 16 bytes", blindPHC(m, ti, p, salt, key[:16])},
		{"key with one byte appended", blindPHC(m, ti, p, salt, append(bytes.Clone(key), 0))},
		{"another password's key", blindPHC(m, ti, p, salt, argon2.IDKey([]byte("other"), salt, cheap.t, cheap.m, cheap.p, 32))},
	}
	if err := h.Verify(ctx, blindMarker, blindPHC(m, ti, p, salt, key)); err != nil {
		t.Fatalf("premise: the untampered hash = %v, want nil", err)
	}
	for _, tt := range tampered {
		t.Run("tampered/"+tt.name, func(t *testing.T) {
			if o := blindVerifyGuarded(h, blindMarker, tt.give); !fault.Is(o.err, password.ErrMismatch) {
				t.Errorf("Verify = %v (panic %v), want ErrMismatch", o.err, o.panicked)
			}
		})
	}
}

func TestBlindParameterRangesMatchNew(t *testing.T) {
	// "the parameters m, t and p ... with the ranges New accepts": a cost New accepts verifies, one it
	// refuses is ErrInvalidHash "Parameter out of range" and does not parse for NeedsRehash. The
	// default hasher is the probe: every candidate has some parameter lower than 19456/2/1, so a
	// NeedsRehash of true means the text parsed. Catastrophic costs are never passed to Verify once
	// the probe says they parse, since that would try to allocate terabytes or run for hours.
	cheap := blindCheapCost(t)
	probe := blindNew(t, password.Config{})
	verifier := blindNew(t, cheap.config(1))
	tests := []struct {
		name             string
		give             blindCost
		giveCatastrophic bool
	}{
		{"memory 1 KiB", blindCost{1, 1, 1}, false},
		{"memory below 8 KiB per thread", blindCost{8, 1, 4}, false},
		{"memory 4 KiB", blindCost{4, 1, 1}, false},
		{"255 threads", blindCost{2048, 1, 255}, false},
		{"1 MiB, 3 iterations, 2 threads", blindCost{1024, 3, 2}, false},
		{"2 MiB, 1 iteration, 4 threads", blindCost{2048, 1, 4}, false},
		{"max uint32 memory", blindCost{math.MaxUint32, 1, 1}, true},
		{"1 TiB memory", blindCost{1 << 30, 1, 1}, true},
		{"max uint32 iterations", blindCost{cheap.m, math.MaxUint32, 1}, true},
		{"a million iterations", blindCost{cheap.m, 1 << 20, 1}, true},
	}
	accepted := 0
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, newErr := password.New(tt.give.config(1))
			if newErr == nil {
				accepted++
				if tt.giveCatastrophic {
					t.Logf("New accepts m=%d,t=%d,p=%d; too costly to verify here", tt.give.m, tt.give.t, tt.give.p)
					return
				}
				enc := blindExternal(blindMarker, tt.give, 16, 32)
				if o := blindVerifyGuarded(verifier, blindMarker, enc); o.err != nil || o.panicked != nil || o.hung {
					t.Errorf("New accepts m=%d,t=%d,p=%d but Verify of a hash with that cost = %v (panic %v, hung %v), want nil",
						tt.give.m, tt.give.t, tt.give.p, o.err, o.panicked, o.hung)
				}
				return
			}
			enc := blindPHC(uint64(tt.give.m), uint64(tt.give.t), uint64(tt.give.p), blindRandom(16), blindRandom(32))
			got, panicked := blindNeedsRehashGuarded(probe, enc)
			if panicked != nil || got {
				t.Errorf("New refuses m=%d,t=%d,p=%d but NeedsRehash parses a hash with it (true=%v, panic %v); "+
					"header: \"A hash that does not parse is false\"", tt.give.m, tt.give.t, tt.give.p, got, panicked)
				if tt.giveCatastrophic {
					return
				}
			}
			o := blindVerifyGuarded(verifier, blindMarker, enc)
			if o.panicked != nil || o.hung {
				t.Fatalf("Verify panicked (%v) or hung (%v) on a refused cost", o.panicked, o.hung)
			}
			if !fault.Is(o.err, password.ErrInvalidHash) || !strings.Contains(o.err.Error(), "Parameter out of range") {
				t.Errorf("New refuses m=%d,t=%d,p=%d, Verify = %v, want ErrInvalidHash reason \"Parameter out of range\"",
					tt.give.m, tt.give.t, tt.give.p, o.err)
			}
		})
	}
	if accepted < 2 {
		t.Errorf("New accepted only %d of the candidate costs; older settings cannot keep working", accepted)
	}
}

func TestBlindInvalidHashReasons(t *testing.T) {
	// "Verify accepts only what Hash writes, read strictly ... Anything else is ErrInvalidHash, whose
	// reason pair is one of ..." and "whose reason never quotes it". Each row is wrong in one way; where
	// the header does not fix which check runs first, a row allows several reasons. Every listed
	// reason must be reachable.
	cheap := blindCheapCost(t)
	params := fmt.Sprintf("m=%d,t=%d,p=%d", cheap.m, cheap.t, cheap.p)
	salt, key := blindRandom(16), blindRandom(32)
	s, k := blindB64.EncodeToString(salt), blindB64.EncodeToString(key)
	with := func(scheme, version, params, salt, key string) string {
		return "$" + scheme + "$" + version + "$" + params + "$" + salt + "$" + key
	}
	valid := with("argon2id", "v=19", params, s, k)
	pm := func(m, t, p string) string { return "m=" + m + ",t=" + t + ",p=" + p }
	ms, ts, ps := strconv.Itoa(int(cheap.m)), strconv.Itoa(int(cheap.t)), strconv.Itoa(int(cheap.p))
	urlSaltBytes := append(bytes.Repeat([]byte{0xfb, 0xff, 0xbf}, 5), 0xfb)
	urlSalt := strings.NewReplacer("+", "-", "/", "_").Replace(blindB64.EncodeToString(urlSaltBytes))
	urlKeyBytes := append(bytes.Repeat([]byte{0xfb, 0xff, 0xbf}, 10), 0xfb, 0xff)
	urlKey := strings.NewReplacer("+", "-", "/", "_").Replace(blindB64.EncodeToString(urlKeyBytes))
	huge := strings.Repeat("A", 1<<20)

	const (
		mh = "Malformed hash"
		tl = "Too long"
		na = "Not Argon2id"
		uv = "Unsupported version"
		mp = "Malformed parameters"
		pr = "Parameter out of range"
		mS = "Malformed salt"
		mk = "Malformed key"
		sl = "Salt length out of range"
		kl = "Key length out of range"
	)
	tests := []struct {
		name  string
		give  string
		allow []string
	}{
		{"empty", "", []string{mh}},
		{"no dollar", "argon2id", []string{mh, na}},
		{"only dollars", "$$$$$", []string{mh, na}},
		{"missing key", "$argon2id$v=19$" + params + "$" + s, []string{mh}},
		{"missing version field", "$argon2id$" + params + "$" + s + "$" + k, []string{mh, uv, mp}},
		{"extra field", valid + "$" + k, []string{mh, mk}},
		{"trailing dollar", valid + "$", []string{mh, mk}},
		{"no leading dollar", valid[1:], []string{mh, na}},
		{"leading space", " " + valid, []string{mh, na}},
		{"trailing newline", valid + "\n", []string{mh, mk}},
		{"1 MiB of A", huge, []string{tl, mh}},
		{"1 MiB key", with("argon2id", "v=19", params, s, huge), []string{tl, kl}},
		{"1 MiB salt", with("argon2id", "v=19", params, huge, k), []string{tl, sl}},
		{"argon2i", with("argon2i", "v=19", params, s, k), []string{na}},
		{"argon2d", with("argon2d", "v=19", params, s, k), []string{na}},
		{"Argon2id capitalized", with("Argon2id", "v=19", params, s, k), []string{na}},
		{"ARGON2ID", with("ARGON2ID", "v=19", params, s, k), []string{na}},
		{"argon2id2", with("argon2id2", "v=19", params, s, k), []string{na}},
		{"scrypt", with("scrypt", "v=19", params, s, k), []string{na}},
		{"bcrypt", "$2b$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW", []string{mh, na}},
		{"version 16", with("argon2id", "v=16", params, s, k), []string{uv}},
		{"version 20", with("argon2id", "v=20", params, s, k), []string{uv}},
		{"version 0", with("argon2id", "v=0", params, s, k), []string{uv}},
		{"version 019", with("argon2id", "v=019", params, s, k), []string{uv, mh, mp}},
		{"version +19", with("argon2id", "v=+19", params, s, k), []string{uv, mh, mp}},
		{"version V=19", with("argon2id", "V=19", params, s, k), []string{uv, mh, mp}},
		{"version empty", with("argon2id", "v=", params, s, k), []string{uv, mh, mp}},
		{"version overflow", with("argon2id", "v=99999999999999999999", params, s, k), []string{uv, mh, mp}},
		{"parameters out of order", with("argon2id", "v=19", "t="+ts+",m="+ms+",p="+ps, s, k), []string{mp}},
		{"parameter p missing", with("argon2id", "v=19", "m="+ms+",t="+ts, s, k), []string{mp}},
		{"extra parameter", with("argon2id", "v=19", params+",k=1", s, k), []string{mp}},
		{"memory not a number", with("argon2id", "v=19", pm("abc", ts, ps), s, k), []string{mp}},
		{"memory with leading zero", with("argon2id", "v=19", pm("0"+ms, ts, ps), s, k), []string{mp}},
		{"memory with plus sign", with("argon2id", "v=19", pm("+"+ms, ts, ps), s, k), []string{mp}},
		{"memory with a space", with("argon2id", "v=19", pm(" "+ms, ts, ps), s, k), []string{mp}},
		{"memory negative", with("argon2id", "v=19", pm("-"+ms, ts, ps), s, k), []string{mp}},
		{"memory in hex", with("argon2id", "v=19", pm("0x40", ts, ps), s, k), []string{mp}},
		{"threads with trailing junk", with("argon2id", "v=19", pm(ms, ts, ps+"x"), s, k), []string{mp}},
		{"uppercase M", with("argon2id", "v=19", "M="+ms+",t="+ts+",p="+ps, s, k), []string{mp}},
		{"semicolons", with("argon2id", "v=19", "m="+ms+";t="+ts+";p="+ps, s, k), []string{mp}},
		{"parameters empty", with("argon2id", "v=19", "", s, k), []string{mp, mh}},
		{"memory overflows uint32", with("argon2id", "v=19", pm("4294967296", ts, ps), s, k), []string{mp, pr}},
		{"iterations overflow uint32", with("argon2id", "v=19", pm(ms, "4294967296", ps), s, k), []string{mp, pr}},
		{"threads overflow uint8", with("argon2id", "v=19", pm(ms, ts, "256"), s, k), []string{mp, pr}},
		{"memory overflows uint64", with("argon2id", "v=19", pm("99999999999999999999999", ts, ps), s, k), []string{mp, pr}},
		{"memory zero", with("argon2id", "v=19", pm("0", ts, ps), s, k), []string{pr, mp}},
		{"iterations zero", with("argon2id", "v=19", pm(ms, "0", ps), s, k), []string{pr, mp}},
		{"threads zero", with("argon2id", "v=19", pm(ms, ts, "0"), s, k), []string{pr, mp}},
		{"salt with a bad character", with("argon2id", "v=19", params, s[:21]+"!", k), []string{mS}},
		{"salt padded", with("argon2id", "v=19", params, base64.StdEncoding.EncodeToString(salt), k), []string{mS}},
		{"salt in the URL alphabet", with("argon2id", "v=19", params, urlSalt, k), []string{mS}},
		{"salt not canonical", with("argon2id", "v=19", params, blindNonCanonical(s), k), []string{mS}},
		{"salt with a newline inside", with("argon2id", "v=19", params, s[:10]+"\n"+s[10:], k), []string{mS, mh}},
		{"salt of impossible length", with("argon2id", "v=19", params, s[:21], k), []string{mS}},
		{"salt empty", with("argon2id", "v=19", params, "", k), []string{mS, sl, mh}},
		{"key with a bad character", with("argon2id", "v=19", params, s, k[:42]+"!"), []string{mk}},
		{"key padded", with("argon2id", "v=19", params, s, base64.StdEncoding.EncodeToString(key)), []string{mk}},
		{"key in the URL alphabet", with("argon2id", "v=19", params, s, urlKey), []string{mk}},
		{"key not canonical", with("argon2id", "v=19", params, s, blindNonCanonical(k)), []string{mk}},
		{"key with a carriage return inside", with("argon2id", "v=19", params, s, k[:20]+"\r"+k[20:]), []string{mk, mh}},
		{"key of impossible length", with("argon2id", "v=19", params, s, k[:41]), []string{mk}},
		{"key empty", with("argon2id", "v=19", params, s, ""), []string{mk, kl, mh}},
		{"salt of 7 bytes", with("argon2id", "v=19", params, blindB64.EncodeToString(salt[:7]), k), []string{sl}},
		{"salt of 65 bytes", with("argon2id", "v=19", params, blindB64.EncodeToString(blindRandom(65)), k), []string{sl}},
		{"key of 15 bytes", with("argon2id", "v=19", params, s, blindB64.EncodeToString(key[:15])), []string{kl}},
		{"key of 65 bytes", with("argon2id", "v=19", params, s, blindB64.EncodeToString(blindRandom(65))), []string{kl}},
	}

	// Fixture check: the untouched hash parses (it only fails to match), so every row below is
	// refused for its one defect and not for something in the shared pieces.
	if err := blindNew(t, cheap.config(1)).Verify(context.Background(), "x", valid); !fault.Is(err, password.ErrMismatch) {
		t.Fatalf("premise: the well-formed hash = %v, want ErrMismatch", err)
	}
	probe := blindNew(t, password.Config{})
	seen := map[string]bool{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := blindVerifyGuarded(blindNew(t, cheap.config(1)), "x", tt.give)
			if o.hung || o.panicked != nil {
				t.Fatalf("Verify hung (%v) or panicked (%v); want ErrInvalidHash", o.hung, o.panicked)
			}
			if !fault.Is(o.err, password.ErrInvalidHash) {
				t.Fatalf("Verify = %v, want ErrInvalidHash", o.err)
			}
			got := blindReasonsIn(o.err)
			if len(got) != 1 {
				t.Errorf("error %q carries reasons %v, want exactly one of %v", o.err, got, tt.allow)
			} else {
				seen[got[0]] = true
				ok := false
				for _, a := range tt.allow {
					ok = ok || a == got[0]
				}
				if !ok {
					t.Errorf("reason %q, want one of %v", got[0], tt.allow)
				}
			}
			secrets := []string{tt.give, s, k}
			if len(tt.give) > 64 {
				secrets = append(secrets, tt.give[len(tt.give)-64:])
			}
			blindAssertNoLeak(t, o.err, secrets...)
			if got, panicked := blindNeedsRehashGuarded(probe, tt.give); got || panicked != nil {
				t.Errorf("NeedsRehash = %v (panic %v); header: \"A hash that does not parse is false\"", got, panicked)
			}
		})
	}
	for _, r := range blindReasons {
		if !seen[r] {
			t.Errorf("no malformed hash produced reason %q, which the header lists", r)
		}
	}
}

func TestBlindNeedsRehash(t *testing.T) {
	// "NeedsRehash is true when the stored hash parses and any of its memory, iterations or threads
	// is lower than the Hasher's ... a hash with higher settings is false".
	base := blindCost{m: 1024, t: 3, p: 2}
	h := blindNew(t, base.config(2))
	salt, key := blindRandom(16), blindRandom(32)
	phc := func(m, t, p uint64) string { return blindPHC(m, t, p, salt, key) }
	tests := []struct {
		name string
		give string
		want bool
	}{
		{"same cost", phc(1024, 3, 2), false},
		{"memory lower", phc(512, 3, 2), true},
		{"iterations lower", phc(1024, 2, 2), true},
		{"threads lower", phc(1024, 3, 1), true},
		{"all higher", phc(2048, 4, 4), false},
		{"memory higher", phc(2048, 3, 2), false},
		{"iterations higher", phc(1024, 4, 2), false},
		{"threads higher", phc(1024, 3, 4), false},
		{"memory higher, iterations lower", phc(4096, 2, 2), true},
		{"iterations higher, threads lower", phc(1024, 9, 1), true},
		{"memory lower, others higher", phc(1023, 9, 8), true},
		{"garbage", "not a hash", false},
		{"empty", "", false},
		{"lower cost but not argon2id", strings.Replace(phc(512, 1, 1), "argon2id", "argon2i", 1), false},
		{"lower cost but bad version", strings.Replace(phc(512, 1, 1), "v=19", "v=16", 1), false},
		{"lower cost but salt too short", blindPHC(512, 1, 1, salt[:7], key), false},
	}
	for _, c := range []blindCost{{512, 3, 2}, {1024, 2, 2}, {1024, 3, 1}} {
		if _, err := password.New(c.config(1)); err != nil {
			t.Fatalf("premise: New refuses the lower cost m=%d,t=%d,p=%d: %v", c.m, c.t, c.p, err)
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := h.NeedsRehash(tt.give); got != tt.want {
				t.Errorf("NeedsRehash = %v, want %v", got, tt.want)
			}
		})
	}
	t.Run("a real hash from a weaker hasher", func(t *testing.T) {
		weak := blindNew(t, blindCost{512, 3, 2}.config(1))
		enc, err := weak.Hash(context.Background(), "x")
		if err != nil {
			t.Fatalf("Hash = %v", err)
		}
		if !h.NeedsRehash(enc) {
			t.Errorf("NeedsRehash of a weaker hasher's output = false")
		}
		if weak.NeedsRehash(enc) {
			t.Errorf("NeedsRehash of its own output = true")
		}
	})
}

func TestBlindContextAlreadyOver(t *testing.T) {
	// "A context that is over ... is ErrCanceled or ErrTimeout and nothing was hashed", in Hash and in
	// Verify. A slow hasher shows nothing was hashed: the call returns long before one hash could end.
	// A Verify that returned nil on a dead context would let a login through without checking.
	slow := blindSlowSetup(t)
	h := blindNew(t, slow.cfg)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	tests := []struct {
		name       string
		giveCtx    context.Context
		wantCode   fault.Code
		otherCode  fault.Code
		wantCtxErr error
	}{
		{"canceled", canceled, password.ErrCanceled, password.ErrTimeout, context.Canceled},
		{"deadline passed", expired, password.ErrTimeout, password.ErrCanceled, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			enc, herr := h.Hash(tt.giveCtx, slow.pw)
			hashTook := time.Since(start)
			start = time.Now()
			verr := h.Verify(tt.giveCtx, slow.pw, slow.enc)
			verifyTook := time.Since(start)
			if enc != "" {
				t.Errorf("Hash on a dead context returned %q; header: \"nothing was hashed\"", enc)
			}
			for op, e := range map[string]error{"Hash": herr, "Verify": verr} {
				if !fault.Is(e, tt.wantCode) || fault.Is(e, tt.otherCode) {
					t.Errorf("%s = %v, want %v", op, e, tt.wantCode)
				}
				if !errors.Is(e, tt.wantCtxErr) {
					t.Errorf("ERRORS.md: %v wraps the context's error; %s = %v does not wrap %v", tt.wantCode, op, e, tt.wantCtxErr)
				}
			}
			for op, took := range map[string]time.Duration{"Hash": hashTook, "Verify": verifyTook} {
				if took > slow.d/4 {
					t.Errorf("%s on a dead context took %v, a hash takes %v: it hashed anyway", op, took, slow.d)
				}
			}
		})
	}
}

func TestBlindContextEndsWhileWaiting(t *testing.T) {
	// "A context that ... ends while Hash waits for a slot, is ErrCanceled or ErrTimeout and nothing
	// was hashed". One holder fills the only slot; four waiters give up in turn; then the slot must
	// still be free for the next caller, so a waiter that gave up did not keep it.
	slow := blindSlowSetup(t)
	cfg := slow.cfg
	cfg.MaxConcurrent = 1
	h := blindNew(t, cfg)
	head, wait := slow.d/6, slow.d/10
	holders := blindStartHolders(1, func() error {
		_, err := h.Hash(context.Background(), "blind-holder")
		return err
	})
	time.Sleep(head)

	tests := []struct {
		name       string
		giveVerify bool
		giveCancel bool
		wantCode   fault.Code
		wantCtxErr error
	}{
		{"Hash, deadline while waiting", false, false, password.ErrTimeout, context.DeadlineExceeded},
		{"Hash, canceled while waiting", false, true, password.ErrCanceled, context.Canceled},
		{"Verify, deadline while waiting", true, false, password.ErrTimeout, context.DeadlineExceeded},
		{"Verify, canceled while waiting", true, true, password.ErrCanceled, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			if tt.giveCancel {
				ctx, cancel = context.WithCancel(context.Background())
				timer := time.AfterFunc(wait, cancel)
				defer timer.Stop()
			} else {
				ctx, cancel = context.WithTimeout(context.Background(), wait)
			}
			defer cancel()
			start := time.Now()
			var err error
			var enc string
			if tt.giveVerify {
				err = h.Verify(ctx, slow.pw, slow.enc)
			} else {
				enc, err = h.Hash(ctx, "blind-waiter")
			}
			took := time.Since(start)
			if !fault.Is(err, tt.wantCode) {
				t.Errorf("= %v, want %v", err, tt.wantCode)
			}
			if !errors.Is(err, tt.wantCtxErr) {
				t.Errorf("ERRORS.md: wraps the context's error; %v does not wrap %v", err, tt.wantCtxErr)
			}
			if enc != "" {
				t.Errorf("Hash returned %q; header: \"nothing was hashed\"", enc)
			}
			if took > slow.d/2 {
				t.Errorf("took %v with a %v context while a hash takes %v: it waited past its context", took, wait, slow.d)
			}
		})
	}

	for _, r := range holders() {
		if r.err != nil {
			t.Errorf("holder Hash = %v", r.err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*slow.d)
	defer cancel()
	if _, err := h.Hash(ctx, "blind-after"); err != nil {
		t.Errorf("Hash after the waiters gave up = %v: a waiter kept the slot", err)
	}
}

func TestBlindMaxConcurrent(t *testing.T) {
	// "lets at most MaxConcurrent hashes run at once" and the default "at most 4 hashes at once".
	// Full: with cap holders running, a further call with a short deadline waits and times out (Verify
	// hashes too, so it takes a slot). Below the cap: with cap-1 holders running, one more call starts
	// at once, so it ends about when they do; had it waited for a slot it would end a whole hash later.
	// Ends are compared rather than durations, since concurrent hashes slow each other down.
	slow := blindSlowSetup(t)
	tests := []struct {
		name           string
		giveCap        int
		wantCap        int
		giveHoldVerify bool
	}{
		{"default cap is 4", 0, 4, false},
		{"cap 2", 2, 2, false},
		{"cap 1 held by Verify", 1, 1, true},
		{"cap 3", 3, 3, false},
	}
	for _, tt := range tests {
		cfg := slow.cfg
		cfg.MaxConcurrent = tt.giveCap
		h := blindNew(t, cfg)
		hold := func(n int) func() []blindHeld {
			return blindStartHolders(n, func() error {
				if tt.giveHoldVerify {
					return h.Verify(context.Background(), slow.pw, slow.enc)
				}
				_, err := h.Hash(context.Background(), "blind-holder")
				return err
			})
		}
		t.Run(tt.name+"/full", func(t *testing.T) {
			blindAttempts(t, func() []string {
				var fails []string
				holders := hold(tt.wantCap)
				time.Sleep(slow.d / 6)
				for _, verify := range []bool{false, true} {
					ctx, cancel := context.WithTimeout(context.Background(), slow.d/10)
					start := time.Now()
					var err error
					if verify {
						err = h.Verify(ctx, slow.pw, slow.enc)
					} else {
						_, err = h.Hash(ctx, "blind-waiter")
					}
					took := time.Since(start)
					cancel()
					if !fault.Is(err, password.ErrTimeout) {
						fails = append(fails, fmt.Sprintf("with %d slots held, a call with a short deadline (Verify %v) = %v after %v, want ErrTimeout: the cap let it run",
							tt.wantCap, verify, err, took))
					} else if took > slow.d/2 {
						fails = append(fails, fmt.Sprintf("waiter (Verify %v) took %v, longer than its deadline allows", verify, took))
					}
				}
				for i, r := range holders() {
					if r.err != nil {
						fails = append(fails, fmt.Sprintf("holder %d = %v", i, r.err))
					}
				}
				return fails
			})
		})
		if tt.wantCap < 2 {
			continue
		}
		t.Run(tt.name+"/below the cap", func(t *testing.T) {
			blindAttempts(t, func() []string {
				var fails []string
				holders := hold(tt.wantCap - 1)
				time.Sleep(slow.d / 6)
				if _, err := h.Hash(context.Background(), "blind-last-slot"); err != nil {
					fails = append(fails, fmt.Sprintf("Hash in the last free slot = %v", err))
				}
				lastEnd := time.Now()
				var holdersEnd time.Time
				for i, r := range holders() {
					if r.err != nil {
						fails = append(fails, fmt.Sprintf("holder %d = %v", i, r.err))
					}
					if r.end.After(holdersEnd) {
						holdersEnd = r.end
					}
				}
				if late := lastEnd.Sub(holdersEnd); late > slow.d/2 {
					fails = append(fails, fmt.Sprintf("call %d ended %v after the other %d (a hash takes %v): it waited for a slot, so fewer than %d run at once",
						tt.wantCap, late, tt.wantCap-1, slow.d, tt.wantCap))
				}
				return fails
			})
		})
	}
}

func TestBlindNoWaitWhenSlotsFull(t *testing.T) {
	// "A password over 1024 bytes is refused (ErrPasswordTooLong) before it waits for a slot" and
	// NeedsRehash "takes no slot: it hashes nothing". With the only slot held, these answer at once.
	slow := blindSlowSetup(t)
	cfg := slow.cfg
	cfg.MaxConcurrent = 1
	h := blindNew(t, cfg)
	holders := blindStartHolders(1, func() error {
		_, err := h.Hash(context.Background(), "blind-holder")
		return err
	})
	time.Sleep(slow.d / 6)
	tooLong := strings.Repeat("a", 1025)
	lower := strings.Replace(slow.enc, fmt.Sprintf("m=%d,", cfg.Memory), fmt.Sprintf("m=%d,", cfg.Memory-1), 1)
	tests := []struct {
		name string
		run  func(ctx context.Context) error
	}{
		{"Hash too long", func(ctx context.Context) error {
			_, err := h.Hash(ctx, tooLong)
			if !fault.Is(err, password.ErrPasswordTooLong) {
				return fmt.Errorf("Hash = %v, want ErrPasswordTooLong", err)
			}
			return nil
		}},
		{"Verify too long", func(ctx context.Context) error {
			if err := h.Verify(ctx, tooLong, slow.enc); !fault.Is(err, password.ErrPasswordTooLong) {
				return fmt.Errorf("Verify = %v, want ErrPasswordTooLong", err)
			}
			return nil
		}},
		{"NeedsRehash same cost", func(context.Context) error {
			if h.NeedsRehash(slow.enc) {
				return errors.New("NeedsRehash of a same-cost hash = true")
			}
			return nil
		}},
		{"NeedsRehash lower cost", func(context.Context) error {
			if !h.NeedsRehash(lower) {
				return errors.New("NeedsRehash of a lower-memory hash = false")
			}
			return nil
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*slow.d)
			defer cancel()
			start := time.Now()
			if err := tt.run(ctx); err != nil {
				t.Error(err)
			}
			if took := time.Since(start); took > slow.d/4 {
				t.Errorf("took %v with the only slot held (a hash takes %v): it waited for the slot", took, slow.d)
			}
		})
	}
	for _, r := range holders() {
		if r.err != nil {
			t.Errorf("holder Hash = %v", r.err)
		}
	}
}

func TestBlindSlotReleasedAfterFailures(t *testing.T) {
	// A slot not given back after an error (or a recovered panic) would, with a cap of 1, block every
	// later call: here that shows as ErrTimeout where the call's own fault was expected.
	cheap := blindCheapCost(t)
	h := blindNew(t, cheap.config(1))
	good, err := h.Hash(context.Background(), blindMarker)
	if err != nil {
		t.Fatalf("Hash = %v", err)
	}
	hostile := fmt.Sprintf("$argon2id$v=19$m=%d,t=0,p=0$%s$%s", cheap.m,
		blindB64.EncodeToString(blindRandom(16)), blindB64.EncodeToString(blindRandom(32)))
	dead, cancel := context.WithCancel(context.Background())
	cancel()
	tooLong := strings.Repeat("a", 1025)
	ops := []struct {
		name     string
		run      func(ctx context.Context) error
		wantCode fault.Code
	}{
		{"Verify mismatch", func(ctx context.Context) error { return h.Verify(ctx, "wrong", good) }, password.ErrMismatch},
		{"Verify invalid hash", func(ctx context.Context) error { return h.Verify(ctx, "x", good[:len(good)-2]+"!!") }, password.ErrInvalidHash},
		{"Hash canceled", func(context.Context) error { _, err := h.Hash(dead, "x"); return err }, password.ErrCanceled},
		{"Verify canceled", func(context.Context) error { return h.Verify(dead, blindMarker, good) }, password.ErrCanceled},
		{"Hash too long", func(ctx context.Context) error { _, err := h.Hash(ctx, tooLong); return err }, password.ErrPasswordTooLong},
		{"Verify too long", func(ctx context.Context) error { return h.Verify(ctx, tooLong, good) }, password.ErrPasswordTooLong},
		{"Verify zero iterations and threads", func(context.Context) error {
			o := blindVerifyGuarded(h, "x", hostile)
			if o.panicked != nil {
				return fmt.Errorf("panicked: %v", o.panicked)
			}
			return o.err
		}, password.ErrInvalidHash},
	}
	for round := range 3 {
		for _, op := range ops {
			t.Run(fmt.Sprintf("round %d/%s", round, op.name), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := op.run(ctx); !fault.Is(err, op.wantCode) {
					t.Errorf("= %v, want %v", err, op.wantCode)
				}
			})
		}
	}
	ctx, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	if _, err := h.Hash(ctx, "after"); err != nil {
		t.Errorf("Hash after the failures = %v: a slot was not released", err)
	}
	if err := h.Verify(ctx, blindMarker, good); err != nil {
		t.Errorf("Verify after the failures = %v: a slot was not released", err)
	}
}

func TestBlindSecretsNeverLeak(t *testing.T) {
	// "none carries the password, a stored hash or the value of a setting": an error is logged, and
	// a log must not become a copy of the credentials table.
	cheap := blindCheapCost(t)
	h := blindNew(t, cheap.config(1))
	ctx := context.Background()
	enc, err := h.Hash(ctx, blindMarker)
	if err != nil {
		t.Fatalf("Hash = %v", err)
	}
	parts := strings.Split(enc, "$")
	salt, key := parts[4], parts[5]
	other := "Jd5Hs2Pb9Gc7Mf3Y"
	dead, cancel := context.WithCancel(ctx)
	cancel()
	expired, cancel2 := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer cancel2()
	tooLong := strings.Repeat(blindMarker, 65)
	badVersion := strings.Replace(enc, "v=19", "v=18", 1)
	badSalt := strings.Replace(enc, "$"+salt+"$", "$"+blindNonCanonical(salt)+"$", 1)
	tests := []struct {
		name        string
		run         func() error
		giveSecrets []string
	}{
		{"mismatch", func() error { return h.Verify(ctx, other, enc) }, []string{other, blindMarker, enc, salt, key}},
		{"Hash too long", func() error { _, err := h.Hash(ctx, tooLong); return err }, []string{blindMarker}},
		{"Verify too long", func() error { return h.Verify(ctx, tooLong, enc) }, []string{blindMarker, enc, salt, key}},
		{"bad version", func() error { return h.Verify(ctx, blindMarker, badVersion) }, []string{blindMarker, badVersion, salt, key}},
		{"non-canonical salt", func() error { return h.Verify(ctx, blindMarker, badSalt) }, []string{blindMarker, badSalt, salt, key}},
		{"Hash canceled", func() error { _, err := h.Hash(dead, blindMarker); return err }, []string{blindMarker}},
		{"Verify deadline passed", func() error { return h.Verify(expired, blindMarker, enc) }, []string{blindMarker, enc, salt, key}},
		{"New with a negative cap", func() error {
			_, err := password.New(password.Config{MaxConcurrent: -987654321})
			return err
		}, []string{"987654321"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.run()
			if err == nil {
				t.Fatalf("want an error, got nil")
			}
			blindAssertNoLeak(t, err, tt.giveSecrets...)
		})
	}
}

func TestBlindConcurrentUse(t *testing.T) {
	// "Safe for concurrent use": many goroutines on one Hasher, under -race, each still verifying only
	// its own password, with a cap smaller than the callers so they contend for slots.
	h := blindNew(t, blindCheapCost(t).config(2))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	const n = 16
	encs := make([]string, n)
	pw := func(i int) string { return fmt.Sprintf("blind-concurrent-%02d", i) }
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			enc, err := h.Hash(ctx, pw(i))
			if err != nil {
				t.Errorf("Hash %d = %v", i, err)
				return
			}
			if err := h.Verify(ctx, pw(i), enc); err != nil {
				t.Errorf("Verify %d = %v", i, err)
			}
			if h.NeedsRehash(enc) {
				t.Errorf("NeedsRehash %d = true", i)
			}
			encs[i] = enc
		}()
	}
	wg.Wait()
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := h.Verify(ctx, pw(i), encs[(i+1)%n]); !fault.Is(err, password.ErrMismatch) {
				t.Errorf("Verify of password %d against hash %d = %v, want ErrMismatch", i, (i+1)%n, err)
			}
		}()
	}
	wg.Wait()
}
