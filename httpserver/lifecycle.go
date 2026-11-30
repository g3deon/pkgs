package httpserver

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// lifecycle is what Start leaves behind. mu guards the fields written by Start; done and err are
// written by the serving goroutine, err before done is closed, so a reader that has seen done closed
// may read err.
type lifecycle struct {
	mu      sync.Mutex
	started bool
	ln      net.Listener
	eng     *engine
	done    chan struct{}
	err     error
	// stopped makes "http.server.stopped" a single line however many times Shutdown is called.
	stopped sync.Once
}

// Start binds Config.Address and serves in the background. The bind is synchronous, so an address
// that is taken is an error here and not a log line later. Routes cannot be added after it; calling
// it twice is a program error and panics.
func (s *Server) Start() error {
	s.life.mu.Lock()
	defer s.life.mu.Unlock()
	if s.life.started {
		panic("httpserver: Start called twice")
	}
	ln, err := net.Listen("tcp", s.cfg.Address)
	if err != nil {
		return fault.Wrap(err, ErrListen, "address", s.cfg.Address)
	}
	s.life.started = true
	s.life.ln = ln
	s.life.eng = s.engine()
	s.life.done = make(chan struct{})
	// The bound address, not the configured one: ":0" says nothing.
	address := ln.Addr().String()
	s.log.Info("http.server.listening", "address", address)
	go func(eng *engine, done chan<- struct{}) {
		// Closed however serving ends, so Run never waits for a server that is already gone.
		defer close(done)
		if err := eng.serve(ln); err != nil {
			s.life.err = fault.Wrap(err, ErrListen, "address", address)
			s.log.Error("http.server.failed", "error", s.life.err)
		}
	}(s.life.eng, s.life.done)
	return nil
}

// Addr is the address Start bound, which tells a program that asked for port 0 where it listens;
// nil before Start succeeds.
func (s *Server) Addr() net.Addr {
	s.life.mu.Lock()
	defer s.life.mu.Unlock()
	if s.life.ln == nil {
		return nil
	}
	return s.life.ln.Addr()
}

// Shutdown stops accepting and waits for the requests in flight, so each is answered, until ctx's
// deadline or Config.ShutdownTimeout, whichever is first. Past it, every connection is closed and
// the error is ErrShutdownTimeout, with the pair timeout (the bound that was waited), or reason when
// ctx had already ended and nothing was waited. After a forced close Shutdown returns once serving
// has stopped, not once the handlers have: a handler that ignores its context may still be running.
// Before Start it does nothing and returns nil.
func (s *Server) Shutdown(ctx context.Context) error {
	s.life.mu.Lock()
	eng, done := s.life.eng, s.life.done
	s.life.mu.Unlock()
	if eng == nil {
		return nil
	}
	bound := s.cfg.ShutdownTimeout
	if deadline, ok := ctx.Deadline(); ok {
		bound = min(bound, max(time.Until(deadline), 0))
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	err := eng.shutdown(ctx)
	// Serving ends as soon as the listener closes, with the connections still being answered; waiting
	// for it makes a failure it logged come before what Shutdown reports.
	<-done
	if err != nil {
		// Only a deadline that really passed has a bound to report; a context that was cancelled, or
		// had ended already, did not wait for it.
		if errors.Is(err, context.DeadlineExceeded) && bound > 0 {
			return fault.New(ErrShutdownTimeout, "timeout", bound.Round(time.Millisecond))
		}
		return fault.New(ErrShutdownTimeout, "reason", "context ended")
	}
	s.life.stopped.Do(func() { s.log.Info("http.server.stopped") })
	return nil
}

// Run is Start, then waiting for ctx to end (a program passes signal.NotifyContext with the
// interrupt and terminate signals) or for serving to stop, then Shutdown on a fresh context, since
// ctx has ended and a stop that began with it would have no time. It is nil on a clean stop.
func (s *Server) Run(ctx context.Context) error {
	if err := s.Start(); err != nil {
		return err
	}
	done := s.life.done
	select {
	case <-ctx.Done():
	case <-done:
	}
	if err := s.Shutdown(context.Background()); err != nil {
		return err
	}
	// Shutdown has waited for done, which is what makes reading err safe.
	return s.life.err
}
