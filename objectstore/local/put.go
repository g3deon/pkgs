package local

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

const (
	copyBufferSize = 32 << 10
	// maxPublishTries bounds the retries of MkdirAll and Rename against a concurrent Delete when
	// the context has no deadline to end them.
	maxPublishTries = 100
)

// Put implements objectstore.Store. The body goes to a file in tmpDir, which is renamed over the
// key's file once it is complete, so a reader sees the old object or the new one whole. The
// body is never held in memory: it is copied through a 32 KiB buffer.
func (s *Store) Put(ctx context.Context, key string, body io.Reader, opts objectstore.PutOptions) (objectstore.Info, error) {
	rel, err := pathOf(key)
	if err != nil {
		return objectstore.Info{}, err
	}
	if err := objectstore.ValidateContentType(opts.ContentType); err != nil {
		return objectstore.Info{}, err
	}
	if err := ctxFault(ctx, "Put", "key", key); err != nil {
		return objectstore.Info{}, err
	}
	contentType := opts.ContentType
	if contentType == "" {
		contentType = objectstore.DefaultContentType
	}
	etag := newETag()

	tmpName := tmpDir + "/" + newETag()
	tmp, err := s.root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return objectstore.Info{}, putFailure(ctx, key, err)
	}
	published, closed := false, false
	defer func() {
		if !closed {
			_ = tmp.Close() // the Put already failed; its own error is the one to report
		}
		if published {
			return
		}
		if err := s.root.Remove(tmpName); err != nil && !errors.Is(err, fs.ErrNotExist) {
			s.logger.Warn("objectstore.cleanup.failed", "op", "Put", "key", key, "error", err)
		}
	}()

	size, err := copyBody(ctx, key, tmp, body)
	if err != nil {
		return objectstore.Info{}, err
	}
	// The context wins over any later failure too: a Put that fails after the context ended is a
	// canceled call, whatever the disk said.
	if err := writeHeader(tmp, etag, contentType); err != nil {
		return objectstore.Info{}, putFailure(ctx, key, err)
	}
	closed = true
	if err := tmp.Close(); err != nil {
		return objectstore.Info{}, putFailure(ctx, key, err)
	}
	parent, err := s.publish(ctx, tmpName, rel, key)
	if err != nil {
		return objectstore.Info{}, err
	}
	published = true
	s.syncDir(parent, key)

	return objectstore.Info{Key: key, Size: size, ContentType: contentType, ETag: etag}, nil
}

// putFailure is the error of a Put step that failed with err: the context's fault if the context
// has ended, else the os error as a fault.
func putFailure(ctx context.Context, key string, err error) error {
	if cerr := ctxFault(ctx, "Put", "key", key); cerr != nil {
		return cerr
	}
	return storageFault(err, "Put", "key", key)
}

// copyBody writes a placeholder header and then the body into tmp, and reports how many body bytes
// it wrote. The body is read through a reader that looks at the context before each Read, so a
// body that never ends cannot hold the Put past its deadline. When more than one thing went wrong
// the context's fault wins, then the body's error (ErrBodyRead), then the disk's.
func copyBody(ctx context.Context, key string, tmp *os.File, body io.Reader) (int64, error) {
	var (
		size     int64
		bodyErr  error
		writeErr error
	)
	// The header is rewritten at offset 0 once the ETag and type are known; these bytes only hold its place.
	if _, err := tmp.Write(make([]byte, headerSize)); err != nil {
		writeErr = err
	}
	src := &bodyReader{ctx: ctx, key: key, r: body}
	buf := make([]byte, copyBufferSize)
	for writeErr == nil {
		n, err := src.Read(buf)
		if err != nil && !errors.Is(err, io.EOF) {
			bodyErr = err
			break
		}
		if n > 0 {
			if _, werr := tmp.Write(buf[:n]); werr != nil {
				writeErr = werr
				break
			}
			size += int64(n)
		}
		if err != nil { // io.EOF
			break
		}
	}

	if cerr := ctxFault(ctx, "Put", "key", key); cerr != nil {
		return 0, cerr
	}
	if bodyErr != nil {
		return 0, fault.Wrap(bodyErr, objectstore.ErrBodyRead, "key", key)
	}
	if writeErr != nil {
		return 0, storageFault(writeErr, "Put", "key", key)
	}
	return size, nil
}

// writeHeader writes the real header over the placeholder and flushes the file to disk.
func writeHeader(tmp *os.File, etag, contentType string) error {
	if _, err := tmp.WriteAt(encodeHeader(etag, contentType), 0); err != nil {
		return err
	}
	return tmp.Sync()
}

// bodyReader is a Put's view of its body: it looks at the context before each Read. A Read that
// blocks is the body's own problem.
type bodyReader struct {
	ctx context.Context
	key string
	r   io.Reader
}

func (b *bodyReader) Read(p []byte) (int, error) {
	if err := ctxFault(b.ctx, "Put", "key", b.key); err != nil {
		return 0, err
	}
	return b.r.Read(p)
}

// publish moves the finished temporary file to rel, making the key's directories first, and returns
// the directory it moved the file into (the caller closes it). No step follows a link: the
// directories are made and opened one name at a time with O_NOFOLLOW (makeDirs) and the file is
// renamed from .tmp's descriptor into the directory's, so a link anywhere in the key's directories,
// even one that stays inside the root, is refused (ErrStorage, "Not an object file") and nothing is
// written through it. A file where a directory must be, and a non-empty directory where the file must
// be, are ErrKeyConflict; an empty directory where the file must be (left by a crash or a race) is
// removed. When a concurrent Delete removes a directory between the two steps, both are tried again
// until the context ends, or at most maxPublishTries times when it has no deadline.
func (s *Store) publish(ctx context.Context, tmpName, rel, key string) (*os.File, error) {
	tmp, err := s.openDir(tmpDir)
	if err != nil {
		return nil, putFailure(ctx, key, err)
	}
	defer tmp.Close() // read only: nothing to lose
	dir, name := path.Dir(rel), path.Base(rel)
	_, hasDeadline := ctx.Deadline()
	for try := 1; ; try++ {
		parent, err := s.makeDirs(dir)
		if err == nil {
			err = withFD(parent, func(parentFD int) error {
				return withFD(tmp, func(tmpFD int) error {
					if err := unix.Renameat(tmpFD, path.Base(tmpName), parentFD, name); err != nil {
						return &os.LinkError{Op: "renameat", Old: tmpName, New: rel, Err: err}
					}
					return nil
				})
			})
			if err == nil {
				return parent, nil
			}
			_ = parent.Close() // read only: nothing to lose
		}
		if cerr := ctxFault(ctx, "Put", "key", key); cerr != nil {
			return nil, cerr
		}

		// capped is true for an error that may be a race but may also be permanent: it is retried
		// at most maxPublishTries times even under a deadline.
		capped := false
		switch {
		case errors.Is(err, syscall.ELOOP):
			return nil, notAnObject("Put", key)
		case s.isDirectory(rel):
			if err := s.removeEmptyTarget(rel, key); err != nil {
				return nil, err
			}
		case errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EEXIST) || errors.Is(err, syscall.EISDIR):
			// The walk says ENOTDIR for a file in the path and Renameat EISDIR for a directory at
			// the key that a Delete has removed since the Lstat above, and EEXIST can be a
			// concurrent Delete's doing too: only a file that is really there is a conflict.
			switch s.blocker(dir) {
			case blockedByFile:
				return nil, fault.New(objectstore.ErrKeyConflict, "key", key)
			case blockedByLink:
				return nil, notAnObject("Put", key)
			}
			capped = true
		case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EINVAL):
			// The directory was removed under us (macOS says EINVAL when mkdirat is given a
			// directory that has just been removed, Linux ENOENT), unless it is the temporary file
			// that is gone: then trying again can never work.
			if _, lerr := s.root.Lstat(tmpName); lerr != nil {
				return nil, storageFault(err, "Put", "key", key)
			}
			capped = errors.Is(err, syscall.EINVAL)
		default:
			return nil, storageFault(err, "Put", "key", key)
		}
		if (capped || !hasDeadline) && try >= maxPublishTries {
			return nil, storageFault(err, "Put", "key", key)
		}
		// The wait ends with the context, which the next pass reports.
		wait := time.NewTimer(time.Duration(min(try, 10)) * time.Millisecond)
		select {
		case <-ctx.Done():
			wait.Stop()
		case <-wait.C:
		}
	}
}

type blocking int

const (
	notBlocked    blocking = iota
	blockedByFile          // a regular file is where a directory of the path must be
	blockedByLink          // a symlink is, which the store never follows out of the root
)

// blocker looks at dir and each directory above it, without following links, for the first that is
// not a directory.
func (s *Store) blocker(dir string) blocking {
	for ; dir != "."; dir = path.Dir(dir) {
		info, err := s.root.Lstat(dir)
		switch {
		case err != nil || info.IsDir():
			continue
		case info.Mode()&fs.ModeSymlink != 0:
			return blockedByLink
		default:
			return blockedByFile
		}
	}
	return notBlocked
}

// isDirectory reports whether a directory (not a link to one) is at rel.
func (s *Store) isDirectory(rel string) bool {
	info, err := s.root.Lstat(rel)
	return err == nil && info.IsDir()
}

// removeEmptyTarget clears the empty directory that sits where an object's file must go. A directory
// with anything in it, even only empty directories, holds other keys or what may become them: this
// key is their parent. It only rmdirs, so a file a concurrent Put renamed into place meanwhile is
// never removed.
func (s *Store) removeEmptyTarget(rel, key string) error {
	err := s.rmdir(rel)
	switch {
	case err == nil || isAbsent(err):
		// Gone, or a file (ENOTDIR) is there now: nothing to clear, and the next rename decides.
		return nil
	case errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST):
		return fault.New(objectstore.ErrKeyConflict, "key", key)
	default:
		return storageFault(err, "Put", "key", key)
	}
}

// syncDir flushes the directory the object was renamed into, which it closes, so the rename
// survives a crash. The object is already in place, and an error here must not turn a stored Put
// into a failed one: it is logged.
func (s *Store) syncDir(d *os.File, key string) {
	err := d.Sync()
	_ = d.Close() // read only: nothing to lose
	if err != nil {
		s.logger.Warn("objectstore.dirSync.failed", "op", "Put", "key", key, "error", err)
	}
}
