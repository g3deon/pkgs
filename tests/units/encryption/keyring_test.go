package encryption_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

func TestFaults_Codes(t *testing.T) {
	tests := []struct {
		name        string
		giveCode    fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"ErrInvalidKey", encryption.ErrInvalidKey, 90901, fault.InvalidArgument, "Invalid encryption key"},
		{"ErrMalformed", encryption.ErrMalformed, 90902, fault.Internal, "The sealed value is malformed"},
		{"ErrUnknownKey", encryption.ErrUnknownKey, 90903, fault.Internal, "The sealed value names an unknown key"},
		{"ErrOpen", encryption.ErrOpen, 90904, fault.Internal, "Cannot open the sealed value"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.giveCode.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.giveCode.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.giveCode.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}

func TestNewKeyring_Valid(t *testing.T) {
	tests := []struct {
		name     string
		giveKeys string
		wantText string
	}{
		{"one key", "k1:" + A.text, "encryption.Keyring{active: k1, keys: [k1]}"},
		{"two keys, spaces ignored", "  k2:" + B.text + " , k1:" + A.text + " ", "encryption.Keyring{active: k2, keys: [k2 k1]}"},
		{"long ID", "k202611:" + A.text, "encryption.Keyring{active: k202611, keys: [k202611]}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ring, err := encryption.NewKeyring(tt.giveKeys)
			if err != nil {
				t.Fatalf("NewKeyring: %v", err)
			}
			if got := fmt.Sprint(ring); got != tt.wantText {
				t.Errorf("ring = %q, want %q", got, tt.wantText)
			}
		})
	}
}

func TestNewKeyring_Invalid(t *testing.T) {
	const head = "90901 Invalid encryption key "
	tests := []struct {
		name      string
		giveKeys  string
		wantError string
	}{
		{"empty text", "", head + "entry=1 reason=empty"},
		{"trailing comma", "k1:" + A.text + ",", head + "entry=2 reason=empty"},
		{"no key ID", A.text, head + "entry=1 reason=no key ID"},
		{"uppercase ID", "K1:" + A.text, head + "entry=1 reason=invalid key ID"},
		{"empty ID", ":" + A.text, head + "entry=1 reason=invalid key ID"},
		{"17 character ID", "abcdefghijklmnopq:" + A.text, head + "entry=1 reason=invalid key ID"},
		{"repeated ID", "k1:" + A.text + ",k1:" + B.text, head + "entry=2 reason=repeated key ID"},
		{"empty key", "k1:", head + "entry=1 reason=empty"},
		{"not base64", "k1:not*base64", head + "entry=1 reason=not base64"},
		{"no padding", "k1:" + base64.RawStdEncoding.EncodeToString(A.raw), head + "entry=1 reason=not base64"},
		{"16 bytes", "k1:" + base64.StdEncoding.EncodeToString(make([]byte, 16)), head + "entry=1 reason=not 32 bytes"},
		{"line feed inside", "k1:" + keyWithLineFeed, head + "entry=1 reason=not base64"},
		{"trailing bits changed", "k1:" + keyWithSiblingTail, head + "entry=1 reason=not base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ring, err := encryption.NewKeyring(tt.giveKeys)
			if err == nil {
				t.Fatalf("NewKeyring = %v, want an error", ring)
			}
			if ring != nil {
				t.Errorf("ring = %v, want nil with an error", ring)
			}
			if got := err.Error(); got != tt.wantError {
				t.Errorf("err = %q, want %q", got, tt.wantError)
			}
			if !fault.Is(err, encryption.ErrInvalidKey) {
				t.Errorf("fault.Is(err, ErrInvalidKey) = false, err = %v", err)
			}
		})
	}
}

func TestNewKeyring_Invalid_ErrorHidesInput(t *testing.T) {
	const marker = "MARKERSECRET"
	tests := []struct {
		name     string
		giveKeys string
	}{
		{"no key ID", marker},
		{"bad key", "k1:" + marker},
		{"bad ID in second entry", "k1:" + A.text + "," + marker + ":" + B.text},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := encryption.NewKeyring(tt.giveKeys)
			if err == nil {
				t.Fatal("NewKeyring: want an error")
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
