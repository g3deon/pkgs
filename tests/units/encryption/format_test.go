package encryption_test

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/encryption"
)

var numberRun = regexp.MustCompile(`(\d+ ){3}\d+`)

func TestKeyring_Format_NeverShowsKey(t *testing.T) {
	ring := ringOf(t, "k2:"+B.text+",k1:"+A.text)
	const want = "encryption.Keyring{active: k2, keys: [k2 k1]}"
	secrets := []string{A.text, B.text, fmt.Sprint(A.raw)[1:20], hex.EncodeToString(A.raw), hex.EncodeToString(B.raw)}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
		t.Run(verb, func(t *testing.T) {
			if got := fmt.Sprintf(verb, ring); got != want {
				t.Errorf("pointer: %s = %q, want %q", verb, got, want)
			}
			if got := fmt.Sprintf(verb, *ring); got != want {
				t.Errorf("value: %s = %q, want %q", verb, got, want)
			}
		})
	}

	// fmt cannot call Format on a value it reaches through an unexported field, so it walks the
	// struct itself; the type must hold no key bytes it could print.
	wrapped := struct{ r encryption.Keyring }{*ring}
	for _, verb := range []string{"%+v", "%d"} {
		got := fmt.Sprintf(verb, wrapped)
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Errorf("%s of a wrapped keyring contains %q: %s", verb, secret, got)
			}
		}
	}

	// A key schedule held by value would print as uint32 words, not as the raw bytes or text the
	// strings above look for, so also reject any run of four or more decimal numbers.
	got := fmt.Sprintf("%+v", wrapped)
	if run := numberRun.FindString(got); run != "" {
		t.Errorf("%%+v of a wrapped keyring has a run of numbers %q: %s", run, got)
	}

	handlers := map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	}
	for name, newHandler := range handlers {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			slog.New(newHandler(&buf)).Info("x", slog.Any("ring", ring))
			for _, secret := range secrets[:2] {
				if strings.Contains(buf.String(), secret) {
					t.Errorf("%s line contains %q: %s", name, secret, buf.String())
				}
			}
			for _, secret := range []string{hex.EncodeToString(A.raw), hex.EncodeToString(B.raw)} {
				if strings.Contains(buf.String(), secret) {
					t.Errorf("%s line contains %q: %s", name, secret, buf.String())
				}
			}
		})
	}
}

func TestIndex_Format_NeverShowsKey(t *testing.T) {
	x := indexOf(t, A.text)
	const want = "encryption.Index{}"
	secrets := []string{A.text, hex.EncodeToString(A.raw), fmt.Sprint(A.raw)[1:20]}

	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
		t.Run(verb, func(t *testing.T) {
			if got := fmt.Sprintf(verb, x); got != want {
				t.Errorf("pointer: %s = %q, want %q", verb, got, want)
			}
			if got := fmt.Sprintf(verb, *x); got != want {
				t.Errorf("value: %s = %q, want %q", verb, got, want)
			}
		})
	}

	// fmt walks a struct's unexported fields without calling Format, so the key must sit behind a
	// pointer it prints as an address.
	wrapped := struct{ x encryption.Index }{*x}
	for _, verb := range []string{"%+v", "%d"} {
		got := fmt.Sprintf(verb, wrapped)
		for _, secret := range secrets {
			if strings.Contains(got, secret) {
				t.Errorf("%s of a wrapped index contains %q: %s", verb, secret, got)
			}
		}
	}
	if run := numberRun.FindString(fmt.Sprintf("%+v", wrapped)); run != "" {
		t.Errorf("%%+v of a wrapped index has a run of numbers %q", run)
	}

	handlers := map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	}
	for name, newHandler := range handlers {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			slog.New(newHandler(&buf)).Info("x", slog.Any("index", x))
			for _, secret := range secrets {
				if strings.Contains(buf.String(), secret) {
					t.Errorf("%s line contains %q: %s", name, secret, buf.String())
				}
			}
		})
	}
}
