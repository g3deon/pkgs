package encryption_test

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

const (
	purpose = "users.national_id"
	id      = "001-1234567-8"
)

// aad is the associated data of a v1 seal, written out here so the test fails if the format drifts.
func aad(keyID, purpose string) []byte {
	return []byte("enc:v1:" + keyID + ":" + purpose)
}

func gcmOf(t *testing.T, k key) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(k.raw)
	if err != nil {
		t.Fatalf("aes.NewCipher: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("cipher.NewGCM: %v", err)
	}
	return gcm
}

func TestSealOpen_RoundTrip(t *testing.T) {
	tests := []struct {
		name          string
		givePlaintext string
	}{
		{"empty", ""},
		{"national ID", id},
		{"non-ASCII", "José Núñez"},
		{"4096 bytes", strings.Repeat("x", 4096)},
	}
	ring := ringOf(t, "k1:"+A.text)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ring.Open(ring.Seal(tt.givePlaintext, purpose), purpose)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if got != tt.givePlaintext {
				t.Errorf("Open(Seal(p)) = %q, want %q", got, tt.givePlaintext)
			}
		})
	}
}

func TestSeal_SameInputTwice_DifferentText(t *testing.T) {
	ring := ringOf(t, "k1:"+A.text)
	first, second := ring.Seal(id, purpose), ring.Seal(id, purpose)
	if first == second {
		t.Fatalf("two seals of the same value are equal: %q", first)
	}
	for _, sealed := range []string{first, second} {
		got, err := ring.Open(sealed, purpose)
		if err != nil || got != id {
			t.Errorf("Open = %q, %v, want %q, nil", got, err, id)
		}
	}
}

func TestSeal_Output_V1Layout(t *testing.T) {
	sealed := ringOf(t, "k1:"+A.text).Seal(id, purpose)
	if !regexp.MustCompile(`^enc:v1:k1:[A-Za-z0-9_-]+$`).MatchString(sealed) {
		t.Fatalf("Seal = %q, want enc:v1:k1:<unpadded base64url>", sealed)
	}
	payload, err := base64.RawURLEncoding.DecodeString(sealed[len("enc:v1:k1:"):])
	if err != nil {
		t.Fatalf("payload is not unpadded base64url: %v", err)
	}
	if want := 12 + len(id) + 16; len(payload) != want {
		t.Fatalf("len(payload) = %d, want %d (nonce + text + tag)", len(payload), want)
	}
	got, err := gcmOf(t, A).Open(nil, payload[:12], payload[12:], aad("k1", purpose))
	if err != nil || string(got) != id {
		t.Errorf("standard AES-256-GCM Open = %q, %v, want %q, nil", got, err, id)
	}
}

func TestOpen_HandBuiltV1_Opens(t *testing.T) {
	nonce := []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}
	ct := gcmOf(t, A).Seal(nil, nonce, []byte(id), aad("k1", purpose))
	sealed := "enc:v1:k1:" + base64.RawURLEncoding.EncodeToString(append(nonce, ct...))

	got, err := ringOf(t, "k1:"+A.text).Open(sealed, purpose)
	if err != nil || got != id {
		t.Errorf("Open = %q, %v, want %q, nil", got, err, id)
	}
}

func TestSeal_ActiveKeyIsFirst(t *testing.T) {
	sealed := ringOf(t, "k2:"+B.text+",k1:"+A.text).Seal(id, purpose)
	if !strings.HasPrefix(sealed, "enc:v1:k2:") {
		t.Errorf("Seal = %q, want the prefix enc:v1:k2:", sealed)
	}
}

func TestOpen_RotatedRings_OpenEachOther(t *testing.T) {
	old := ringOf(t, "k1:"+A.text)
	staging := ringOf(t, "k1:"+A.text+",k2:"+B.text)
	rotated := ringOf(t, "k2:"+B.text+",k1:"+A.text)

	tests := []struct {
		name     string
		giveOpen *encryption.Keyring
		giveSeal *encryption.Keyring
	}{
		{"rotated opens old", rotated, old},
		{"staging opens rotated", staging, rotated},
		{"rotated opens staging", rotated, staging},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.giveOpen.Open(tt.giveSeal.Seal(id, purpose), purpose)
			if err != nil || got != id {
				t.Errorf("Open = %q, %v, want %q, nil", got, err, id)
			}
		})
	}
}

func TestOpen_KeyNotInRing_ErrUnknownKey(t *testing.T) {
	sealed := ringOf(t, "k1:"+A.text).Seal(id, purpose)
	got, err := ringOf(t, "k2:"+B.text).Open(sealed, purpose)
	if err == nil {
		t.Fatal("Open: want an error")
	}
	if !fault.Is(err, encryption.ErrUnknownKey) {
		t.Errorf("fault.Is(err, ErrUnknownKey) = false, err = %v", err)
	}
	const want = "90903 The sealed value names an unknown key keyID=k1 purpose=users.national_id"
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err.Error(), want)
	}
	if got != "" {
		t.Errorf("plaintext = %q, want empty with an error", got)
	}
}

func TestOpen_SameIDOtherKey_ErrOpen(t *testing.T) {
	sealed := ringOf(t, "k1:"+A.text).Seal(id, purpose)
	got, err := ringOf(t, "k1:"+B.text).Open(sealed, purpose)
	if err == nil {
		t.Fatal("Open: want an error")
	}
	const want = "90904 Cannot open the sealed value keyID=k1 purpose=users.national_id"
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err.Error(), want)
	}
	if !fault.Is(err, encryption.ErrOpen) {
		t.Errorf("fault.Is(err, ErrOpen) = false, err = %v", err)
	}
	if got != "" {
		t.Errorf("plaintext = %q, want empty with an error", got)
	}
}

func TestOpen_OtherPurpose_ErrOpen(t *testing.T) {
	ring := ringOf(t, "k1:"+A.text)
	got, err := ring.Open(ring.Seal(id, "users.national_id"), "clients.national_id")
	if !fault.Is(err, encryption.ErrOpen) {
		t.Errorf("fault.Is(err, ErrOpen) = false, err = %v", err)
	}
	if got != "" {
		t.Errorf("plaintext = %q, want empty with an error", got)
	}
}

func TestOpen_Tampered_ErrOpen(t *testing.T) {
	const header = "enc:v1:k1:"
	tests := []struct {
		name     string
		giveByte int
	}{
		{"nonce", 0},
		{"ciphertext", 12},
		{"tag", -1},
	}
	ring := ringOf(t, "k1:"+A.text)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sealed := ring.Seal(id, purpose)
			payload, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(sealed, header))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			i := tt.giveByte
			if i < 0 {
				i = len(payload) + i
			}
			payload[i] ^= 0x01
			tampered := header + base64.RawURLEncoding.EncodeToString(payload)

			got, err := ring.Open(tampered, purpose)
			if !fault.Is(err, encryption.ErrOpen) {
				t.Errorf("fault.Is(err, ErrOpen) = false, err = %v", err)
			}
			if got != "" {
				t.Errorf("plaintext = %q, want empty with an error", got)
			}
		})
	}
}

func TestOpen_Malformed(t *testing.T) {
	tests := []struct {
		name       string
		giveSealed string
		wantReason string
	}{
		{"empty", "", "not sealed"},
		{"plain text", "plain", "not sealed"},
		{"uppercase prefix", "ENC:v1:k1:AAAA", "not sealed"},
		{"version 2", "enc:v2:k1:AAAA", "unknown version"},
		{"no version", "enc:", "unknown version"},
		{"uppercase key ID", "enc:v1:K1:AAAA", "invalid key ID"},
		{"empty key ID", "enc:v1::AAAA", "invalid key ID"},
		{"no payload separator", "enc:v1:k1", "invalid key ID"},
		{"17 character key ID", "enc:v1:abcdefghijklmnopq:AAAA", "invalid key ID"},
		{"not base64", "enc:v1:k1:!!!!", "not base64"},
		{"padded base64", "enc:v1:k1:AAAA==", "not base64"},
		{"27 bytes", "enc:v1:k1:" + base64.RawURLEncoding.EncodeToString(make([]byte, 27)), "too short"},
	}
	ring := ringOf(t, "k1:"+A.text)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ring.Open(tt.giveSealed, "p")
			if err == nil {
				t.Fatalf("Open = %q, want an error", got)
			}
			if !fault.Is(err, encryption.ErrMalformed) {
				t.Errorf("fault.Is(err, ErrMalformed) = false, err = %v", err)
			}
			if want := "90902 The sealed value is malformed purpose=p reason=" + tt.wantReason; err.Error() != want {
				t.Errorf("err = %q, want %q", err.Error(), want)
			}
			if got != "" {
				t.Errorf("plaintext = %q, want empty with an error", got)
			}
		})
	}
}

// base64URLAlphabet is the RFC 4648 URL-safe alphabet, to find another character with the same
// leading bits.
const base64URLAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

func TestOpen_NonCanonicalPayload_ErrMalformed(t *testing.T) {
	const header = "enc:v1:k1:"
	ring := ringOf(t, "k1:"+A.text)
	sealed := ring.Seal(id, purpose)
	payload := strings.TrimPrefix(sealed, header)

	// 12 + 13 + 16 = 41 bytes leave two unused bits in the last character, which a non-strict decoder
	// ignores: the last character can change while the bytes stay the same.
	last := strings.IndexByte(base64URLAlphabet, payload[len(payload)-1])
	sibling := base64URLAlphabet[last^1]
	sameBytes := payload[:len(payload)-1] + string(sibling)
	loose, err := base64.RawURLEncoding.DecodeString(sameBytes)
	if err != nil {
		t.Fatalf("test setup: non-strict decode: %v", err)
	}
	orig, _ := base64.RawURLEncoding.DecodeString(payload)
	if !bytes.Equal(loose, orig) {
		t.Fatal("test setup: the sibling character must decode to the same bytes")
	}

	tests := []struct {
		name       string
		giveSealed string
	}{
		{"line feed inside", header + payload[:10] + "\n" + payload[10:]},
		{"carriage return inside", header + payload[:10] + "\r" + payload[10:]},
		{"line feed at the end", sealed + "\n"},
		{"trailing bits changed", header + sameBytes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ring.Open(tt.giveSealed, purpose)
			if err == nil {
				t.Fatalf("Open = %q, want an error", got)
			}
			const want = "90902 The sealed value is malformed purpose=users.national_id reason=not base64"
			if err.Error() != want {
				t.Errorf("err = %q, want %q", err.Error(), want)
			}
			if !fault.Is(err, encryption.ErrMalformed) {
				t.Errorf("fault.Is(err, ErrMalformed) = false, err = %v", err)
			}
		})
	}
}

func TestOpen_OtherKeyID_ErrOpen(t *testing.T) {
	// The same key bytes under two IDs: only the header in the associated data tells the seals apart.
	ring := ringOf(t, "k1:"+A.text+",k2:"+A.text)
	sealed := ring.Seal(id, purpose)
	moved := strings.Replace(sealed, "enc:v1:k1:", "enc:v1:k2:", 1)
	if moved == sealed {
		t.Fatal("test setup: the header was not rewritten")
	}
	got, err := ring.Open(moved, purpose)
	if !fault.Is(err, encryption.ErrOpen) {
		t.Errorf("fault.Is(err, ErrOpen) = false, err = %v", err)
	}
	if got != "" {
		t.Errorf("plaintext = %q, want empty with an error", got)
	}
}

func TestOpen_28BytePayload_ErrOpenNotMalformed(t *testing.T) {
	// 28 bytes is the shortest payload that can hold a seal (nonce and tag around an empty text), so
	// it passes the length check and fails at authentication.
	payload := make([]byte, 28)
	if _, err := rand.Read(payload); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	ring := ringOf(t, "k1:"+A.text)
	got, err := ring.Open("enc:v1:k1:"+base64.RawURLEncoding.EncodeToString(payload), purpose)
	if !fault.Is(err, encryption.ErrOpen) {
		t.Errorf("fault.Is(err, ErrOpen) = false, err = %v", err)
	}
	if got != "" {
		t.Errorf("plaintext = %q, want empty with an error", got)
	}
}

func TestOpen_Errors_HideInput(t *testing.T) {
	const marker = "MARKERSECRET"
	ring := ringOf(t, "k1:"+A.text)
	tests := []struct {
		name      string
		giveRing  *encryption.Keyring
		giveInput string
		givePurp  string
	}{
		{"bad base64 carrying the marker", ring, "enc:v1:k1:" + marker + "!", purpose},
		{"unknown version carrying the marker", ring, "enc:v9:" + marker, purpose},
		{"not sealed, the marker itself", ring, marker, purpose},
		{"sealed marker, other purpose", ring, ring.Seal(marker, purpose), "other"},
		{"sealed marker, other key", ringOf(t, "k1:"+B.text), ring.Seal(marker, purpose), purpose},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := tt.giveRing.Open(tt.giveInput, tt.givePurp)
			if err == nil {
				t.Fatal("Open: want an error")
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("err.Error() = %q contains the input", err.Error())
			}
			var buf bytes.Buffer
			slog.New(slog.NewJSONHandler(&buf, nil)).Info("x", slog.Any("err", err))
			if strings.Contains(buf.String(), marker) {
				t.Errorf("log line = %s contains the input", buf.String())
			}
		})
	}
}

func TestIsSealed(t *testing.T) {
	tests := []struct {
		name string
		give string
		want bool
	}{
		{"sealed", "enc:v1:k1:AAAA", true},
		{"prefix only", "enc:", true},
		{"garbage after prefix", "enc:garbage", true},
		{"empty", "", false},
		{"plain text", "plain", false},
		{"uppercase prefix", "ENC:v1:k1:AAAA", false},
		{"leading space", " enc:v1:k1:AAAA", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := encryption.IsSealed(tt.give); got != tt.want {
				t.Errorf("IsSealed(%q) = %v, want %v", tt.give, got, tt.want)
			}
		})
	}
}

func TestKeyring_Concurrent_SealOpen(t *testing.T) {
	ring := ringOf(t, "k1:"+A.text)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprint(i)
			got, err := ring.Open(ring.Seal(want, purpose), purpose)
			if err != nil || got != want {
				t.Errorf("Open = %q, %v, want %q, nil", got, err, want)
			}
		}()
	}
	wg.Wait()
}
