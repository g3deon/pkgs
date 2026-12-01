package messaging

import (
	"slices"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// The defaults repeat the default tags of Config: a struct built by hand never goes through config, so
// Resolve fills a zero field itself.
const (
	defaultConcurrency    = 8
	defaultHandlerTimeout = 30 * time.Second

	minConcurrency = 1
	maxConcurrency = 256

	// maxHandlerTimeout stays below RabbitMQ's 30-minute delivery acknowledgement timeout.
	minHandlerTimeout = time.Millisecond
	maxHandlerTimeout = 15 * time.Minute

	// A delay becomes a TTL in milliseconds and part of a queue name.
	maxRetryDelays = 10
	minRetryDelay  = time.Millisecond
	maxRetryDelay  = 24 * time.Hour
)

var defaultRetryDelays = []time.Duration{time.Second, 10 * time.Second, time.Minute, 10 * time.Minute}

// The reasons of a refused setting.
const (
	reasonBelowMinimum   = "below the minimum"
	reasonAboveMaximum   = "above the maximum"
	reasonTooMany        = "too many"
	reasonNotWholeMillis = "not whole milliseconds"
)

// The names of the settings a refusal can name.
const (
	settingConcurrency    = "Concurrency"
	settingHandlerTimeout = "HandlerTimeout"
	settingRetryDelays    = "RetryDelays"
)

// Config is the part of every implementation's settings that decides how handlers run; config fills
// it. A zero field takes the default in its tag, whether it was left out of a struct built by hand or
// set to 0 (or left empty) in the environment or the YAML file: Resolve cannot tell the two apart. So
// retries cannot be turned off; a handler that wants no retry returns Permanent.
type Config struct {
	Concurrency    int             `env:"MESSAGING_CONCURRENCY"     yaml:"concurrency"    default:"8"`
	HandlerTimeout time.Duration   `env:"MESSAGING_HANDLER_TIMEOUT" yaml:"handlerTimeout" default:"30s"`
	RetryDelays    []time.Duration `env:"MESSAGING_RETRY_DELAYS"    yaml:"retryDelays"    default:"1s,10s,1m,10m"`
}

// Resolve fills the zero fields with the defaults and refuses a setting out of range
// (ErrInvalidConfig). The fault names the setting and the reason, never the value. The result does
// not share RetryDelays with c.
func (c Config) Resolve() (Config, error) {
	if c.Concurrency == 0 {
		c.Concurrency = defaultConcurrency
	}
	if c.HandlerTimeout == 0 {
		c.HandlerTimeout = defaultHandlerTimeout
	}
	if len(c.RetryDelays) == 0 {
		c.RetryDelays = defaultRetryDelays
	}
	c.RetryDelays = slices.Clone(c.RetryDelays)
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// validate takes a Config whose zero fields are already filled.
func (c Config) validate() error {
	switch {
	case c.Concurrency < minConcurrency:
		return invalidConfig(settingConcurrency, reasonBelowMinimum)
	case c.Concurrency > maxConcurrency:
		return invalidConfig(settingConcurrency, reasonAboveMaximum)
	case c.HandlerTimeout < minHandlerTimeout:
		return invalidConfig(settingHandlerTimeout, reasonBelowMinimum)
	case c.HandlerTimeout > maxHandlerTimeout:
		return invalidConfig(settingHandlerTimeout, reasonAboveMaximum)
	}
	if reason := retryDelaysReason(c.RetryDelays); reason != "" {
		return invalidConfig(settingRetryDelays, reason)
	}
	return nil
}

// retryDelaysReason is "" for a list of delays a Config or a Subscription may have, else the reason it
// is refused: the count first, then each delay for below the minimum, above the maximum and not whole
// milliseconds. An empty list is valid here; the caller decides what it means.
func retryDelaysReason(delays []time.Duration) string {
	if len(delays) > maxRetryDelays {
		return reasonTooMany
	}
	for _, d := range delays {
		switch {
		case d < minRetryDelay:
			return reasonBelowMinimum
		case d > maxRetryDelay:
			return reasonAboveMaximum
		case d%time.Millisecond != 0:
			return reasonNotWholeMillis
		}
	}
	return ""
}

// invalidConfig keeps its reasons to fixed words without digits: a setting's value could be a secret
// someone pasted in the wrong place, so it never reaches an error or a log.
func invalidConfig(setting, reason string) error {
	return fault.New(ErrInvalidConfig, "setting", setting, "reason", reason)
}
