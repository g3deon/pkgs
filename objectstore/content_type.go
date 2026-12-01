package objectstore

import (
	"mime"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// ValidateContentType reports whether contentType can be stored: "" (which stores DefaultContentType)
// or at most MaxContentTypeBytes of printable ASCII (0x20 to 0x7E) that mime.ParseMediaType reads as
// "type/subtype", one slash with both sides not empty. A refusal is ErrInvalidContentType with the
// pair "reason" ("Too long", "Not printable ASCII" or "Not a media type"), never the value. The value
// is stored and returned as given; nothing is sniffed from the bytes.
func ValidateContentType(contentType string) error {
	if reason := checkContentType(contentType); reason != "" {
		return fault.New(ErrInvalidContentType, "reason", reason)
	}
	return nil
}

func checkContentType(s string) string {
	if s == "" {
		return ""
	}
	if len(s) > MaxContentTypeBytes {
		return "Too long"
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return "Not printable ASCII"
		}
	}
	mediaType, _, err := mime.ParseMediaType(s)
	if err != nil {
		return "Not a media type"
	}
	// ParseMediaType accepts a bare token such as "text", which is no media type.
	typ, subtype, ok := strings.Cut(mediaType, "/")
	if !ok || typ == "" || subtype == "" || strings.Contains(subtype, "/") {
		return "Not a media type"
	}
	return ""
}
