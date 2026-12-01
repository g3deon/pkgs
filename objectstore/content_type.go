package objectstore

import (
	"mime"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// ValidateContentType reports whether contentType can be stored: "" (which stores DefaultContentType)
// or at most MaxContentTypeBytes of printable ASCII (0x20 to 0x7E), not starting or ending with a
// space, that mime.ParseMediaType reads as "type/subtype", one slash with both sides not empty. A
// refusal is ErrInvalidContentType with the pair "reason" ("Too long", "Not printable ASCII" or "Not a
// media type"), never the value. The value is stored and returned as given, which is why surrounding
// spaces are refused: HTTP drops them from a header, so a driver over HTTP could not return them.
// Nothing is sniffed from the bytes.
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
	// A tab is already refused above, so only a space can be left at an end. HTTP trims a header's
	// ends, so the value would come back from an HTTP driver different from what was stored.
	if s[0] == ' ' || s[len(s)-1] == ' ' {
		return "Not a media type"
	}
	// ParseMediaType refuses an empty type, an empty subtype and anything after the subtype, but it
	// accepts a bare token such as "text", which is no media type: only that is left to check.
	mediaType, _, err := mime.ParseMediaType(s)
	if err != nil || !strings.Contains(mediaType, "/") {
		return "Not a media type"
	}
	return ""
}
