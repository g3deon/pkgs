package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"iter"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

var _ objectstore.Store = (*Store)(nil)

const (
	// tmpDir holds the files of Puts in flight, inside the root so a rename into place never
	// crosses a file system. No key can name it: no file name starts with a dot.
	tmpDir = ".tmp"
	// staleTemp is the age after which a file in tmpDir is a crashed Put's leftover. Several
	// processes may share a root, and an hour is far past any Put.
	staleTemp = time.Hour
)

// Store is an objectstore.Store over a directory, safe for concurrent use. Open makes one.
type Store struct {
	root   *os.Root
	logger *slog.Logger
}

// Open opens the directory cfg.Root as a store. It must exist and be a writable directory. A nil
// logger panics. Every later access goes through the *os.Root Open makes, so a symlink planted
// inside the directory cannot lead a call outside it.
func Open(cfg Config, logger *slog.Logger) (*Store, error) {
	if logger == nil {
		panic("local: Open needs a logger")
	}
	if cfg.Root == "" {
		return nil, fault.New(objectstore.ErrInvalidConfig, "setting", "Root", "reason", "Empty")
	}
	abs, err := filepath.Abs(cfg.Root)
	if err != nil {
		return nil, fault.Wrap(err, objectstore.ErrOpen, "root", cfg.Root)
	}

	// os.OpenRoot on a file fails with an error no errno matches, so the kind is looked at first.
	info, err := os.Stat(abs)
	if err != nil {
		return nil, openFault(err, abs)
	}
	if !info.IsDir() {
		return nil, fault.New(objectstore.ErrOpen, "root", abs, "reason", "Not a directory")
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, openFault(err, abs)
	}
	if err := root.MkdirAll(tmpDir, 0o700); err != nil {
		_ = root.Close() // the Open already failed; its own error is the one to report
		return nil, fault.Wrap(err, objectstore.ErrOpen, "root", abs, "reason", "Not writable")
	}
	s := &Store{root: root, logger: logger}
	s.removeStaleTemp()
	logger.Info("objectstore.opened", "driver", "local", "root", abs)
	return s, nil
}

// openFault is the ErrOpen for an error from opening the root directory: the three reasons a
// directory can be unusable, or none for anything else.
func openFault(err error, root string) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Does not exist")
	case errors.Is(err, syscall.ENOTDIR):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Not a directory")
	case errors.Is(err, fs.ErrPermission):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Not writable")
	default:
		return fault.Wrap(err, objectstore.ErrOpen, "root", root)
	}
}

// removeStaleTemp deletes what crashed Puts left in tmpDir. It is housekeeping: a failure is
// logged and never stops Open.
func (s *Store) removeStaleTemp() {
	dir, err := s.root.Open(tmpDir)
	if err != nil {
		s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
		return
	}
	entries, err := dir.ReadDir(-1)
	_ = dir.Close() // read only: nothing to lose
	if err != nil {
		s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
		return
	}
	removed := 0
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < staleTemp {
			continue
		}
		if err := s.root.Remove(tmpDir + "/" + e.Name()); err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // another process removed it first
				s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
			}
			continue
		}
		removed++
	}
	if removed > 0 {
		s.logger.Debug("objectstore.tempFiles.removed", "count", removed)
	}
}

// Close releases the directory. Calls after it fail with ErrStorage (reason "Closed"); a reader
// Get returned before keeps working, since it holds its own file.
func (s *Store) Close() error {
	if err := s.root.Close(); err != nil {
		return fault.Wrap(err, objectstore.ErrStorage)
	}
	return nil
}

// List implements objectstore.Store. It is a stub until the listing is built.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error] {
	return func(yield func(objectstore.Info, error) bool) {
		yield(objectstore.Info{}, fault.New(objectstore.ErrStorage, "op", "List", "prefix", prefix))
	}
}

// ctxFault is nil while ctx is live, and otherwise the fault for how it ended, wrapping the
// context's own error. The pair k=v names what the call was about (key or prefix).
func ctxFault(ctx context.Context, op, k, v string) error {
	err := ctx.Err()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return fault.Wrap(err, objectstore.ErrTimeout, "op", op, k, v)
	default:
		return fault.Wrap(err, objectstore.ErrCanceled, "op", op, k, v)
	}
}

// storageFault is the one place an os error becomes a fault: a refused permission is
// ErrAccessDenied, a closed store is ErrStorage with the reason "Closed", and anything else (a full
// disk, a link that leads out of the root) is ErrStorage wrapping the os error as it is.
func storageFault(err error, op, k, v string) error {
	switch {
	case errors.Is(err, os.ErrClosed):
		return fault.Wrap(err, objectstore.ErrStorage, "op", op, k, v, "reason", "Closed")
	case errors.Is(err, fs.ErrPermission):
		return fault.Wrap(err, objectstore.ErrAccessDenied, "op", op, k, v)
	default:
		return fault.Wrap(err, objectstore.ErrStorage, "op", op, k, v)
	}
}

// isAbsent reports whether err says nothing is at a path: it, or a directory on the way, is missing,
// or a file is where a directory should be.
func isAbsent(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// newETag is 16 random bytes in lowercase hex: cheaper than hashing the object, and the ETag is
// opaque (it promises no content hash). It also names a Put's temporary file.
func newETag() string {
	var b [16]byte
	// crypto/rand.Read never fails since Go 1.24: it crashes the program instead.
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
