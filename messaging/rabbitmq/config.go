package rabbitmq

import "go.g3deon.com/pkgs/messaging"

// defaultExchange repeats the default tag of Config.Exchange: a struct built by hand never goes
// through config, so Open fills an empty one itself.
const defaultExchange = "events"

// Config is the driver's settings; its tags are those config reads. The embedded messaging.Config is
// untagged, so its variables and keys sit beside these (MESSAGING_CONCURRENCY, "concurrency", ...).
type Config struct {
	URL      string `env:"RABBITMQ_URL" required:"true"`                       // secret: environment only
	Exchange string `env:"RABBITMQ_EXCHANGE" yaml:"exchange" default:"events"` // the topic exchange events are published to
	messaging.Config
}
