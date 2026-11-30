package config

// defaultKeysVariable is where the keyring that opens sealed settings is read from.
const defaultKeysVariable = "CONFIG_KEYS"

// options is built per Load call from its Option arguments and never shared, so concurrent loads
// need no lock.
type options struct {
	// environment is only read when hasEnvironment is set: a nil map given to WithEnvironment is an
	// empty environment, which a nil check alone could not tell from "not given".
	environment    map[string]string
	hasEnvironment bool
	workingDir     string
	keysVariable   string
}

// Option changes how Load finds the settings.
type Option func(*options)

// WithEnvironment replaces the process environment, so a test needs no os.Setenv. A nil map is an
// empty environment, not the process's.
func WithEnvironment(vars map[string]string) Option {
	return func(o *options) {
		o.environment = vars
		o.hasEnvironment = true
	}
}

// WithWorkingDir is where the search for configs/<service> starts, instead of the process's working
// directory: the seam for tests and for a program with an unusual layout.
func WithWorkingDir(dir string) Option {
	return func(o *options) { o.workingDir = dir }
}

// WithKeysVariable names the environment variable that holds the keyring for sealed settings,
// instead of CONFIG_KEYS. An empty name makes Load and LoadPart fail with ErrInvalidCall.
func WithKeysVariable(name string) Option {
	return func(o *options) { o.keysVariable = name }
}

func newOptions(opts []Option) options {
	o := options{keysVariable: defaultKeysVariable}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}
