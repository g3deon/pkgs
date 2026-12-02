package s3

import (
	"fmt"
	"io"
	"log/slog"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// redacted is all a Secret ever shows.
const redacted = "[REDACTED]"

// sealedMark is what a sealed value holds ("enc:v1:..."); only a stage file may carry one, and config
// opens it before it reaches a Secret.
const sealedMark = "enc:"

// Secret is a string that never prints: every fmt verb except %p (which prints only an address), String,
// MarshalText (so encoding/json too) and LogValue give "[REDACTED]", also when the Secret is a field of a struct that is printed or
// logged whole, whether that field is exported or not. It is a struct around a pointer to the text,
// not a string type, for that last case: fmt and slog's text handler cannot call a method on an
// unexported field, so they print what lies inside it, and inside a Secret there is only an address.
//
// config fills it from the environment or from a sealed value like any text (it implements
// encoding.TextUnmarshaler); a program builds one with NewSecret, and the driver reads it with
// Reveal. The zero Secret is empty.
type Secret struct{ v *string }

// NewSecret is a Secret holding text.
func NewSecret(text string) Secret { return Secret{v: &text} }

// UnmarshalText keeps text as the secret, which is how config and autoenv fill it. A text that holds
// "enc:" is refused, as config refuses it in a string field: a sealed value is opened only from the
// stage file, so one that reaches the environment unopened would be sent to the store as it is. (config
// cannot check a Secret itself, since a type that reads itself from text is opaque to it.) The refusal
// is objectstore.ErrInvalidConfig with the pairs setting SecretAccessKey and reason "Sealed text",
// never the text: autoenv reports only that the setting could not be read, and any other caller
// (encoding/json, say) gets a fault like every other bad setting.
func (s *Secret) UnmarshalText(text []byte) error {
	t := string(text)
	if strings.Contains(t, sealedMark) {
		return fault.New(objectstore.ErrInvalidConfig, "setting", "SecretAccessKey", "reason", "Sealed text")
	}
	s.v = &t
	return nil
}

// Reveal is the text the Secret holds, "" for the zero Secret. It is for the code that signs a
// request; never log or print what it returns.
func (s Secret) Reveal() string {
	if s.v == nil {
		return ""
	}
	return *s.v
}

// String is "[REDACTED]".
func (Secret) String() string { return redacted }

// Format writes "[REDACTED]" for every verb, so %x, %q and %#v cannot show the value that String
// alone would not stop: fmt calls String only for the verbs that print text. The one exception is %p,
// which fmt handles before it looks for a Formatter and prints only an address (that of a *Secret, or
// the pointer inside a Secret in a "%!p(s3.Secret={0x...})" complaint), never the text.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// MarshalText is "[REDACTED]", which is what encoding/json writes for a Secret.
func (Secret) MarshalText() ([]byte, error) { return []byte(redacted), nil }

// LogValue is "[REDACTED]" for log/slog's handlers, JSON and text.
func (Secret) LogValue() slog.Value { return slog.StringValue(redacted) }
