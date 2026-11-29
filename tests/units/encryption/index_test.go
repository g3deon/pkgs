package encryption_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

func indexOf(t *testing.T, s string) *encryption.Index {
	t.Helper()
	x, err := encryption.NewIndex(s)
	if err != nil {
		t.Fatalf("NewIndex: %v", err)
	}
	return x
}

func TestNewIndex_Invalid(t *testing.T) {
	tests := []struct {
		name      string
		giveKey   string
		wantError string
	}{
		{"empty", "", "90901 Invalid encryption key reason=empty"},
		{"not base64", "not*base64", "90901 Invalid encryption key reason=not base64"},
		{"16 bytes", base64.StdEncoding.EncodeToString(make([]byte, 16)), "90901 Invalid encryption key reason=not 32 bytes"},
		{"line feed inside", keyWithLineFeed, "90901 Invalid encryption key reason=not base64"},
		{"trailing bits changed", keyWithSiblingTail, "90901 Invalid encryption key reason=not base64"},
		{"key with an ID", "k1:" + A.text, "90901 Invalid encryption key reason=not base64"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x, err := encryption.NewIndex(tt.giveKey)
			if err == nil {
				t.Fatalf("NewIndex = %v, want an error", x)
			}
			if x != nil {
				t.Errorf("index = %v, want nil with an error", x)
			}
			if !fault.Is(err, encryption.ErrInvalidKey) {
				t.Errorf("fault.Is(err, ErrInvalidKey) = false, err = %v", err)
			}
			if got := err.Error(); got != tt.wantError {
				t.Errorf("err = %q, want %q", got, tt.wantError)
			}
		})
	}
}

func TestIndex_Of_HandBuiltV1(t *testing.T) {
	m := hmac.New(sha256.New, A.raw)
	m.Write(binary.BigEndian.AppendUint32(nil, uint32(len("users.phone"))))
	m.Write([]byte("users.phone"))
	m.Write([]byte("18095550100"))
	want := base64.RawURLEncoding.EncodeToString(m.Sum(nil))

	got := indexOf(t, A.text).Of("18095550100", "users.phone")
	if got != want {
		t.Errorf("Of = %q, want %q", got, want)
	}
	if len(got) != 43 {
		t.Errorf("len(Of) = %d, want 43", len(got))
	}
}

func TestIndex_Of_SameInput_SameIndex(t *testing.T) {
	x := indexOf(t, A.text)
	if first, second := x.Of("18095550100", "users.phone"), x.Of("18095550100", "users.phone"); first != second {
		t.Errorf("same input twice: %q != %q", first, second)
	}
	if first, second := x.Of("18095550100", "users.phone"), indexOf(t, A.text).Of("18095550100", "users.phone"); first != second {
		t.Errorf("same key in two Index values: %q != %q", first, second)
	}
}

func TestIndex_Of_Distinguishes(t *testing.T) {
	a, b := indexOf(t, A.text), indexOf(t, B.text)
	tests := []struct {
		name  string
		first string
		other string
	}{
		{"purpose", a.Of("18095550100", "users.phone"), a.Of("18095550100", "clients.phone")},
		{"length prefix", a.Of("ab", "c"), a.Of("b", "ca")},
		{"value and purpose swapped", a.Of("a", ""), a.Of("", "a")},
		{"key", a.Of("18095550100", "users.phone"), b.Of("18095550100", "users.phone")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.first == tt.other {
				t.Errorf("both indexes are %q, want different ones", tt.first)
			}
		})
	}
}

func TestIndex_Matches(t *testing.T) {
	x := indexOf(t, A.text)
	idx := x.Of("18095550100", "users.phone")
	tests := []struct {
		name        string
		giveIndex   string
		giveValue   string
		givePurpose string
		want        bool
	}{
		{"same value and purpose", idx, "18095550100", "users.phone", true},
		{"other value", idx, "18095550101", "users.phone", false},
		{"other purpose", idx, "18095550100", "clients.phone", false},
		{"index of another key", indexOf(t, B.text).Of("18095550100", "users.phone"), "18095550100", "users.phone", false},
		{"empty index", "", "18095550100", "users.phone", false},
		{"truncated index", idx[:42], "18095550100", "users.phone", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := x.Matches(tt.giveIndex, tt.giveValue, tt.givePurpose); got != tt.want {
				t.Errorf("Matches = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIndex_Concurrent_Of(t *testing.T) {
	x := indexOf(t, A.text)
	var want [5]string
	for i := range want {
		want[i] = x.Of(fmt.Sprint(i), "p")
	}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got := x.Of(fmt.Sprint(i%5), "p"); got != want[i%5] {
				t.Errorf("Of(%d) = %q, want %q", i%5, got, want[i%5])
			}
		}()
	}
	wg.Wait()
}
