package encryption_test

// Blind tests: written only from the package's public header (go doc -all) and docs/ERRORS.md,
// without reading the implementation. Each test quotes the promise it checks.

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

// blindRaw makes 32 key bytes that are printable and distinctive, so a leak shows up whether it
// is printed raw, in base64, in hex or as a decimal byte slice.
func blindRaw(label string) []byte {
	raw := []byte(strings.Repeat(label, 32/len(label)+1))[:32]
	return raw
}

func blindKey(label string) string {
	return base64.StdEncoding.EncodeToString(blindRaw(label))
}

// blindLeakForms are the ways key bytes could appear in printed text.
func blindLeakForms(label string) []string {
	raw := blindRaw(label)
	decimal := fmt.Sprint(raw[:8])
	// An AES key schedule starts with the key itself as 32-bit words, so a printed cipher shows
	// the key as decimal words in either byte order.
	var little, big []string
	for i := 0; i < 16; i += 4 {
		little = append(little, strconv.FormatUint(uint64(binary.LittleEndian.Uint32(raw[i:])), 10))
		big = append(big, strconv.FormatUint(uint64(binary.BigEndian.Uint32(raw[i:])), 10))
	}
	return []string{
		string(raw),
		blindKey(label),
		hex.EncodeToString(raw),
		strings.ToUpper(hex.EncodeToString(raw)),
		strings.Trim(decimal, "[]"),
		base64.RawURLEncoding.EncodeToString(raw),
		strings.Join(little, " "),
		strings.Join(big, " "),
	}
}

var (
	blindKeyOld   = blindKey("BlindOldSealKey!")
	blindKeyNew   = blindKey("BlindNewSealKey#")
	blindKeyOther = blindKey("BlindOtherSeal$$")
	blindKeyIndex = blindKey("BlindIndexKey%%%")
)

func blindRing(t *testing.T, keys string) *encryption.Keyring {
	t.Helper()
	ring, err := encryption.NewKeyring(keys)
	if err != nil {
		t.Fatalf("NewKeyring() error = %v", err)
	}
	return ring
}

func blindIndex(t *testing.T, key string) *encryption.Index {
	t.Helper()
	index, err := encryption.NewIndex(key)
	if err != nil {
		t.Fatalf("NewIndex() error = %v", err)
	}
	return index
}

// "NewKeyring parses "<id>:<base64 key>[,<id>:<base64 key>...]" ... Spaces around an entry are
// ignored." Valid rings must be accepted, or a correct deployment fails at startup.
func TestBlindNewKeyringAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give string
	}{
		{"one entry", "k1:" + blindKeyOld},
		{"two entries", "k2:" + blindKeyNew + ",k1:" + blindKeyOld},
		{"spaces around entries", "  k2:" + blindKeyNew + " ,\tk1:" + blindKeyOld + "  "},
		{"key with + and /", "k1:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xff, 0xbf}, 11)[:32])},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ring, err := encryption.NewKeyring(tt.give)
			if err != nil {
				t.Fatalf("NewKeyring() error = %v", err)
			}
			sealed := ring.Seal("blind value", "blind.purpose")
			if got, err := ring.Open(sealed, "blind.purpose"); err != nil || got != "blind value" {
				t.Errorf("Open(Seal()) = %q, %v, want the plaintext", got, err)
			}
		})
	}
}

// "A key is 32 random bytes in standard base64"; "A bad entry is an ErrInvalidKey with its 1-based
// position and a fixed reason, never its text." ErrInvalidKey is "the caller's to fix".
func TestBlindNewKeyringRefuses(t *testing.T) {
	t.Parallel()

	secret := "BlindSecretNotBase64!!Never.Print"
	short := base64.StdEncoding.EncodeToString(blindRaw("BlindShort")[:16])
	long := base64.StdEncoding.EncodeToString(append(blindRaw("BlindLong33"), 'x'))
	almost := base64.StdEncoding.EncodeToString(blindRaw("BlindAlmost")[:31])
	urlAlphabet := base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0xff}, 32))
	tests := []struct {
		name       string
		give       string
		wantEntry  string
		wantHidden string
	}{
		{"empty", "", "", ""},
		{"only spaces", "   ", "", ""},
		{"no colon", "k1" + blindKeyOld, "1", ""},
		{"empty key", "k1:", "1", ""},
		{"empty id", ":" + blindKeyOld, "1", ""},
		{"not base64", "k1:" + secret, "1", secret},
		{"16 bytes", "k1:" + short, "1", short},
		{"31 bytes", "k1:" + almost, "1", almost},
		{"33 bytes", "k1:" + long, "1", long},
		{"url alphabet", "k1:" + urlAlphabet, "1", urlAlphabet},
		{"second entry bad", "k1:" + blindKeyOld + ",k2:" + secret, "2", secret},
		{"third entry bad", "k1:" + blindKeyOld + ",k2:" + blindKeyNew + ",k3:" + short, "3", short},
		{"empty second entry", "k1:" + blindKeyOld + ",", "2", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ring, err := encryption.NewKeyring(tt.give)
			if err == nil {
				t.Fatalf("NewKeyring(%q) = %v, nil; want ErrInvalidKey", tt.give, ring)
			}
			if got := fault.CodeOf(err); got != encryption.ErrInvalidKey {
				t.Errorf("CodeOf() = %v, want %v", got, encryption.ErrInvalidKey)
			}
			if !fault.Expected(err) {
				t.Error("Expected() = false; a bad key at startup is the caller's to fix")
			}
			text := err.Error()
			if tt.wantEntry != "" && !strings.Contains(text, "entry="+tt.wantEntry) {
				t.Errorf("Error() = %q, want the 1-based position entry=%s", text, tt.wantEntry)
			}
			if tt.wantHidden != "" && strings.Contains(text, tt.wantHidden) {
				t.Errorf("Error() = %q, leaks the entry's key text", text)
			}
		})
	}
}

// "A bad key is an ErrInvalidKey with a fixed reason, never its text."
func TestBlindNewIndexRefuses(t *testing.T) {
	t.Parallel()

	secret := "BlindIndexSecret!!NotBase64"
	tests := []struct {
		name string
		give string
	}{
		{"empty", ""},
		{"not base64", secret},
		{"16 bytes", base64.StdEncoding.EncodeToString(blindRaw("BlindIdxShort")[:16])},
		{"33 bytes", base64.StdEncoding.EncodeToString(append(blindRaw("BlindIdxLong"), 'y'))},
		{"url alphabet", base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0xfb, 0xef, 0xbe}, 11)[:32])},
		{"keyring syntax", "k1:" + blindKeyIndex},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := encryption.NewIndex(tt.give)
			if err == nil {
				t.Fatalf("NewIndex(%q) error = nil, want ErrInvalidKey", tt.give)
			}
			if got := fault.CodeOf(err); got != encryption.ErrInvalidKey {
				t.Errorf("CodeOf() = %v, want %v", got, encryption.ErrInvalidKey)
			}
			if tt.give != "" && strings.Contains(err.Error(), tt.give) {
				t.Errorf("Error() = %q, leaks the key text", err.Error())
			}
		})
	}
}

// "Open returns the plaintext of a value made by Seal with the same purpose". Any value a
// repository stores must come back byte for byte.
func TestBlindSealOpenRoundTrip(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k1:"+blindKeyOld)
	tests := []struct {
		name        string
		givePlain   string
		givePurpose string
	}{
		{"national id", "V-12.345.678", "users.national_id"},
		{"empty plaintext", "", "users.phone"},
		{"empty purpose", "+58 412 000 0000", ""},
		{"unicode", "José Ñandú ✓ 日本", "users.name"},
		{"binary bytes", "\x00\x01\xff\xfe\n\r\t", "blobs.raw"},
		{"looks sealed", "enc:not really", "users.note"},
		{"one megabyte", strings.Repeat("blind0123456789", 70000), "blobs.big"},
		{"purpose with separators", "value", "a:b,c.d e"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sealed := ring.Seal(tt.givePlain, tt.givePurpose)
			if !encryption.IsSealed(sealed) {
				t.Errorf("IsSealed(Seal()) = false for %q", blindHead(sealed))
			}
			if len(tt.givePlain) >= 4 && strings.Contains(sealed, tt.givePlain) {
				t.Error("the sealed text contains the plaintext")
			}
			got, err := ring.Open(sealed, tt.givePurpose)
			if err != nil {
				t.Fatalf("Open() error = %v", err)
			}
			if got != tt.givePlain {
				t.Errorf("Open() = %q, want %q", blindHead(got), blindHead(tt.givePlain))
			}
		})
	}
}

// "Each call uses a fresh random nonce, so sealing the same value twice gives different texts". A
// repeated text would reveal equal values across rows.
func TestBlindSealIsRandomized(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k1:"+blindKeyOld)
	seen := map[string]bool{}
	for range 2000 {
		sealed := ring.Seal("same value", "users.phone")
		if seen[sealed] {
			t.Fatalf("Seal produced the same text twice: %q", sealed)
		}
		seen[sealed] = true
	}
	t.Run("empty plaintext", func(t *testing.T) {
		if ring.Seal("", "p") == ring.Seal("", "p") {
			t.Error("two seals of an empty value are equal")
		}
	})
}

// "an ErrOpen when the key, the purpose or the bytes are not the ones sealed"; "The purpose ... is
// authenticated but not stored: Open must be given the same one."
func TestBlindOpenRefusesWrongPurposeOrKey(t *testing.T) {
	t.Parallel()

	sealer := blindRing(t, "blindkid1:"+blindKeyOld)
	sealed := sealer.Seal("BlindPlaintextSecret", "users.national_id")
	sameIDOtherKey := blindRing(t, "blindkid1:"+blindKeyOther)
	tests := []struct {
		name        string
		giveRing    *encryption.Keyring
		givePurpose string
	}{
		{"other purpose", sealer, "users.phone"},
		{"empty purpose", sealer, ""},
		{"purpose with a suffix", sealer, "users.national_id "},
		{"purpose prefix", sealer, "users.national"},
		{"same id, another key", sameIDOtherKey, "users.national_id"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.giveRing.Open(sealed, tt.givePurpose)
			if err == nil {
				t.Fatalf("Open() = %q, nil; want ErrOpen", got)
			}
			if code := fault.CodeOf(err); code != encryption.ErrOpen {
				t.Errorf("CodeOf() = %v, want %v", code, encryption.ErrOpen)
			}
			if got != "" {
				t.Errorf("Open() returned %q with an error, want no plaintext", got)
			}
			blindNoLeak(t, err, sealed, "BlindPlaintextSecret")
			if fault.Expected(err) {
				t.Error("Expected() = true; a damaged row is the system's failure")
			}
			if !strings.Contains(err.Error(), "blindkid1") {
				t.Errorf("Error() = %q, want the key ID", err.Error())
			}
		})
	}
}

// "an ErrUnknownKey when the ring lacks the key"; "The faults carry the purpose and key ID, never
// the sealed text."
func TestBlindOpenUnknownKey(t *testing.T) {
	t.Parallel()

	sealer := blindRing(t, "blindkid9:"+blindKeyOld)
	sealed := sealer.Seal("BlindPlaintextSecret", "blind.purpose")
	tests := []struct {
		name     string
		giveRing *encryption.Keyring
	}{
		{"other id, same key bytes", blindRing(t, "blindkid8:"+blindKeyOld)},
		{"other id, other key", blindRing(t, "other:"+blindKeyOther)},
		{"id as a prefix", blindRing(t, "blindkid:"+blindKeyOld)},
		{"id extended", blindRing(t, "blindkid99:"+blindKeyOld)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.giveRing.Open(sealed, "blind.purpose")
			if code := fault.CodeOf(err); code != encryption.ErrUnknownKey {
				t.Fatalf("CodeOf() = %v (%v), want %v", code, err, encryption.ErrUnknownKey)
			}
			blindNoLeak(t, err, sealed, "BlindPlaintextSecret")
			text := err.Error()
			if !strings.Contains(text, "blindkid9") || !strings.Contains(text, "blind.purpose") {
				t.Errorf("Error() = %q, want the key ID and the purpose", text)
			}
		})
	}
}

// "Keys rotate by ID: add the new key after the old one on every instance, then put it first so
// new seals use it, and drop the old key once no value is sealed with it." Every step of the
// rotation must keep every stored value readable.
func TestBlindRotation(t *testing.T) {
	t.Parallel()

	before := blindRing(t, "old:"+blindKeyOld)
	added := blindRing(t, "old:"+blindKeyOld+",new:"+blindKeyNew)
	promoted := blindRing(t, "new:"+blindKeyNew+",old:"+blindKeyOld)
	after := blindRing(t, "new:"+blindKeyNew)

	oldValue := before.Seal("sealed before", "p")
	addedValue := added.Seal("sealed while added", "p")
	newValue := promoted.Seal("sealed after promotion", "p")

	tests := []struct {
		name     string
		giveRing *encryption.Keyring
		give     string
		want     string
		wantCode fault.Code
	}{
		{"added ring opens old", added, oldValue, "sealed before", fault.Code{}},
		{"promoted ring opens old", promoted, oldValue, "sealed before", fault.Code{}},
		{"old ring opens a seal made while the new key was only added", before, addedValue, "sealed while added", fault.Code{}},
		{"old ring cannot open a seal of the promoted key", before, newValue, "", encryption.ErrUnknownKey},
		{"new-only ring opens the promoted key's seal", after, newValue, "sealed after promotion", fault.Code{}},
		{"new-only ring cannot open the old key's seal", after, oldValue, "", encryption.ErrUnknownKey},
		{"added ring opens the promoted key's seal", added, newValue, "sealed after promotion", fault.Code{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.giveRing.Open(tt.give, "p")
			if code := fault.CodeOf(err); code != tt.wantCode {
				t.Fatalf("Open() error = %v, want code %v", err, tt.wantCode)
			}
			if got != tt.want {
				t.Errorf("Open() = %q, want %q", got, tt.want)
			}
		})
	}
}

// "an ErrMalformed for a text that is not a v1 seal", checked first, "so the same input always
// gets the same fault". A ring that holds no key named by the text must still say Malformed,
// since the format check runs before the key lookup.
func TestBlindOpenMalformed(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k1:"+blindKeyOld)
	sealed := ring.Seal("BlindPlaintextSecret", "p")
	tests := []struct {
		name string
		give string
	}{
		{"empty", ""},
		{"plain text", "V-12.345.678"},
		{"prefix only", "enc:"},
		{"prefix in upper case", "ENC:" + strings.TrimPrefix(sealed, "enc:")},
		{"prefix stripped", strings.TrimPrefix(sealed, "enc:")},
		{"leading space", " " + sealed},
		{"garbage after prefix", "enc:%%%%"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ring.Open(tt.give, "p")
			if code := fault.CodeOf(err); code != encryption.ErrMalformed {
				t.Fatalf("Open(%q) = %q, %v; want ErrMalformed", blindHead(tt.give), got, err)
			}
			if fault.Expected(err) {
				t.Error("Expected() = true; a damaged row is the system's failure")
			}
			if len(tt.give) > 8 && strings.Contains(err.Error(), tt.give) {
				t.Errorf("Error() = %q, carries the sealed text", err.Error())
			}
		})
	}
}

// "The checks run in a fixed order so the same input always gets the same fault"; GCM is
// authenticated, so any change to a seal must fail to open, with one of the three Open faults,
// the same one every time, and never carry the sealed text or the plaintext.
func TestBlindOpenTampered(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k1:"+blindKeyOld)
	sealed := ring.Seal("BlindPlaintextSecret value", "p")
	openCodes := []fault.Code{encryption.ErrMalformed, encryption.ErrUnknownKey, encryption.ErrOpen}

	var tests []struct {
		name string
		give string
	}
	add := func(name, give string) {
		tests = append(tests, struct {
			name string
			give string
		}{name, give})
	}
	alphabet := "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	if strings.ContainsAny(sealed, "-_") {
		alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	}
	for i := len("enc:"); i < len(sealed); i++ {
		// Flipping the top bit of a base64 digit always changes the decoded bytes, even in the
		// last digit, whose low bits may be ignored; a separator becomes a letter.
		swapped := byte('A')
		if at := strings.IndexByte(alphabet, sealed[i]); at >= 0 {
			swapped = alphabet[at^32]
		}
		add(fmt.Sprintf("char %d changed", i), sealed[:i]+string(swapped)+sealed[i+1:])
	}
	add("last char dropped", sealed[:len(sealed)-1])
	add("half", sealed[:len(sealed)/2])
	add("suffix added", sealed+"AAAA")
	add("doubled", sealed+sealed)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ring.Open(tt.give, "p")
			if err == nil {
				t.Fatalf("Open() of a tampered seal = %q, nil; want a fault", got)
			}
			code := fault.CodeOf(err)
			known := false
			for _, c := range openCodes {
				known = known || code == c
			}
			if !known {
				t.Errorf("CodeOf() = %v, want ErrMalformed, ErrUnknownKey or ErrOpen", code)
			}
			if _, again := ring.Open(tt.give, "p"); fault.CodeOf(again) != code {
				t.Errorf("second Open() code = %v, first was %v", fault.CodeOf(again), code)
			}
			blindNoLeak(t, err, tt.give, "BlindPlaintextSecret")
		})
	}
}

// "IsSealed reports whether s looks like a value made by Seal, by its "enc:" prefix alone ... It
// does not validate the rest."
func TestBlindIsSealed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		give string
		want bool
	}{
		{"", false},
		{"enc", false},
		{"enc:", true},
		{"enc:anything at all", true},
		{"enc:%%%%", true},
		{"ENC:abc", false},
		{" enc:abc", false},
		{"xenc:abc", false},
		{"V-12.345.678", false},
		{"plain enc: inside", false},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.give), func(t *testing.T) {
			if got := encryption.IsSealed(tt.give); got != tt.want {
				t.Errorf("IsSealed(%q) = %v, want %v", tt.give, got, tt.want)
			}
		})
	}
}

// "Of returns the unpadded base64url index ... The purpose is part of the input, so the same
// value in two columns gets two indexes ... It is length-prefixed so ("ab", "c") and ("b", "ca")
// differ." Equal inputs must give equal indexes (lookups) and every other pair must differ.
func TestBlindIndexOf(t *testing.T) {
	t.Parallel()

	index := blindIndex(t, blindKeyIndex)
	otherKey := blindIndex(t, blindKeyOther)

	t.Run("deterministic", func(t *testing.T) {
		again := blindIndex(t, blindKeyIndex)
		if index.Of("+58 412", "users.phone") != again.Of("+58 412", "users.phone") {
			t.Error("two Index values with one key give different indexes for one input")
		}
	})

	tests := []struct {
		name               string
		giveValueA, givePA string
		giveValueB, givePB string
	}{
		{"header's example", "ab", "c", "b", "ca"},
		{"value and purpose swapped", "users.phone", "+58", "+58", "users.phone"},
		{"boundary moved into purpose", "a", "bc", "ab", "c"},
		{"empty value vs empty purpose", "", "x", "x", ""},
		{"other purpose", "+58 412", "users.phone", "+58 412", "contacts.phone"},
		{"other value", "+58 412", "users.phone", "+58 413", "users.phone"},
		{"trailing space", "v", "p", "v ", "p"},
		{"empty vs empty purpose with value", "", "", "", "p"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := index.Of(tt.giveValueA, tt.givePA)
			b := index.Of(tt.giveValueB, tt.givePB)
			if a == b {
				t.Errorf("Of(%q, %q) == Of(%q, %q) = %q", tt.giveValueA, tt.givePA, tt.giveValueB, tt.givePB, a)
			}
		})
	}

	t.Run("other key", func(t *testing.T) {
		if index.Of("v", "p") == otherKey.Of("v", "p") {
			t.Error("two keys give the same index")
		}
	})

	t.Run("unpadded base64url of an HMAC-SHA256", func(t *testing.T) {
		for _, give := range []string{"", "v", strings.Repeat("long value ", 1000)} {
			got := index.Of(give, "p")
			if strings.ContainsAny(got, "=+/") {
				t.Errorf("Of() = %q, want unpadded base64url", got)
			}
			raw, err := base64.RawURLEncoding.DecodeString(got)
			if err != nil {
				t.Fatalf("Of() = %q does not decode as unpadded base64url: %v", got, err)
			}
			if len(raw) != 32 {
				t.Errorf("Of() decodes to %d bytes, want 32 (SHA-256)", len(raw))
			}
			if len(give) >= 8 && strings.Contains(got, give) {
				t.Error("the index contains the value")
			}
		}
	})
}

// "Matches reports whether index is the one Of gives for value and purpose". Only the exact
// index may match; a near miss must not.
func TestBlindIndexMatches(t *testing.T) {
	t.Parallel()

	index := blindIndex(t, blindKeyIndex)
	other := blindIndex(t, blindKeyOther)
	good := index.Of("+58 412", "users.phone")
	tests := []struct {
		name        string
		giveIndex   string
		giveValue   string
		givePurpose string
		want        bool
	}{
		{"exact", good, "+58 412", "users.phone", true},
		{"empty value's own index", index.Of("", ""), "", "", true},
		{"other value", good, "+58 413", "users.phone", false},
		{"other purpose", good, "+58 412", "contacts.phone", false},
		{"empty index", "", "+58 412", "users.phone", false},
		{"truncated", good[:len(good)-1], "+58 412", "users.phone", false},
		{"extended", good + "A", "+58 412", "users.phone", false},
		{"padded", good + "=", "+58 412", "users.phone", false},
		{"standard alphabet", base64.StdEncoding.EncodeToString(blindMustDecode(t, good)), "+58 412", "users.phone", false},
		{"one char changed", blindFlip(good, len(good)/2), "+58 412", "users.phone", false},
		{"other key's index", other.Of("+58 412", "users.phone"), "+58 412", "users.phone", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.name == "standard alphabet" && !strings.ContainsAny(tt.giveIndex, "=+/") {
				// Without padding or + and /, the standard text equals the base64url one.
				tt.giveIndex += "="
			}
			if got := index.Matches(tt.giveIndex, tt.giveValue, tt.givePurpose); got != tt.want {
				t.Errorf("Matches() = %v, want %v", got, tt.want)
			}
		})
	}
}

// "Format prints the same text for every verb, so a Keyring never shows a key through %v, %+v,
// %#v, %x or a logger. It has a value receiver so both the value and the pointer are covered";
// "It keeps no raw key bytes ... so fmt cannot print them even when it walks a struct that holds
// a Keyring in an unexported field." The same promises are made for Index.
func TestBlindFormatHidesKeys(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k1:"+blindKeyOld+",k2:"+blindKeyNew)
	index := blindIndex(t, blindKeyIndex)
	verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d", "%T"}

	t.Run("same text for every verb", func(t *testing.T) {
		tests := []struct {
			name      string
			giveValue any
			givePtr   any
		}{
			{"Keyring", *ring, ring},
			{"Index", *index, index},
		}
		for _, tt := range tests {
			want := fmt.Sprintf("%v", tt.giveValue)
			for _, verb := range verbs[:len(verbs)-1] {
				if got := fmt.Sprintf(verb, tt.giveValue); got != want {
					t.Errorf("%s value with %s = %q, want %q", tt.name, verb, got, want)
				}
				if got := fmt.Sprintf(verb, tt.givePtr); got != want {
					t.Errorf("%s pointer with %s = %q, want %q", tt.name, verb, got, want)
				}
			}
		}
	})

	// One holder per field, so a leak names the exact way the value was reached.
	tests := []struct {
		name string
		give any
	}{
		{"Keyring value", *ring},
		{"Keyring pointer", ring},
		{"Index value", *index},
		{"Index pointer", index},
		{"Keyring in an exported value field", struct{ Ring encryption.Keyring }{*ring}},
		{"Keyring in an exported pointer field", struct{ Ring *encryption.Keyring }{ring}},
		{"Keyring in an unexported value field", struct{ ring encryption.Keyring }{*ring}},
		{"Keyring in an unexported pointer field", struct{ ring *encryption.Keyring }{ring}},
		{"Index in an exported value field", struct{ Index encryption.Index }{*index}},
		{"Index in an exported pointer field", struct{ Index *encryption.Index }{index}},
		{"Index in an unexported value field", struct{ index encryption.Index }{*index}},
		{"Index in an unexported pointer field", struct{ index *encryption.Index }{index}},
		{"slice of pointers", []any{ring, index}},
		{"map of mixed values", map[string]any{"ring": ring, "index": *index}},
	}
	printed := map[string]string{}
	for _, tt := range tests {
		for _, verb := range verbs {
			printed[tt.name+" with "+verb] = fmt.Sprintf(verb, tt.give)
		}
	}
	holder := struct {
		ring  encryption.Keyring
		index encryption.Index
	}{*ring, *index}
	var text, js bytes.Buffer
	slog.New(slog.NewTextHandler(&text, nil)).Info("blind", "ring", ring, "index", index, "holder", holder)
	slog.New(slog.NewJSONHandler(&js, nil)).Info("blind", "ring", ring, "index", index, "holder", holder)
	printed["slog text"] = text.String()
	printed["slog json"] = js.String()

	for name, out := range printed {
		for _, label := range []string{"BlindOldSealKey!", "BlindNewSealKey#", "BlindIndexKey%%%"} {
			for _, form := range blindLeakForms(label) {
				if strings.Contains(out, form) {
					t.Errorf("%s leaks key %s as %q: %q", name, label, form, blindAround(out, form))
					break
				}
			}
		}
	}
}

// "It is immutable after NewKeyring, so it is safe for concurrent use"; the same for Index.
// Many goroutines sealing, opening and indexing at once must not race (run with -race) and
// must not mix values.
func TestBlindConcurrentUse(t *testing.T) {
	t.Parallel()

	ring := blindRing(t, "k2:"+blindKeyNew+",k1:"+blindKeyOld)
	old := blindRing(t, "k1:"+blindKeyOld).Seal("old value", "p")
	index := blindIndex(t, blindKeyIndex)
	wantIndex := index.Of("shared", "p")

	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := range 16 {
		wg.Go(func() {
			for i := range 100 {
				plain := fmt.Sprintf("g%d-i%d", g, i)
				got, err := ring.Open(ring.Seal(plain, "p"), "p")
				if err != nil || got != plain {
					errs <- fmt.Sprintf("Open(Seal(%q)) = %q, %v", plain, got, err)
					return
				}
				if got, err := ring.Open(old, "p"); err != nil || got != "old value" {
					errs <- fmt.Sprintf("Open(old) = %q, %v", got, err)
					return
				}
				if index.Of("shared", "p") != wantIndex || !index.Matches(wantIndex, "shared", "p") {
					errs <- "the index changed under concurrent use"
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
}

func blindNoLeak(t *testing.T, err error, sealed, plaintext string) {
	t.Helper()
	text := err.Error()
	if strings.Contains(text, plaintext) {
		t.Errorf("Error() = %q, carries the plaintext", text)
	}
	body := strings.TrimPrefix(sealed, "enc:")
	if len(body) >= 16 && strings.Contains(text, body[len(body)-16:]) {
		t.Errorf("Error() = %q, carries the sealed text", text)
	}
	if len(sealed) > 8 && strings.Contains(text, sealed) {
		t.Errorf("Error() = %q, carries the sealed text", text)
	}
}

func blindHead(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}

// blindAround shows the printed text near a leak, so a report names where the key appeared.
func blindAround(s, sub string) string {
	at := strings.Index(s, sub)
	from, to := max(at-80, 0), min(at+len(sub)+20, len(s))
	return s[from:to]
}

func blindFlip(s string, i int) string {
	c := byte('A')
	if s[i] == 'A' {
		c = 'B'
	}
	return s[:i] + string(c) + s[i+1:]
}

func blindMustDecode(t *testing.T, s string) []byte {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatalf("DecodeString(%q) error = %v", s, err)
	}
	return raw
}
