package s3

import (
	"fmt"
	"io"
	"log/slog"
)

// redacted is all a Secret ever shows.
const redacted = "[REDACTED]"

// Secret is a string that never prints: every fmt verb, String, MarshalText (so encoding/json too)
// and LogValue give "[REDACTED]", also when the Secret is a field of a struct that is printed or
// logged whole. config fills it from the environment or from a sealed value like any string; the
// driver reads it by converting it, string(secret), and nowhere else.
type Secret string

// String is "[REDACTED]".
func (Secret) String() string { return redacted }

// Format writes "[REDACTED]" for every verb, so %x, %q and %#v cannot show the value that String
// alone would not stop: fmt calls String only for the verbs that print text.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// MarshalText is "[REDACTED]", which is what encoding/json writes for a Secret.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LogValue is "[REDACTED]" for log/slog's handlers, JSON and text.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }
