package password

import "go.g3deon.com/pkgs/fault"

// The defaults are OWASP's minimum Argon2id profile and four hashes at once, so a burst of logins on
// hashes costs at most 76 MiB (a stored hash costlier than all of it runs alone).
// They repeat the default tags of Config: a struct built by hand and passed to New never goes through
// config, so New fills a zero field itself.
const (
	defaultMemory        uint32 = 19456
	defaultIterations    uint32 = 2
	defaultThreads       uint8  = 1
	defaultMaxConcurrent        = 4

	maxIterations    = 64
	maxMemory        = 4194304 // KiB, 4 GiB
	maxMaxConcurrent = 1024
	minMemoryPerLane = 8 // KiB per thread, the floor Argon2 itself sets
)

// Config is the hasher's section of a program's configuration; config fills it. A zero field takes
// the default in its tag, whether it was left out of a struct built by hand or set to 0 explicitly in
// the environment or the YAML file: New cannot tell the two apart.
type Config struct {
	Memory        uint32 `env:"PASSWORD_MEMORY_KIB"     yaml:"memoryKiB"     default:"19456"`
	Iterations    uint32 `env:"PASSWORD_ITERATIONS"     yaml:"iterations"    default:"2"`
	Threads       uint8  `env:"PASSWORD_THREADS"        yaml:"threads"       default:"1"`
	MaxConcurrent int    `env:"PASSWORD_MAX_CONCURRENT" yaml:"maxConcurrent" default:"4"`
}

// Hasher hashes and verifies passwords with the settings it was made with, which never change, and
// lets at most MaxConcurrent hashes run at once. Safe for concurrent use. Only New makes a Hasher: a
// zero Hasher panics when it would hash.
type Hasher struct {
	memory     uint32
	iterations uint32
	threads    uint8
	// slots is the semaphore: a slot stands for Memory KiB, a hash holds the slots its memory needs
	// while it runs, and the capacity is the ceiling on what runs at once.
	slots chan struct{}
	// gather lets one call at a time take more than one slot, so two costly Verify calls never hold
	// half the slots each and wait for each other forever.
	gather chan struct{}
}

// New fills the zero fields of cfg with the defaults, then refuses a setting out of range
// (ErrInvalidConfig). The fault names the setting and the reason, never the value.
func New(cfg Config) (*Hasher, error) {
	if cfg.Memory == 0 {
		cfg.Memory = defaultMemory
	}
	if cfg.Iterations == 0 {
		cfg.Iterations = defaultIterations
	}
	if cfg.Threads == 0 {
		cfg.Threads = defaultThreads
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = defaultMaxConcurrent
	}
	if err := validate(cfg); err != nil {
		return nil, err
	}
	return &Hasher{
		memory:     cfg.Memory,
		iterations: cfg.Iterations,
		threads:    cfg.Threads,
		slots:      make(chan struct{}, cfg.MaxConcurrent),
		gather:     make(chan struct{}, 1),
	}, nil
}

// validate takes a Config whose zero fields are already filled. Threads needs no check: a uint8 that
// is not zero is already 1 to 255.
func validate(cfg Config) error {
	switch {
	case cfg.Iterations > maxIterations:
		return invalid("Iterations", "above the maximum")
	case cfg.Memory < minMemoryPerLane*uint32(cfg.Threads):
		return invalid("Memory", "below the minimum for the threads")
	case cfg.Memory > maxMemory:
		return invalid("Memory", "above the maximum")
	case cfg.MaxConcurrent < 0:
		return invalid("MaxConcurrent", "below the minimum")
	case cfg.MaxConcurrent > maxMaxConcurrent:
		return invalid("MaxConcurrent", "above the maximum")
	}
	return nil
}

// invalid keeps its reasons to fixed words without digits: a setting's value could be a secret
// someone pasted in the wrong place, so it never reaches an error or a log.
func invalid(setting, reason string) error {
	return fault.New(ErrInvalidConfig, "setting", setting, "reason", reason)
}
