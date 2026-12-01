package rabbitmq

import (
	"strconv"

	amqp "github.com/rabbitmq/amqp091-go"

	"go.g3deon.com/pkgs/messaging"
)

// toPublishing is the AMQP message for msg: persistent, with MessageId = ID, the headers as text plus
// HeaderTopic (a broker's routing key may not survive a dead-letter) and, when the message has been
// delivered before, HeaderAttempt. A publish carries no attempt, since PrepareMessage leaves it 0:
// the first delivery is attempt 1 by default and a retry's move sets it.
func toPublishing(msg messaging.Message) amqp.Publishing {
	headers := make(amqp.Table, len(msg.Headers)+2)
	for key, value := range msg.Headers {
		headers[key] = value
	}
	headers[messaging.HeaderTopic] = msg.Topic
	if msg.Attempt > 0 {
		headers[messaging.HeaderAttempt] = strconv.Itoa(msg.Attempt)
	}
	return amqp.Publishing{
		Headers:      headers,
		DeliveryMode: amqp.Persistent,
		MessageId:    msg.ID,
		Body:         msg.Body,
	}
}

// fromDelivery is the message a handler sees:
//   - the topic is HeaderTopic, or the routing key when a foreign producer did not set it;
//   - the attempt is HeaderAttempt, or 1;
//   - every other header with a text value ([]byte too) is kept, as the handler's own map, which is never
//     nil. The broker's bookkeeping (x-death, x-first-death-*, x-last-death-*), any other key with the
//     x-messaging- prefix, in any case (a dead letter moved back to its queue carries them) and values that are not text are dropped,
//     so a retry never carries them back.
//
// So the headers are exactly what the publisher set: HeaderTopic and HeaderAttempt are consumed into
// Topic and Attempt. Body is the delivery's, shared and read-only.
func fromDelivery(d amqp.Delivery) messaging.Message {
	msg := messaging.Message{
		ID:      d.MessageId,
		Topic:   d.RoutingKey,
		Body:    d.Body,
		Headers: make(map[string]string, len(d.Headers)),
		Attempt: 1,
	}
	for key, value := range d.Headers {
		text, ok := headerText(value)
		switch {
		case !ok || brokerHeader(key):
		case key == messaging.HeaderTopic:
			msg.Topic = text
		case key == messaging.HeaderAttempt:
			if n, err := strconv.Atoi(text); err == nil && n >= 1 {
				msg.Attempt = n
			}
		case hasPrefixFold(key, packagePrefix):
			// HeaderReason, HeaderError and HeaderQueue of a dead letter an operator moved back, or any other
			// key of the package's: a handler never sees one.
		default:
			msg.Headers[key] = text
		}
	}
	return msg
}

// packagePrefix starts every header the package sets.
const packagePrefix = "x-messaging-"

func headerText(v any) (string, bool) {
	switch v := v.(type) {
	case string:
		return v, true
	case []byte:
		return string(v), true
	}
	return "", false
}

// brokerHeader reports whether RabbitMQ wrote the header itself while dead-lettering, in any case.
func brokerHeader(key string) bool {
	return len(key) == len("x-death") && hasPrefixFold(key, "x-death") ||
		hasPrefixFold(key, "x-first-death-") || hasPrefixFold(key, "x-last-death-")
}

// hasPrefixFold is HasPrefix ignoring the case of ASCII letters; prefix must be lowercase. It is not
// strings.EqualFold, which would also match letters like "ſ" that a broker treats as different.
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
