package benchkit

// Keep records what a /keep handler read, for the strings_stable gate. Routes does it for the
// engine prototypes; a candidate that registers its own routes (the real package, whose handlers
// take its own Ctx) calls it from its /keep handler.
func Keep(param, query, header string) {
	probe.mu.Lock()
	probe.kept = append(probe.kept, [3]string{param, query, header})
	probe.mu.Unlock()
}

// SlowEnded tells the disconnect_cancels finding that a /slow handler's context ended.
func SlowEnded() {
	select {
	case probe.slowEnded <- struct{}{}:
	default:
	}
}
