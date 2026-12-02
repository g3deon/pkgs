package local

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"sync/atomic"
	"syscall"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// Get implements objectstore.Store.
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, objectstore.Info, error) {
	rel, err := pathOf(key)
	if err != nil {
		return nil, objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Get", "key", key); err != nil {
		return nil, objectstore.Info{}, err
	}
	f, info, err := s.openObject("Get", key, rel)
	if err != nil {
		return nil, objectstore.Info{}, err
	}
	return &reader{ctx: ctx, key: key, f: f}, info, nil
}

// Stat implements objectstore.Store.
func (s *Store) Stat(ctx context.Context, key string) (objectstore.Info, error) {
	rel, err := pathOf(key)
	if err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Stat", "key", key); err != nil {
		return objectstore.Info{}, err
	}
	f, info, err := s.openObject("Stat", key, rel)
	if err != nil {
		return objectstore.Info{}, err
	}
	_ = f.Close() // read only: nothing to lose
	return info, nil
}

// Delete implements objectstore.Store.
func (s *Store) Delete(ctx context.Context, key string) error {
	rel, err := pathOf(key)
	if err != nil {
		return err
	}
	if err := ctxFault(ctx, "Delete", "key", key); err != nil {
		return err
	}
	_, isObject, err := s.lookup("Delete", key, rel)
	if err != nil || !isObject {
		return err
	}
	if err := s.unlinkFile(rel); err != nil {
		// Absent: a concurrent Delete got there first. A directory (EISDIR on Linux, EPERM on macOS,
		// told from a refused permission by looking): a Put of a child key filled the place, so the
		// key is absent too.
		if isAbsent(err) || errors.Is(err, syscall.EISDIR) || (errors.Is(err, syscall.EPERM) && s.isDirectory(rel)) {
			return nil
		}
		return storageFault(err, "Delete", "key", key)
	}
	s.removeEmptyParents(rel, key)
	return nil
}

// removeEmptyParents removes each directory above rel that the Delete left empty, up to the root,
// and stops at the first that is not. The object is already gone, so a failure here is logged
// and never returned. It only ever rmdirs: a file that replaced a directory since, or a symlink, is
// left alone (ENOTDIR), as is a directory that got a new entry (ENOTEMPTY).
func (s *Store) removeEmptyParents(rel, key string) {
	for dir := path.Dir(rel); dir != "."; dir = path.Dir(dir) {
		err := s.rmdir(dir)
		switch {
		case err == nil || errors.Is(err, fs.ErrNotExist):
			continue // gone, or a concurrent Delete removed it: its parents may be empty now
		case errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP):
			return
		default:
			s.logger.Warn("objectstore.cleanup.failed", "op", "Delete", "key", key, "error", err)
			return
		}
	}
}

// lookup looks at rel without following a link at its end. It reports the entry and true for a
// regular file, nothing and false for a missing path or a directory (neither is an object), and
// ErrStorage for anything else: a symlink is never an object, and neither is a FIFO or a device.
func (s *Store) lookup(op, key, rel string) (fs.FileInfo, bool, error) {
	info, err := s.root.Lstat(rel)
	switch {
	case err != nil && isAbsent(err):
		return nil, false, nil
	case err != nil:
		return nil, false, storageFault(err, op, "key", key)
	case info.IsDir():
		return nil, false, nil
	case !info.Mode().IsRegular():
		return nil, false, notAnObject(op, key)
	}
	return info, true, nil
}

func notAnObject(op, key string) error {
	return fault.New(objectstore.ErrStorage, "op", op, "key", key, "reason", "Not an object file")
}

// openObject opens the object's file, positioned after the header, with its Info. The caller closes
// the file. A missing object is ErrNotFound here, so Get never hands out a reader that fails on
// its first Read. What kind of entry is at rel is decided on the file that was opened, so a path
// swapped between a look and the open cannot make Get serve another entry; a link, a FIFO or a
// device is ErrStorage ("Not an object file").
func (s *Store) openObject(op, key, rel string) (*os.File, objectstore.Info, error) {
	f, isDir, err := s.openObjectFile(rel)
	switch {
	case err != nil && isAbsent(err): // missing, or a file where a directory of the path should be
		return nil, objectstore.Info{}, fault.New(objectstore.ErrNotFound, "key", key)
	case errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.EMLINK): // a link at the end
		return nil, objectstore.Info{}, notAnObject(op, key)
	case err != nil:
		return nil, objectstore.Info{}, storageFault(err, op, "key", key)
	case isDir:
		return nil, objectstore.Info{}, fault.New(objectstore.ErrNotFound, "key", key)
	case f == nil:
		return nil, objectstore.Info{}, notAnObject(op, key)
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close() // the Stat's error is the one to report
		return nil, objectstore.Info{}, storageFault(err, op, "key", key)
	}
	corrupt := func() error {
		_ = f.Close()
		return fault.New(objectstore.ErrStorage, "op", op, "key", key, "reason", "Corrupt object file")
	}
	if st.Size() < headerSize {
		return nil, objectstore.Info{}, corrupt()
	}
	etag, contentType, err := readHeader(f)
	if errors.Is(err, errCorrupt) {
		return nil, objectstore.Info{}, corrupt()
	}
	if err != nil {
		_ = f.Close()
		return nil, objectstore.Info{}, storageFault(err, op, "key", key)
	}
	return f, objectstore.Info{
		Key:         key,
		Size:        st.Size() - headerSize,
		ContentType: contentType,
		ETag:        etag,
		Modified:    st.ModTime().UTC(),
	}, nil
}

// reader is a Get's reader: it stays bound to the Get's context and reports a failed read as a fault.
type reader struct {
	ctx context.Context
	key string
	f   *os.File
	// closed makes a second Close nil, as in every driver: os.File.Close fails the second time.
	closed atomic.Bool
}

func (r *reader) Read(p []byte) (int, error) {
	if err := ctxFault(r.ctx, "Read", "key", r.key); err != nil {
		return 0, err
	}
	n, err := r.f.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		return n, storageFault(err, "Read", "key", r.key)
	}
	return n, err
}

func (r *reader) Close() error {
	if r.closed.Swap(true) {
		return nil
	}
	if err := r.f.Close(); err != nil {
		return storageFault(err, "Read", "key", r.key)
	}
	return nil
}
