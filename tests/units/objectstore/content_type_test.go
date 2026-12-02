package objectstore_test

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

func TestValidateContentType(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		give       string
		wantReason string // "" means accepted
	}{
		{"none, so the default", "", ""},
		{"plain", "text/plain", ""},
		{"with a parameter", "text/plain; charset=utf-8", ""},
		{"with a quoted parameter", `text/plain; charset="utf-8"`, ""},
		{"with a suffix", "application/vnd.api+json", ""},
		{"longest", "text/" + strings.Repeat("a", objectstore.MaxContentTypeBytes-len("text/")), ""},
		{"one byte over", "text/" + strings.Repeat("a", objectstore.MaxContentTypeBytes-len("text/")+1), "Too long"},
		{"newline", "text/plain\n", "Not printable ASCII"},
		{"leading tab", "\ttext/plain", "Not printable ASCII"},
		// HTTP drops the spaces around a header value, so a driver over HTTP could not return it as given.
		{"leading space", " text/plain", "Not a media type"},
		{"trailing space", "text/plain ", "Not a media type"},
		{"trailing space after a parameter", "text/plain; charset=utf-8 ", "Not a media type"},
		{"non-ASCII", "téxt/plain", "Not printable ASCII"},
		{"DEL", "text/plain\x7f", "Not printable ASCII"},
		{"no slash", "text", "Not a media type"},
		{"no subtype", "text/", "Not a media type"},
		{"no type", "/plain", "Not a media type"},
		{"two slashes", "text/plain/x", "Not a media type"},
		{"broken parameter", "text/plain; =", "Not a media type"},
		{"marker without a slash", "SECRETMARK", "Not a media type"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := objectstore.ValidateContentType(tt.give)
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("ValidateContentType(%q) = %v, want nil", tt.give, err)
				}
				return
			}
			if !fault.Is(err, objectstore.ErrInvalidContentType) {
				t.Fatalf("got %v, want ErrInvalidContentType", err)
			}
			if !fault.Is(err, fault.InvalidArgument) {
				t.Errorf("fault.Is(err, InvalidArgument) = false for %v", err)
			}
			if !strings.Contains(err.Error()+" ", "reason="+tt.wantReason+" ") {
				t.Errorf("error %q lacks reason=%s", err, tt.wantReason)
			}
			var line bytes.Buffer
			slog.New(slog.NewJSONHandler(&line, nil)).Error("refused", "err", err)
			for _, text := range []string{err.Error(), line.String()} {
				if tt.give != "" && strings.Contains(text, tt.give) {
					t.Errorf("the refused value %q reached %q", tt.give, text)
				}
			}
		})
	}
}
