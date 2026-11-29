package autoenv

// options is built per Load call from its Option arguments and never shared, so concurrent loads
// need no lock.
type options struct {
	// environment is only read when hasEnvironment is set: a nil map given to WithEnvironment is an
	// empty environment, which a nil check alone could not tell from "not given".
	environment    map[string]string
	hasEnvironment bool
	variables      []map[string]string
	document       map[string]any
	documentTag    string // empty: no field has a document key
	strict         bool
	prefix         string
	envTagsOnly    bool
}

// Option changes how Load finds settings.
type Option func(*options)

// WithEnvironment replaces the process environment as the top layer, so a test or a caller that has
// unsealed its variables needs no os.Setenv. A nil map is an empty environment, not the process's.
func WithEnvironment(vars map[string]string) Option {
	return func(o *options) {
		o.environment = vars
		o.hasEnvironment = true
	}
}

// WithVariables adds a layer below the environment, such as a .env file's variables. Given more
// than once, a later map wins over an earlier one.
func WithVariables(vars map[string]string) Option {
	return func(o *options) { o.variables = append(o.variables, vars) }
}

// WithDocument adds a layer below the variables: a decoded YAML or JSON document, whose keys are
// the fields' tag named by tag ("yaml"). The caller decodes it, so autoenv needs no parser. Given
// more than once, the last one is used.
func WithDocument(document map[string]any, tag string) Option {
	return func(o *options) {
		o.document = document
		o.documentTag = tag
	}
}

// WithStrictDocument refuses a document key no field reads, so a typo or a secret that does not
// belong in the file fails the load instead of being ignored.
func WithStrictDocument() Option {
	return func(o *options) { o.strict = true }
}

// WithPrefix is put before every derived variable name (WithPrefix("app") gives APP_PORT). An env
// tag is a whole name and never gets it.
func WithPrefix(prefix string) Option {
	return func(o *options) { o.prefix = prefix }
}

// WithEnvTagsOnly names variables by env tags alone: a field without one has no variable.
func WithEnvTagsOnly() Option {
	return func(o *options) { o.envTagsOnly = true }
}
