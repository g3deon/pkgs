package local

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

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
	// probePrefix starts the name of the file Open renames into the root to prove it writable. A
	// crash between the rename and the removal leaves it there; no key can be it (it starts with a dot).
	probePrefix = ".probe-"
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
	if err := prepareTemp(root); err != nil {
		_ = root.Close() // the Open already failed; its own error is the one to report
		return nil, openFault(err, abs)
	}
	s := &Store{root: root, logger: logger}
	s.removeStaleTemp()
	logger.Info("objectstore.opened", "driver", "local", "root", abs)
	return s, nil
}

// errTempNotDirectory says .tmp exists and is not a real directory (a file, or a link).
var errTempNotDirectory = errors.New("local: .tmp is not a directory")

// prepareTemp makes sure tmpDir is a real directory of the root and that the root can be written:
// it creates a probe file in tmpDir, renames it into the root (what every Put does at its end,
// which a read-only root refuses even when tmpDir already exists and is writable) and removes it.
// The probe's name starts with a dot, so no key can be it.
func prepareTemp(root *os.Root) error {
	// A .tmp that is a link would be followed, and its target cleaned and written to as scratch.
	info, err := root.Lstat(tmpDir)
	if err != nil && errors.Is(err, fs.ErrNotExist) {
		if err = root.Mkdir(tmpDir, 0o700); err != nil && errors.Is(err, fs.ErrExist) { // another process made it
			err = nil
		}
		if err == nil {
			info, err = root.Lstat(tmpDir)
		}
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errTempNotDirectory
	}

	name := newETag()
	probeTmp, probe := tmpDir+"/"+name, probePrefix+name
	f, err := root.OpenFile(probeTmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_ = f.Close() // empty and unused: nothing to lose
	if err := root.Rename(probeTmp, probe); err != nil {
		_ = root.Remove(probeTmp) // the Rename's error is the one to report
		return err
	}
	return root.Remove(probe)
}

// openFault is the ErrOpen for an error from opening the root directory or preparing it: the four
// reasons a directory can be unusable, or none for anything else (a full disk, say). "Not writable"
// is only for the errors that say so (EACCES, EPERM, EROFS), never for a failure of another kind.
func openFault(err error, root string) error {
	switch {
	case errors.Is(err, errTempNotDirectory):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Temporary directory is not a directory")
	case errors.Is(err, fs.ErrNotExist):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Does not exist")
	case errors.Is(err, syscall.ENOTDIR):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Not a directory")
	case errors.Is(err, syscall.EACCES), errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EROFS):
		return fault.Wrap(err, objectstore.ErrOpen, "root", root, "reason", "Not writable")
	default:
		return fault.Wrap(err, objectstore.ErrOpen, "root", root)
	}
}

// removeStaleTemp deletes what crashed calls left: regular files directly in tmpDir (a Put's file),
// and the probe files Open's writability test makes in the root, never anything else and never
// through a link. A file is a leftover only when it is more than staleTemp old: a probe lives for
// a moment, and another process sharing the root may be inside its own Open. It is housekeeping: a
// failure is logged and never stops Open.
func (s *Store) removeStaleTemp() {
	removed := s.removeOld(tmpDir, func(string) bool { return true })
	removed += s.removeOld(".", func(name string) bool { return strings.HasPrefix(name, probePrefix) })
	if removed > 0 {
		s.logger.Debug("objectstore.tempFiles.removed", "count", removed)
	}
}

// removeOld removes the regular files of the directory dir whose name match accepts and that are
// more than staleTemp old, and reports how many it removed.
func (s *Store) removeOld(dir string, match func(name string) bool) int {
	d, err := s.openDir(dir)
	if err != nil {
		s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
		return 0
	}
	defer d.Close() // read only: nothing to lose
	// Names only: the type a directory read reports may be unknown, so each candidate's own status
	// is taken below, on the descriptor.
	names, err := d.Readdirnames(-1)
	if err != nil {
		s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
		return 0
	}
	removed := 0
	for _, name := range names {
		if !match(name) {
			continue
		}
		// The entry's own status, on the descriptor of the directory, and the removal in the same call:
		// unlinkat without AT_REMOVEDIR removes a file and refuses a directory.
		gone := false
		err := withFD(d, func(fd int) error {
			var st unix.Stat_t
			if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				return err
			}
			mtime := time.Unix(st.Mtim.Unix())
			if st.Mode&unix.S_IFMT != unix.S_IFREG || time.Since(mtime) < staleTemp {
				return nil
			}
			gone = true
			return unix.Unlinkat(fd, name, 0)
		})
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) { // another process removed it first
				s.logger.Warn("objectstore.cleanup.failed", "op", "Open", "error", err)
			}
			continue
		}
		if !gone {
			continue
		}
		removed++
	}
	return removed
}

// Close releases the directory. Calls after it fail with ErrStorage (reason "Closed"); a reader
// Get returned before keeps working, since it holds its own file.
func (s *Store) Close() error {
	if err := s.root.Close(); err != nil {
		return fault.Wrap(err, objectstore.ErrStorage)
	}
	return nil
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
