package local

// Config is the store's settings. It carries the config tags the config package reads.
type Config struct {
	// Root is the directory that holds every object. It must exist and be writable; a relative
	// path is made absolute when the store opens, and a symlink is resolved then.
	Root string `env:"OBJECTSTORE_LOCAL_ROOT" yaml:"root" required:"true"`
}
