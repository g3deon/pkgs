package messaging

import (
	"slices"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
)

const maxTopics = 64

// The reasons of a refused subscription, besides those of a name.
const (
	reasonReservedName = "reserved name"
	reasonMissing      = "missing"
)

// Subscription is one queue and what feeds it. On one broker a queue may be subscribed only once.
type Subscription struct {
	Queue   string   // <service>.<purpose> ("orders.markPaid"); every replica of a service shares it
	Topics  []string // the topics the queue receives
	Handler Handler

	// RetryDelays is this queue's own backoff, one step per retry, so it is tried len(RetryDelays)+1
	// times. Empty takes the broker's Config.RetryDelays. It has the bounds of Config.RetryDelays: 1 to
	// 10 items, each 1ms to 24h and a whole number of milliseconds. Only retries are per queue:
	// Concurrency and HandlerTimeout stay the broker's.
	RetryDelays []time.Duration
}

// Validate checks a subscription (ErrInvalidSubscription), the handler first. The fault names the
// field and the reason, never the value. A queue follows the name rule (ValidName) and also may not
// end in the segment "dlq" nor have a segment "retry", which would collide with another queue's
// dead-letter or delay queue. There are 1 to 64 topics, each a valid name; a topic listed twice counts
// once. A wildcard in a queue or a topic is "malformed" here: only a message's topic says "wildcard".
// RetryDelays, when set, is checked last as Config.Resolve checks its own (the count, then each delay
// for below the minimum, above the maximum and not whole milliseconds), with the same reasons.
func (s Subscription) Validate() error {
	if s.Handler == nil {
		return invalidSubscription("Handler", reasonMissing)
	}
	if reason := nameReason(s.Queue); reason != "" {
		return invalidSubscription("Queue", subscriptionReason(reason))
	}
	if segments := strings.Split(s.Queue, "."); segments[len(segments)-1] == "dlq" || slices.Contains(segments, "retry") {
		return invalidSubscription("Queue", reasonReservedName)
	}
	if len(s.Topics) == 0 {
		return invalidSubscription("Topics", reasonMissing)
	}
	distinct := make(map[string]struct{}, min(len(s.Topics), maxTopics+1))
	for _, topic := range s.Topics {
		if reason := nameReason(topic); reason != "" {
			return invalidSubscription("Topics", subscriptionReason(reason))
		}
		distinct[topic] = struct{}{}
		if len(distinct) > maxTopics {
			return invalidSubscription("Topics", reasonTooMany)
		}
	}
	if reason := retryDelaysReason(s.RetryDelays); reason != "" {
		return invalidSubscription(settingRetryDelays, reason)
	}
	return nil
}

// subscriptionReason folds the wildcard reason into malformed, since a subscription's reasons are a
// closed set without it.
func subscriptionReason(reason string) string {
	if reason == reasonWildcard {
		return reasonMalformed
	}
	return reason
}

func invalidSubscription(field, reason string) error {
	return fault.New(ErrInvalidSubscription, "field", field, "reason", reason)
}
