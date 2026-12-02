package messaging

import (
	"crypto/rand"
	"encoding/hex"

	"go.g3deon.com/pkgs/fault"
)

const (
	maxIDBytes   = 255
	maxBodyBytes = 1 << 20 // 1 MiB, well under RabbitMQ 4's maximum message size

	// AMQP short strings, which header keys are, hold 255 bytes; amqp091-go closes the whole
	// connection on a longer one. The header table travels in one frame, which a broker's frame size
	// bounds, so the keys and values together are capped too.
	maxHeaderKeyBytes = 255
	maxHeaderBytes    = 64 << 10

	headerPrefix = "x-messaging-"
)

// The headers this package sets. A published message may not set any key starting with
// "x-messaging-", in any case, so a caller's header can never be mistaken for one of these.
const (
	// HeaderTopic is the topic, which a broker's routing may not keep.
	HeaderTopic = "x-messaging-topic"
	// HeaderAttempt is the attempt about to run, as decimal text.
	HeaderAttempt = "x-messaging-attempt"
	// HeaderReason is why a message was dead-lettered: "permanent" or "exhausted".
	HeaderReason = "x-messaging-reason"
	// HeaderError is the fault code number of the last error of a dead letter, as decimal text.
	HeaderError = "x-messaging-error"
	// HeaderQueue is the queue a dead letter failed in.
	HeaderQueue = "x-messaging-queue"
)

// The reasons of a refused message, besides those of a name. A header is also "empty" or "too long".
const (
	reasonNotPrintable = "not printable ASCII"
	reasonTooLarge     = "too large"
	reasonReserved     = "reserved prefix"
)

// Message is one event. On Publish, ID, Topic, Body and Headers are the caller's; on delivery, Attempt
// says which try this is, and Headers are exactly what the publisher set (a non-nil map in a handler,
// empty when the publisher set none): the package's own x-messaging- headers are consumed by the broker
// and never reach a handler.
type Message struct {
	ID      string            // unique per event, what consumers deduplicate on; Publish fills an empty one
	Topic   string            // the event's name, <thing>.<verb>ed ("order.paid")
	Body    []byte            // the payload; at most 1 MiB
	Headers map[string]string // x-correlation-id, traceparent...; keys starting x-messaging- are this package's
	Attempt int               // on delivery: 1, then +1 per retry; Publish ignores it
}

// Body is read-only while a message is delivered: a delivery's Body is shared with the retry or the dead
// letter that may follow, which saves copying up to 1 MiB per delivery. In a handler, Headers is never
// nil, even for a message published without headers, and it is the handler's own copy: a handler may
// write to it, though the edits go nowhere.

// PrepareMessage checks a message for publishing (ErrInvalidMessage) and gives it an ID when it has
// none: 32 lowercase hex characters from crypto/rand. It sets Attempt to 0, since the broker numbers
// the attempts, not the caller. The result shares Body and Headers with msg; the broker copies them.
// The fault names the field and the reason, never the value.
//
// A header key is 1 to 255 bytes and may not be reserved: it does not start with "x-messaging-", is not
// "x-death" and does not start with "x-first-death-" or "x-last-death-", in any case, because the
// broker owns those names. Keys and values together are at most 65536 bytes. When several keys are
// refused, which key and which reason the fault reports is unspecified.
func PrepareMessage(msg Message) (Message, error) {
	if reason := nameReason(msg.Topic); reason != "" {
		return Message{}, invalidMessage("Topic", reason)
	}
	if msg.ID == "" {
		msg.ID = newID()
	} else if reason := idReason(msg.ID); reason != "" {
		return Message{}, invalidMessage("ID", reason)
	}
	if len(msg.Body) > maxBodyBytes {
		return Message{}, invalidMessage("Body", reasonTooLarge)
	}
	headerBytes := 0
	for key, value := range msg.Headers {
		switch {
		case key == "":
			return Message{}, invalidMessage("Headers", reasonEmpty)
		case reservedHeader(key):
			return Message{}, invalidMessage("Headers", reasonReserved)
		case len(key) > maxHeaderKeyBytes:
			return Message{}, invalidMessage("Headers", reasonTooLong)
		}
		headerBytes += len(key) + len(value)
	}
	if headerBytes > maxHeaderBytes {
		return Message{}, invalidMessage("Headers", reasonTooLarge)
	}
	msg.Attempt = 0
	return msg, nil
}

// reservedHeader reports whether the key is one the package or the broker owns. RabbitMQ writes
// x-death, x-first-death-* and x-last-death-* itself, and a delivery drops them, so memory refuses
// them too and both give a handler the same headers.
func reservedHeader(key string) bool {
	return hasPrefixFold(key, headerPrefix) ||
		hasPrefixFold(key, "x-first-death-") ||
		hasPrefixFold(key, "x-last-death-") ||
		len(key) == len("x-death") && hasPrefixFold(key, "x-death")
}

// idReason is "" for a valid ID: 1 to 255 bytes of "!" to "~". An empty ID never gets here: it is replaced.
func idReason(id string) string {
	if len(id) > maxIDBytes {
		return reasonTooLong
	}
	for i := range len(id) {
		if id[i] < '!' || id[i] > '~' {
			return reasonNotPrintable
		}
	}
	return ""
}

func newID() string {
	var b [16]byte
	// Since Go 1.24 Read crashes the program instead of failing, so there is no error to return.
	if _, err := rand.Read(b[:]); err != nil {
		panic("messaging: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b[:])
}

// hasPrefixFold is HasPrefix ignoring the case of ASCII letters; prefix must be lowercase.
// strings.EqualFold would also match letters like "ſ", which a broker treats as different from "s".
func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func invalidMessage(field, reason string) error {
	return fault.New(ErrInvalidMessage, "field", field, "reason", reason)
}
